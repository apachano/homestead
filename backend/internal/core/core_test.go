package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

func TestRenderCaddyfileAndComposeYAML(t *testing.T) {
	state := system.State{
		ServerName: "cosmos",
		Apps: map[string]system.AppRecord{
			"jellyfin": {Domain: "media", Port: 8096},
			"bad":      {Domain: "Bad_Domain", Port: 8080},
			"collide":  {Domain: "cosmos", Port: 9999},
		},
	}
	caddyfile := RenderCaddyfile(state, ":8080")
	for _, want := range []string{
		"admin 127.0.0.1:2019",
		"local_certs",
		"https://cosmos.local {",
		"tls internal",
		"reverse_proxy 127.0.0.1:8080",
		"header_up X-Real-IP {remote_host}",
		"https://settings.cosmos.local {",
		"redir https://cosmos.local{uri} 302",
		"https://media.local {",
		"reverse_proxy 127.0.0.1:8096",
	} {
		if !strings.Contains(caddyfile, want) {
			t.Fatalf("Caddyfile missing %q:\n%s", want, caddyfile)
		}
	}
	if strings.Contains(caddyfile, "Bad_Domain") || strings.Contains(caddyfile, "127.0.0.1:9999") {
		t.Fatalf("expected invalid/colliding apps skipped:\n%s", caddyfile)
	}

	composeYAML := RenderComposeYAML("/var/lib/homestead")
	for _, want := range []string{
		CaddyImage,
		CaddyContainerName,
		"network_mode: host",
		"io.appliance.managed: \"true\"",
		"no-new-privileges:true",
		`"/var/lib/homestead/core/Caddyfile:/etc/caddy/Caddyfile:ro"`,
		`"/var/lib/homestead/core/caddy-data:/data"`,
		`"/var/lib/homestead/core/caddy-config:/config"`,
	} {
		if !strings.Contains(composeYAML, want) {
			t.Fatalf("Compose YAML missing %q:\n%s", want, composeYAML)
		}
	}
	if strings.Contains(composeYAML, "docker.sock") {
		t.Fatalf("Caddy must not mount docker.sock:\n%s", composeYAML)
	}
}

func TestManagerEnableRollbackDriftAndCA(t *testing.T) {
	dataDir := t.TempDir()
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(config.Config{DataDir: dataDir, APIAddr: "127.0.0.1:8080"}, state)

	var stoppedGo, startedGo int
	var commands []string
	m.SetProxyHandoff(
		func(context.Context) error { stoppedGo++; return nil },
		func() error { startedGo++; return nil },
	)
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	// Failing readiness probe triggers rollback to Go :80 proxy and compose down.
	m.probe = func(context.Context) error { return errors.New("not ready") }
	if err := m.Enable(context.Background()); err == nil {
		t.Fatal("expected Enable error when readiness probe fails")
	}
	if stoppedGo != 1 || startedGo != 1 || len(commands) != 2 || commands[1] != "down" {
		t.Fatalf("unexpected rollback behavior: stopped=%d started=%d cmds=%v", stoppedGo, startedGo, commands)
	}

	// Successful enable records ManagedHash and clears decoupled state.
	commands = nil
	m.probe = func(context.Context) error { return nil }
	if err := m.Enable(context.Background()); err != nil {
		t.Fatalf("Enable failed: %v", err)
	}
	if state.Snapshot().Settings.CoreProxy.ManagedHash == "" {
		t.Fatal("expected ManagedHash recorded after Enable")
	}

	// Manual edit triggers auto-decouple instead of overwriting Caddyfile.
	edited := []byte("# user customized\n")
	if err := os.WriteFile(CaddyfilePath(dataDir), edited, 0o644); err != nil {
		t.Fatal(err)
	}
	m.SyncConfig(state.Snapshot())
	after := state.Snapshot().Settings.CoreProxy
	if !after.Decoupled || after.DecoupledReason != "drift" {
		t.Fatalf("expected auto-decouple on drift, got %+v", after)
	}
	disk, _ := os.ReadFile(CaddyfilePath(dataDir))
	if string(disk) != string(edited) {
		t.Fatal("SyncConfig overwrote drifted Caddyfile")
	}

	// CA reads return ErrCANotReady until present, accept public cert from disk or admin API, and reject private key.
	m.fetchCA = nil
	if _, err := m.ReadRootCA(); !errors.Is(err, ErrCANotReady) {
		t.Fatalf("expected ErrCANotReady, got %v", err)
	}
	validCert := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	m.fetchCA = func() ([]byte, error) { return []byte(validCert), nil }
	gotAPICA, err := m.ReadRootCA()
	if err != nil || string(gotAPICA) != validCert {
		t.Fatalf("ReadRootCA() via admin API fallback = (%q, %v)", gotAPICA, err)
	}
	m.fetchCA = func() ([]byte, error) {
		return []byte("-----BEGIN CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\n"), nil
	}
	if _, err := m.ReadRootCA(); err == nil {
		t.Fatal("expected ReadRootCA to refuse private key material from admin API")
	}
	m.fetchCA = nil
	caPath := RootCAPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(caPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caPath, []byte(validCert), 0o644); err != nil {
		t.Fatal(err)
	}
	gotCA, err := m.ReadRootCA()
	if err != nil || string(gotCA) != validCert {
		t.Fatalf("ReadRootCA() = (%q, %v)", gotCA, err)
	}
	if err := os.WriteFile(caPath, []byte("-----BEGIN CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadRootCA(); err == nil {
		t.Fatal("expected ReadRootCA to refuse private key material")
	}
}
