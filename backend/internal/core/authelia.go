package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// RenderAutheliaConfig generates a minimal Authelia config enabling WebAuthn Passkeys, TOTP/2FA,
// and forward_auth for opt-in <app>.local routes using file-based user storage.
func RenderAutheliaConfig(serverName string) string {
	name := strings.ToLower(strings.TrimSpace(serverName))
	if !system.IsValidDNSLabel(name) {
		name = system.DefaultServerName
	}
	domain := name + ".local"
	var b strings.Builder
	b.WriteString("# Managed by Homestead Manager — Passkeys, TOTP/2FA, and opt-in SSO for .local apps.\n")
	b.WriteString("theme: auto\n")
	b.WriteString("server:\n")
	b.WriteString("  address: tcp://127.0.0.1:9091\n")
	b.WriteString("log:\n")
	b.WriteString("  level: info\n")
	b.WriteString("totp:\n")
	b.WriteString("  issuer: " + domain + "\n")
	b.WriteString("webauthn:\n")
	b.WriteString("  disable: false\n")
	b.WriteString("  display_name: Homestead\n")
	b.WriteString("authentication_backend:\n")
	b.WriteString("  file:\n")
	b.WriteString("    path: /config/users_database.yml\n")
	b.WriteString("    watch: true\n")
	b.WriteString("    password:\n")
	b.WriteString("      algorithm: argon2id\n")
	b.WriteString("session:\n")
	b.WriteString("  cookies:\n")
	fmt.Fprintf(&b, "    - domain: %s\n", domain)
	fmt.Fprintf(&b, "      authelia_url: https://auth.%s\n", domain)
	b.WriteString("storage:\n")
	b.WriteString("  local:\n")
	b.WriteString("    path: /config/db.sqlite3\n")
	b.WriteString("access_control:\n")
	b.WriteString("  default_policy: deny\n")
	b.WriteString("  rules:\n")
	fmt.Fprintf(&b, "    - domain: '*.%s'\n", domain)
	b.WriteString("      policy: two_factor\n")
	b.WriteString("notifier:\n")
	b.WriteString("  filesystem:\n")
	b.WriteString("    filename: /config/notification.txt\n")
	return b.String()
}

// RenderAutheliaComposeYAML generates the Manager-owned Compose definition for Authelia.
// Authelia binds strictly to loopback via host networking and never mounts docker.sock.
func RenderAutheliaComposeYAML(dataDir string) string {
	dir := AutheliaDir(dataDir)
	secretsDir := filepath.Join(dir, "secrets")
	var b strings.Builder
	b.WriteString("services:\n")
	b.WriteString("  authelia:\n")
	b.WriteString("    image: " + AutheliaImage + "\n")
	b.WriteString("    container_name: " + AutheliaContainerName + "\n")
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    network_mode: host\n")
	b.WriteString("    security_opt:\n")
	b.WriteString("      - no-new-privileges:true\n")
	b.WriteString("    labels:\n")
	b.WriteString("      io.appliance.managed: \"true\"\n")
	b.WriteString("      io.appliance.role: \"core-auth\"\n")
	b.WriteString("    environment:\n")
	b.WriteString("      AUTHELIA_SESSION_SECRET_FILE: /secrets/session_secret\n")
	b.WriteString("      AUTHELIA_STORAGE_ENCRYPTION_KEY_FILE: /secrets/storage_key\n")
	b.WriteString("      AUTHELIA_IDENTITY_VALIDATION_RESET_PASSWORD_JWT_SECRET_FILE: /secrets/jwt_secret\n")
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %q\n", dir+":/config")
	fmt.Fprintf(&b, "      - %q\n", secretsDir+":/secrets:ro")
	return b.String()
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
	if err := m.runCmd(ctx, dir, "up", "-d"); err != nil {
		_ = m.runCmd(context.Background(), dir, "down")
		m.mu.Unlock()
		return err
	}
	enabled := true
	if _, err := m.state.UpdateCoreProxy(system.CoreProxyPatch{AutheliaEnabled: &enabled}); err != nil {
		_ = m.runCmd(context.Background(), dir, "down")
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
