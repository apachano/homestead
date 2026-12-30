package api

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"homestead/internal/auth"
	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/mdns"
	"homestead/internal/system"
)

// TestV040UpgradeSafetyAndFullAuthLifecycle exercises schema v2->v3 upgrade safety,
// mDNS record hot-reload, Caddy loopback proxy trust, local auth lifecycle, and -reset-auth recovery.
func TestV040UpgradeSafetyAndFullAuthLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	statePath := filepath.Join(dataDir, "state.json")

	// Seed a v0.3.0 (schema v2) state file with an existing app.
	legacyJSON := `{
  "schema_version": 2,
  "server_name": "cosmos",
  "is_configured": true,
  "update_channel": "stable",
  "settings": {
    "manager_update_check_interval": "12h",
    "container_update_check_interval": "24h",
    "show_update_banners": false,
    "default_theme": "light"
  },
  "apps": {
    "media": {
      "domain": "jellyfin",
      "port": 8096,
      "status": "running",
      "last_error": ""
    }
  }
}`
	if err := os.WriteFile(statePath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	stateStore, err := system.NewStateStore(statePath)
	if err != nil {
		t.Fatalf("NewStateStore(v2) failed: %v", err)
	}
	snap := stateStore.Snapshot()
	if snap.SchemaVersion != system.CurrentSchemaVersion || snap.Settings.SafeMode || snap.Settings.CoreProxy.Enabled || snap.Settings.CoreProxy.ProxyMode != system.ProxyModeBuiltin || snap.Settings.CoreProxy.AuthProvider != system.AuthProviderNone {
		t.Fatalf("unexpected v2->v3 upgrade defaults: schema=%d safe_mode=%v core=%+v",
			snap.SchemaVersion, snap.Settings.SafeMode, snap.Settings.CoreProxy)
	}
	if snap.Settings.DefaultTheme != "light" || snap.Settings.ShowUpdateBanners || snap.Apps["media"].Port != 8096 {
		t.Fatalf("upgrade lost existing v2 data: %+v", snap)
	}

	// Verify mDNS registry tracks rename and app mutations via SetOnChange.
	registry := mdns.NewRegistry([]net.IP{net.ParseIP("192.168.1.138")})
	registry.SetState(snap)
	stateStore.SetOnChange(registry.SetState)
	if err := stateStore.PutApp("photos", system.AppRecord{Domain: "immich", Port: 2283, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	hosts := registry.Hostnames()
	for _, want := range []string{"cosmos.local", "jellyfin.local", "immich.local"} {
		if !slices.Contains(hosts, want) {
			t.Fatalf("mDNS registry missing %q, got %v", want, hosts)
		}
	}

	// Wire Router with local AuthStore and enable Caddy proxy trust mode.
	authPath := filepath.Join(dataDir, "auth.json")
	authStore, err := auth.NewStore(authPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:         dataDir,
		APIAddr:         "127.0.0.1:8080",
		ProxyAddr:       ":80",
		MarketplaceFile: filepath.Join(dataDir, "catalog.json"),
	}
	if err := os.WriteFile(cfg.MarketplaceFile, []byte(`{"apps":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router, err := NewRouter(cfg, stateStore, compose.NewManager(cfg, stateStore), newFakeLANAccess(t))
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureAuth(authStore)
	router.ConfigureCore(&fakeCoreProxyManager{caBytes: []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")})
	router.loginLimiter = auth.NewLimiter(5, time.Minute)
	enabled := true
	if _, err := stateStore.UpdateCoreProxy(system.CoreProxyPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}

	send := func(method, path, body, remoteAddr, realIP, proto string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "cosmos.local"
		req.RemoteAddr = remoteAddr
		if method != http.MethodGet && method != http.MethodHead {
			req.Header.Set("Content-Type", "application/json")
		}
		if realIP != "" {
			req.Header.Set("X-Real-IP", realIP)
		}
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Spoofed non-loopback X-Real-IP stays 403 even with valid endpoint paths.
	if rec := send(http.MethodGet, "/api/health", "", "192.168.2.99:50000", "127.0.0.1", "https", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("spoofed non-loopback X-Real-IP = %d, want 403", rec.Code)
	}

	// Pre-auth public routes succeed while protected routes return 401.
	if rec := send(http.MethodGet, "/api/core/ca.crt", "", "127.0.0.1:50000", "192.168.1.25", "https", nil); rec.Code != http.StatusOK {
		t.Fatalf("pre-auth CA download = %d, want 200", rec.Code)
	}
	if rec := send(http.MethodGet, "/api/apps", "", "127.0.0.1:50000", "192.168.1.25", "https", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("pre-auth /api/apps = %d, want 401", rec.Code)
	}

	// First-run setup issues Secure HttpOnly SameSite=Lax cookie and unlocks /api/apps.
	setupRec := send(http.MethodPost, "/api/auth/setup", `{"password":"initial-admin-password"}`, "127.0.0.1:50000", "192.168.1.25", "https", nil)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("setup = %d: %s", setupRec.Code, setupRec.Body.String())
	}
	var session1 *http.Cookie
	for _, c := range setupRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			session1 = c
		}
	}
	if session1 == nil || !session1.Secure || !session1.HttpOnly || session1.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected setup cookie: %+v", session1)
	}

	// Second browser signs in; password change keeps session2 and revokes session1.
	loginRec := send(http.MethodPost, "/api/auth/login", `{"password":"initial-admin-password"}`, "127.0.0.1:50000", "192.168.1.30", "https", nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login = %d: %s", loginRec.Code, loginRec.Body.String())
	}
	var session2 *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			session2 = c
		}
	}
	changeRec := send(http.MethodPost, "/api/auth/password", `{"current_password":"initial-admin-password","new_password":"rotated-admin-password"}`, "127.0.0.1:50000", "192.168.1.30", "https", session2)
	if changeRec.Code != http.StatusOK {
		t.Fatalf("password change = %d: %s", changeRec.Code, changeRec.Body.String())
	}
	if rec := send(http.MethodGet, "/api/apps", "", "127.0.0.1:50000", "192.168.1.25", "https", session1); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session1 = %d, want 401", rec.Code)
	}
	if rec := send(http.MethodGet, "/api/apps", "", "127.0.0.1:50000", "127.0.0.1", "https", session2); rec.Code != http.StatusOK {
		t.Fatalf("active session2 = %d, want 200", rec.Code)
	}

	// Simulated -reset-auth clears credentials and returns auth/status to uninitialized.
	if err := authStore.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := stateStore.SetAuthInitialized(false); err != nil {
		t.Fatal(err)
	}
	statusRec := send(http.MethodGet, "/api/auth/status", "", "127.0.0.1:50000", "192.168.1.30", "https", session2)
	var status authStatusResponse
	if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Initialized || status.Authenticated {
		t.Fatalf("expected uninitialized/unauthenticated after reset, got %+v", status)
	}
}
