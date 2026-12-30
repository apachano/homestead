package core

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

func TestAutheliaRenderFilesAndOptInForwardAuth(t *testing.T) {
	cfgText := RenderAutheliaConfig("cosmos")
	for _, want := range []string{
		"address: tcp://127.0.0.1:9091/auth",
		"webauthn:",
		"disable: false",
		"totp:",
		"authelia_url: https://cosmos.local/auth",
		"algorithm: argon2id",
	} {
		if !strings.Contains(cfgText, want) {
			t.Fatalf("Authelia config missing %q:\n%s", want, cfgText)
		}
	}

	composeYAML := RenderAutheliaComposeYAML("/var/lib/homestead")
	for _, want := range []string{
		AutheliaImage,
		AutheliaContainerName,
		"network_mode: host",
		"no-new-privileges:true",
		`PUID: "` + strconv.Itoa(os.Getuid()) + `"`,
		`PGID: "` + strconv.Itoa(os.Getgid()) + `"`,
		`io.appliance.managed: "true"`,
		`io.appliance.role: "core-auth"`,
		`"/var/lib/homestead/core/authelia:/config"`,
		`"/var/lib/homestead/core/authelia/secrets:/secrets:ro"`,
	} {
		if !strings.Contains(composeYAML, want) {
			t.Fatalf("Authelia compose missing %q:\n%s", want, composeYAML)
		}
	}
	if strings.Contains(composeYAML, "docker.sock") {
		t.Fatal("Authelia must not mount docker.sock")
	}

	// Opt-in forward_auth applies only to apps with RequireSSO=true when Authelia is enabled.
	state := system.State{
		ServerName: "cosmos",
		Settings: system.Settings{
			CoreProxy: system.CoreProxySettings{Enabled: true, AutheliaEnabled: true},
		},
		Apps: map[string]system.AppRecord{
			"jellyfin": {Domain: "media", Port: 8096, RequireSSO: false},
			"admin":    {Domain: "vault", Port: 8222, RequireSSO: true},
		},
	}
	caddyfile := RenderCaddyfile(state, "127.0.0.1:8080")
	if !strings.Contains(caddyfile, "handle /auth/*") {
		t.Fatalf("expected /auth/* route on cosmos.local:\n%s", caddyfile)
	}
	if count := strings.Count(caddyfile, "forward_auth 127.0.0.1:9091"); count != 2 {
		t.Fatalf("expected exactly 2 forward_auth blocks (/api/auth/sso/login + opt-in vault), got %d:\n%s", count, caddyfile)
	}
	if !strings.Contains(caddyfile, "handle /api/auth/sso/login") {
		t.Fatalf("expected Manager SSO login forward_auth handler:\n%s", caddyfile)
	}

	// WriteAutheliaFiles creates 0600 secrets once and preserves them on subsequent runs.
	dataDir := t.TempDir()
	store, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(config.Config{DataDir: dataDir, APIAddr: "127.0.0.1:8080"}, store)
	m.runCmd = func(context.Context, string, ...string) error { return nil }
	if err := m.WriteAutheliaFiles("cosmos"); err != nil {
		t.Fatalf("WriteAutheliaFiles failed: %v", err)
	}
	secretPath := filepath.Join(AutheliaDir(dataDir), "secrets", "session_secret")
	stat, err := os.Stat(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("session_secret perm = %o, want 600", stat.Mode().Perm())
	}
	firstSecret, _ := os.ReadFile(secretPath)
	if err := os.Chmod(secretPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.EnableAuthelia(context.Background()); err != nil {
		t.Fatalf("EnableAuthelia failed: %v", err)
	}
	repaired, err := os.Stat(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if repaired.Mode().Perm() != 0o600 {
		t.Fatalf("expected existing secret permissions repaired to 600, got %o", repaired.Mode().Perm())
	}
	secondSecret, _ := os.ReadFile(secretPath)
	if string(firstSecret) != string(secondSecret) {
		t.Fatal("WriteAutheliaFiles rotated existing session_secret unexpectedly")
	}
	if !store.Snapshot().Settings.CoreProxy.AutheliaEnabled {
		t.Fatal("expected AutheliaEnabled=true")
	}
	if err := m.DisableAuthelia(context.Background()); err != nil {
		t.Fatalf("DisableAuthelia failed: %v", err)
	}
	if store.Snapshot().Settings.CoreProxy.AutheliaEnabled {
		t.Fatal("expected AutheliaEnabled=false after DisableAuthelia")
	}

	// DisableAuthelia restarts Authelia if state persistence fails after compose down.
	var cmds []string
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		cmds = append(cmds, strings.Join(args, " "))
		return nil
	}
	if err := m.EnableAuthelia(context.Background()); err != nil {
		t.Fatalf("re-enable Authelia failed: %v", err)
	}
	statePath := filepath.Join(dataDir, "state.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(statePath, "blocker"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmds = nil
	if err := m.DisableAuthelia(context.Background()); err == nil {
		t.Fatal("expected DisableAuthelia error when state save fails")
	}
	if len(cmds) != 2 || cmds[0] != "down" || cmds[1] != "up -d" {
		t.Fatalf("expected down+restart rollback on DisableAuthelia save failure, got %v", cmds)
	}

	// Defense-in-depth: malformed ExternalSSO values never emit forward_auth directives in Caddyfile.
	badState := system.State{
		ServerName: "cosmos",
		Settings: system.Settings{
			CoreProxy: system.CoreProxySettings{
				Enabled:      true,
				ProxyMode:    system.ProxyModeCaddy,
				AuthProvider: system.AuthProviderExternal,
				ExternalSSO: &system.ExternalSSOConfig{
					ForwardAuthAddr: "127.0.0.1:9000\nrespond 200",
					ForwardAuthURI:  "/api/authz/forward-auth",
				},
			},
		},
	}
	if rendered := RenderCaddyfile(badState, "127.0.0.1:8080"); strings.Contains(rendered, "forward_auth") || strings.Contains(rendered, "respond 200") {
		t.Fatalf("malformed ExternalSSO leaked into Caddyfile:\n%s", rendered)
	}
}
