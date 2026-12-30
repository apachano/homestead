package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"homestead/internal/system"
)

const (
	// AutheliaImage is the pinned upstream Authelia image providing Passkeys, 2FA, and SSO.
	AutheliaImage = "authelia/authelia:4.39"
	// AutheliaContainerName is the reserved container name for the core SSO/2FA service.
	AutheliaContainerName = "homestead-authelia"
	// AutheliaAddr is Authelia's loopback-only HTTP address used by Caddy forward_auth.
	AutheliaAddr = "127.0.0.1:9091"
)

// AutheliaDir returns the persistent Authelia configuration directory under DataDir.
func AutheliaDir(dataDir string) string {
	return filepath.Join(CaddyDir(dataDir), "authelia")
}

// AutheliaComposePath returns the path to the generated Authelia Compose file.
func AutheliaComposePath(dataDir string) string {
	return filepath.Join(AutheliaDir(dataDir), "docker-compose.yml")
}

// RenderAutheliaConfig renders the embedded Authelia configuration template enabling WebAuthn
// Passkeys, TOTP/2FA, and forward_auth for opt-in <app>.local routes using file-based user storage.
func RenderAutheliaConfig(serverName string) string {
	name := strings.ToLower(strings.TrimSpace(serverName))
	if !system.IsValidDNSLabel(name) {
		name = system.DefaultServerName
	}
	return renderTemplate("templates/authelia/configuration.yml", map[string]string{
		"HOMESTEAD_DOMAIN": name + ".local",
	})
}

// RenderAutheliaComposeYAML renders the embedded Compose template for Authelia with resolved host paths.
// Authelia binds strictly to loopback via host networking and never mounts docker.sock.
func RenderAutheliaComposeYAML(dataDir string) string {
	return renderTemplate("templates/authelia/docker-compose.yml", map[string]string{
		"HOMESTEAD_AUTHELIA_DIR": AutheliaDir(dataDir),
		"HOMESTEAD_UID":          strconv.Itoa(os.Getuid()),
		"HOMESTEAD_GID":          strconv.Itoa(os.Getgid()),
	})
}

// WriteAutheliaFiles creates Authelia's 0700 config dir, generates random 0600 secrets once,
// and writes configuration.yml and docker-compose.yml atomically.
func (m *Manager) WriteAutheliaFiles(serverName string) error {
	dir := AutheliaDir(m.cfg.DataDir)
	secretsDir := filepath.Join(dir, "secrets")
	for _, sub := range []string{dir, secretsDir} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return fmt.Errorf("create authelia dir %s: %w", sub, err)
		}
		if err := os.Chmod(sub, 0o700); err != nil {
			return fmt.Errorf("secure authelia dir %s: %w", sub, err)
		}
	}
	for _, name := range []string{"session_secret", "storage_key", "jwt_secret"} {
		if err := ensureSecretFile(filepath.Join(secretsDir, name)); err != nil {
			return err
		}
	}
	usersPath := filepath.Join(dir, "users_database.yml")
	if _, err := os.Stat(usersPath); errors.Is(err, os.ErrNotExist) {
		if err := writeFileAtomic(usersPath, []byte("users: {}\n"), 0o600); err != nil {
			return fmt.Errorf("write authelia users database: %w", err)
		}
	} else if err == nil {
		if chmodErr := os.Chmod(usersPath, 0o600); chmodErr != nil {
			return fmt.Errorf("secure authelia users database: %w", chmodErr)
		}
	} else {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, "configuration.yml"), []byte(RenderAutheliaConfig(serverName)), 0o600); err != nil {
		return fmt.Errorf("write authelia config: %w", err)
	}
	if err := writeFileAtomic(AutheliaComposePath(m.cfg.DataDir), []byte(RenderAutheliaComposeYAML(m.cfg.DataDir)), 0o600); err != nil {
		return fmt.Errorf("write authelia compose file: %w", err)
	}
	return nil
}

// EnableAuthelia generates Authelia config/secrets, starts the container, and persists authelia_enabled=true.
func (m *Manager) EnableAuthelia(ctx context.Context) error {
	m.mu.Lock()
	snap := m.state.Snapshot()
	if err := m.WriteAutheliaFiles(snap.ServerName); err != nil {
		m.mu.Unlock()
		return err
	}
	dir := AutheliaDir(m.cfg.DataDir)
	db, dbErr := readAutheliaUsersLocked(m.cfg.DataDir)
	startedContainer := false
	if dbErr == nil && len(db.Users) > 0 {
		if err := m.runCmd(ctx, dir, "up", "-d"); err != nil {
			_ = m.runCmd(context.Background(), dir, "down")
			m.mu.Unlock()
			return err
		}
		startedContainer = true
	}
	enabled := true
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{AutheliaEnabled: &enabled}); err != nil {
		if startedContainer {
			_ = m.runCmd(context.Background(), dir, "down")
		}
		m.mu.Unlock()
		return fmt.Errorf("persist authelia_enabled state: %w", err)
	}
	m.mu.Unlock()
	m.SyncConfig(m.state.Snapshot())
	return nil
}

// DisableAuthelia stops the Authelia container (preserving user DB and secrets) and persists authelia_enabled=false.
// If state persistence fails after stopping Authelia, it restores the container to match authelia_enabled=true.
func (m *Manager) DisableAuthelia(ctx context.Context) error {
	m.mu.Lock()
	dir := AutheliaDir(m.cfg.DataDir)
	stoppedAuthelia := false
	if _, err := os.Stat(AutheliaComposePath(m.cfg.DataDir)); err == nil {
		if err := m.runCmd(ctx, dir, "down"); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("stop Authelia container: %w", err)
		}
		stoppedAuthelia = true
	}
	enabled := false
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{AutheliaEnabled: &enabled}); err != nil {
		if stoppedAuthelia {
			if upErr := m.runCmd(context.Background(), dir, "up", "-d"); upErr != nil {
				m.mu.Unlock()
				return fmt.Errorf("persist authelia_enabled=false (%w) and restart Authelia (%v)", err, upErr)
			}
		}
		m.mu.Unlock()
		return fmt.Errorf("persist authelia_enabled=false: %w", err)
	}
	m.mu.Unlock()
	m.SyncConfig(m.state.Snapshot())
	return nil
}

func ensureSecretFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		if chmodErr := os.Chmod(path, 0o600); chmodErr != nil {
			return fmt.Errorf("secure secret %s: %w", filepath.Base(path), chmodErr)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate secret %s: %w", filepath.Base(path), err)
	}
	return writeFileAtomic(path, []byte(hex.EncodeToString(raw)), 0o600)
}
