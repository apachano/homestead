package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/core"
	"homestead/internal/docker"
	"homestead/internal/system"
)

type fakeCoreProxyManager struct {
	enableErr     error
	disableErr    error
	enableSSOErr  error
	disableSSOErr error
	caBytes       []byte
	caErr         error
	enabled       int
	disabled      int
	ssoEnabled    int
	ssoDisabled   int
	synced        int
}

func (f *fakeCoreProxyManager) Enable(context.Context) error {
	f.enabled++
	return f.enableErr
}

func (f *fakeCoreProxyManager) Disable(context.Context) error {
	f.disabled++
	return f.disableErr
}

func (f *fakeCoreProxyManager) EnableSSO(context.Context, string, string) error {
	f.ssoEnabled++
	return f.enableSSOErr
}

func (f *fakeCoreProxyManager) DisableSSO(context.Context, bool) error {
	f.ssoDisabled++
	return f.disableSSOErr
}

func (f *fakeCoreProxyManager) SyncConfig(system.State) {
	f.synced++
}

func (f *fakeCoreProxyManager) ReadRootCA() ([]byte, error) {
	if f.caErr != nil {
		return nil, f.caErr
	}
	return f.caBytes, nil
}

func TestCoreEndpointsAndSafeModePatch(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)

	// Fresh test store defaults SafeMode=true and CoreProxy.Enabled=true.
	statusReq := httptest.NewRequest(http.MethodGet, "/api/core/status", nil)
	statusReq.Host = "localhost:8080"
	statusRec := httptest.NewRecorder()
	router.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /api/core/status = %d: %s", statusRec.Code, statusRec.Body.String())
	}
	var status coreStatusResponse
	if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.SafeMode || !status.CoreProxy.Enabled || status.CoreProxy.Decoupled || !status.Auth.RequireAuth {
		t.Fatalf("unexpected initial core status: %+v", status)
	}

	// Safe Mode ON blocks decoupling and disabling core services directly.
	decoupleReq := httptest.NewRequest(http.MethodPost, "/api/core/decouple", nil)
	decoupleReq.Host = "localhost:8080"
	decoupleReq.Header.Set("Content-Type", "application/json")
	decoupleRec := httptest.NewRecorder()
	router.ServeHTTP(decoupleRec, decoupleReq)
	if decoupleRec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/core/decouple with Safe Mode ON = %d, want 403", decoupleRec.Code)
	}

	// Turn off Safe Mode before decoupling/disabling.
	safeOffReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"safe_mode":false}`))
	safeOffReq.Host = "localhost:8080"
	safeOffReq.Header.Set("Content-Type", "application/json")
	safeOffRec := httptest.NewRecorder()
	router.ServeHTTP(safeOffRec, safeOffReq)
	if safeOffRec.Code != http.StatusOK {
		t.Fatalf("PATCH safe_mode=false = %d: %s", safeOffRec.Code, safeOffRec.Body.String())
	}

	// Decouple with empty body defaults reason to "manual".
	decoupleReq = httptest.NewRequest(http.MethodPost, "/api/core/decouple", nil)
	decoupleReq.Host = "localhost:8080"
	decoupleReq.Header.Set("Content-Type", "application/json")
	decoupleRec = httptest.NewRecorder()
	router.ServeHTTP(decoupleRec, decoupleReq)
	if decoupleRec.Code != http.StatusOK {
		t.Fatalf("POST /api/core/decouple = %d: %s", decoupleRec.Code, decoupleRec.Body.String())
	}
	if err := json.Unmarshal(decoupleRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.CoreProxy.Decoupled || status.CoreProxy.DecoupledReason != "manual" {
		t.Fatalf("unexpected decoupled state: %+v", status.CoreProxy)
	}

	// Reject unknown fields and oversized reasons.
	badFieldReq := httptest.NewRequest(http.MethodPost, "/api/core/decouple", bytes.NewBufferString(`{"extra":true}`))
	badFieldReq.Host = "localhost:8080"
	badFieldReq.Header.Set("Content-Type", "application/json")
	badFieldRec := httptest.NewRecorder()
	router.ServeHTTP(badFieldRec, badFieldReq)
	if badFieldRec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", badFieldRec.Code)
	}

	tooLong := `{"reason":"` + strings.Repeat("a", 201) + `"}`
	longReq := httptest.NewRequest(http.MethodPost, "/api/core/decouple", bytes.NewBufferString(tooLong))
	longReq.Host = "localhost:8080"
	longReq.Header.Set("Content-Type", "application/json")
	longRec := httptest.NewRecorder()
	router.ServeHTTP(longRec, longReq)
	if longRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("oversized reason = %d, want 422", longRec.Code)
	}

	// Re-enable clears decoupled state.
	enableReq := httptest.NewRequest(http.MethodPost, "/api/core/enable", nil)
	enableReq.Host = "localhost:8080"
	enableReq.Header.Set("Content-Type", "application/json")
	enableRec := httptest.NewRecorder()
	router.ServeHTTP(enableRec, enableReq)
	if enableRec.Code != http.StatusOK {
		t.Fatalf("POST /api/core/enable = %d: %s", enableRec.Code, enableRec.Body.String())
	}
	var enabledStatus coreStatusResponse
	if err := json.Unmarshal(enableRec.Body.Bytes(), &enabledStatus); err != nil {
		t.Fatal(err)
	}
	if !enabledStatus.CoreProxy.Enabled || enabledStatus.CoreProxy.Decoupled || enabledStatus.CoreProxy.DecoupledReason != "" {
		t.Fatalf("expected enable to clear decoupled flag: %+v", enabledStatus.CoreProxy)
	}

	// Disable toggles enabled=false.
	disableReq := httptest.NewRequest(http.MethodPost, "/api/core/disable", nil)
	disableReq.Host = "localhost:8080"
	disableReq.Header.Set("Content-Type", "application/json")
	disableRec := httptest.NewRecorder()
	router.ServeHTTP(disableRec, disableReq)
	if disableRec.Code != http.StatusOK {
		t.Fatalf("POST /api/core/disable = %d: %s", disableRec.Code, disableRec.Body.String())
	}
	var disabledStatus coreStatusResponse
	if err := json.Unmarshal(disableRec.Body.Bytes(), &disabledStatus); err != nil {
		t.Fatal(err)
	}
	if disabledStatus.CoreProxy.Enabled {
		t.Fatalf("expected disabled core proxy: %+v", disabledStatus.CoreProxy)
	}

	// PATCH /api/settings toggles safe_mode cleanly.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"safe_mode":false}`))
	patchReq.Host = "localhost:8080"
	patchReq.Header.Set("Content-Type", "application/json")
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH safe_mode=false = %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var settingsResp settingsResponse
	if err := json.Unmarshal(patchRec.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.Settings.SafeMode {
		t.Fatalf("expected safe_mode=false, got %+v", settingsResp.Settings)
	}
}

func TestCoreStatusDetectsCaddyfileDrift(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	caddyPath := router.managedCaddyfilePath()
	if err := os.MkdirAll(filepath.Dir(caddyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	content := []byte("homestead.local {\n  reverse_proxy 127.0.0.1:8080\n}\n")
	if err := os.WriteFile(caddyPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	hash := system.HashManagedConfig(content)
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{ManagedHash: &hash}); err != nil {
		t.Fatal(err)
	}

	checkDrift := func() bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/core/status", nil)
		req.Host = "localhost:8080"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/core/status = %d: %s", rec.Code, rec.Body.String())
		}
		var resp coreStatusResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.DriftDetected
	}

	if checkDrift() {
		t.Fatal("expected drift_detected=false when Caddyfile matches managed hash")
	}
	if err := os.WriteFile(caddyPath, []byte("homestead.local {\n  respond \"edited\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !checkDrift() {
		t.Fatal("expected drift_detected=true after Caddyfile was modified")
	}
	if err := os.Remove(caddyPath); err != nil {
		t.Fatal(err)
	}
	if !checkDrift() {
		t.Fatal("expected drift_detected=true after managed Caddyfile was deleted")
	}
}

func TestCoreProxyManagerDelegationAndRootCA(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)

	// Without a wired CoreProxyManager, CA endpoint reports 404.
	req := httptest.NewRequest(http.MethodGet, "/api/core/ca.crt", nil)
	req.Host = "localhost:8080"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/core/ca.crt (nil manager) = %d, want 404", rec.Code)
	}

	fake := &fakeCoreProxyManager{caErr: core.ErrCANotReady}
	router.ConfigureCore(fake)

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/core/ca.crt (not ready) = %d, want 404", rec.Code)
	}

	fake.caErr = nil
	fake.caBytes = []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/core/ca.crt = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/x-pem-file" {
		t.Fatalf("Content-Type = %q, want application/x-pem-file", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "homestead-local-ca.crt") {
		t.Fatalf("unexpected Content-Disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	if rec.Body.String() != string(fake.caBytes) {
		t.Fatalf("unexpected CA body: %q", rec.Body.String())
	}

	// Unexpected read error returns 500 without leaking internal text.
	fake.caErr = errors.New("secret filesystem detail")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("unexpected CA error response: %d %s", rec.Code, rec.Body.String())
	}

	// Enable/Disable delegate to CoreProxyManager and return 502 on runtime failure.
	safeOffReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"safe_mode":false}`))
	safeOffReq.Host = "localhost:8080"
	safeOffReq.Header.Set("Content-Type", "application/json")
	safeOffRec := httptest.NewRecorder()
	router.ServeHTTP(safeOffRec, safeOffReq)
	if safeOffRec.Code != http.StatusOK {
		t.Fatalf("PATCH safe_mode=false = %d: %s", safeOffRec.Code, safeOffRec.Body.String())
	}

	enableReq := httptest.NewRequest(http.MethodPost, "/api/core/enable", nil)
	enableReq.Host = "localhost:8080"
	enableReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, enableReq)
	if rec.Code != http.StatusOK || fake.enabled != 1 {
		t.Fatalf("POST /api/core/enable = %d enabled=%d: %s", rec.Code, fake.enabled, rec.Body.String())
	}
	fake.enableErr = errors.New("caddy failed")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, enableReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("POST /api/core/enable error = %d, want 502", rec.Code)
	}

	disableReq := httptest.NewRequest(http.MethodPost, "/api/core/disable", nil)
	disableReq.Host = "localhost:8080"
	disableReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, disableReq)
	if rec.Code != http.StatusOK || fake.disabled != 1 {
		t.Fatalf("POST /api/core/disable = %d disabled=%d: %s", rec.Code, fake.disabled, rec.Body.String())
	}
	fake.disableErr = errors.New("stop failed")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, disableReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("POST /api/core/disable error = %d, want 502", rec.Code)
	}
}

func TestCoreModesAndGuidedSafeModeEnable(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	fake := &fakeCoreProxyManager{}
	router.ConfigureCore(fake)
	sendJSON := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "localhost:8080"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Safe Mode ON rejects switching modes away from defaults.
	if rec := sendJSON(http.MethodPost, "/api/core/modes", `{"proxy_mode":"external"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("modes change with Safe Mode ON = %d, want 403", rec.Code)
	}

	// Turn Safe Mode OFF and reject unsafe external SSO fields (Caddy injection / javascript: URL).
	if rec := sendJSON(http.MethodPatch, "/api/settings", `{"safe_mode":false}`); rec.Code != http.StatusOK {
		t.Fatalf("safe_mode=false = %d: %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{
		`{"auth_provider":"external","external_sso":{"forward_auth_addr":"127.0.0.1:9000\nreverse_proxy evil"}}`,
		`{"auth_provider":"external","external_sso":{"forward_auth_uri":"/ok { respond 200 }"}}`,
		`{"auth_provider":"external","external_sso":{"copy_headers":["Remote-User","Bad Header"]}}`,
		`{"auth_provider":"external","external_sso":{"admin_portal_url":"javascript:alert(1)"}}`,
	} {
		if rec := sendJSON(http.MethodPost, "/api/core/modes", bad); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for unsafe external_sso %s, got %d: %s", bad, rec.Code, rec.Body.String())
		}
	}

	// Switching away from Caddy + Rauthy stops both services.
	if rec := sendJSON(http.MethodPost, "/api/core/modes", `{"proxy_mode":"external","auth_provider":"external","trust_loopback_proxy":true,"external_sso":{"forward_auth_addr":"127.0.0.1:9000","manager_group":"homestead-managers","admin_portal_url":"https://sso.example.com"}}`); rec.Code != http.StatusOK {
		t.Fatalf("modes external = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.disabled != 1 || fake.ssoDisabled != 1 {
		t.Fatalf("expected Caddy and Rauthy stopped on mode switch, got disabled=%d ssoDisabled=%d", fake.disabled, fake.ssoDisabled)
	}

	// Failed reconciliation rolls back persisted state.
	fake.enableErr = errors.New("caddy boom")
	if rec := sendJSON(http.MethodPost, "/api/core/modes", `{"proxy_mode":"caddy"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failed Caddy enable, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := router.state.Snapshot().Settings.CoreProxy.ProxyMode; got != system.ProxyModeExternal {
		t.Fatalf("expected ProxyMode rolled back to external, got %q", got)
	}
	fake.enableErr = nil

	// Switching back to Caddy reloads config when updating external SSO settings.
	if rec := sendJSON(http.MethodPost, "/api/core/modes", `{"proxy_mode":"caddy"}`); rec.Code != http.StatusOK {
		t.Fatalf("modes caddy = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.enabled != 2 || fake.synced < 1 {
		t.Fatalf("expected Caddy enabled and config synced, got enabled=%d synced=%d", fake.enabled, fake.synced)
	}

	// PATCH safe_mode=true fails with 422 while modes aren't Caddy+Rauthy.
	if rec := sendJSON(http.MethodPatch, "/api/settings", `{"safe_mode":true}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH safe_mode=true while external = %d, want 422", rec.Code)
	}

	// Guided enable requires confirm_replace_external when either is external.
	if rec := sendJSON(http.MethodPost, "/api/core/safe-mode/enable", `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("safe-mode/enable without confirm = %d, want 409", rec.Code)
	}
	if rec := sendJSON(http.MethodPost, "/api/core/safe-mode/enable", `{"confirm_replace_external":true}`); rec.Code != http.StatusOK {
		t.Fatalf("safe-mode/enable with confirm = %d: %s", rec.Code, rec.Body.String())
	}
	after := router.state.Snapshot().Settings
	if !after.SafeMode || after.CoreProxy.ProxyMode != system.ProxyModeCaddy || after.CoreProxy.AuthProvider != system.AuthProviderRauthy {
		t.Fatalf("unexpected state after guided enable: %+v", after)
	}
}

type cancelCheckingProxyManager struct {
	*fakeCoreProxyManager
	cancelReq        context.CancelFunc
	sawCanceledCtx   bool
	disableActionCnt int
	lastRestart      bool
	lastRemove       bool
}

func (m *cancelCheckingProxyManager) DisableWithAction(ctx context.Context, restartBuiltin, removeContainer bool) error {
	m.disableActionCnt++
	m.lastRestart = restartBuiltin
	m.lastRemove = removeContainer
	if m.cancelReq != nil {
		m.cancelReq()
	}
	m.sawCanceledCtx = ctx.Err() != nil
	return m.disableErr
}

func TestCoreModeSwitchDetachesFromRequestContext(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	safeOff := false
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatalf("UpdateSettings safe_mode=false: %v", err)
	}
	fake := &cancelCheckingProxyManager{fakeCoreProxyManager: &fakeCoreProxyManager{}}
	router.ConfigureCore(fake)

	reqCtx, cancelReq := context.WithCancel(context.Background())
	fake.cancelReq = cancelReq
	defer cancelReq()

	req := httptest.NewRequest(http.MethodPost, "/api/core/modes", bytes.NewBufferString(`{"proxy_mode":"builtin","previous_proxy_action":"stop"}`))
	req = req.WithContext(reqCtx)
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/core/modes builtin = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.disableActionCnt != 1 || !fake.lastRestart || fake.lastRemove {
		t.Fatalf("unexpected DisableWithAction call: count=%d restart=%v remove=%v", fake.disableActionCnt, fake.lastRestart, fake.lastRemove)
	}
	if fake.sawCanceledCtx {
		t.Fatal("lifecycle context was canceled when HTTP request context was canceled")
	}
	if got := router.state.Snapshot().Settings.CoreProxy.ProxyMode; got != system.ProxyModeBuiltin {
		t.Fatalf("expected ProxyMode=builtin persisted, got %q", got)
	}
}

type statefulDisableProxyManager struct {
	*fakeCoreProxyManager
	store *system.StateStore
}

func (m *statefulDisableProxyManager) DisableWithAction(_ context.Context, _, _ bool) error {
	m.disabled++
	disabled := false
	_, err := m.store.UpdateCoreProxy(system.CoreProxyPatch{Enabled: &disabled})
	return err
}

func TestCoreModeRollbackRestoresEnabled(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	safeOff := false
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	fake := &statefulDisableProxyManager{
		fakeCoreProxyManager: &fakeCoreProxyManager{disableSSOErr: errors.New("sso stop failed")},
		store:                router.state,
	}
	router.ConfigureCore(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/core/modes", bytes.NewBufferString(`{"proxy_mode":"builtin","auth_provider":"none"}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when DisableSSO fails, got %d: %s", rec.Code, rec.Body.String())
	}
	got := router.state.Snapshot().Settings.CoreProxy
	if !got.Enabled || got.ProxyMode != system.ProxyModeCaddy || !got.SSOEnabled || got.AuthProvider != system.AuthProviderRauthy {
		t.Fatalf("expected Enabled, SSOEnabled, ProxyMode, and AuthProvider restored after rollback, got %+v", got)
	}
}

func TestExternalSSOClientSecretRedactedAndPreserved(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	safeOff := false
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	router.ConfigureCore(&fakeCoreProxyManager{})

	body := `{"auth_provider":"external","external_sso":{"issuer_url":"https://sso.example.com","client_id":"hs","client_secret":"super-secret-value","manager_group":"homestead-managers"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/core/modes", bytes.NewBufferString(body))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/core/modes = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-value") {
		t.Fatal("API response must never expose plaintext client_secret")
	}
	var resp coreStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.CoreProxy.ExternalSSO == nil || !resp.CoreProxy.ExternalSSO.HasClientSecret || resp.CoreProxy.ExternalSSO.ClientSecret != "" {
		t.Fatalf("expected redacted has_client_secret=true, got %+v", resp.CoreProxy.ExternalSSO)
	}

	// Updating without client_secret must preserve the previously stored secret.
	updateBody := `{"auth_provider":"external","external_sso":{"issuer_url":"https://sso.example.com","client_id":"hs-2","manager_group":"homestead-managers"}}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/core/modes", bytes.NewBufferString(updateBody))
	req2.Host = "localhost:8080"
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second POST /api/core/modes = %d: %s", rec2.Code, rec2.Body.String())
	}
	if got := router.state.Snapshot().Settings.CoreProxy.ExternalSSO.ClientSecret; got != "super-secret-value" {
		t.Fatalf("expected stored client_secret preserved, got %q", got)
	}

	// Plain HTTP issuer_url without allow_insecure must be rejected.
	httpBody := `{"auth_provider":"external","external_sso":{"issuer_url":"http://sso.local","client_id":"hs"}}`
	req3 := httptest.NewRequest(http.MethodPost, "/api/core/modes", bytes.NewBufferString(httpBody))
	req3.Host = "localhost:8080"
	req3.Header.Set("Content-Type", "application/json")
	rec3 := httptest.NewRecorder()
	router.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for http issuer_url without allow_insecure, got %d: %s", rec3.Code, rec3.Body.String())
	}
}

func TestPromoteSystemAppToMarketplaceAndSafeModeGuards(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	caddyDir := filepath.Join(router.cfg.DataDir, "core")
	if err := os.MkdirAll(caddyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caddyDir, "docker-compose.yml"), []byte("services:\n  caddy:\n    image: caddy:2.10-alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// docker-socket-proxy stays System permanently, even with Safe Mode off.
	safeOff := false
	reqProxy := httptest.NewRequest(http.MethodPost, "/api/core/system/docker-socket-proxy/promote", bytes.NewBufferString(`{"confirm":true}`))
	reqProxy.Host = "localhost:8080"
	reqProxy.Header.Set("Content-Type", "application/json")
	recProxy := httptest.NewRecorder()
	router.ServeHTTP(recProxy, reqProxy)
	if recProxy.Code != http.StatusForbidden {
		t.Fatalf("promote socket-proxy = %d, want 403", recProxy.Code)
	}

	// Blocked while Safe Mode is ON.
	reqSafe := httptest.NewRequest(http.MethodPost, "/api/core/system/caddy/promote", bytes.NewBufferString(`{"confirm":true}`))
	reqSafe.Host = "localhost:8080"
	reqSafe.Header.Set("Content-Type", "application/json")
	recSafe := httptest.NewRecorder()
	router.ServeHTTP(recSafe, reqSafe)
	if recSafe.Code != http.StatusForbidden {
		t.Fatalf("promote caddy with Safe Mode on = %d, want 403", recSafe.Code)
	}

	// Deploy Stack and Import are also blocked while Safe Mode is ON.
	reqDeploy := httptest.NewRequest(http.MethodPost, "/api/apps", bytes.NewBufferString(`{"app_name":"demo","compose":"services:\n  web:\n    image: nginx:alpine\n","domain":"demo","port":8080}`))
	reqDeploy.Host = "localhost:8080"
	reqDeploy.Header.Set("Content-Type", "application/json")
	recDeploy := httptest.NewRecorder()
	router.ServeHTTP(recDeploy, reqDeploy)
	if recDeploy.Code != http.StatusForbidden {
		t.Fatalf("deploy stack with Safe Mode on = %d, want 403", recDeploy.Code)
	}

	// With Safe Mode OFF, requires confirm=true then promotes caddy -> Marketplace.
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	reqNoConfirm := httptest.NewRequest(http.MethodPost, "/api/core/system/caddy/promote", bytes.NewBufferString(`{"confirm":false}`))
	reqNoConfirm.Host = "localhost:8080"
	reqNoConfirm.Header.Set("Content-Type", "application/json")
	recNoConfirm := httptest.NewRecorder()
	router.ServeHTTP(recNoConfirm, reqNoConfirm)
	if recNoConfirm.Code != http.StatusUnprocessableEntity {
		t.Fatalf("promote without confirm = %d, want 422", recNoConfirm.Code)
	}

	router.containerList = &fakeContainerLister{
		containers: []docker.Container{
			{ID: "caddy1", Name: "/homestead-caddy", Status: "exited"},
		},
	}
	reqOK := httptest.NewRequest(http.MethodPost, "/api/core/system/caddy/promote", bytes.NewBufferString(`{"confirm":true}`))
	reqOK.Host = "localhost:8080"
	reqOK.Header.Set("Content-Type", "application/json")
	recOK := httptest.NewRecorder()
	router.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("promote caddy = %d: %s", recOK.Code, recOK.Body.String())
	}
	app, ok := router.state.Snapshot().Apps["caddy"]
	if !ok || app.Source != "marketplace" || app.Origin != "system" || app.ComposeProject != "core" {
		t.Fatalf("unexpected promoted caddy record: %+v", app)
	}
	if app.Status != "stopped" {
		t.Fatalf("expected unverified caddy status=stopped, got %q", app.Status)
	}
}

func TestEnableSafeModeRollsBackCaddyWhenSSOFails(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	safeOff := false
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	builtin := system.ProxyModeBuiltin
	none := system.AuthProviderNone
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{ProxyMode: &builtin, AuthProvider: &none}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeCoreProxyManager{enableSSOErr: errors.New("rauthy failed")}
	router.ConfigureCore(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/core/safe-mode/enable", bytes.NewBufferString(`{}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on SSO failure, got %d: %s", rec.Code, rec.Body.String())
	}
	if fake.enabled != 1 || fake.disabled != 1 {
		t.Fatalf("expected Caddy enabled then rolled back, got enabled=%d disabled=%d", fake.enabled, fake.disabled)
	}
	if router.state.Snapshot().Settings.SafeMode {
		t.Fatal("expected SafeMode to remain false after rollback")
	}
}

func TestPromoteSystemAppFailsOnEnvReadErrorAndReadsLiveStatus(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	safeOff := false
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	rauthyDir := filepath.Join(router.cfg.DataDir, "core", "rauthy")
	if err := os.MkdirAll(filepath.Join(rauthyDir, ".env"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rauthyDir, "docker-compose.yml"), []byte("services:\n  rauthy:\n    image: ghcr.io/sebadob/rauthy:0.38.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/core/system/rauthy/promote", bytes.NewBufferString(`{"confirm":true}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when .env read fails, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(router.cfg.DataDir, "apps", "rauthy")); !os.IsNotExist(err) {
		t.Fatalf("expected partial promotion dir cleaned up, stat err=%v", err)
	}
	if _, exists := router.state.Snapshot().Apps["rauthy"]; exists {
		t.Fatal("expected rauthy not recorded after .env copy failure")
	}
}
