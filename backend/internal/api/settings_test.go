package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/system"
	"homestead/internal/updater"
)

func newSettingsTestRouter(t *testing.T, updateEnabled bool) (*Router, *fakeUpdateChecker) {
	t.Helper()
	dataDir := t.TempDir()
	catalogPath := filepath.Join(dataDir, "marketplace.json")
	if err := os.WriteFile(catalogPath, []byte(`{"apps":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:         dataDir,
		MarketplaceFile: catalogPath,
		DockerHost:      "tcp://127.0.0.1:2375",
		APIAddr:         "127.0.0.1:8080",
		ProxyAddr:       ":80",
		AdminInterfaces: []string{"eth0"},
		AdminSubnets:    []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")},
		LogLevel:        "info",
		UpdateEnabled:   updateEnabled,
		UpdateChannel:   "stable",
	}
	router, err := NewRouter(cfg, state, compose.NewManager(cfg, state))
	if err != nil {
		t.Fatal(err)
	}
	checker := &fakeUpdateChecker{}
	router.ConfigureUpdates(&fakeUpdaterClient{
		status: updater.StatusSnapshot{CurrentVersion: "0.2.0", UpdaterAvailable: true},
	}, checker)
	return router, checker
}

func TestGetAndPatchSettings(t *testing.T) {
	router, checker := newSettingsTestRouter(t, true)

	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.Host = "localhost:8080"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d: %s", rec.Code, rec.Body.String())
	}
	var got settingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	defaults := system.DefaultSettings()
	wantSettings := publicSettings{
		ManagerUpdateCheckInterval:   defaults.ManagerUpdateCheckInterval,
		ContainerUpdateCheckInterval: defaults.ContainerUpdateCheckInterval,
		ShowUpdateBanners:            defaults.ShowUpdateBanners,
		DefaultTheme:                 defaults.DefaultTheme,
		SafeMode:                     defaults.SafeMode,
	}
	if got.Settings != wantSettings {
		t.Fatalf("unexpected default settings: %+v", got.Settings)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if rawSettings, ok := raw["settings"].(map[string]any); ok {
		if _, hasCore := rawSettings["core_proxy"]; hasCore {
			t.Fatal("GET /api/settings must not expose core_proxy")
		}
		if _, hasAuth := rawSettings["auth"]; hasAuth {
			t.Fatal("GET /api/settings must not expose auth")
		}
	}
	if got.Runtime.ProxyAddr != ":80" || got.Runtime.APIAddr != "127.0.0.1:8080" || !got.Runtime.UpdaterAvailable {
		t.Fatalf("unexpected runtime metadata: %+v", got.Runtime)
	}
	if len(got.Runtime.AdminSubnets) != 1 || got.Runtime.AdminSubnets[0] != "192.168.1.0/24" {
		t.Fatalf("unexpected admin subnets: %+v", got.Runtime.AdminSubnets)
	}

	// Renaming server hostname is blocked while Safe Mode is enabled (including combined safe_mode=false PATCH).
	for _, body := range []string{`{"server_name":"cosmos"}`, `{"safe_mode":false,"server_name":"cosmos"}`} {
		blockedReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(body))
		blockedReq.Host = "localhost:8080"
		blockedReq.Header.Set("Content-Type", "application/json")
		blockedRec := httptest.NewRecorder()
		router.ServeHTTP(blockedRec, blockedReq)
		if blockedRec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s with Safe Mode on, got %d: %s", body, blockedRec.Code, blockedRec.Body.String())
		}
	}
	if !router.state.Snapshot().Settings.SafeMode || router.state.Snapshot().ServerName != system.DefaultServerName {
		t.Fatalf("state mutated after rejected rename: %+v", router.state.Snapshot())
	}

	// Disable Safe Mode first before changing the server hostname.
	disableReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"safe_mode":false}`))
	disableReq.Host = "localhost:8080"
	disableReq.Header.Set("Content-Type", "application/json")
	disableRec := httptest.NewRecorder()
	router.ServeHTTP(disableRec, disableReq)
	if disableRec.Code != http.StatusOK {
		t.Fatalf("PATCH disable safe_mode = %d: %s", disableRec.Code, disableRec.Body.String())
	}

	patchBody := `{"server_name":"cosmos","update_channel":"beta","manager_update_check_interval":"12h","container_update_check_interval":"off","show_update_banners":false,"default_theme":"light"}`
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(patchBody))
	patchReq.Host = "localhost:8080"
	patchReq.Header.Set("Content-Type", "application/json")
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings = %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patched settingsResponse
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.ServerName != "cosmos" || !patched.IsConfigured || patched.UpdateChannel != "beta" {
		t.Fatalf("unexpected patched identity: %+v", patched)
	}
	if patched.Settings.ManagerUpdateCheckInterval != "12h" ||
		patched.Settings.ContainerUpdateCheckInterval != "off" ||
		patched.Settings.ShowUpdateBanners ||
		patched.Settings.DefaultTheme != "light" {
		t.Fatalf("unexpected patched settings: %+v", patched.Settings)
	}
	if checker.channel != "beta" {
		t.Fatalf("expected checker channel updated to beta, got %q", checker.channel)
	}
}

type intervalTrackingChecker struct {
	fakeUpdateChecker
	interval time.Duration
}

func (c *intervalTrackingChecker) SetInterval(d time.Duration) {
	c.interval = d
}

func (c *intervalTrackingChecker) NextCheckAt() *time.Time {
	return nil
}

func TestPatchSettingsReloadsIntervalsLive(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	tracker := &intervalTrackingChecker{}
	router.ConfigureUpdates(&fakeUpdaterClient{
		status: updater.StatusSnapshot{CurrentVersion: "0.2.0", UpdaterAvailable: true},
	}, tracker)

	req := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"manager_update_check_interval":"2d","container_update_check_interval":"off"}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings = %d: %s", rec.Code, rec.Body.String())
	}
	if tracker.interval != 48*time.Hour {
		t.Fatalf("expected checker interval updated to 48h, got %v", tracker.interval)
	}
}

func TestPatchSettingsValidationAndGuards(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)

	cases := []struct {
		name string
		body string
		want int
	}{
		{"unknown field", `{"bogus":true}`, http.StatusBadRequest},
		{"invalid server_name", `{"server_name":"Bad_Name"}`, http.StatusUnprocessableEntity},
		{"invalid channel", `{"update_channel":"nightly"}`, http.StatusUnprocessableEntity},
		{"invalid manager interval", `{"manager_update_check_interval":"5m"}`, http.StatusUnprocessableEntity},
		{"invalid container interval", `{"container_update_check_interval":"1m"}`, http.StatusUnprocessableEntity},
		{"invalid theme", `{"default_theme":"neon"}`, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(tc.body))
			req.Host = "localhost:8080"
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("PATCH %s = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	// Channel change rejected when updates are disabled.
	disabledRouter, _ := newSettingsTestRouter(t, false)
	req := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"update_channel":"beta"}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	disabledRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when updates disabled, got %d: %s", rec.Code, rec.Body.String())
	}

	// Channel change rejected while an update operation is active.
	router.updates.beginOperation()
	defer router.updates.endOperation()
	busyReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"update_channel":"beta"}`))
	busyReq.Host = "localhost:8080"
	busyReq.Header.Set("Content-Type", "application/json")
	busyRec := httptest.NewRecorder()
	router.ServeHTTP(busyRec, busyReq)
	if busyRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when update running, got %d: %s", busyRec.Code, busyRec.Body.String())
	}
}
