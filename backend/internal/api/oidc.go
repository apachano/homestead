package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"homestead/internal/core"
	"homestead/internal/system"
)

const (
	oidcCookieName = "homestead_oidc"
	oidcCookieTTL  = 5 * time.Minute
	oidcScopes     = "openid profile email groups"
)

// oidcRuntimeConfig holds resolved public/internal OIDC endpoints and authorization rules.
type oidcRuntimeConfig struct {
	issuerURL     string
	authorizeURL  string
	tokenURL      string
	userinfoURL   string
	clientID      string
	clientSecret  string
	managerGroups []string
	managerRoles  []string
}

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

type oidcTokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	Error       string `json:"error"`
}

type oidcUserinfo struct {
	Sub               string   `json:"sub"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Groups            []string `json:"groups"`
	Roles             []string `json:"roles"`
}

// isBlockedOIDCHost reports whether host resolves to loopback, link-local, or unspecified addresses.
func isBlockedOIDCHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
	}
	return false
}

// isAllowedOIDCScheme reports whether scheme is permitted for an external OIDC request.
func isAllowedOIDCScheme(scheme string, allowInsecure bool) bool {
	return scheme == "https" || (scheme == "http" && allowInsecure)
}

// validateExternalOIDCEndpoint verifies scheme, host, SSRF guard, and same-origin match against issuer.
func validateExternalOIDCEndpoint(rawURL string, issuer *url.URL, allowInsecure bool) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid OIDC endpoint URL")
	}
	if !isAllowedOIDCScheme(parsed.Scheme, allowInsecure) {
		return fmt.Errorf("OIDC endpoint must use https://")
	}
	if !strings.EqualFold(parsed.Scheme, issuer.Scheme) || !strings.EqualFold(parsed.Host, issuer.Host) {
		return fmt.Errorf("OIDC endpoint origin must match issuer_url")
	}
	if isBlockedOIDCHost(parsed.Hostname()) && !allowInsecure {
		return fmt.Errorf("OIDC endpoint host is blocked")
	}
	return nil
}

// oidcHTTPClient returns an HTTP client that trusts system CAs plus Caddy's local root CA when present.
func (router *Router) oidcHTTPClient(allowInsecure bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if router.coreManager != nil {
		if caPEM, err := router.coreManager.ReadRootCA(); err == nil && len(caPEM) > 0 {
			pool, poolErr := x509.SystemCertPool()
			if poolErr != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM(caPEM)
			transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		}
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many OIDC redirects")
			}
			if !isAllowedOIDCScheme(req.URL.Scheme, allowInsecure) {
				return fmt.Errorf("blocked insecure OIDC redirect")
			}
			if isBlockedOIDCHost(req.URL.Hostname()) && !allowInsecure {
				return fmt.Errorf("blocked OIDC redirect to internal host")
			}
			return nil
		},
	}
}

// resolveOIDCConfig resolves standard OIDC settings from either the bundled Rauthy manifest
// or the user-configured external SSO provider.
func (router *Router) resolveOIDCConfig(ctx context.Context) (oidcRuntimeConfig, error) {
	coreSettings := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
	switch coreSettings.AuthProvider {
	case system.AuthProviderRauthy:
		manifest, err := core.LoadCoreManifest(system.AuthProviderRauthy)
		if err != nil || manifest.Provides.SSO == nil {
			return oidcRuntimeConfig{}, fmt.Errorf("Rauthy SSO manifest is unavailable")
		}
		sso := manifest.Provides.SSO
		ssoHost := system.ApplyLocalSuffix(system.AuthProviderRauthy, router.cfg.LocalSuffix)
		issuer := "https://" + ssoHost + ".local/auth/v1"
		internalBase := strings.TrimRight(strings.TrimSpace(sso.InternalBaseURL), "/")
		if internalBase == "" {
			internalBase = issuer
		}
		secretPath := filepath.Join(core.SSODir(router.cfg.DataDir, system.AuthProviderRauthy), "secrets", "oidc_client_secret")
		secretBytes, err := os.ReadFile(secretPath)
		if err != nil {
			return oidcRuntimeConfig{}, fmt.Errorf("read OIDC client secret: %w", err)
		}
		groups := sso.ManagerGroups
		if len(groups) == 0 {
			groups = []string{system.DefaultManagerGroup, "admins"}
		}
		roles := sso.ManagerRoles
		if len(roles) == 0 {
			roles = []string{"rauthy_admin"}
		}
		return oidcRuntimeConfig{
			issuerURL:     issuer,
			authorizeURL:  issuer + "/oidc/authorize",
			tokenURL:      internalBase + "/oidc/token",
			userinfoURL:   internalBase + "/oidc/userinfo",
			clientID:      sso.ClientID,
			clientSecret:  strings.TrimSpace(string(secretBytes)),
			managerGroups: groups,
			managerRoles:  roles,
		}, nil

	case system.AuthProviderExternal:
		ext := coreSettings.ExternalSSO
		if ext == nil || strings.TrimSpace(ext.IssuerURL) == "" || strings.TrimSpace(ext.ClientID) == "" {
			return oidcRuntimeConfig{}, fmt.Errorf("external OIDC issuer_url and client_id are not configured")
		}
		issuer := strings.TrimRight(strings.TrimSpace(ext.IssuerURL), "/")
		parsedIssuer, parseErr := url.Parse(issuer)
		if parseErr != nil || parsedIssuer.Host == "" {
			return oidcRuntimeConfig{}, fmt.Errorf("external OIDC issuer_url is invalid")
		}
		if !isAllowedOIDCScheme(parsedIssuer.Scheme, ext.AllowInsecure) {
			return oidcRuntimeConfig{}, fmt.Errorf("external OIDC issuer_url must use https:// unless allow_insecure is enabled")
		}
		if isBlockedOIDCHost(parsedIssuer.Hostname()) && !ext.AllowInsecure {
			return oidcRuntimeConfig{}, fmt.Errorf("external OIDC issuer_url cannot target loopback or link-local addresses")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
		if err != nil {
			return oidcRuntimeConfig{}, err
		}
		resp, err := router.oidcHTTPClient(ext.AllowInsecure).Do(req)
		if err != nil {
			return oidcRuntimeConfig{}, fmt.Errorf("fetch OIDC discovery: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return oidcRuntimeConfig{}, fmt.Errorf("OIDC discovery returned status %d", resp.StatusCode)
		}
		var disc oidcDiscovery
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&disc); err != nil {
			return oidcRuntimeConfig{}, fmt.Errorf("decode OIDC discovery: %w", err)
		}
		if disc.AuthorizationEndpoint == "" || disc.TokenEndpoint == "" || disc.UserinfoEndpoint == "" {
			return oidcRuntimeConfig{}, fmt.Errorf("OIDC discovery document is missing required endpoints")
		}
		for _, ep := range []string{disc.AuthorizationEndpoint, disc.TokenEndpoint, disc.UserinfoEndpoint} {
			if err := validateExternalOIDCEndpoint(ep, parsedIssuer, ext.AllowInsecure); err != nil {
				return oidcRuntimeConfig{}, err
			}
		}
		group := strings.TrimSpace(ext.ManagerGroup)
		if group == "" {
			group = system.DefaultManagerGroup
		}
		return oidcRuntimeConfig{
			issuerURL:     issuer,
			authorizeURL:  disc.AuthorizationEndpoint,
			tokenURL:      disc.TokenEndpoint,
			userinfoURL:   disc.UserinfoEndpoint,
			clientID:      strings.TrimSpace(ext.ClientID),
			clientSecret:  strings.TrimSpace(ext.ClientSecret),
			managerGroups: []string{group},
		}, nil

	default:
		return oidcRuntimeConfig{}, fmt.Errorf("SSO provider is disabled")
	}
}

func (router *Router) oidcCallbackURL(r *http.Request) string {
	scheme := "http"
	if router.isHTTPSRequest(r) {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		serverName := router.state.Snapshot().ServerName
		if serverName == "" {
			serverName = system.DefaultServerName
		}
		host = system.ApplyLocalSuffix(serverName, router.cfg.LocalSuffix) + ".local"
	}
	return scheme + "://" + host + "/api/auth/oidc/callback"
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// setOIDCCookie writes or clears the short-lived OIDC PKCE state cookie with HttpOnly, SameSite=Lax,
// and Secure when the request uses HTTPS (matching auth.go's session cookie policy).
func (router *Router) setOIDCCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	cookie := &http.Cookie{
		Name:     oidcCookieName,
		Value:    value,
		Path:     "/api/auth/oidc",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if router.isHTTPSRequest(r) {
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
}

// handleAuthOIDCLogin initiates standard OIDC Authorization Code + PKCE (S256) sign-in.
// No cookies are shared between the identity provider (e.g. rauthy.local) and Homestead.
func (router *Router) handleAuthOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	cfg, err := router.resolveOIDCConfig(r.Context())
	if err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	stateVal, err := randomURLToken(24)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	verifier, err := randomURLToken(32)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	nonce, err := randomURLToken(24)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	callbackURL := router.oidcCallbackURL(r)

	cookieVal := stateVal + "|" + verifier + "|" + nonce + "|" + base64.RawURLEncoding.EncodeToString([]byte(callbackURL))
	router.setOIDCCookie(w, r, cookieVal, int(oidcCookieTTL.Seconds()))

	authURL, err := url.Parse(cfg.authorizeURL)
	if err != nil {
		writeServiceError(w, http.StatusBadGateway, "invalid OIDC authorize URL")
		return
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.clientID)
	q.Set("redirect_uri", callbackURL)
	q.Set("scope", oidcScopes)
	q.Set("state", stateVal)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	http.Redirect(w, r, authURL.String(), http.StatusFound)
}

// handleAuthOIDCCallback validates state, exchanges the authorization code with PKCE verifier,
// checks manager role/group membership via userinfo, and mints a Homestead session cookie.
func (router *Router) handleAuthOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	creator, ok := router.auth.(ssoSessionCreator)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "SSO session creation is not supported")
		return
	}
	if !router.checkRateLimit(w, r, router.loginLimiter) {
		return
	}
	// Always clear the short-lived PKCE cookie immediately.
	router.setOIDCCookie(w, r, "", -1)

	gotState := strings.TrimSpace(r.URL.Query().Get("state"))
	c, err := r.Cookie(oidcCookieName)
	if err != nil {
		writeServiceError(w, http.StatusBadRequest, "missing OIDC session state cookie; please try signing in again")
		return
	}
	parts := strings.SplitN(c.Value, "|", 4)
	if len(parts) != 4 || gotState == "" || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(gotState)) != 1 {
		writeServiceError(w, http.StatusUnauthorized, "invalid OIDC state parameter")
		return
	}
	if providerErr := strings.TrimSpace(r.URL.Query().Get("error")); providerErr != "" {
		writeServiceError(w, http.StatusUnauthorized, "SSO sign-in was denied or canceled")
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeServiceError(w, http.StatusBadRequest, "missing OIDC authorization code")
		return
	}
	verifier := parts[1]
	expectedNonce := parts[2]
	callbackBytes, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		writeServiceError(w, http.StatusBadRequest, "invalid OIDC callback state")
		return
	}
	callbackURL := string(callbackBytes)

	cfg, err := router.resolveOIDCConfig(r.Context())
	if err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	coreSettings := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
	allowInsecure := coreSettings.AuthProvider == system.AuthProviderExternal && coreSettings.ExternalSSO != nil && coreSettings.ExternalSSO.AllowInsecure

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", callbackURL)
	form.Set("client_id", cfg.clientID)
	form.Set("code_verifier", verifier)
	if cfg.clientSecret != "" {
		form.Set("client_secret", cfg.clientSecret)
	}
	tokenReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, cfg.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		writeInternalError(w, err)
		return
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResp, err := router.oidcHTTPClient(allowInsecure).Do(tokenReq)
	if err != nil {
		slog.Warn("OIDC token exchange failed", "error", err)
		writeServiceError(w, http.StatusBadGateway, "could not exchange authorization code with SSO provider")
		return
	}
	defer func() { _ = tokenResp.Body.Close() }()
	var tok oidcTokenResponse
	if err := json.NewDecoder(io.LimitReader(tokenResp.Body, 64<<10)).Decode(&tok); err != nil {
		writeServiceError(w, http.StatusBadGateway, "invalid token response from SSO provider")
		return
	}
	if tokenResp.StatusCode < 200 || tokenResp.StatusCode >= 300 || tok.AccessToken == "" {
		writeServiceError(w, http.StatusUnauthorized, "SSO token exchange was rejected")
		return
	}
	// Validate ID token nonce/issuer/audience/expiration when returned (userinfo fetched over the
	// validated TLS channel remains authoritative for identity and group claims).
	if tok.IDToken != "" {
		if err := validateIDTokenClaims(tok.IDToken, cfg.issuerURL, cfg.clientID, expectedNonce); err != nil {
			writeServiceError(w, http.StatusUnauthorized, err.Error())
			return
		}
	}

	userReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.userinfoURL, nil)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	userReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	userResp, err := router.oidcHTTPClient(allowInsecure).Do(userReq)
	if err != nil {
		slog.Warn("OIDC userinfo request failed", "error", err)
		writeServiceError(w, http.StatusBadGateway, "could not fetch user identity from SSO provider")
		return
	}
	defer func() { _ = userResp.Body.Close() }()
	if userResp.StatusCode != http.StatusOK {
		writeServiceError(w, http.StatusUnauthorized, "SSO provider rejected identity lookup")
		return
	}
	var info oidcUserinfo
	if err := json.NewDecoder(io.LimitReader(userResp.Body, 64<<10)).Decode(&info); err != nil {
		writeServiceError(w, http.StatusBadGateway, "invalid userinfo response from SSO provider")
		return
	}
	if !hasAnyClaim(info.Roles, cfg.managerRoles) && !hasAnyClaim(info.Groups, cfg.managerGroups) {
		writeServiceError(w, http.StatusForbidden, "user does not have Homestead Manager access")
		return
	}
	identity := strings.TrimSpace(info.PreferredUsername)
	if identity == "" {
		identity = strings.TrimSpace(info.Email)
	}
	if identity == "" {
		identity = strings.TrimSpace(info.Sub)
	}
	token, _, err := creator.CreateSSOSession(identity, router.clientIPForRequest(r), r.UserAgent())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	router.setSessionCookie(w, r, token)
	http.Redirect(w, r, "/", http.StatusFound)
}

// validateIDTokenClaims checks issuer, audience, expiry, and nonce on a JWT id_token payload
// returned directly from the validated token_endpoint.
func validateIDTokenClaims(rawJWT, expectedIssuer, expectedAudience, expectedNonce string) error {
	segments := strings.Split(rawJWT, ".")
	if len(segments) != 3 {
		return fmt.Errorf("invalid OIDC id_token format")
	}
	payload, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		return fmt.Errorf("invalid OIDC id_token encoding")
	}
	var claims struct {
		Iss   string `json:"iss"`
		Aud   any    `json:"aud"`
		Exp   int64  `json:"exp"`
		Nonce string `json:"nonce"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return fmt.Errorf("invalid OIDC id_token payload")
	}
	if strings.TrimRight(claims.Iss, "/") != strings.TrimRight(expectedIssuer, "/") {
		return fmt.Errorf("OIDC id_token issuer mismatch")
	}
	audMatch := false
	switch aud := claims.Aud.(type) {
	case string:
		audMatch = aud == expectedAudience
	case []any:
		for _, item := range aud {
			if s, ok := item.(string); ok && s == expectedAudience {
				audMatch = true
				break
			}
		}
	}
	if !audMatch {
		return fmt.Errorf("OIDC id_token audience mismatch")
	}
	if claims.Exp <= time.Now().Unix() {
		return fmt.Errorf("OIDC id_token has expired")
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return fmt.Errorf("OIDC id_token nonce mismatch")
	}
	return nil
}

func hasAnyClaim(actual, allowed []string) bool {
	for _, want := range allowed {
		normWant := strings.ToLower(strings.TrimSpace(want))
		if normWant == "" {
			continue
		}
		for _, got := range actual {
			if strings.ToLower(strings.TrimSpace(got)) == normWant {
				return true
			}
		}
	}
	return false
}
