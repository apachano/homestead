package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"homestead/internal/auth"
)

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
