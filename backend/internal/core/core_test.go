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
		"\n:80 {\n\tredir https://cosmos.local{uri} 302\n}\n",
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
	m.reloadConfig = func(context.Context, []byte) error { return nil }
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

func TestManagerTransactionalEnableDisableAndReloadRollback(t *testing.T) {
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

	// 1. compose up -d failure still runs compose down and restores Go proxy.
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		cmd := strings.Join(args, " ")
		commands = append(commands, cmd)
		if cmd == "up -d" {
			return errors.New("partial startup")
		}
		return nil
	}
	m.probe = func(context.Context) error { return nil }
	m.reloadConfig = func(context.Context, []byte) error { return nil }
	if err := m.Enable(context.Background()); err == nil {
		t.Fatal("expected Enable error when compose up -d fails")
	}
	if stoppedGo != 1 || startedGo != 1 || len(commands) != 2 || commands[0] != "up -d" || commands[1] != "down" {
		t.Fatalf("expected down+rollback on up -d failure: stopped=%d started=%d cmds=%v", stoppedGo, startedGo, commands)
	}

	// 2. Successful Enable establishes initial ManagedHash and Caddyfile.
	commands = nil
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	if err := m.Enable(context.Background()); err != nil {
		t.Fatalf("Enable failed: %v", err)
	}
	initialHash := state.Snapshot().Settings.CoreProxy.ManagedHash
	initialCaddyfile, err := os.ReadFile(CaddyfilePath(dataDir))
	if err != nil {
		t.Fatal(err)
	}

	// 3. Reload failure restores previous Caddyfile and does NOT advance ManagedHash.
	m.reloadConfig = func(context.Context, []byte) error {
		return errors.New("invalid syntax")
	}
	if err := state.PutApp("jellyfin", system.AppRecord{Domain: "media", Port: 8096, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	m.SyncConfig(state.Snapshot())
	if gotHash := state.Snapshot().Settings.CoreProxy.ManagedHash; gotHash != initialHash {
		t.Fatalf("ManagedHash advanced on failed reload: got %q, want %q", gotHash, initialHash)
	}
	afterCaddyfile, err := os.ReadFile(CaddyfilePath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCaddyfile) != string(initialCaddyfile) {
		t.Fatalf("Caddyfile was not restored after reload failure:\ngot:\n%s\nwant:\n%s", afterCaddyfile, initialCaddyfile)
	}

	// 4. Disable fails cleanly without mutating enabled=true or restarting Go proxy when compose down fails.
	startedBeforeDisable := startedGo
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		if strings.Join(args, " ") == "down" {
			return errors.New("docker unavailable")
		}
		return nil
	}
	if err := m.Disable(context.Background()); err == nil {
		t.Fatal("expected Disable error when compose down fails")
	}
	if !state.Snapshot().Settings.CoreProxy.Enabled {
		t.Fatal("expected Enabled to remain true when compose down fails")
	}
	if startedGo != startedBeforeDisable {
		t.Fatal("Go proxy should not start when Caddy failed to stop")
	}

	// 5. Disable returns an error if Caddy stops but Go proxy fails to bind.
	m.runCmd = func(_ context.Context, _ string, _ ...string) error { return nil }
	m.SetProxyHandoff(
		func(context.Context) error { return nil },
		func() error { return errors.New("port 80 in use") },
	)
	if err := m.Disable(context.Background()); err == nil {
		t.Fatal("expected Disable error when Go proxy fails to restart")
	}
	if state.Snapshot().Settings.CoreProxy.Enabled {
		t.Fatal("expected Enabled=false once Caddy stopped successfully")
	}

	// 6. Enable rolls back Caddy and restarts Go proxy if persisting state fails after startup.
	statePath := filepath.Join(dataDir, "state.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(statePath, "blocker"), 0o755); err != nil {
		t.Fatal(err)
	}
	commands = nil
	startedGo = 0
	m.SetProxyHandoff(
		func(context.Context) error { return nil },
		func() error { startedGo++; return nil },
	)
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	if err := m.Enable(context.Background()); err == nil {
		t.Fatal("expected Enable error when UpdateCoreProxy persistence fails")
	}
	if startedGo != 1 || len(commands) != 2 || commands[0] != "up -d" || commands[1] != "down" {
		t.Fatalf("expected rollback on state persistence failure: started=%d cmds=%v", startedGo, commands)
	}

	// 7. Disable restores Caddy when persisting enabled=false fails (and falls back to Go proxy if Caddy cannot restart).
	commands = nil
	startedGo = 0
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	m.probe = func(context.Context) error { return nil }
	m.reloadConfig = func(context.Context, []byte) error { return nil }
	if err := m.Disable(context.Background()); err == nil {
		t.Fatal("expected Disable error when state persistence fails")
	}
	if startedGo != 0 || len(commands) != 2 || commands[0] != "down" || commands[1] != "up -d" {
		t.Fatalf("expected Caddy restored on Disable state save failure: started=%d cmds=%v", startedGo, commands)
	}
}

func TestValidateBootstrapInputsAndPreserveConfig(t *testing.T) {
	if got, err := ValidateBootstrapEmail(""); err != nil || got != "admin@localhost" {
		t.Fatalf("empty email = (%q, %v), want (admin@localhost, nil)", got, err)
	}
	if _, err := ValidateBootstrapEmail("admin@localhost"); err != nil {
		t.Fatalf("admin@localhost rejected: %v", err)
	}
	for _, bad := range []string{
		"a@b.com'\ntrusted_proxies = ['0.0.0.0/0']",
		"\"quoted\"@example.com",
		"admin@example.com\\nfoo",
		"not-an-email",
	} {
		if _, err := ValidateBootstrapEmail(bad); err == nil {
			t.Fatalf("expected TOML-injection/invalid email %q rejected", bad)
		}
	}
	validPHC := "$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNhbHQ$aGFzaGhhc2g="
	if _, err := ValidateBootstrapPasswordHash(validPHC); err != nil {
		t.Fatalf("valid PHC rejected: %v", err)
	}
	if _, err := ValidateBootstrapPasswordHash(validPHC + "'\nreconcile = false"); err == nil {
		t.Fatal("expected injected PHC hash rejected")
	}

	dir := t.TempDir()
	manifest, err := LoadCoreManifest("rauthy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareCoreApp(dir, manifest, "homestead", map[string]string{
		"HOMESTEAD_BOOTSTRAP_EMAIL":         "owner@example.com",
		"HOMESTEAD_BOOTSTRAP_PASSWORD_LINE": "password_argon2id = '" + validPHC + "'",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareCoreApp(dir, manifest, "homestead", map[string]string{
		"HOMESTEAD_BOOTSTRAP_EMAIL":         "admin@localhost",
		"HOMESTEAD_BOOTSTRAP_PASSWORD_LINE": "",
	}, map[string]bool{"config.toml": true}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "owner@example.com") || !strings.Contains(string(content), validPHC) {
		t.Fatalf("expected existing config.toml preserved on restart, got:\n%s", content)
	}
}

func TestEnableSSOForceRecreatesWhenConfigURLChanges(t *testing.T) {
	dataDir := t.TempDir()
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var commands []string
	m := NewManager(config.Config{DataDir: dataDir, APIAddr: "127.0.0.1:8080", LocalSuffix: "-dev"}, state)
	m.runCmd = func(_ context.Context, _ string, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	m.reloadConfig = func(context.Context, []byte) error { return nil }

	// Seed an existing config.toml pointing at the unsuffixed host.
	rauthyDir := SSODir(dataDir, system.AuthProviderRauthy)
	if err := os.MkdirAll(rauthyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rauthyDir, "config.toml"), []byte("pub_url = 'rauthy.local'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := m.EnableSSO(context.Background(), "", ""); err != nil {
		t.Fatalf("EnableSSO failed: %v", err)
	}
	if len(commands) != 1 || commands[0] != "up -d --force-recreate" {
		t.Fatalf("expected force-recreate when pub_url changed, got %v", commands)
	}
	updated, err := os.ReadFile(filepath.Join(rauthyDir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "pub_url = 'rauthy-dev.local'") {
		t.Fatalf("expected config.toml updated to rauthy-dev.local, got:\n%s", updated)
	}

	// Subsequent restart reconciliation with matching pub_url uses plain up -d.
	commands = nil
	if err := m.EnableSSO(context.Background(), "", ""); err != nil {
		t.Fatalf("second EnableSSO failed: %v", err)
	}
	if len(commands) != 1 || commands[0] != "up -d" {
		t.Fatalf("expected plain up -d when pub_url unchanged, got %v", commands)
	}
}
