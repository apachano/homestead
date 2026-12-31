package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"homestead/internal/auth"
	"homestead/internal/docker"
	"homestead/internal/system"
)

type stubContainerListAndDelete struct {
	containers []docker.Container
	listErr    error
	deleted    int
}

func (s *stubContainerListAndDelete) List(context.Context) ([]docker.Container, error) {
	return s.containers, s.listErr
}

func (s *stubContainerListAndDelete) Delete(context.Context, string) (docker.DeleteResult, error) {
	s.deleted++
	return docker.DeleteResult{}, nil
}

func TestAuthEndpointsMiddlewareCookiesAndRateLimit(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	router.lanAccess = newFakeLANAccess(t)
	authStore, err := auth.NewStore(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureAuth(authStore)
	router.loginLimiter = auth.NewLimiter(3, time.Minute)
	router.caLimiter = auth.NewLimiter(2, time.Minute)

	doReq := func(method, path, body string, cookie *http.Cookie, extraHeaders map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		var buf *bytes.Buffer
		if body != "" {
			buf = bytes.NewBufferString(body)
		} else {
			buf = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, buf)
		req.Host = "homestead.local"
		req.RemoteAddr = "127.0.0.1:41000"
		if method != http.MethodGet && method != http.MethodHead {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Protected API route returns 401 before authentication.
	if rec := doReq(http.MethodGet, "/api/apps", "", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/apps = %d, want 401", rec.Code)
	}
	// Public routes remain accessible without a session.
	if rec := doReq(http.MethodGet, "/api/health", "", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health = %d, want 200", rec.Code)
	}
	statusRec := doReq(http.MethodGet, "/api/auth/status", "", nil, nil)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/status = %d", statusRec.Code)
	}
	var status authStatusResponse
	if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Initialized || status.Authenticated || !status.RequireAuth {
		t.Fatalf("unexpected initial auth status: %+v", status)
	}

	// Setup over trusted loopback HTTPS sets HttpOnly, SameSite=Lax, Secure cookie.
	setupRec := doReq(http.MethodPost, "/api/auth/setup", `{"password":"super-secret-password"}`, nil, map[string]string{
		"X-Real-IP":         "192.168.1.25",
		"X-Forwarded-Proto": "https",
	})
	if setupRec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/setup = %d: %s", setupRec.Code, setupRec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range setupRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected session cookie attributes: %+v", sessionCookie)
	}

	// Repeat setup returns 409.
	if rec := doReq(http.MethodPost, "/api/auth/setup", `{"password":"another-secret-password"}`, nil, nil); rec.Code != http.StatusConflict {
		t.Fatalf("repeat setup = %d, want 409", rec.Code)
	}

	// Authenticated request succeeds on protected route.
	if rec := doReq(http.MethodGet, "/api/apps", "", sessionCookie, nil); rec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /api/apps = %d: %s", rec.Code, rec.Body.String())
	}

	// Sessions listing & revoke-all keep current session.
	sessionsRec := doReq(http.MethodGet, "/api/auth/sessions", "", sessionCookie, nil)
	if sessionsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/sessions = %d", sessionsRec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/auth/sessions/revoke-all", "", sessionCookie, nil); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/sessions/revoke-all = %d", rec.Code)
	}

	// Login rate limit returns 429 with Retry-After after 3 attempts.
	for i := range 3 {
		rec := doReq(http.MethodPost, "/api/auth/login", `{"password":"wrong-password"}`, nil, map[string]string{
			"X-Real-IP": "192.168.1.99",
		})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("login attempt %d = %d, want 401", i+1, rec.Code)
		}
	}
	throttled := doReq(http.MethodPost, "/api/auth/login", `{"password":"wrong-password"}`, nil, map[string]string{
		"X-Real-IP": "192.168.1.99",
	})
	if throttled.Code != http.StatusTooManyRequests || throttled.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 + Retry-After on login, got %d (%q)", throttled.Code, throttled.Header().Get("Retry-After"))
	}

	// Public CA endpoint is rate-limited.
	router.ConfigureCore(&fakeCoreProxyManager{caBytes: []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")})
	for range 2 {
		if rec := doReq(http.MethodGet, "/api/core/ca.crt", "", nil, map[string]string{"X-Real-IP": "192.168.1.88"}); rec.Code != http.StatusOK {
			t.Fatalf("GET /api/core/ca.crt = %d, want 200", rec.Code)
		}
	}
	if rec := doReq(http.MethodGet, "/api/core/ca.crt", "", nil, map[string]string{"X-Real-IP": "192.168.1.88"}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on CA rate limit, got %d", rec.Code)
	}

	// Logout clears session server-side.
	if rec := doReq(http.MethodPost, "/api/auth/logout", "", sessionCookie, nil); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/logout = %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/apps", "", sessionCookie, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}
}

func TestSSOLoginRequiresLoopbackAndManagerRole(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	router.lanAccess = newFakeLANAccess(t)
	authStore, err := auth.NewStore(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureAuth(authStore)
	enabled := true
	sso := true
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{Enabled: &enabled, SSOEnabled: &sso}); err != nil {
		t.Fatal(err)
	}

	// Non-loopback peer spoofing Remote-User is rejected with 403.
	spoof := httptest.NewRequest(http.MethodGet, "/api/auth/sso/login", nil)
	spoof.Host = "homestead.local"
	spoof.RemoteAddr = "192.168.1.50:40000"
	spoof.Header.Set("Remote-User", "alice")
	spoof.Header.Set("Remote-Groups", "homestead-managers")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, spoof)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("spoofed non-loopback SSO = %d, want 403", rec.Code)
	}

	// Loopback peer without homestead-managers group is rejected with 403.
	wrongGroup := httptest.NewRequest(http.MethodGet, "/api/auth/sso/login", nil)
	wrongGroup.Host = "homestead.local"
	wrongGroup.RemoteAddr = "127.0.0.1:40000"
	wrongGroup.Header.Set("X-Real-IP", "192.168.1.25")
	wrongGroup.Header.Set("Remote-User", "bob")
	wrongGroup.Header.Set("Remote-Groups", "family")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, wrongGroup)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("SSO without manager role = %d, want 403", rec.Code)
	}

	// Valid loopback SSO user in homestead-managers receives session cookie and 302 /.
	valid := httptest.NewRequest(http.MethodGet, "/api/auth/sso/login", nil)
	valid.Host = "homestead.local"
	valid.RemoteAddr = "127.0.0.1:40000"
	valid.Header.Set("X-Real-IP", "192.168.1.25")
	valid.Header.Set("X-Forwarded-Proto", "https")
	valid.Header.Set("Remote-User", "alice")
	valid.Header.Set("Remote-Groups", "family, homestead-managers")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, valid)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("valid SSO login = %d loc=%q, want 302 /", rec.Code, rec.Header().Get("Location"))
	}
	var ssoCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			ssoCookie = c
		}
	}
	if ssoCookie == nil || !ssoCookie.Secure || !ssoCookie.HttpOnly {
		t.Fatalf("unexpected SSO session cookie: %+v", ssoCookie)
	}

	// Bootstrapped Rauthy admin@localhost (role rauthy_admin, no group) also signs in cleanly.
	adminReq := httptest.NewRequest(http.MethodGet, "/api/auth/sso/login", nil)
	adminReq.Host = "homestead.local"
	adminReq.RemoteAddr = "127.0.0.1:40001"
	adminReq.Header.Set("X-Real-IP", "192.168.1.25")
	adminReq.Header.Set("X-Forwarded-Proto", "https")
	adminReq.Header.Set("Remote-User", "admin@localhost")
	adminReq.Header.Set("Remote-Roles", "rauthy_admin")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, adminReq)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("rauthy_admin SSO login = %d loc=%q, want 302 /", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRecoveryCodeSetupLoginAndRegenerate(t *testing.T) {
	router, _ := newSettingsTestRouter(t, false)
	authStore, err := auth.NewStore(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureAuth(authStore)

	doJSON := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "localhost:8080"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Safe Mode ON setup returns a one-time formatted recovery code.
	rec := doJSON(http.MethodPost, "/api/auth/setup", `{"safe_mode":true,"email":"admin@localhost","password":"super-secret-password"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/setup = %d: %s", rec.Code, rec.Body.String())
	}
	var setupResp authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &setupResp); err != nil {
		t.Fatal(err)
	}
	if len(setupResp.RecoveryCode) != 19 {
		t.Fatalf("expected XXXX-XXXX-XXXX-XXXX recovery code, got %q", setupResp.RecoveryCode)
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}

	// Recovery code works without dashes and in lowercase (reusable until rotated).
	normalized := strings.ToLower(strings.ReplaceAll(setupResp.RecoveryCode, "-", ""))
	if loginRec := doJSON(http.MethodPost, "/api/auth/login", `{"recovery_code":"`+normalized+`"}`, nil); loginRec.Code != http.StatusOK {
		t.Fatalf("recovery code login = %d: %s", loginRec.Code, loginRec.Body.String())
	}

	// Rotating returns a new code and invalidates the previous one.
	regenRec := doJSON(http.MethodPost, "/api/auth/recovery/regenerate", `{}`, sessionCookie)
	if regenRec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/recovery/regenerate = %d: %s", regenRec.Code, regenRec.Body.String())
	}
	var regenResp recoveryCodeResponse
	if err := json.Unmarshal(regenRec.Body.Bytes(), &regenResp); err != nil {
		t.Fatal(err)
	}
	if regenResp.RecoveryCode == "" || regenResp.RecoveryCode == setupResp.RecoveryCode {
		t.Fatalf("expected distinct regenerated recovery code, got %q", regenResp.RecoveryCode)
	}
	if oldRec := doJSON(http.MethodPost, "/api/auth/login", `{"recovery_code":"`+setupResp.RecoveryCode+`"}`, nil); oldRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old recovery code rejected with 401, got %d", oldRec.Code)
	}
	if newRec := doJSON(http.MethodPost, "/api/auth/login", `{"recovery_code":"`+regenResp.RecoveryCode+`"}`, nil); newRec.Code != http.StatusOK {
		t.Fatalf("expected new recovery code accepted, got %d: %s", newRec.Code, newRec.Body.String())
	}
}

func TestSafeModeDeleteContainerFailsClosed(t *testing.T) {
	router, _ := newSettingsTestRouter(t, true)
	router.lanAccess = newFakeLANAccess(t)
	stub := &stubContainerListAndDelete{
		listErr: errors.New("docker api down"),
	}
	router.containerList = stub
	router.containerDeleter = stub

	req := httptest.NewRequest(http.MethodDelete, "/api/containers/abc123", nil)
	req.Host = "homestead.local"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code == http.StatusAccepted || stub.deleted != 0 {
		t.Fatalf("Safe Mode should fail closed when inventory lookup fails: code=%d deleted=%d", rec.Code, stub.deleted)
	}

	// Safe Mode blocks deleting homestead-caddy when lookup succeeds.
	stub.listErr = nil
	stub.containers = []docker.Container{{ID: "abc123def", Name: "homestead-caddy"}}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || stub.deleted != 0 {
		t.Fatalf("expected 403 protecting homestead-caddy: code=%d deleted=%d", rec.Code, stub.deleted)
	}
}
