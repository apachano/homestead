package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/system"
)

func TestLoadCoreManifestAndPrepareCoreApp(t *testing.T) {
	manifest, err := LoadCoreManifest("caddy")
	if err != nil {
		t.Fatalf("LoadCoreManifest(caddy) failed: %v", err)
	}
	if manifest.Role != "reverse-proxy" {
		t.Fatalf("caddy role = %q, want reverse-proxy", manifest.Role)
	}
	if len(manifest.Routes) != 0 {
		t.Fatalf("expected caddy manifest to declare 0 web routes, got %d", len(manifest.Routes))
	}
	if manifest.Provides.Proxy == nil || manifest.Provides.Proxy.AdminURL != "http://127.0.0.1:2019" {
		t.Fatalf("unexpected caddy provides.proxy: %+v", manifest.Provides.Proxy)
	}

	appDir := t.TempDir()
	env, err := PrepareCoreApp(appDir, manifest, "cosmos", nil)
	if err != nil {
		t.Fatalf("PrepareCoreApp failed: %v", err)
	}
	if env["HOMESTEAD_DOMAIN"] != "cosmos.local" || env["HOMESTEAD_DATA_DIR"] != appDir {
		t.Fatalf("unexpected runtime env: %+v", env)
	}
	envStat, err := os.Stat(filepath.Join(appDir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if envStat.Mode().Perm() != 0o600 {
		t.Fatalf(".env perm = %o, want 600", envStat.Mode().Perm())
	}
	envBytes, _ := os.ReadFile(filepath.Join(appDir, ".env"))
	for _, want := range []string{"HOMESTEAD_DOMAIN=cosmos.local", "HOMESTEAD_SERVER_NAME=cosmos", "HOMESTEAD_UID=", "HOMESTEAD_GID="} {
		if !strings.Contains(string(envBytes), want) {
			t.Fatalf(".env missing %q:\n%s", want, envBytes)
		}
	}

	// Declared secrets are generated once with 0600 permissions and preserved across re-runs.
	secretDir := t.TempDir()
	secretPath := filepath.Join(secretDir, "enc_key")
	spec := system.SecretSpec{Name: "enc_key", Format: "base64_32", Prefix: "hs1/"}
	first, err := ensureDeclaredSecret(secretPath, spec)
	if err != nil {
		t.Fatalf("ensureDeclaredSecret failed: %v", err)
	}
	if !strings.HasPrefix(first, "hs1/") {
		t.Fatalf("expected prefix hs1/, got %q", first)
	}
	stat, err := os.Stat(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("secret perm = %o, want 600", stat.Mode().Perm())
	}
	if err := os.Chmod(secretPath, 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := ensureDeclaredSecret(secretPath, spec)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatal("ensureDeclaredSecret rotated existing secret unexpectedly")
	}
	repaired, _ := os.Stat(secretPath)
	if repaired.Mode().Perm() != 0o600 {
		t.Fatalf("expected secret perm repaired to 600, got %o", repaired.Mode().Perm())
	}
}

func TestRenderCaddyfileExplicitAndInternalOnlyRoutes(t *testing.T) {
	state := system.State{
		ServerName: "cosmos",
		Apps: map[string]system.AppRecord{
			// Internal-only app (explicit empty routes slice) gets NO Caddy route.
			"postgres": {Domain: "postgres", Port: 5432, Routes: []system.Route{}},
			// Disabled route gets NO Caddy route.
			"worker": {Routes: []system.Route{{Host: "worker", Port: 9000, Enabled: false}}},
			// Multi-route app with both standalone host and subpath on server host.
			"tools": {
				Routes: []system.Route{
					{Host: "tools", Port: 8090, Enabled: true},
					{Host: "", Path: "/docs", Port: 8091, Enabled: true},
				},
			},
		},
	}
	caddyfile := RenderCaddyfile(state, "127.0.0.1:8080")
	for _, want := range []string{"https://tools.local", "reverse_proxy 127.0.0.1:8090", "handle /docs", "reverse_proxy 127.0.0.1:8091"} {
		if !strings.Contains(caddyfile, want) {
			t.Fatalf("Caddyfile missing %q:\n%s", want, caddyfile)
		}
	}
	for _, forbidden := range []string{"postgres.local", "127.0.0.1:5432", "worker.local", "127.0.0.1:9000"} {
		if strings.Contains(caddyfile, forbidden) {
			t.Fatalf("Caddyfile should omit %q:\n%s", forbidden, caddyfile)
		}
	}
}

func TestValidateRouteRejectsServerHostRoot(t *testing.T) {
	for _, bad := range []system.Route{
		{Host: "", Path: "", Port: 8080, Enabled: true},
		{Host: "", Path: "/", Port: 8080, Enabled: true},
	} {
		if err := system.ValidateRoute(bad); err == nil {
			t.Fatalf("expected error for server-host root route %+v", bad)
		}
	}
	for _, ok := range []system.Route{
		{Host: "", Path: "/docs", Port: 8080, Enabled: true},
		{Host: "docs", Path: "", Port: 8080, Enabled: true},
	} {
		if err := system.ValidateRoute(ok); err != nil {
			t.Fatalf("unexpected error for valid route %+v: %v", ok, err)
		}
	}
}

func TestPrepareRauthyBundleFromCatalog(t *testing.T) {
	manifest, err := LoadCoreManifest("rauthy")
	if err != nil {
		t.Fatalf("LoadCoreManifest(rauthy): %v", err)
	}
	if manifest.Provides.SSO == nil || manifest.Provides.SSO.IssuerURL != "https://rauthy.local/auth/v1" {
		t.Fatalf("unexpected Rauthy SSO metadata: %+v", manifest.Provides.SSO)
	}
	if len(manifest.Routes) != 1 || manifest.Routes[0].Host != "rauthy" || manifest.Routes[0].Path != "" {
		t.Fatalf("expected standalone rauthy.local root route, got %+v", manifest.Routes)
	}
	appDir := filepath.Join(t.TempDir(), "rauthy")
	hash := "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA"
	env, err := PrepareCoreApp(appDir, manifest, "cosmos", map[string]string{
		"HOMESTEAD_BOOTSTRAP_EMAIL":         "admin@localhost",
		"HOMESTEAD_BOOTSTRAP_PASSWORD_LINE": "password_argon2id = '" + hash + "'",
	})
	if err != nil {
		t.Fatalf("PrepareCoreApp(rauthy): %v", err)
	}
	if !strings.HasPrefix(env["HOMESTEAD_SECRET_ENC_KEY"], "hs1/") {
		t.Fatalf("expected hs1/ prefix on generated enc_key, got %q", env["HOMESTEAD_SECRET_ENC_KEY"])
	}
	if len(env["HOMESTEAD_SECRET_OIDC_CLIENT_SECRET"]) != 64 {
		t.Fatalf("expected 64-char hex oidc_client_secret, got len=%d", len(env["HOMESTEAD_SECRET_OIDC_CLIENT_SECRET"]))
	}
	cfgBytes, err := os.ReadFile(filepath.Join(appDir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(cfgBytes)
	for _, want := range []string{
		"pub_url = 'rauthy.local'",
		"port_http = 9091",
		"cookie_mode = 'host'",
		"cookie_set_path = true",
		"bootstrap_dir = '/app/bootstrap'",
		"reconcile = true",
		"password_argon2id = '" + hash + "'",
		"keys = ['" + env["HOMESTEAD_SECRET_ENC_KEY"] + "']",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("rendered config.toml missing %q:\n%s", want, cfg)
		}
	}
	clientsBytes, err := os.ReadFile(filepath.Join(appDir, "bootstrap", "clients.json"))
	if err != nil {
		t.Fatalf("expected bootstrap/clients.json rendered: %v", err)
	}
	clients := string(clientsBytes)
	for _, want := range []string{
		`"id": "homestead"`,
		`"https://cosmos.local/api/auth/oidc/callback"`,
		env["HOMESTEAD_SECRET_OIDC_CLIENT_SECRET"],
		`"S256"`,
	} {
		if !strings.Contains(clients, want) {
			t.Fatalf("rendered bootstrap/clients.json missing %q:\n%s", want, clients)
		}
	}
}

func TestRenderCaddyfileAndRauthyWithLocalSuffix(t *testing.T) {
	state := system.State{
		ServerName: "homestead",
		Settings: system.Settings{
			CoreProxy: system.CoreProxySettings{
				Enabled:      true,
				SSOEnabled:   true,
				AuthProvider: system.AuthProviderRauthy,
			},
		},
		Apps: map[string]system.AppRecord{
			"demo": {
				Routes: []system.Route{{Host: "nginx-demo", Port: 8082, Enabled: true}},
			},
		},
	}
	caddyfile := RenderCaddyfile(state, "127.0.0.1:8080", "-dev")
	for _, want := range []string{
		"https://homestead-dev.local {",
		"https://settings.homestead-dev.local {",
		"https://rauthy-dev.local {",
		"https://nginx-demo-dev.local {",
	} {
		if !strings.Contains(caddyfile, want) {
			t.Fatalf("expected suffixed host %q in Caddyfile:\n%s", want, caddyfile)
		}
	}
	appDir := t.TempDir()
	manifest, err := LoadCoreManifest("rauthy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareCoreApp(appDir, manifest, "homestead-dev", map[string]string{
		"HOMESTEAD_SSO_HOST": "rauthy-dev",
	}); err != nil {
		t.Fatal(err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(appDir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"pub_url = 'rauthy-dev.local'",
		"rp_id = 'rauthy-dev.local'",
		"rp_origin = 'https://rauthy-dev.local:443'",
	} {
		if !strings.Contains(string(cfgBytes), want) {
			t.Fatalf("expected %q in rendered config.toml:\n%s", want, string(cfgBytes))
		}
	}
}
