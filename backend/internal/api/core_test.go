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
	"homestead/internal/system"
)

type fakeCoreProxyManager struct {
	enableErr  error
	disableErr error
	caBytes    []byte
	caErr      error
	enabled    int
	disabled   int
}

func (f *fakeCoreProxyManager) Enable(context.Context) error {
	f.enabled++
	return f.enableErr
}

func (f *fakeCoreProxyManager) Disable(context.Context) error {
	f.disabled++
	return f.disableErr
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

	// Decouple with empty body defaults reason to "manual".
	decoupleReq := httptest.NewRequest(http.MethodPost, "/api/core/decouple", nil)
	decoupleReq.Host = "localhost:8080"
	decoupleReq.Header.Set("Content-Type", "application/json")
	decoupleRec := httptest.NewRecorder()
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
