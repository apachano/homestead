// Package compose validates and manages application Compose projects.
package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"homestead/internal/config"
	"homestead/internal/system"
)

var (
	// ErrConflict indicates that an operation is already running for an app.
	ErrConflict = errors.New("conflict")
	// ErrNotFound indicates that an app does not exist.
	ErrNotFound = errors.New("not found")
	// ErrReadOnly indicates that an app's Compose file is managed by the Marketplace and cannot be edited directly.
	ErrReadOnly = errors.New("marketplace-managed app Compose is read-only; migrate to Managed to customize")
	// ErrNotMarketplace indicates a Marketplace-only action was attempted on a custom app.
	ErrNotMarketplace = errors.New("app is not managed by the Marketplace")
)

const (
	maxAppLogBytes      = 1 << 20
	maxAppLogLines      = 200
	maxComposeFileBytes = 1 << 20
)

// ComposeFile is the API representation of an application's Compose document.
type ComposeFile struct {
	Compose        string `json:"compose"`
	Source         string `json:"source"`
	Writable       bool   `json:"writable"`
	ReadOnlyReason string `json:"read_only_reason,omitempty"`
}

// DeployRequest contains a compose deployment request.
type DeployRequest struct {
	AppName string `json:"app_name"`
	Compose string `json:"compose"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
}

// Validate checks that deployment request fields are safe to persist and execute.
func (request DeployRequest) Validate() error {
	if !system.IsValidDNSLabel(request.AppName) {
		return fmt.Errorf("invalid app_name")
	}
	if !system.IsValidDNSLabel(request.Domain) {
		return fmt.Errorf("invalid domain")
	}
	if request.Port < 1 || request.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if strings.TrimSpace(request.Compose) == "" {
		return fmt.Errorf("compose cannot be empty")
	}
	return nil
}

// Manager executes Docker Compose operations with per-project locks.
type Manager struct {
	cfg              config.Config
	state            *system.StateStore
	projectLocks     *system.ProjectLocks
	onProjectUpdated func(projectName string)
	lockMux          sync.Mutex
	routeMux         sync.Mutex
	wg               sync.WaitGroup
}

// RecoverStuckStates marks any app left in a transitional state after a crash or restart as failed.
func (manager *Manager) RecoverStuckStates() {
	snapshot := manager.state.Snapshot()
	for name, app := range snapshot.Apps {
		switch app.Status {
		case "deploying", "starting", "stopping", "restarting", "updating", "deleting":
			previousStatus := app.Status
			slog.Warn("recovering app stuck in transitional state", "app", name, "status", previousStatus)
			app.Status = "failed"
			app.LastError = fmt.Sprintf("previous %s operation was interrupted by a manager restart", previousStatus)
			if err := manager.state.PutApp(name, app); err != nil {
				slog.Error("could not persist recovered app state", "app", name, "error", err)
			}
		}
	}
}

// Wait blocks until all in-flight background Compose operations finish or ctx expires.
func (manager *Manager) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		manager.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// NewManager creates a compose manager.
func NewManager(cfg config.Config, state *system.StateStore) *Manager {
	return &Manager{
		cfg:          cfg,
		state:        state,
		projectLocks: system.NewProjectLocks(),
	}
}

// SetProjectLocks replaces the lock registry so compose and docker managers serialize on the same project mutexes.
func (manager *Manager) SetProjectLocks(locks *system.ProjectLocks) {
	if locks == nil {
		return
	}
	manager.lockMux.Lock()
	manager.projectLocks = locks
	manager.lockMux.Unlock()
}

// SetOnProjectUpdated registers a hook called after a stack update succeeds so cached container digests refresh.
func (manager *Manager) SetOnProjectUpdated(hook func(projectName string)) {
	manager.lockMux.Lock()
	manager.onProjectUpdated = hook
	manager.lockMux.Unlock()
}

// AppMetadata describes server-assigned ownership fields persisted with a deployed app.
type AppMetadata struct {
	Source             string
	MarketplaceID      string
	MarketplaceVersion string
}

// Deploy validates and asynchronously deploys a custom application.
func (manager *Manager) Deploy(request DeployRequest) error {
	return manager.DeployWithMetadata(request, AppMetadata{Source: "custom"})
}

// checkRouteCollisionLocked ensures no other app already claims the given domain or port.
// Callers must hold manager.routeMux.
func (manager *Manager) checkRouteCollisionLocked(appName, domain string, port int) error {
	snap := manager.state.Snapshot()
	coreProxy := system.NormalizeCoreProxy(snap.Settings.CoreProxy)
	if coreProxy.AuthProvider == system.AuthProviderRauthy {
		reserved := strings.TrimSpace(coreProxy.SSOAppID)
		if reserved == "" {
			reserved = system.AuthProviderRauthy
		}
		if strings.EqualFold(strings.TrimSpace(domain), reserved) {
			return fmt.Errorf("%w: domain %q is reserved for the managed SSO service", ErrConflict, reserved)
		}
	}
	for existingName, existing := range snap.Apps {
		if existingName == appName {
			continue
		}
		if existing.Domain == domain {
			return fmt.Errorf("%w: domain %q is already in use by %s", ErrConflict, domain, existingName)
		}
		if existing.Port == port {
			return fmt.Errorf("%w: port %d is already in use by %s", ErrConflict, port, existingName)
		}
	}
	return nil
}

// DeployWithMetadata validates and asynchronously deploys an application with server-owned metadata.
func (manager *Manager) DeployWithMetadata(request DeployRequest, meta AppMetadata) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := ValidatePolicy(request.AppName, request.Compose, manager.cfg.DataDir, request.Port); err != nil {
		return err
	}
	if meta.Source == "" {
		meta.Source = "custom"
	}
	lock := manager.lock(request.AppName)
	if !lock.TryLock() {
		return ErrConflict
	}
	manager.routeMux.Lock()
	if err := manager.checkRouteCollisionLocked(request.AppName, request.Domain, request.Port); err != nil {
		manager.routeMux.Unlock()
		lock.Unlock()
		return err
	}
	if err := manager.state.PutApp(request.AppName, system.AppRecord{
		Domain: request.Domain, Port: request.Port, Status: "deploying",
		Source: meta.Source, MarketplaceID: meta.MarketplaceID, MarketplaceVersion: meta.MarketplaceVersion,
	}); err != nil {
		manager.routeMux.Unlock()
		lock.Unlock()
		return fmt.Errorf("persist deploying app state: %w", err)
	}
	manager.routeMux.Unlock()

	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		appDir := filepath.Join(manager.cfg.DataDir, "apps", request.AppName)
		if err := os.MkdirAll(appDir, 0o700); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		composePath := filepath.Join(appDir, "docker-compose.yml")
		if err := writeFileAtomic(composePath, []byte(request.Compose), 0o600); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		if err := manager.run(ctx, appDir, "up", "-d"); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		if err := manager.state.PutApp(request.AppName, system.AppRecord{
			Domain: request.Domain, Port: request.Port, Status: "running",
			Source: meta.Source, MarketplaceID: meta.MarketplaceID, MarketplaceVersion: meta.MarketplaceVersion,
		}); err != nil {
			slog.Error("could not persist running state after deploy", "app", request.AppName, "error", err)
		}
	}()
	return nil
}

// Start starts an existing application.
func (manager *Manager) Start(name string) error {
	return manager.lifecycle(name, "starting", "running", "start")
}

// Stop stops an existing application.
func (manager *Manager) Stop(name string) error {
	return manager.lifecycle(name, "stopping", "stopped", "stop")
}

// Restart restarts an existing application stack.
func (manager *Manager) Restart(name string) error {
	return manager.lifecycle(name, "restarting", "running", "restart")
}

// Update pulls newer images for a custom app stack and recreates its containers.
// Marketplace-managed apps are rejected with ErrReadOnly.
func (manager *Manager) Update(name string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	app, exists := manager.app(name)
	if !exists {
		lock.Unlock()
		return ErrNotFound
	}
	if app.Source == "marketplace" {
		lock.Unlock()
		return ErrReadOnly
	}
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		previousStatus := stableRuntimeStatus(app.Status)
		app.Status = "updating"
		app.LastError = ""
		app.UpdateError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist updating state for app", "app", name, "error", err)
			return
		}
		appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
		projectName := system.EffectiveComposeProject(name, app)
		if err := manager.runProject(ctx, appDir, projectName, "pull"); err != nil {
			slog.Error("app update pull failed", "app", name, "error", err)
			app.Status = previousStatus
			app.LastError = ""
			app.UpdateError = summarizeUpdateError(err, previousStatus, true)
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist update failure state after app pull", "app", name, "error", saveErr)
			}
			return
		}
		if err := manager.runProject(ctx, appDir, projectName, "up", "-d"); err != nil {
			slog.Error("app update apply failed", "app", name, "error", err)
			app.Status = "failed"
			app.UpdateError = summarizeUpdateError(err, previousStatus, false)
			app.LastError = app.UpdateError
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist failed state after app update", "app", name, "error", saveErr)
			}
			return
		}
		app.Status = "running"
		app.LastError = ""
		app.UpdateError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist running state after app update", "app", name, "error", err)
		}
		manager.notifyProjectUpdated(projectName)
	}()
	return nil
}

// Detach converts a Marketplace-managed app into a custom app so users can edit its Compose file
// and perform Tier 2 image refreshes without future catalog upgrades overwriting their changes.
func (manager *Manager) Detach(name string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	defer lock.Unlock()
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	if app.Source != "marketplace" {
		return ErrNotMarketplace
	}
	app.Source = "custom"
	app.MarketplaceID = ""
	app.MarketplaceVersion = ""
	app.UpdateError = ""
	return manager.state.PutApp(name, app)
}

// UpgradeMarketplace backs up the current docker-compose.yml, validates and atomically replaces it
// with the new catalog template, pulls images, reapplies the stack, and updates the stored version.
// On failure, the previous Compose file is restored automatically.
func (manager *Manager) UpgradeMarketplace(name, composeYAML, marketplaceID, version string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	if strings.TrimSpace(composeYAML) == "" {
		return fmt.Errorf("compose cannot be empty")
	}
	if len(composeYAML) > maxComposeFileBytes {
		return fmt.Errorf("compose exceeds %d bytes", maxComposeFileBytes)
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	app, exists := manager.app(name)
	if !exists {
		lock.Unlock()
		return ErrNotFound
	}
	if app.Source != "marketplace" {
		lock.Unlock()
		return ErrNotMarketplace
	}
	if err := ValidatePolicy(name, composeYAML, manager.cfg.DataDir, app.Port); err != nil {
		lock.Unlock()
		return err
	}
	appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
	composePath := filepath.Join(appDir, "docker-compose.yml")
	previousYAML, err := os.ReadFile(composePath)
	if err != nil {
		lock.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return fmt.Errorf("read existing Compose file: %w", err)
	}
	if err := writeFileAtomic(composePath, []byte(composeYAML), 0o600); err != nil {
		lock.Unlock()
		return fmt.Errorf("write upgraded Compose file: %w", err)
	}
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		previousStatus := stableRuntimeStatus(app.Status)
		projectName := system.EffectiveComposeProject(name, app)
		app.Status = "updating"
		app.LastError = ""
		app.UpdateError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist updating state for Marketplace upgrade", "app", name, "error", err)
			if restoreErr := writeFileAtomic(composePath, previousYAML, 0o600); restoreErr != nil {
				slog.Error("could not restore previous Compose after state write failure", "app", name, "error", restoreErr)
			}
			return
		}
		if err := manager.runProject(ctx, appDir, projectName, "pull"); err != nil {
			slog.Error("Marketplace upgrade pull failed", "app", name, "version", version, "error", err)
			if restoreErr := writeFileAtomic(composePath, previousYAML, 0o600); restoreErr != nil {
				slog.Error("could not restore previous Compose after Marketplace pull failure", "app", name, "error", restoreErr)
				app.Status = "failed"
				app.UpdateError = summarizeUpdateError(err, previousStatus, false)
				app.LastError = app.UpdateError
			} else {
				app.Status = previousStatus
				app.LastError = ""
				app.UpdateError = summarizeUpdateError(err, previousStatus, true)
			}
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist update failure state after Marketplace pull", "app", name, "error", saveErr)
			}
			return
		}
		if err := manager.runProject(ctx, appDir, projectName, "up", "-d", "--remove-orphans"); err != nil {
			slog.Error("Marketplace upgrade apply failed", "app", name, "version", version, "error", err)
			restored, detail := manager.rollbackComposeWithStatus(appDir, composePath, previousYAML, previousStatus, err)
			if restored {
				app.Status = previousStatus
				app.LastError = ""
				app.UpdateError = summarizeUpdateError(err, previousStatus, true)
			} else {
				slog.Error("Marketplace upgrade rollback failed", "app", name, "detail", detail)
				app.Status = "failed"
				app.UpdateError = summarizeUpdateError(err, previousStatus, false)
				app.LastError = app.UpdateError
			}
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist failure state after Marketplace upgrade rollback", "app", name, "error", saveErr)
			}
			return
		}
		app.Status = "running"
		app.LastError = ""
		app.UpdateError = ""
		app.MarketplaceID = marketplaceID
		app.MarketplaceVersion = version
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist running state after Marketplace upgrade", "app", name, "error", err)
		}
		manager.notifyProjectUpdated(projectName)
	}()
	return nil
}

// notifyProjectUpdated invokes the registered digest-refresh callback outside the lock mutex.
func (manager *Manager) notifyProjectUpdated(projectName string) {
	manager.lockMux.Lock()
	hook := manager.onProjectUpdated
	manager.lockMux.Unlock()
	if hook != nil {
		hook(projectName)
	}
}

// ReadCompose returns the stored docker-compose.yml for a managed application along with editability metadata.
func (manager *Manager) ReadCompose(name string) (ComposeFile, error) {
	if !system.IsValidDNSLabel(name) {
		return ComposeFile{}, ErrNotFound
	}
	app, exists := manager.app(name)
	if !exists {
		return ComposeFile{}, ErrNotFound
	}
	composePath := filepath.Join(manager.cfg.DataDir, "apps", name, "docker-compose.yml")
	sourceFile, err := os.Open(composePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ComposeFile{}, ErrNotFound
		}
		return ComposeFile{}, fmt.Errorf("open app Compose file: %w", err)
	}
	defer func() { _ = sourceFile.Close() }()
	data, err := io.ReadAll(io.LimitReader(sourceFile, maxComposeFileBytes+1))
	if err != nil {
		return ComposeFile{}, fmt.Errorf("read app Compose file: %w", err)
	}
	if len(data) > maxComposeFileBytes {
		return ComposeFile{}, fmt.Errorf("app Compose file exceeds %d bytes", maxComposeFileBytes)
	}
	source := app.Source
	if source == "" {
		source = "custom"
	}
	if source == "marketplace" {
		return ComposeFile{
			Compose:        string(data),
			Source:         source,
			Writable:       false,
			ReadOnlyReason: "Managed by Marketplace — migrate to Managed to customize",
		}, nil
	}
	return ComposeFile{
		Compose:  string(data),
		Source:   source,
		Writable: true,
	}, nil
}

// UpdateCompose validates and atomically applies a new docker-compose.yml for a custom application.
// If docker compose up fails, the previous Compose file is restored automatically.
func (manager *Manager) UpdateCompose(name, composeYAML string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	if strings.TrimSpace(composeYAML) == "" {
		return fmt.Errorf("compose cannot be empty")
	}
	if len(composeYAML) > maxComposeFileBytes {
		return fmt.Errorf("compose exceeds %d bytes", maxComposeFileBytes)
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	app, exists := manager.app(name)
	if !exists {
		lock.Unlock()
		return ErrNotFound
	}
	if app.Source == "marketplace" {
		lock.Unlock()
		return ErrReadOnly
	}
	if app.Origin != "import" && app.Origin != "system" {
		if err := ValidatePolicy(name, composeYAML, manager.cfg.DataDir, app.Port); err != nil {
			lock.Unlock()
			return err
		}
	}
	appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
	projectName := system.EffectiveComposeProject(name, app)
	composePath := filepath.Join(appDir, "docker-compose.yml")
	previousYAML, err := os.ReadFile(composePath)
	if err != nil {
		lock.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return fmt.Errorf("read existing Compose file: %w", err)
	}
	if err := writeFileAtomic(composePath, []byte(composeYAML), 0o600); err != nil {
		lock.Unlock()
		return fmt.Errorf("write updated Compose file: %w", err)
	}
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		app.Status = "deploying"
		app.LastError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist deploying state for Compose update", "app", name, "error", err)
			if restoreErr := writeFileAtomic(composePath, previousYAML, 0o600); restoreErr != nil {
				slog.Error("could not restore previous Compose after state write failure", "app", name, "error", restoreErr)
			}
			return
		}
		if err := manager.runProject(ctx, appDir, projectName, "up", "-d", "--remove-orphans"); err != nil {
			app.Status = "failed"
			app.LastError = manager.rollbackCompose(appDir, composePath, previousYAML, err)
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist failed state after Compose rollback", "app", name, "error", saveErr)
			}
			return
		}
		app.Status = "running"
		app.LastError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist running state after Compose update", "app", name, "error", err)
		}
	}()
	return nil
}

// rollbackCompose restores previousYAML and reapplies it so Docker does not remain partially updated.
func (manager *Manager) rollbackCompose(appDir, composePath string, previousYAML []byte, cause error) string {
	_, message := manager.rollbackComposeWithStatus(appDir, composePath, previousYAML, "running", cause)
	return message
}

// rollbackComposeWithStatus restores previousYAML, preserves previousStatus (recreating stopped
// stacks without starting them), and reports whether rollback succeeded.
func (manager *Manager) rollbackComposeWithStatus(appDir, composePath string, previousYAML []byte, previousStatus string, cause error) (bool, string) {
	if restoreErr := writeFileAtomic(composePath, previousYAML, 0o600); restoreErr != nil {
		return false, fmt.Sprintf("%s (failed to restore previous Compose: %v)", cause.Error(), restoreErr)
	}
	rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if previousStatus == "stopped" {
		if recreateErr := manager.run(rollbackCtx, appDir, "up", "--no-start", "--remove-orphans"); recreateErr != nil {
			return false, fmt.Sprintf("%s (previous Compose restored, but rollback recreate failed: %v)", cause.Error(), recreateErr)
		}
		if stopErr := manager.run(rollbackCtx, appDir, "stop"); stopErr != nil {
			return false, fmt.Sprintf("%s (previous Compose restored, but rollback stop failed: %v)", cause.Error(), stopErr)
		}
		return true, fmt.Sprintf("%s (previous Compose restored in stopped state)", cause.Error())
	}
	if reapplyErr := manager.run(rollbackCtx, appDir, "up", "-d", "--remove-orphans"); reapplyErr != nil {
		return false, fmt.Sprintf("%s (previous Compose restored, but rollback apply failed: %v)", cause.Error(), reapplyErr)
	}
	return true, fmt.Sprintf("%s (previous Compose restored and re-applied)", cause.Error())
}

var imageRefInErrorPattern = regexp.MustCompile(`failed to resolve reference "([^"]+)"`)
var composePrefixPattern = regexp.MustCompile(`^docker compose failed:\s*exit status \d+:\s*`)

// stableRuntimeStatus returns the non-transitional status to restore when an update aborts cleanly.
func stableRuntimeStatus(status string) string {
	if status == "stopped" {
		return "stopped"
	}
	return "running"
}

// summarizeUpdateError converts verbose Docker Compose stderr into a concise, human-readable message.
func summarizeUpdateError(err error, previousStatus string, restored bool) string {
	raw := strings.TrimSpace(err.Error())
	lower := strings.ToLower(raw)

	var summary string
	if match := imageRefInErrorPattern.FindStringSubmatch(raw); len(match) == 2 {
		image := strings.TrimPrefix(match[1], "docker.io/library/")
		image = strings.TrimPrefix(image, "docker.io/")
		switch {
		case strings.Contains(lower, "not found"):
			summary = fmt.Sprintf("Could not pull image %q because that tag was not found.", image)
		case strings.Contains(lower, "unauthorized") || strings.Contains(lower, "authentication required") || strings.Contains(lower, "pull access denied"):
			summary = fmt.Sprintf("Could not pull image %q because registry access was denied.", image)
		default:
			summary = fmt.Sprintf("Could not pull image %q from the registry.", image)
		}
	} else if strings.Contains(lower, "unauthorized") || strings.Contains(lower, "authentication required") {
		summary = "Could not pull the update because registry authentication failed."
	} else if strings.Contains(lower, "no such host") || strings.Contains(lower, "connection refused") || strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timeout") {
		summary = "Could not reach the container registry to download the update."
	} else {
		cleaned := composePrefixPattern.ReplaceAllString(raw, "")
		cleaned = strings.Join(strings.Fields(cleaned), " ")
		if len(cleaned) > 180 {
			cleaned = cleaned[:177] + "..."
		}
		if cleaned == "" {
			summary = "The update failed while applying the new version."
		} else {
			summary = cleaned
		}
	}

	if restored {
		if previousStatus == "stopped" {
			return summary + " Your previous configuration was restored."
		}
		return summary + " Your previous version is still running."
	}
	return summary + " Automatic rollback failed — check the app logs and Compose file."
}

// writeFileAtomic replaces path with data using a sibling temp file and rename.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tempFile, err := os.CreateTemp(filepath.Dir(path), ".compose-*.tmp")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	cleanup := func() { _ = os.Remove(tempPath) }
	if err := tempFile.Chmod(mode); err != nil {
		_ = tempFile.Close()
		cleanup()
		return err
	}
	if _, err := tempFile.Write(data); err != nil {
		_ = tempFile.Close()
		cleanup()
		return err
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		cleanup()
		return err
	}
	if err := tempFile.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// Delete removes an application and retains state on teardown failure.
func (manager *Manager) Delete(name string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	app, exists := manager.app(name)
	if !exists {
		lock.Unlock()
		return ErrNotFound
	}
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		app.Status = "deleting"
		app.LastError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist deleting state", "app", name, "error", err)
		}
		appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
		projectName := system.EffectiveComposeProject(name, app)
		downArgs := []string{"down", "--remove-orphans"}
		if app.Origin != "import" && app.Origin != "system" {
			downArgs = []string{"down", "--volumes", "--remove-orphans"}
		}
		if err := manager.runProject(ctx, appDir, projectName, downArgs...); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist failed state after delete", "app", name, "error", saveErr)
			}
			return
		}
		if err := os.RemoveAll(appDir); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
			if saveErr := manager.state.PutApp(name, app); saveErr != nil {
				slog.Error("could not persist failed state after removing app dir", "app", name, "error", saveErr)
			}
			return
		}
		if err := manager.state.DeleteApp(name); err != nil {
			slog.Error("could not delete app state record", "app", name, "error", err)
		}
	}()
	return nil
}

// UpdateDomain updates persisted domain and port metadata.
func (manager *Manager) UpdateDomain(name, domain string, port int) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	if !system.IsValidDNSLabel(domain) {
		return fmt.Errorf("invalid domain")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	defer lock.Unlock()
	manager.routeMux.Lock()
	defer manager.routeMux.Unlock()
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	if err := manager.checkRouteCollisionLocked(name, domain, port); err != nil {
		return err
	}
	app.Domain = domain
	app.Port = port
	return manager.state.PutApp(name, app)
}

// UpdateAppSSO toggles opt-in forward_auth SSO protection for a managed app route.
func (manager *Manager) UpdateAppSSO(name string, requireSSO bool) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	defer lock.Unlock()
	manager.routeMux.Lock()
	defer manager.routeMux.Unlock()
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	app.RequireSSO = requireSSO
	return manager.state.PutApp(name, app)
}

// Logs returns a bounded tail of an application's Compose logs.
func (manager *Manager) Logs(ctx context.Context, name string, timestamps ...bool) (string, bool, error) {
	if !system.IsValidDNSLabel(name) {
		return "", false, ErrNotFound
	}
	app, exists := manager.app(name)
	if !exists {
		return "", false, ErrNotFound
	}

	appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
	commandArgs := []string{
		"compose", "-p", system.EffectiveComposeProject(name, app),
		"-f", filepath.Join(appDir, "docker-compose.yml"),
		"logs", "--tail", fmt.Sprint(maxAppLogLines), "--no-color",
	}
	if len(timestamps) > 0 && timestamps[0] {
		commandArgs = append(commandArgs, "--timestamps")
	}
	commandCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, "docker", commandArgs...)
	command.Dir = appDir
	command.Env = config.DockerEnv(manager.cfg.DockerHost)
	output := limitedBuffer{limit: maxAppLogBytes}
	errorOutput := limitedBuffer{limit: 64 << 10}
	command.Stdout = &output
	command.Stderr = &errorOutput
	if err := command.Run(); err != nil {
		return "", output.truncated, fmt.Errorf("docker compose logs failed: %w: %s", err, errorOutput.String())
	}
	return output.String(), output.truncated, nil
}

// limitedBuffer stores at most its configured byte limit while consuming all writes.
type limitedBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

// Write stores the portion of data that fits and reports the original write length.
func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	writeLength := len(data)
	remaining := buffer.limit - buffer.Len()
	if remaining <= 0 {
		buffer.truncated = buffer.truncated || writeLength > 0
		return writeLength, nil
	}
	if len(data) > remaining {
		buffer.truncated = true
		data = data[:remaining]
	}
	if _, err := buffer.Buffer.Write(data); err != nil {
		return 0, err
	}
	return writeLength, nil
}

// lifecycle schedules a serialized start or stop operation for an existing app.
func (manager *Manager) lifecycle(name, transitional, finalStatus, action string) error {
	if !system.IsValidDNSLabel(name) {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	app, exists := manager.app(name)
	if !exists {
		lock.Unlock()
		return ErrNotFound
	}
	manager.wg.Add(1)
	go func() {
		defer manager.wg.Done()
		defer lock.Unlock()
		app.Status = transitional
		app.LastError = ""
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist transitional app state", "app", name, "status", transitional, "error", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
		projectName := system.EffectiveComposeProject(name, app)
		if err := manager.runProject(ctx, appDir, projectName, action); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
		} else {
			app.Status = finalStatus
		}
		if err := manager.state.PutApp(name, app); err != nil {
			slog.Error("could not persist final app state", "app", name, "status", app.Status, "error", err)
		}
	}()
	return nil
}

// app reads an app record from a consistent state snapshot.
func (manager *Manager) app(name string) (system.AppRecord, bool) {
	app, exists := manager.state.Snapshot().Apps[name]
	return app, exists
}

// lock returns the stable per-project mutex used to serialize Compose operations.
func (manager *Manager) lock(name string) *sync.Mutex {
	manager.lockMux.Lock()
	registry := manager.projectLocks
	if registry == nil {
		registry = system.NewProjectLocks()
		manager.projectLocks = registry
	}
	manager.lockMux.Unlock()
	return registry.Lock("homestead-" + name)
}

// IsBusy reports whether a lifecycle operation currently holds an app's lock.
func (manager *Manager) IsBusy(name string) bool {
	lock := manager.lock(name)
	if !lock.TryLock() {
		return true
	}
	lock.Unlock()
	return false
}

// ActiveOperations returns sorted app names whose shared project locks are currently held.
func (manager *Manager) ActiveOperations() []string {
	manager.lockMux.Lock()
	registry := manager.projectLocks
	if registry == nil {
		registry = system.NewProjectLocks()
		manager.projectLocks = registry
	}
	manager.lockMux.Unlock()
	return registry.ActiveWithPrefix("homestead-")
}

// run executes Docker Compose for a default Homestead-prefixed app project.
func (manager *Manager) run(ctx context.Context, appDir string, args ...string) error {
	return manager.runProject(ctx, appDir, "homestead-"+filepath.Base(appDir), args...)
}

// runProject executes Docker Compose targeting an explicit Compose project name
// (preserving original project names for imported and promoted system apps).
func (manager *Manager) runProject(ctx context.Context, appDir, projectName string, args ...string) error {
	commandArgs := append([]string{"compose", "-p", projectName, "-f", filepath.Join(appDir, "docker-compose.yml")}, args...)
	command := exec.CommandContext(ctx, "docker", commandArgs...)
	command.Dir = appDir
	command.Env = config.DockerEnv(manager.cfg.DockerHost)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker compose failed: %w: %s", err, string(output))
	}
	return nil
}

// ReadRestartPolicy reads the stored Compose file for an app and returns its restart policy summary.
func (manager *Manager) ReadRestartPolicy(name string) string {
	if !system.IsValidDNSLabel(name) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(manager.cfg.DataDir, "apps", name, "docker-compose.yml"))
	if err != nil {
		return ""
	}
	return ExtractRestartPolicy(string(data))
}

// ExtractRestartPolicy summarizes service restart policies declared in a Compose YAML document.
func ExtractRestartPolicy(composeYAML string) string {
	var doc struct {
		Services map[string]struct {
			Restart string `yaml:"restart"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeYAML), &doc); err != nil {
		return ""
	}
	seen := make([]string, 0, len(doc.Services))
	seenSet := make(map[string]bool)
	for _, svc := range doc.Services {
		policy := strings.TrimSpace(svc.Restart)
		if policy == "" || seenSet[policy] {
			continue
		}
		seenSet[policy] = true
		seen = append(seen, policy)
	}
	sort.Strings(seen)
	return strings.Join(seen, ", ")
}

// markFailed persists a failed status and the associated operation error.
func (manager *Manager) markFailed(name string, err error) {
	app, exists := manager.app(name)
	if !exists {
		app = system.AppRecord{}
	}
	app.Status = "failed"
	app.LastError = err.Error()
	if saveErr := manager.state.PutApp(name, app); saveErr != nil {
		slog.Error("could not persist failed app state", "app", name, "error", saveErr)
	}
}
