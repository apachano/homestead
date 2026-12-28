package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/config"
)

const (
	// DefaultBaseDir is the Debian installation root holding releases/ and current/previous symlinks.
	DefaultBaseDir = "/opt/homestead"
	// DefaultStateDir holds homestead-updater's transaction metadata and staging directory.
	DefaultStateDir = "/var/lib/homestead-updater"
	// DefaultDataDir is Homestead Manager's persistent state directory.
	DefaultDataDir = "/var/lib/homestead"
	// DefaultMarketplaceFile is the server-owned marketplace catalog preserved across updates.
	DefaultMarketplaceFile = "/etc/homestead/marketplace.json"
	// DefaultHealthURL is the loopback health endpoint polled after restarting the manager.
	DefaultHealthURL = "http://127.0.0.1:8080/api/health"
	// DefaultServiceName is the systemd unit restarted during activation and rollback.
	DefaultServiceName = "homestead-manager"
	// DefaultServiceUser is the unprivileged account running homestead-manager.
	DefaultServiceUser = "homestead"
	// DefaultReleaseRetention is how many release directories are kept (never removing current/previous).
	DefaultReleaseRetention = 3
	// maxBinaryBytes caps extracted manager binary size.
	maxBinaryBytes = 100 << 20 // 100 MiB
)

// ErrBusy indicates another update or rollback operation is currently running.
var ErrBusy = errors.New("update already in progress")

// ErrActiveAppOperations indicates app lifecycle operations are running and must finish first.
var ErrActiveAppOperations = errors.New("cannot update while application operations are in progress")

// HealthSnapshot mirrors GET /api/health returned by homestead-manager.
type HealthSnapshot struct {
	Status           string `json:"status"`
	Version          string `json:"version"`
	Commit           string `json:"commit"`
	StateLoaded      bool   `json:"state_loaded"`
	DockerReachable  bool   `json:"docker_reachable"`
	ActiveOperations int    `json:"active_operations"`
}

// ServiceController restarts the managed systemd service.
type ServiceController interface {
	Restart(ctx context.Context) error
}

// HealthProbe queries the running manager's loopback health endpoint.
type HealthProbe interface {
	Check(ctx context.Context) (HealthSnapshot, error)
}

// SmokeTester executes a staged binary's -version flag before activation.
type SmokeTester interface {
	VerifyVersion(ctx context.Context, binaryPath string) (string, error)
}

// EngineConfig configures filesystem paths and timing for the updater engine.
type EngineConfig struct {
	BaseDir          string
	StateDir         string
	DataDir          string
	MarketplaceFile  string
	ManifestURL      string
	Channel          string
	HealthURL        string
	ServiceName      string
	ServiceUser      string
	Platform         string
	TrustedKeys      []ed25519.PublicKey
	HealthTimeout    time.Duration
	HealthInterval   time.Duration
	RequiredHealthy  int
	BackupRetention  int
	ReleaseRetention int
	StateUID         int
	StateGID         int
}

// Engine executes signed updates, backups, health-gated activations, and rollbacks.
type Engine struct {
	cfg     EngineConfig
	fetcher HTTPFetcher
	service ServiceController
	health  HealthProbe
	smoke   SmokeTester
	now     func() time.Time
}

// EngineDeps holds optional test doubles injected into Engine.
type EngineDeps struct {
	Fetcher HTTPFetcher
	Service ServiceController
	Health  HealthProbe
	Smoke   SmokeTester
	Now     func() time.Time
}

// pendingTx records an in-flight activation so crashes can be inspected or recovered.
type pendingTx struct {
	OldVersion         string    `json:"old_version"`
	NewVersion         string    `json:"new_version"`
	BackupPath         string    `json:"backup_path"`
	PreDockerReachable bool      `json:"pre_docker_reachable"`
	StartedAt          time.Time `json:"started_at"`
}

// NewEngine constructs an Engine with production defaults for omitted dependencies.
func NewEngine(cfg EngineConfig, deps EngineDeps) *Engine {
	applyEngineDefaults(&cfg)
	if deps.Fetcher == nil {
		deps.Fetcher = NewDefaultFetcher()
	}
	if deps.Service == nil {
		deps.Service = systemdController{serviceName: cfg.ServiceName}
	}
	if deps.Health == nil {
		deps.Health = httpHealthProbe{url: cfg.HealthURL, client: &http.Client{Timeout: 3 * time.Second}}
	}
	if deps.Smoke == nil {
		deps.Smoke = execSmokeTester{serviceUser: cfg.ServiceUser}
	}
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Engine{
		cfg:     cfg,
		fetcher: deps.Fetcher,
		service: deps.Service,
		health:  deps.Health,
		smoke:   deps.Smoke,
		now:     deps.Now,
	}
}

// applyEngineDefaults populates omitted EngineConfig fields with safe production defaults.
func applyEngineDefaults(cfg *EngineConfig) {
	if cfg.BaseDir == "" {
		cfg.BaseDir = DefaultBaseDir
	}
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir
	}
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultDataDir
	}
	if cfg.MarketplaceFile == "" {
		cfg.MarketplaceFile = DefaultMarketplaceFile
	}
	if cfg.Channel == "" {
		cfg.Channel = "stable"
	}
	if cfg.HealthURL == "" {
		cfg.HealthURL = DefaultHealthURL
	}
	if cfg.ServiceName == "" {
		cfg.ServiceName = DefaultServiceName
	}
	if cfg.ServiceUser == "" {
		cfg.ServiceUser = DefaultServiceUser
	}
	if cfg.Platform == "" {
		cfg.Platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	if cfg.HealthTimeout <= 0 {
		cfg.HealthTimeout = 30 * time.Second
	}
	if cfg.HealthInterval <= 0 {
		cfg.HealthInterval = time.Second
	}
	if cfg.RequiredHealthy <= 0 {
		cfg.RequiredHealthy = 3
	}
	if cfg.BackupRetention <= 0 {
		cfg.BackupRetention = DefaultBackupRetention
	}
	if cfg.ReleaseRetention <= 0 {
		cfg.ReleaseRetention = DefaultReleaseRetention
	}
}

// Status reports current/previous symlinked releases and last persisted update outcome.
func (engine *Engine) Status() StatusSnapshot {
	snap := StatusSnapshot{
		CurrentVersion:   readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current")),
		PreviousVersion:  readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "previous")),
		UpdaterAvailable: true,
	}
	if last, err := engine.readLastResult(); err == nil {
		snap.LastResult = &last
	}
	return snap
}

// Check fetches and verifies the release manifest for the configured channel.
func (engine *Engine) Check(ctx context.Context) (StatusSnapshot, error) {
	return engine.CheckForChannel(ctx, "")
}

// CheckForChannel fetches and verifies the manifest for an optional channel override.
func (engine *Engine) CheckForChannel(ctx context.Context, requestedChannel string) (StatusSnapshot, error) {
	snap := engine.Status()
	now := engine.now()
	snap.LastCheckedAt = &now
	channel, manifestURL, err := engine.resolveChannelAndURL(requestedChannel)
	if err != nil {
		snap.CheckError = err.Error()
		return snap, err
	}
	manifest, err := engine.fetchVerifiedManifest(ctx, channel, manifestURL)
	if err != nil {
		snap.CheckError = err.Error()
		return snap, err
	}
	available, err := selectAvailableUpdate(manifest, snap.CurrentVersion, engine.cfg.Platform)
	if err != nil {
		snap.CheckError = err.Error()
		return snap, err
	}
	snap.AvailableUpdate = available
	return snap, nil
}

// Apply verifies, backs up, stages, activates, and health-checks targetVersion with auto-rollback.
func (engine *Engine) Apply(ctx context.Context, targetVersion string, emit func(ProgressEvent)) (StatusSnapshot, error) {
	return engine.ApplyForChannel(ctx, targetVersion, "", emit)
}

// ApplyForChannel applies targetVersion from the requested channel ("stable" or "beta").
func (engine *Engine) ApplyForChannel(ctx context.Context, targetVersion string, requestedChannel string, emit func(ProgressEvent)) (StatusSnapshot, error) {
	unlock, err := engine.acquireLock()
	if err != nil {
		return engine.Status(), err
	}
	defer unlock()

	channel, manifestURL, err := engine.resolveChannelAndURL(requestedChannel)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, err, emit)
	}
	engine.emitEvent(emit, StageChecking, "Verifying release manifest", targetVersion)
	manifest, err := engine.fetchVerifiedManifest(ctx, channel, manifestURL)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, err, emit)
	}
	if targetVersion != "" {
		cmp, cmpErr := CompareVersions(manifest.Version, targetVersion)
		if cmpErr != nil || cmp != 0 {
			return engine.failBeforeSwap(targetVersion,
				fmt.Errorf("requested version %q does not match signed manifest version %q", targetVersion, manifest.Version), emit)
		}
	}
	artifact, ok := manifest.Artifacts[engine.cfg.Platform]
	if !ok {
		return engine.failBeforeSwap(manifest.Version, fmt.Errorf("manifest has no artifact for %s", engine.cfg.Platform), emit)
	}
	oldVersion := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current"))
	if manifest.MinSupportedVersion != "" && oldVersion != "" {
		if cmp, cmpErr := CompareVersions(oldVersion, manifest.MinSupportedVersion); cmpErr == nil && cmp < 0 {
			return engine.failBeforeSwap(manifest.Version,
				fmt.Errorf("current version %s is older than minimum supported version %s for %s",
					oldVersion, manifest.MinSupportedVersion, manifest.Version), emit)
		}
	}
	preHealth, err := engine.checkPreconditions(ctx)
	if err != nil {
		return engine.failBeforeSwap(manifest.Version, err, emit)
	}
	backupPath, err := engine.createPreUpdateBackup(oldVersion, manifest.Version, emit)
	if err != nil {
		return engine.failBeforeSwap(manifest.Version, err, emit)
	}
	stagedBin, cleanupStage, err := engine.downloadAndStage(ctx, artifact, manifest.Version, emit)
	if err != nil {
		return engine.failBeforeSwap(manifest.Version, err, emit)
	}
	defer cleanupStage()

	return engine.activateAndVerify(ctx, activateOptions{
		oldVersion:         oldVersion,
		newVersion:         manifest.Version,
		stagedBinary:       stagedBin,
		backupPath:         backupPath,
		preDockerReachable: preHealth.DockerReachable,
	}, emit)
}

// InstallLocal installs a local binary or tar.gz archive through backup, smoke-test, and rollback.
func (engine *Engine) InstallLocal(ctx context.Context, sourcePath string, targetVersion string, emit func(ProgressEvent)) (StatusSnapshot, error) {
	unlock, err := engine.acquireLock()
	if err != nil {
		return engine.Status(), err
	}
	defer unlock()

	oldVersion := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current"))
	preHealth, err := engine.checkPreconditions(ctx)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, err, emit)
	}
	backupPath, err := engine.createPreUpdateBackup(oldVersion, targetVersion, emit)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, err, emit)
	}
	stagedBin, cleanupStage, err := engine.stageLocalFile(sourcePath)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, err, emit)
	}
	defer cleanupStage()
	engine.emitEvent(emit, StageInstalling, "Smoke-testing local binary", targetVersion)
	detected, err := engine.smoke.VerifyVersion(ctx, stagedBin)
	if err != nil {
		return engine.failBeforeSwap(targetVersion, fmt.Errorf("smoke test failed: %w", err), emit)
	}
	if targetVersion == "" {
		targetVersion = detected
	}
	if !isSafeVersionLabel(targetVersion) {
		return engine.failBeforeSwap(targetVersion, fmt.Errorf("invalid target release version %q", targetVersion), emit)
	}
	releasesDir := filepath.Clean(filepath.Join(engine.cfg.BaseDir, "releases"))
	destDir := filepath.Clean(filepath.Join(releasesDir, targetVersion))
	if rel, relErr := filepath.Rel(releasesDir, destDir); relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return engine.failBeforeSwap(targetVersion, fmt.Errorf("invalid target release path for %q", targetVersion), emit)
	}
	return engine.activateAndVerify(ctx, activateOptions{
		oldVersion:         oldVersion,
		newVersion:         targetVersion,
		stagedBinary:       stagedBin,
		backupPath:         backupPath,
		preDockerReachable: preHealth.DockerReachable,
	}, emit)
}

// Rollback atomically swaps current back to previous and verifies the service recovers.
func (engine *Engine) Rollback(ctx context.Context, emit func(ProgressEvent)) (StatusSnapshot, error) {
	unlock, err := engine.acquireLock()
	if err != nil {
		return engine.Status(), err
	}
	defer unlock()

	currentVersion := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current"))
	previousVersion := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "previous"))
	if previousVersion == "" {
		return engine.Status(), errors.New("no previous release available to roll back to")
	}
	if _, err := engine.checkPreconditions(ctx); err != nil {
		return engine.Status(), err
	}
	engine.emitEvent(emit, StageRollingBack, fmt.Sprintf("Rolling back to %s", previousVersion), previousVersion)
	previousLink := filepath.Join(engine.cfg.BaseDir, "previous")
	currentLink := filepath.Join(engine.cfg.BaseDir, "current")
	restoreLinks := func() {
		if currentVersion != "" {
			if linkErr := swapSymlinkAtomic(currentLink, filepath.Join("releases", currentVersion)); linkErr != nil {
				slog.Error("failed to restore current symlink after manual rollback failure", "version", currentVersion, "error", linkErr)
			}
		}
		if previousVersion != "" {
			if linkErr := swapSymlinkAtomic(previousLink, filepath.Join("releases", previousVersion)); linkErr != nil {
				slog.Error("failed to restore previous symlink after manual rollback failure", "version", previousVersion, "error", linkErr)
			}
		}
	}
	if err := swapSymlinkAtomic(currentLink, filepath.Join("releases", previousVersion)); err != nil {
		return engine.Status(), err
	}
	if currentVersion != "" && currentVersion != previousVersion {
		if err := swapSymlinkAtomic(previousLink, filepath.Join("releases", currentVersion)); err != nil {
			restoreLinks()
			return engine.Status(), fmt.Errorf("update previous symlink failed: %w", err)
		}
	}
	if err := engine.service.Restart(ctx); err != nil {
		restoreLinks()
		return engine.Status(), fmt.Errorf("restart after rollback failed: %w", err)
	}
	if err := engine.waitForHealthy(ctx, previousVersion, false); err != nil {
		restoreLinks()
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if restartErr := engine.service.Restart(rollbackCtx); restartErr != nil {
			slog.Error("failed to restart previous release after rollback health failure", "error", restartErr)
		}
		return engine.Status(), fmt.Errorf("health check after rollback failed: %w", err)
	}
	result := LastResult{
		State:         StageSucceeded,
		TargetVersion: previousVersion,
		ActiveVersion: previousVersion,
		Reason:        fmt.Sprintf("manual rollback from %s", currentVersion),
		FinishedAt:    engine.now(),
	}
	_ = engine.writeLastResult(result)
	engine.emitEvent(emit, StageSucceeded, fmt.Sprintf("Rolled back to %s", previousVersion), previousVersion)
	return engine.Status(), nil
}

// activateOptions groups parameters for installing a staged binary and running the health gate.
type activateOptions struct {
	oldVersion         string
	newVersion         string
	stagedBinary       string
	backupPath         string
	preDockerReachable bool
}

// activateAndVerify installs the release directory, swaps symlinks, restarts, and rolls back on failure.
func (engine *Engine) activateAndVerify(ctx context.Context, opts activateOptions, emit func(ProgressEvent)) (StatusSnapshot, error) {
	releaseDir := filepath.Join(engine.cfg.BaseDir, "releases", opts.newVersion)
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		return engine.failBeforeSwap(opts.newVersion, err, emit)
	}
	binaryDest := filepath.Join(releaseDir, "homestead-manager")
	if err := copyFileAtomic(opts.stagedBinary, binaryDest, 0o755); err != nil {
		return engine.failBeforeSwap(opts.newVersion, err, emit)
	}
	if err := engine.writePending(pendingTx{
		OldVersion:         opts.oldVersion,
		NewVersion:         opts.newVersion,
		BackupPath:         opts.backupPath,
		PreDockerReachable: opts.preDockerReachable,
		StartedAt:          engine.now(),
	}); err != nil {
		return engine.failBeforeSwap(opts.newVersion, err, emit)
	}

	currentLink := filepath.Join(engine.cfg.BaseDir, "current")
	previousLink := filepath.Join(engine.cfg.BaseDir, "previous")
	if opts.oldVersion != "" && opts.oldVersion != opts.newVersion {
		if err := swapSymlinkAtomic(previousLink, filepath.Join("releases", opts.oldVersion)); err != nil {
			_ = engine.clearPending()
			return engine.failBeforeSwap(opts.newVersion, err, emit)
		}
	}
	if err := swapSymlinkAtomic(currentLink, filepath.Join("releases", opts.newVersion)); err != nil {
		_ = engine.clearPending()
		return engine.failBeforeSwap(opts.newVersion, err, emit)
	}

	engine.emitEvent(emit, StageRestarting, fmt.Sprintf("Restarting %s", engine.cfg.ServiceName), opts.newVersion)
	if err := engine.service.Restart(ctx); err != nil {
		return engine.rollbackAfterFailure(ctx, opts, fmt.Errorf("service restart failed: %w", err), emit)
	}
	engine.emitEvent(emit, StageVerifying, fmt.Sprintf("Verifying health of %s", opts.newVersion), opts.newVersion)
	if err := engine.waitForHealthy(ctx, opts.newVersion, opts.preDockerReachable); err != nil {
		return engine.rollbackAfterFailure(ctx, opts, err, emit)
	}

	_ = engine.clearPending()
	_ = engine.pruneReleases()
	_ = engine.writeLastResult(LastResult{
		State:         StageSucceeded,
		TargetVersion: opts.newVersion,
		ActiveVersion: opts.newVersion,
		FinishedAt:    engine.now(),
	})
	engine.emitEvent(emit, StageSucceeded, fmt.Sprintf("Updated to %s", opts.newVersion), opts.newVersion)
	return engine.Status(), nil
}

// rollbackAfterFailure reverts the current symlink, restores state.json, and restarts the old release.
func (engine *Engine) rollbackAfterFailure(_ context.Context, opts activateOptions, cause error, emit func(ProgressEvent)) (StatusSnapshot, error) {
	engine.emitEvent(emit, StageRollingBack, fmt.Sprintf("Update failed (%s); rolling back to %s", cause, opts.oldVersion), opts.oldVersion)
	if opts.oldVersion != "" {
		if err := swapSymlinkAtomic(filepath.Join(engine.cfg.BaseDir, "current"), filepath.Join("releases", opts.oldVersion)); err != nil {
			_ = engine.writeLastResult(LastResult{
				State: StageFailed, TargetVersion: opts.newVersion, ActiveVersion: opts.newVersion,
				Reason: fmt.Sprintf("update failed (%s) and rollback symlink failed (%s)", cause, err), FinishedAt: engine.now(),
			})
			return engine.Status(), fmt.Errorf("rollback symlink failed: %w", err)
		}
	}
	if opts.backupPath != "" {
		uid, gid := engine.resolveStateOwner()
		if err := RestoreStateFromBackup(opts.backupPath, filepath.Join(engine.cfg.DataDir, "state.json"), uid, gid); err != nil {
			cause = fmt.Errorf("%w (state restore warning: %v)", cause, err)
		}
	}
	rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := engine.service.Restart(rollbackCtx); err != nil {
		_ = engine.writeLastResult(LastResult{
			State: StageFailed, TargetVersion: opts.newVersion, ActiveVersion: opts.oldVersion,
			Reason: fmt.Sprintf("rollback restart failed: %v", err), FinishedAt: engine.now(),
		})
		return engine.Status(), fmt.Errorf("rollback restart failed: %w", err)
	}
	_ = engine.clearPending()
	_ = engine.writeLastResult(LastResult{
		State:         StageRolledBack,
		TargetVersion: opts.newVersion,
		ActiveVersion: opts.oldVersion,
		Reason:        cause.Error(),
		FinishedAt:    engine.now(),
	})
	engine.emitEvent(emit, StageRolledBack, fmt.Sprintf("Rolled back to %s", opts.oldVersion), opts.oldVersion)
	return engine.Status(), fmt.Errorf("update to %s rolled back to %s: %w", opts.newVersion, opts.oldVersion, cause)
}

// checkPreconditions rejects updates when app lifecycle operations are actively running.
func (engine *Engine) checkPreconditions(ctx context.Context) (HealthSnapshot, error) {
	health, err := engine.health.Check(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return HealthSnapshot{}, ctx.Err()
		}
		slog.Warn("pre-update health check unavailable; proceeding cautiously", "error", err)
		return HealthSnapshot{}, nil
	}
	if health.ActiveOperations > 0 {
		return health, ErrActiveAppOperations
	}
	return health, nil
}

// createPreUpdateBackup creates and prunes a pre-update state/compose/marketplace archive.
func (engine *Engine) createPreUpdateBackup(oldVersion string, newVersion string, emit func(ProgressEvent)) (string, error) {
	engine.emitEvent(emit, StageBackingUp, "Backing up state and configuration", newVersion)
	path, err := CreateBackup(BackupOptions{
		DataDir:         engine.cfg.DataDir,
		MarketplaceFile: engine.cfg.MarketplaceFile,
		FromVersion:     oldVersion,
		ToVersion:       newVersion,
		Now:             engine.now(),
	})
	if err != nil {
		return "", err
	}
	_ = PruneBackups(filepath.Join(engine.cfg.DataDir, "backups"), engine.cfg.BackupRetention)
	return path, nil
}

// resolveChannelAndURL validates an optional channel override and maps built-in URLs safely.
func (engine *Engine) resolveChannelAndURL(requested string) (string, string, error) {
	channel := strings.TrimSpace(requested)
	if channel == "" {
		channel = engine.cfg.Channel
	}
	if channel != "stable" && channel != "beta" {
		return "", "", fmt.Errorf("invalid update channel %q: must be stable or beta", channel)
	}
	manifestURL := engine.cfg.ManifestURL
	if config.IsDefaultManifestURL(manifestURL) {
		manifestURL = config.DefaultManifestURLForChannel(channel)
	}
	return channel, manifestURL, nil
}

// fetchVerifiedManifest downloads and Ed25519-verifies the channel manifest.
func (engine *Engine) fetchVerifiedManifest(ctx context.Context, channel string, manifestURL string) (Manifest, error) {
	if manifestURL == "" {
		return Manifest{}, errors.New("manifest URL is not configured")
	}
	keys := engine.cfg.TrustedKeys
	if len(keys) == 0 {
		loaded, err := TrustedPublicKeys()
		if err != nil {
			return Manifest{}, err
		}
		keys = loaded
	}
	rawManifest, err := engine.fetcher.Fetch(ctx, manifestURL, MaxManifestBytes)
	if err != nil {
		return Manifest{}, err
	}
	rawSig, err := engine.fetcher.Fetch(ctx, manifestURL+".sig", 4096)
	if err != nil {
		return Manifest{}, err
	}
	return ParseAndVerifyManifest(VerifyOptions{
		RawManifest: rawManifest,
		Signature:   string(rawSig),
		TrustedKeys: keys,
		Channel:     channel,
		Now:         engine.now(),
	})
}

// downloadAndStage downloads, checksum-verifies, extracts, and smoke-tests the release binary.
func (engine *Engine) downloadAndStage(ctx context.Context, artifact Artifact, version string, emit func(ProgressEvent)) (string, func(), error) {
	engine.emitEvent(emit, StageDownloading, fmt.Sprintf("Downloading version %s", version), version)
	if err := os.MkdirAll(filepath.Join(engine.cfg.StateDir, "staging"), 0o755); err != nil {
		return "", nil, err
	}
	stageDir, err := os.MkdirTemp(filepath.Join(engine.cfg.StateDir, "staging"), "release-*")
	if err != nil {
		return "", nil, err
	}
	if err := os.Chmod(stageDir, 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	payload, err := engine.fetcher.Fetch(ctx, artifact.URL, artifact.Size)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	archivePath := filepath.Join(stageDir, "release.tar.gz")
	if err := os.WriteFile(archivePath, payload, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := VerifyFileSHA256(archivePath, artifact.SHA256, artifact.Size); err != nil {
		cleanup()
		return "", nil, err
	}
	engine.emitEvent(emit, StageInstalling, "Extracting and smoke-testing binary", version)
	binaryPath := filepath.Join(stageDir, "homestead-manager")
	if err := extractManagerBinary(archivePath, binaryPath); err != nil {
		cleanup()
		return "", nil, err
	}
	detected, err := engine.smoke.VerifyVersion(ctx, binaryPath)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("smoke test failed: %w", err)
	}
	normDetected, errA := NormalizeVersion(detected)
	normTarget, errB := NormalizeVersion(version)
	if errA != nil || errB != nil || normDetected != normTarget {
		cleanup()
		return "", nil, fmt.Errorf("staged binary reported version %q, want %q", detected, version)
	}
	return binaryPath, cleanup, nil
}

// stageLocalFile copies a local binary or extracts a local tar.gz archive into staging.
func (engine *Engine) stageLocalFile(sourcePath string) (string, func(), error) {
	if err := os.MkdirAll(filepath.Join(engine.cfg.StateDir, "staging"), 0o755); err != nil {
		return "", nil, err
	}
	stageDir, err := os.MkdirTemp(filepath.Join(engine.cfg.StateDir, "staging"), "local-*")
	if err != nil {
		return "", nil, err
	}
	if err := os.Chmod(stageDir, 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	binaryPath := filepath.Join(stageDir, "homestead-manager")
	if strings.HasSuffix(sourcePath, ".tar.gz") || strings.HasSuffix(sourcePath, ".tgz") {
		if err := extractManagerBinary(sourcePath, binaryPath); err != nil {
			cleanup()
			return "", nil, err
		}
		return binaryPath, cleanup, nil
	}
	if err := copyFileAtomic(sourcePath, binaryPath, 0o755); err != nil {
		cleanup()
		return "", nil, err
	}
	return binaryPath, cleanup, nil
}

// extractManagerBinary safely extracts only the single homestead-manager regular file.
func extractManagerBinary(archivePath string, destPath string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("open release gzip: %w", err)
	}
	defer gzReader.Close()
	tarReader := tar.NewReader(gzReader)
	found := false
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read release archive: %w", err)
		}
		cleanName := filepath.Clean(header.Name)
		if cleanName != "homestead-manager" || header.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected archive entry %q", header.Name)
		}
		if found {
			return errors.New("archive contains duplicate homestead-manager entry")
		}
		found = true
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		written, err := io.Copy(out, io.LimitReader(tarReader, maxBinaryBytes+1))
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if written > maxBinaryBytes {
			return errors.New("extracted binary exceeds size limit")
		}
	}
	if !found {
		return errors.New("release archive does not contain homestead-manager")
	}
	return nil
}

// waitForHealthy polls /api/health until the expected version reports healthy consistently.
func (engine *Engine) waitForHealthy(ctx context.Context, expectedVersion string, requireDocker bool) error {
	deadline := time.Now().Add(engine.cfg.HealthTimeout)
	consecutive := 0
	var lastErr error
	for time.Now().Before(deadline) {
		health, err := engine.health.Check(ctx)
		if err == nil && isHealthOK(health, expectedVersion, requireDocker) {
			consecutive++
			if consecutive >= engine.cfg.RequiredHealthy {
				return nil
			}
		} else {
			consecutive = 0
			if err != nil {
				lastErr = err
			} else {
				lastErr = fmt.Errorf("unhealthy response: status=%s version=%s state_loaded=%t docker_reachable=%t",
					health.Status, health.Version, health.StateLoaded, health.DockerReachable)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(engine.cfg.HealthInterval):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("health check timed out")
	}
	return lastErr
}

// isHealthOK evaluates whether a health response satisfies the post-restart gate.
func isHealthOK(health HealthSnapshot, expectedVersion string, requireDocker bool) bool {
	if health.Status != "ok" || !health.StateLoaded {
		return false
	}
	if requireDocker && !health.DockerReachable {
		return false
	}
	if expectedVersion != "" {
		normGot, errA := NormalizeVersion(health.Version)
		normWant, errB := NormalizeVersion(expectedVersion)
		if errA == nil && errB == nil {
			return normGot == normWant
		}
		return health.Version == expectedVersion
	}
	return true
}

// pruneReleases removes older releases while always retaining current, previous, and newest N.
func (engine *Engine) pruneReleases() error {
	releasesDir := filepath.Join(engine.cfg.BaseDir, "releases")
	current := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current"))
	previous := readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "previous"))
	entries, err := os.ReadDir(releasesDir)
	if err != nil {
		return err
	}
	type releaseInfo struct {
		name    string
		modTime time.Time
	}
	var releases []releaseInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		releases = append(releases, releaseInfo{name: entry.Name(), modTime: info.ModTime()})
	}
	sort.Slice(releases, func(i int, j int) bool {
		return releases[i].modTime.After(releases[j].modTime)
	})
	kept := 0
	for _, rel := range releases {
		if rel.name == current || rel.name == previous {
			kept++
			continue
		}
		if kept < engine.cfg.ReleaseRetention {
			kept++
			continue
		}
		_ = os.RemoveAll(filepath.Join(releasesDir, rel.name))
	}
	return nil
}

// acquireLock takes a non-blocking flock so concurrent updates never collide.
func (engine *Engine) acquireLock() (func(), error) {
	if err := os.MkdirAll(engine.cfg.StateDir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(engine.cfg.StateDir, "updater.lock")
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, ErrBusy
	}
	engine.recoverStalePending()
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

// recoverStalePending logs and clears an orphaned pending.json left by a crashed updater process.
func (engine *Engine) recoverStalePending() {
	pendingPath := filepath.Join(engine.cfg.StateDir, "pending.json")
	data, err := os.ReadFile(pendingPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("could not read stale pending transaction file", "path", pendingPath, "error", err)
		}
		return
	}
	var tx pendingTx
	if err := json.Unmarshal(data, &tx); err != nil {
		slog.Warn("removing unreadable stale pending transaction file", "path", pendingPath, "error", err)
	} else {
		slog.Warn("clearing orphaned pending update transaction from prior crash",
			"old_version", tx.OldVersion, "new_version", tx.NewVersion, "started_at", tx.StartedAt)
	}
	if err := os.Remove(pendingPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not remove stale pending transaction file", "path", pendingPath, "error", err)
	}
}

// failBeforeSwap emits a failure event without touching symlinks or state.
func (engine *Engine) failBeforeSwap(version string, err error, emit func(ProgressEvent)) (StatusSnapshot, error) {
	_ = engine.writeLastResult(LastResult{
		State:         StageFailed,
		TargetVersion: version,
		ActiveVersion: readSymlinkVersion(filepath.Join(engine.cfg.BaseDir, "current")),
		Reason:        err.Error(),
		FinishedAt:    engine.now(),
	})
	engine.emitEvent(emit, StageFailed, err.Error(), version)
	return engine.Status(), err
}

// emitEvent sends a timestamped progress event when a listener callback is provided.
func (engine *Engine) emitEvent(emit func(ProgressEvent), stage string, message string, version string) {
	if emit != nil {
		emit(ProgressEvent{Stage: stage, Message: message, Version: version, Timestamp: engine.now()})
	}
}

func (engine *Engine) writePending(tx pendingTx) error {
	data, err := json.MarshalIndent(tx, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(engine.cfg.StateDir, "pending.json"), append(data, '\n'), 0o600, -1, -1)
}

func (engine *Engine) clearPending() error {
	err := os.Remove(filepath.Join(engine.cfg.StateDir, "pending.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (engine *Engine) writeLastResult(result LastResult) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(engine.cfg.StateDir, "status.json"), append(data, '\n'), 0o644, -1, -1)
}

func (engine *Engine) readLastResult() (LastResult, error) {
	data, err := os.ReadFile(filepath.Join(engine.cfg.StateDir, "status.json"))
	if err != nil {
		return LastResult{}, err
	}
	var result LastResult
	if err := json.Unmarshal(data, &result); err != nil {
		return LastResult{}, err
	}
	return result, nil
}

// resolveStateOwner returns uid/gid used when restoring state.json.
func (engine *Engine) resolveStateOwner() (int, int) {
	if engine.cfg.StateUID >= 0 && engine.cfg.StateGID >= 0 && (engine.cfg.StateUID > 0 || engine.cfg.StateGID > 0) {
		return engine.cfg.StateUID, engine.cfg.StateGID
	}
	acct, err := user.Lookup(engine.cfg.ServiceUser)
	if err != nil {
		return -1, -1
	}
	uid, errA := strconv.Atoi(acct.Uid)
	gid, errB := strconv.Atoi(acct.Gid)
	if errA != nil || errB != nil {
		return -1, -1
	}
	return uid, gid
}

// swapSymlinkAtomic replaces linkPath atomically using a temporary symlink and rename(2).
func swapSymlinkAtomic(linkPath string, target string) error {
	dir := filepath.Dir(linkPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tempPath := filepath.Join(dir, "."+filepath.Base(linkPath)+".tmp")
	_ = os.Remove(tempPath)
	if err := os.Symlink(target, tempPath); err != nil {
		return err
	}
	if err := os.Rename(tempPath, linkPath); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	return syncDir(dir)
}

// readSymlinkVersion extracts the release directory basename referenced by a symlink.
func readSymlinkVersion(linkPath string) string {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return ""
	}
	base := filepath.Base(target)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return ""
	}
	return base
}

// copyFileAtomic copies src into dst via temp file, chmod, fsync, and rename.
func copyFileAtomic(src string, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(dst)
	temp, err := os.CreateTemp(dir, ".bin-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := io.Copy(temp, in); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, dst); err != nil {
		return err
	}
	return syncDir(dir)
}

type systemdController struct {
	serviceName string
}

func (ctrl systemdController) Restart(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "systemctl", "restart", ctrl.serviceName)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl restart %s: %w: %s", ctrl.serviceName, err, strings.TrimSpace(string(output)))
	}
	return nil
}

type httpHealthProbe struct {
	url    string
	client *http.Client
}

func (probe httpHealthProbe) Check(ctx context.Context) (HealthSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probe.url, nil)
	if err != nil {
		return HealthSnapshot{}, err
	}
	resp, err := probe.client.Do(req)
	if err != nil {
		return HealthSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return HealthSnapshot{}, fmt.Errorf("health HTTP %d", resp.StatusCode)
	}
	var snap HealthSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return HealthSnapshot{}, err
	}
	return snap, nil
}

type execSmokeTester struct {
	serviceUser string
}

func (tester execSmokeTester) VerifyVersion(ctx context.Context, binaryPath string) (string, error) {
	cmd := exec.CommandContext(ctx, binaryPath, "-version")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent"}
	if os.Geteuid() == 0 {
		acct, err := user.Lookup(tester.serviceUser)
		if err != nil {
			return "", fmt.Errorf("look up unprivileged service user %q for smoke test: %w", tester.serviceUser, err)
		}
		uid, errA := strconv.ParseUint(acct.Uid, 10, 32)
		gid, errB := strconv.ParseUint(acct.Gid, 10, 32)
		if errA != nil || errB != nil {
			return "", fmt.Errorf("invalid UID/GID for service user %q", tester.serviceUser)
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
		}
	}
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var info buildinfo.Info
	if err := json.Unmarshal(output, &info); err != nil {
		return "", fmt.Errorf("parse -version output: %w", err)
	}
	if strings.TrimSpace(info.Version) == "" {
		return "", errors.New("binary reported empty version")
	}
	return info.Version, nil
}

// isSafeVersionLabel rejects path separators, traversal segments, and empty labels.
func isSafeVersionLabel(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return false
	}
	if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\ \t\r\n`) {
		return false
	}
	return filepath.Base(trimmed) == trimmed
}
