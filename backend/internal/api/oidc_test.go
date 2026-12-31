package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"homestead/internal/auth"
	"homestead/internal/system"
)

func TestExternalOIDCPKCEFlowAndAuthorization(t *testing.T) {
	var seenChallenge string
	var seenVerifier string
	var userRoles []string
	var userGroups []string

	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 idp.URL,
				"authorization_endpoint": idp.URL + "/authorize",
				"token_endpoint":         idp.URL + "/token",
				"userinfo_endpoint":      idp.URL + "/userinfo",
			})
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			seenVerifier = r.FormValue("code_verifier")
			sum := sha256.Sum256([]byte(seenVerifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != seenChallenge {
				http.Error(w, "pkce mismatch", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-123"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer tok-123" {
				http.Error(w, "bad token", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"sub":                "u-1",
				"preferred_username": "alice",
				"roles":              userRoles,
				"groups":             userGroups,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	router, _ := newSettingsTestRouter(t, false)
	authStore, err := auth.NewStore(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureAuth(authStore)
	external := system.AuthProviderExternal
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		AuthProvider: &external,
		ExternalSSO: &system.ExternalSSOConfig{
			IssuerURL:     idp.URL,
			ClientID:      "homestead",
			ClientSecret:  "secret-abc",
			AllowInsecure: true,
			ManagerGroup:  "homestead-managers",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Step 1: Login redirects to IdP authorize endpoint with S256 PKCE challenge.
	loginReq := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login", nil)
	loginReq.Host = "homestead.local"
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("GET /api/auth/oidc/login = %d: %s", loginRec.Code, loginRec.Body.String())
	}
	loc, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	seenChallenge = loc.Query().Get("code_challenge")
	stateParam := loc.Query().Get("state")
	if seenChallenge == "" || loc.Query().Get("code_challenge_method") != "S256" || stateParam == "" {
		t.Fatalf("missing PKCE/state params in redirect: %s", loc.String())
	}
	var oidcCookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == oidcCookieName {
			oidcCookie = c
		}
	}
	if oidcCookie == nil {
		t.Fatal("expected homestead_oidc cookie")
	}

	// Step 2: Callback without matching group (including broad "admins") is rejected with 403.
	userGroups = []string{"guests", "admins"}
	deniedReq := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=abc&state="+stateParam, nil)
	deniedReq.Host = "homestead.local"
	deniedReq.AddCookie(oidcCookie)
	deniedRec := httptest.NewRecorder()
	router.ServeHTTP(deniedRec, deniedReq)
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized user, got %d: %s", deniedRec.Code, deniedRec.Body.String())
	}

	// Step 3: Callback with matching group mints homestead_session and redirects to /.
	userGroups = []string{"homestead-managers"}
	okReq := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=abc&state="+stateParam, nil)
	okReq.Host = "homestead.local"
	okReq.AddCookie(oidcCookie)
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusFound || okRec.Header().Get("Location") != "/" {
		t.Fatalf("expected 302 /, got %d loc=%q: %s", okRec.Code, okRec.Header().Get("Location"), okRec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range okRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", sessionCookie)
	}
}
