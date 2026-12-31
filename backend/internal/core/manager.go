package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"homestead/internal/config"
	"homestead/internal/system"
)

const coreRollbackTimeout = 30 * time.Second

var argon2idPHCPattern = regexp.MustCompile(`^\$argon2id\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+$`)

// ValidateBootstrapEmail checks that an optional Rauthy bootstrap email is safe to emit into TOML.
func ValidateBootstrapEmail(raw string) (string, error) {
	email := strings.TrimSpace(raw)
	if email == "" {
		return "admin@localhost", nil
	}
	if len(email) > 254 || strings.ContainsAny(email, "'\"\\\r\n\t") {
		return "", fmt.Errorf("%w: invalid bootstrap email address", system.ErrInvalidInput)
	}
	for _, r := range email {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: invalid bootstrap email address", system.ErrInvalidInput)
		}
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return "", fmt.Errorf("%w: invalid bootstrap email address", system.ErrInvalidInput)
	}
	return email, nil
}

// ValidateBootstrapPasswordHash ensures an Argon2id PHC string is safe to emit into single-quoted TOML.
func ValidateBootstrapPasswordHash(raw string) (string, error) {
	hash := strings.TrimSpace(raw)
	if hash == "" {
		return "", nil
	}
	if !argon2idPHCPattern.MatchString(hash) {
		return "", fmt.Errorf("%w: invalid bootstrap password hash format", system.ErrInvalidInput)
	}
	return hash, nil
}

// ErrCANotReady indicates Caddy has not generated its local root CA certificate yet.
var ErrCANotReady = errors.New("local root CA certificate is not available yet")

// CommandRunner executes a Compose CLI command inside dir.
type CommandRunner func(ctx context.Context, dir string, args ...string) error

// ReadinessProbe checks whether the managed Caddy instance is serving requests.
type ReadinessProbe func(ctx context.Context) error

// Manager orchestrates the managed Caddy reverse proxy files, reloads, and CA certificate reads.
type Manager struct {
	cfg          config.Config
	state        *system.StateStore
	mu           sync.Mutex
	runCmd       CommandRunner
	probe        ReadinessProbe
	reloadConfig func(ctx context.Context, caddyfile []byte) error
	fetchCA      func() ([]byte, error)
	onStopGo     func(ctx context.Context) error
	onStart      func() error
}

// NewManager creates a core proxy manager wired to config.DockerHost.
func NewManager(cfg config.Config, state *system.StateStore) *Manager {
	m := &Manager{
		cfg:     cfg,
		state:   state,
		fetchCA: defaultFetchRootCA,
	}
	m.runCmd = m.defaultRunCommand
	m.probe = defaultReadinessProbe
	m.reloadConfig = defaultReloadConfig
	return m
}

// SetProxyHandoff registers callbacks that release and reclaim Homestead's built-in Go :80 proxy.
func (m *Manager) SetProxyHandoff(stopGo func(ctx context.Context) error, startGo func() error) {
	m.mu.Lock()
	m.onStopGo = stopGo
	m.onStart = startGo
	m.mu.Unlock()
}

// defaultRunCommand executes docker compose with the minimal loopback Docker environment.
func (m *Manager) defaultRunCommand(ctx context.Context, dir string, args ...string) error {
	cmdArgs := append([]string{"compose"}, args...)
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Dir = dir
	cmd.Env = config.DockerEnv(m.cfg.DockerHost)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(output.String())
		if text != "" {
			return fmt.Errorf("docker compose %s failed: %w: %s", strings.Join(args, " "), err, text)
		}
		return fmt.Errorf("docker compose %s failed: %w", strings.Join(args, " "), err)
	}
	return nil
}

// defaultReadinessProbe waits for Caddy's loopback admin API to answer HTTP 200.
func defaultReadinessProbe(ctx context.Context) error {
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+CaddyAdminAddr+"/config/", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return fmt.Errorf("Caddy admin API did not become ready at %s", CaddyAdminAddr)
}

// WriteFiles atomically writes the managed Caddyfile and prepares the Caddy app bundle
// (Compose file + .env) using the shared generic core runner, returning the Caddyfile SHA-256.
func (m *Manager) WriteFiles(state system.State) (string, error) {
	dir := CaddyDir(m.cfg.DataDir)
	for _, sub := range []string{dir, filepath.Join(dir, "caddy-data"), filepath.Join(dir, "caddy-config")} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return "", fmt.Errorf("create core proxy dir %s: %w", sub, err)
		}
	}
	caddyfile := []byte(RenderCaddyfile(state, m.cfg.APIAddr, m.cfg.LocalSuffix))
	if err := writeFileAtomic(CaddyfilePath(m.cfg.DataDir), caddyfile, 0o644); err != nil {
		return "", fmt.Errorf("write Caddyfile: %w", err)
	}
	manifest, err := LoadCoreManifest("caddy")
	if err != nil {
		return "", err
	}
	serverHost := system.ApplyLocalSuffix(state.ServerName, m.cfg.LocalSuffix)
	if _, err := PrepareCoreApp(dir, manifest, serverHost, map[string]string{
		"HOMESTEAD_DOMAIN": serverHost + ".local",
	}); err != nil {
		return "", err
	}
	return system.HashManagedConfig(caddyfile), nil
}

// Enable hands off :80 from the built-in Go proxy, starts Caddy, and rolls back on any post-handoff failure.
func (m *Manager) Enable(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := m.state.Snapshot()
	hash, err := m.WriteFiles(snap)
	if err != nil {
		return err
	}
	if m.onStopGo != nil {
		if err := m.onStopGo(ctx); err != nil {
			return fmt.Errorf("stop built-in proxy before starting Caddy: %w", err)
		}
	}
	dir := CaddyDir(m.cfg.DataDir)
	rollback := func() {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), coreRollbackTimeout)
		defer rbCancel()
		if downErr := m.runCmd(rbCtx, dir, "down"); downErr != nil {
			slog.Warn("could not stop Caddy during enable rollback", "error", downErr)
		}
		m.rollbackGoProxy()
	}
	if err := m.runCmd(ctx, dir, "up", "-d"); err != nil {
		rollback()
		return err
	}
	if err := m.probe(ctx); err != nil {
		rollback()
		return fmt.Errorf("Caddy failed readiness check (restored built-in proxy): %w", err)
	}
	// Reload via Caddy's loopback admin API so already-running containers pick up
	// atomically replaced Caddyfiles without relying on docker exec or inode replacement.
	if m.reloadConfig != nil {
		caddyfile := []byte(RenderCaddyfile(snap, m.cfg.APIAddr, m.cfg.LocalSuffix))
		if err := m.reloadConfig(ctx, caddyfile); err != nil {
			rollback()
			return fmt.Errorf("Caddy failed config reload (restored built-in proxy): %w", err)
		}
	}
	enabled := true
	decoupled := false
	empty := ""
	patch := system.CoreProxyPatch{
		Enabled:         &enabled,
		Decoupled:       &decoupled,
		DecoupledReason: &empty,
		ManagedHash:     &hash,
	}
	if manifest, err := LoadCoreManifest("caddy"); err == nil && manifest.Provides.Proxy != nil {
		appID := manifest.ID
		adapter := manifest.Provides.Proxy.Adapter
		adminURL := manifest.Provides.Proxy.AdminURL
		patch.AppID = &appID
		patch.Adapter = &adapter
		patch.AdminURL = &adminURL
	}
	if _, err := m.state.UpdateCoreProxy(patch); err != nil {
		rollback()
		return fmt.Errorf("persist enabled core proxy state (restored built-in proxy): %w", err)
	}
	return nil
}

// Disable stops Caddy (preserving CA cert volumes), persists enabled=false, and reclaims the Go :80 proxy.
// If Caddy cannot be stopped, Disable returns an error without mutating persisted state or starting the Go proxy.
func (m *Manager) Disable(ctx context.Context) error {
	return m.DisableWithAction(ctx, true, true)
}

// DisableRelease stops Caddy without starting the built-in Go :80 proxy so an external proxy
// (e.g. Traefik or Nginx Proxy Manager) can bind :80/:443 cleanly without port conflicts.
func (m *Manager) DisableRelease(ctx context.Context) error {
	return m.DisableWithAction(ctx, false, true)
}

// DisableWithAction stops ("stop") or removes ("down") the Caddy container while preserving
// persistent CA/data directories, and optionally restarts Homestead's built-in Go :80 proxy.
func (m *Manager) DisableWithAction(ctx context.Context, restartBuiltin, removeContainer bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	dir := CaddyDir(m.cfg.DataDir)
	stoppedCaddy := false
	action := "stop"
	if removeContainer {
		action = "down"
	}
	if _, err := os.Stat(ComposePath(m.cfg.DataDir)); err == nil {
		if err := m.runCmd(ctx, dir, action); err != nil {
			return fmt.Errorf("stop Caddy container: %w", err)
		}
		stoppedCaddy = true
	}
	enabled := false
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{
		Enabled: &enabled,
	}); err != nil {
		if stoppedCaddy {
			rbCtx, rbCancel := context.WithTimeout(context.Background(), coreRollbackTimeout)
			defer rbCancel()
			if upErr := m.runCmd(rbCtx, dir, "up", "-d"); upErr != nil {
				slog.Error("could not restart Caddy after disable state save failure; falling back to built-in proxy", "error", upErr)
				m.rollbackGoProxy()
				return fmt.Errorf("persist disabled core proxy state (%w) and restart Caddy (%v)", err, upErr)
			}
			if probeErr := m.probe(rbCtx); probeErr != nil {
				slog.Error("Caddy failed readiness after disable state save failure; falling back to built-in proxy", "error", probeErr)
				if downErr := m.runCmd(rbCtx, dir, "down"); downErr != nil {
					slog.Warn("could not stop failed Caddy rollback", "error", downErr)
				}
				m.rollbackGoProxy()
				return fmt.Errorf("persist disabled core proxy state (%w) and verify Caddy (%v)", err, probeErr)
			}
		}
		return fmt.Errorf("persist disabled core proxy state: %w", err)
	}
	if restartBuiltin && m.onStart != nil {
		if err := m.onStart(); err != nil {
			return fmt.Errorf("Caddy stopped and disabled, but built-in proxy failed to start: %w", err)
		}
	}
	return nil
}

// SSODir returns the persistent directory for the managed SSO app bundle (e.g. "rauthy").
func SSODir(dataDir, appID string) string {
	return filepath.Join(CaddyDir(dataDir), appID)
}

// EnableSSO prepares the managed SSO app bundle via the generic core runner, starts its container,
// persists sso_enabled=true and sso_app_id, and triggers a Caddy reload.
// Plaintext passwords are never passed or stored; bootstrapPasswordHash must be an Argon2id PHC string.
func (m *Manager) EnableSSO(ctx context.Context, bootstrapEmail, bootstrapPasswordHash string) error {
	const ssoAppID = system.AuthProviderRauthy
	manifest, err := LoadCoreManifest(ssoAppID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	snap := m.state.Snapshot()
	dir := SSODir(m.cfg.DataDir, ssoAppID)
	dataSubdir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataSubdir, 0o700); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("create SSO data dir %s: %w", dataSubdir, err)
	}
	email, err := ValidateBootstrapEmail(bootstrapEmail)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	trimmedHash, err := ValidateBootstrapPasswordHash(bootstrapPasswordHash)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	pwLine := ""
	if trimmedHash != "" {
		pwLine = "password_argon2id = '" + trimmedHash + "'"
	}
	// Preserve an already-provisioned config.toml during restart reconciliation so custom
	// bootstrap emails and password settings are never overwritten with empty defaults, unless
	// HOMESTEAD_LOCAL_SUFFIX changed the target SSO hostname.
	serverHost := system.ApplyLocalSuffix(snap.ServerName, m.cfg.LocalSuffix)
	ssoHost := system.ApplyLocalSuffix(ssoAppID, m.cfg.LocalSuffix)
	var skipExisting map[string]bool
	configPath := filepath.Join(dir, "config.toml")
	existingCfg, existingCfgErr := os.ReadFile(configPath)
	configExisted := existingCfgErr == nil
	if strings.TrimSpace(bootstrapEmail) == "" && trimmedHash == "" {
		if configExisted && strings.Contains(string(existingCfg), "pub_url = '"+ssoHost+".local'") {
			skipExisting = map[string]bool{"config.toml": true}
		}
	}
	if _, err := prepareCoreApp(dir, manifest, serverHost, map[string]string{
		"HOMESTEAD_DOMAIN":                  serverHost + ".local",
		"HOMESTEAD_SSO_HOST":                ssoHost,
		"HOMESTEAD_BOOTSTRAP_EMAIL":         email,
		"HOMESTEAD_BOOTSTRAP_PASSWORD_LINE": pwLine,
	}, skipExisting); err != nil {
		m.mu.Unlock()
		return err
	}
	// docker compose up -d does not reload a running container when only a bind-mounted
	// config file changes via atomic rename; force-recreate so the new inode is mounted.
	upArgs := []string{"up", "-d"}
	if configExisted && !skipExisting["config.toml"] {
		upArgs = append(upArgs, "--force-recreate")
	}
	if err := m.runCmd(ctx, dir, upArgs...); err != nil {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), coreRollbackTimeout)
		if downErr := m.runCmd(rbCtx, dir, "down"); downErr != nil {
			slog.Warn("could not stop SSO container during enable rollback", "error", downErr)
		}
		rbCancel()
		m.mu.Unlock()
		return err
	}
	enabled := true
	appID := manifest.ID
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{
		SSOEnabled: &enabled,
		SSOAppID:   &appID,
	}); err != nil {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), coreRollbackTimeout)
		if downErr := m.runCmd(rbCtx, dir, "down"); downErr != nil {
			slog.Warn("could not stop SSO container after state save failure", "error", downErr)
		}
		rbCancel()
		m.mu.Unlock()
		return fmt.Errorf("persist sso_enabled state: %w", err)
	}
	m.mu.Unlock()
	m.SyncConfig(m.state.Snapshot())
	return nil
}

// DisableSSO stops ("stop") or removes ("down") the managed SSO container while preserving
// persistent data and secrets, persists sso_enabled=false, and reloads Caddy.
func (m *Manager) DisableSSO(ctx context.Context, removeContainer bool) error {
	const ssoAppID = system.AuthProviderRauthy
	m.mu.Lock()
	dir := SSODir(m.cfg.DataDir, ssoAppID)
	composeFile := filepath.Join(dir, "docker-compose.yml")
	stopped := false
	action := "stop"
	if removeContainer {
		action = "down"
	}
	if _, err := os.Stat(composeFile); err == nil {
		if err := m.runCmd(ctx, dir, action); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("stop SSO container: %w", err)
		}
		stopped = true
	}
	enabled := false
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{SSOEnabled: &enabled}); err != nil {
		if stopped {
			rbCtx, rbCancel := context.WithTimeout(context.Background(), coreRollbackTimeout)
			upErr := m.runCmd(rbCtx, dir, "up", "-d")
			rbCancel()
			if upErr != nil {
				m.mu.Unlock()
				return fmt.Errorf("persist sso_enabled=false (%w) and restart SSO (%v)", err, upErr)
			}
		}
		m.mu.Unlock()
		return fmt.Errorf("persist sso_enabled=false: %w", err)
	}
	m.mu.Unlock()
	m.SyncConfig(m.state.Snapshot())
	return nil
}

// SyncConfig regenerates and reloads the Caddyfile unless disabled, decoupled, or drifted.
// When on-disk drift is detected, it automatically decouples to preserve manual edits.
// ManagedHash is only advanced after Caddy reloads successfully; on reload failure, the previous Caddyfile is restored.
func (m *Manager) SyncConfig(state system.State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fresh := m.state.Snapshot()
	if !fresh.Settings.CoreProxy.Enabled || fresh.Settings.CoreProxy.Decoupled {
		return
	}
	state.Settings.CoreProxy = fresh.Settings.CoreProxy

	caddyfilePath := CaddyfilePath(m.cfg.DataDir)
	existing, readErr := os.ReadFile(caddyfilePath)
	if state.Settings.CoreProxy.ManagedHash != "" {
		if readErr != nil || state.Settings.CoreProxy.HasCoreDrift(existing) {
			decoupled := true
			reason := "drift"
			if _, updateErr := m.state.UpdateCoreProxy(system.CoreProxyPatch{
				Decoupled:       &decoupled,
				DecoupledReason: &reason,
			}); updateErr != nil {
				slog.Warn("could not persist core proxy drift decouple", "error", updateErr)
			} else {
				slog.Warn("detected manual edits to Caddyfile; decoupled core proxy")
			}
			return
		}
	}

	next := []byte(RenderCaddyfile(state, m.cfg.APIAddr, m.cfg.LocalSuffix))
	nextHash := system.HashManagedConfig(next)
	if nextHash == state.Settings.CoreProxy.ManagedHash {
		return
	}
	if err := writeFileAtomic(caddyfilePath, next, 0o644); err != nil {
		slog.Warn("could not update managed Caddyfile", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if m.reloadConfig != nil {
		if reloadErr := m.reloadConfig(ctx, next); reloadErr != nil {
			slog.Warn("could not reload Caddy after config update; restoring previous Caddyfile", "error", reloadErr)
			if readErr == nil {
				if restoreErr := writeFileAtomic(caddyfilePath, existing, 0o644); restoreErr != nil {
					slog.Warn("could not restore previous Caddyfile after reload failure", "error", restoreErr)
				}
			}
			return
		}
	}
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{ManagedHash: &nextHash}); err != nil {
		slog.Warn("could not update managed Caddyfile hash", "error", err)
	}
}

// ReadRootCA reads Caddy's public root CA certificate (strictly refusing any private key material).
// It reads from disk when accessible and falls back to Caddy's loopback admin PKI endpoint when
// caddy-data/caddy is owned by root inside the container.
func (m *Manager) ReadRootCA() ([]byte, error) {
	data, err := os.ReadFile(RootCAPath(m.cfg.DataDir))
	if err == nil {
		return validateRootCAPEM(data)
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
		return nil, err
	}
	if m.fetchCA == nil {
		return nil, ErrCANotReady
	}
	apiCert, apiErr := m.fetchCA()
	if apiErr != nil {
		if errors.Is(apiErr, ErrCANotReady) {
			return nil, ErrCANotReady
		}
		return nil, apiErr
	}
	return validateRootCAPEM(apiCert)
}

// validateRootCAPEM ensures the payload is a public PEM certificate with no private key material.
func validateRootCAPEM(data []byte) ([]byte, error) {
	text := string(data)
	if !strings.Contains(text, "BEGIN CERTIFICATE") || strings.Contains(text, "PRIVATE KEY") {
		return nil, fmt.Errorf("unexpected root CA file contents")
	}
	return data, nil
}

// defaultReloadConfig pushes the full Caddyfile directly to Caddy's loopback admin API
// so reloads require neither docker exec privileges nor bind-mount inode tricks.
func defaultReloadConfig(ctx context.Context, caddyfile []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+CaddyAdminAddr+"/load", bytes.NewReader(caddyfile))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/caddyfile")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("POST Caddy admin /load: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			return fmt.Errorf("Caddy /load returned %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("Caddy /load returned %d", resp.StatusCode)
	}
	return nil
}

// defaultFetchRootCA retrieves the public local root CA certificate from Caddy's loopback admin API.
func defaultFetchRootCA() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+CaddyAdminAddr+"/pki/ca/local", nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil, ErrCANotReady
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrCANotReady
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Caddy PKI endpoint returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("read Caddy PKI response: %w", err)
	}
	var payload struct {
		RootCertificate string `json:"root_certificate"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode Caddy PKI response: %w", err)
	}
	if strings.TrimSpace(payload.RootCertificate) == "" {
		return nil, ErrCANotReady
	}
	return []byte(payload.RootCertificate), nil
}

// rollbackGoProxy restarts Homestead's built-in Go :80 proxy when registered.
func (m *Manager) rollbackGoProxy() {
	if m.onStart == nil {
		return
	}
	if err := m.onStart(); err != nil {
		slog.Error("could not restart built-in Go proxy", "error", err)
	}
}

// writeFileAtomic writes content to a sibling temp file, fsyncs, chmods, and renames it in place.
func writeFileAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".core-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(content); err != nil {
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
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	if dirFile, err := os.Open(dir); err == nil {
		syncErr := dirFile.Sync()
		_ = dirFile.Close()
		if syncErr != nil {
			return syncErr
		}
	}
	return nil
}
