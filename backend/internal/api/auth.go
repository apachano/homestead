package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"homestead/internal/auth"
	"homestead/internal/core"
	"homestead/internal/system"
)

// AuthStore is the narrow persistence contract required by the Manager auth endpoints.
type AuthStore interface {
	Initialized() bool
	Setup(password, clientIP, userAgent string) (string, auth.SessionInfo, error)
	Login(password, clientIP, userAgent string) (string, auth.SessionInfo, error)
	ValidateSession(rawToken string) (auth.SessionInfo, error)
	Logout(rawToken string) error
	ChangePassword(currentPassword, newPassword, keepSessionID string) error
	ListSessions(currentSessionID string) []auth.SessionInfo
	RevokeSession(sessionID string) error
	RevokeAllSessions(keepSessionID string) error
}

// ssoSessionCreator is implemented by auth.Store to mint sessions for verified upstream SSO identities.
type ssoSessionCreator interface {
	CreateSSOSession(username, clientIP, userAgent string) (string, auth.SessionInfo, error)
}

// ConfigureAuth attaches the local admin auth store and enables session enforcement.
func (router *Router) ConfigureAuth(store AuthStore) {
	router.auth = store
}

type authStatusResponse struct {
	Initialized   bool   `json:"initialized"`
	Authenticated bool   `json:"authenticated"`
	RequireAuth   bool   `json:"require_auth"`
	SessionID     string `json:"session_id,omitempty"`
	AuthProvider  string `json:"auth_provider,omitempty"`
}

type authPasswordRequest struct {
	Password     string `json:"password"`
	Username     string `json:"username,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	Email        string `json:"email,omitempty"`
	SafeMode     *bool  `json:"safe_mode,omitempty"`
	ProxyMode    string `json:"proxy_mode,omitempty"`
	AuthProvider string `json:"auth_provider,omitempty"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type authSessionResponse struct {
	Session auth.SessionInfo `json:"session"`
}

type authSessionsResponse struct {
	Sessions []auth.SessionInfo `json:"sessions"`
}

// isPublicAPIPath reports whether an /api/* route may be accessed without a session cookie.
func isPublicAPIPath(method, path string) bool {
	if path == "/api/health" && method == http.MethodGet {
		return true
	}
	if path == "/api/core/ca.crt" && method == http.MethodGet {
		return true
	}
	if path == "/api/auth/status" && method == http.MethodGet {
		return true
	}
	if (path == "/api/auth/setup" || path == "/api/auth/login" || path == "/api/auth/logout") && method == http.MethodPost {
		return true
	}
	if path == "/api/auth/sso/login" && method == http.MethodGet {
		return true
	}
	return false
}

// checkRateLimit checks limiter for the request's effective client IP and writes 429 if throttled.
func (router *Router) checkRateLimit(w http.ResponseWriter, r *http.Request, limiter *auth.Limiter) bool {
	if limiter == nil {
		return true
	}
	clientIP := router.clientIPForRequest(r)
	allowed, retryAfter := limiter.Allow(clientIP)
	if !allowed {
		seconds := int(retryAfter.Round(time.Second).Seconds())
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeServiceError(w, http.StatusTooManyRequests, "too many attempts; please try again shortly")
		return false
	}
	return true
}

// clientIPForRequest extracts the trusted client IP honoring X-Real-IP only from loopback when proxy headers are trusted.
func (router *Router) clientIPForRequest(r *http.Request) string {
	trust := router.state.Snapshot().Settings.CoreProxy.TrustsLoopbackProxy()
	addr := effectiveRemoteAddr(r.RemoteAddr, r.Header, trust)
	if ip := requestIP(addr); ip.IsValid() {
		return ip.String()
	}
	return addr
}

// isHTTPSRequest reports whether the request arrived over TLS or via trusted loopback HTTPS proxy.
func (router *Router) isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if router.state.Snapshot().Settings.CoreProxy.TrustsLoopbackProxy() && requestIP(r.RemoteAddr).IsLoopback() {
		protos := r.Header.Values("X-Forwarded-Proto")
		return len(protos) == 1 && strings.EqualFold(strings.TrimSpace(protos[0]), "https")
	}
	return false
}

func (router *Router) readSessionCookie(r *http.Request) string {
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (router *Router) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	cookie := &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(auth.SessionAbsoluteTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	// Mark Secure whenever the request uses HTTPS (direct TLS or trusted loopback Caddy).
	// Plain HTTP LAN fallback (e.g. upgraded servers before enabling Caddy) must still accept the cookie.
	if router.isHTTPSRequest(r) {
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
}

func (router *Router) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	cookie := &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if router.isHTTPSRequest(r) {
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
}

// requireAuth blocks unauthenticated access to protected /api/* routes when auth is configured and required.
func (router *Router) requireAuth(w http.ResponseWriter, r *http.Request) bool {
	if router.auth == nil || !strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	if isPublicAPIPath(r.Method, r.URL.Path) {
		return true
	}
	if !router.state.Snapshot().Settings.Auth.RequireAuth {
		return true
	}
	token := router.readSessionCookie(r)
	if _, err := router.auth.ValidateSession(token); err != nil {
		writeServiceError(w, http.StatusUnauthorized, "authentication required")
		return false
	}
	return true
}

// handleAuthStatus reports whether local admin auth is initialized and whether the caller holds a valid session.
func (router *Router) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	snap := router.state.Snapshot()
	requireAuth := snap.Settings.Auth.RequireAuth
	provider := system.NormalizeCoreProxy(snap.Settings.CoreProxy).AuthProvider
	if router.auth == nil {
		writeJSON(w, http.StatusOK, authStatusResponse{
			Initialized:   false,
			Authenticated: true,
			RequireAuth:   false,
			AuthProvider:  provider,
		})
		return
	}
	resp := authStatusResponse{
		Initialized:  router.auth.Initialized(),
		RequireAuth:  requireAuth,
		AuthProvider: provider,
	}
	if info, err := router.auth.ValidateSession(router.readSessionCookie(r)); err == nil {
		resp.Authenticated = true
		resp.SessionID = info.ID
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAuthSetup creates the single local admin password once and starts an authenticated session.
func (router *Router) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	if !router.checkRateLimit(w, r, router.setupLimiter) {
		return
	}
	req, err := decodeJSON[authPasswordRequest](w, r)
	if err != nil {
		return
	}
	token, info, err := router.auth.Setup(req.Password, router.clientIPForRequest(r), r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrAlreadyInitialized):
			writeServiceError(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrWeakPassword):
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeInternalError(w, err)
		}
		return
	}
	if err := router.state.SetAuthInitialized(true); err != nil {
		writeInternalError(w, err)
		return
	}
	// Apply initial Safe Mode / provider choices if supplied by the first-run setup wizard.
	if req.SafeMode != nil {
		if !*req.SafeMode {
			prevCore := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
			safeOff := false
			_, _ = router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff})
			patch := system.CoreProxyPatch{}
			if req.ProxyMode == system.ProxyModeCaddy || req.ProxyMode == system.ProxyModeBuiltin || req.ProxyMode == system.ProxyModeExternal {
				pm := req.ProxyMode
				patch.ProxyMode = &pm
			}
			if req.AuthProvider == system.AuthProviderAuthelia || req.AuthProvider == system.AuthProviderExternal || req.AuthProvider == system.AuthProviderNone {
				ap := req.AuthProvider
				patch.AuthProvider = &ap
			}
			if patch.ProxyMode != nil || patch.AuthProvider != nil {
				if nextCore, updateErr := router.state.UpdateCoreProxy(patch); updateErr != nil {
					slog.Warn("could not persist setup core mode choices", "error", updateErr)
				} else if recErr := router.reconcileCoreModes(r.Context(), prevCore, nextCore, ""); recErr != nil {
					slog.Warn("could not reconcile core services after setup mode choices", "error", recErr)
				}
			}
		}
	}
	// When Authelia is active and the setup form provided a username, also seed the manager account.
	if usersMgr, ok := router.coreManager.(autheliaUserManager); ok && strings.TrimSpace(req.Username) != "" {
		if router.state.Snapshot().Settings.CoreProxy.AuthProvider == system.AuthProviderAuthelia {
			email := strings.TrimSpace(req.Email)
			if email == "" {
				email = strings.ToLower(strings.TrimSpace(req.Username)) + "@" + router.state.Snapshot().ServerName + ".local"
			}
			if _, putErr := usersMgr.PutAutheliaUser(core.UpsertAutheliaUserRequest{
				Username:    req.Username,
				DisplayName: req.DisplayName,
				Email:       email,
				Password:    req.Password,
				Groups:      []string{system.DefaultManagerGroup, "admins"},
			}); putErr != nil {
				slog.Warn("could not seed initial Authelia user during setup", "username", req.Username, "error", putErr)
			} else if ctrl, hasCtrl := router.coreManager.(autheliaController); hasCtrl && router.state.Snapshot().Settings.CoreProxy.AutheliaEnabled {
				if err := ctrl.EnableAuthelia(r.Context()); err != nil {
					slog.Warn("could not start Authelia after setup", "username", req.Username, "error", err)
				}
			}
		}
	}
	router.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, authSessionResponse{Session: info})
}

// handleAuthSSOLogin accepts a loopback-trusted forward_auth identity (Remote-User / Remote-Groups)
// from Authelia or an external SSO provider and mints a normal Homestead Manager session cookie.
func (router *Router) handleAuthSSOLogin(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	creator, ok := router.auth.(ssoSessionCreator)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "SSO session creation is not supported")
		return
	}
	coreSettings := router.state.Snapshot().Settings.CoreProxy
	if !coreSettings.TrustsLoopbackProxy() || !requestIP(r.RemoteAddr).IsLoopback() {
		writeServiceError(w, http.StatusForbidden, "SSO login requires a trusted loopback reverse proxy")
		return
	}
	if coreSettings.AuthProvider == system.AuthProviderNone {
		writeServiceError(w, http.StatusForbidden, "SSO provider is disabled")
		return
	}
	remoteUser := strings.TrimSpace(r.Header.Get("Remote-User"))
	if remoteUser == "" {
		writeServiceError(w, http.StatusUnauthorized, "missing verified SSO identity")
		return
	}
	requiredGroup := system.DefaultManagerGroup
	if coreSettings.AuthProvider == system.AuthProviderExternal && coreSettings.ExternalSSO != nil && strings.TrimSpace(coreSettings.ExternalSSO.ManagerGroup) != "" {
		requiredGroup = strings.TrimSpace(coreSettings.ExternalSSO.ManagerGroup)
	}
	if !hasSSOGroup(r.Header.Get("Remote-Groups"), requiredGroup) && !hasSSOGroup(r.Header.Get("Remote-Groups"), "admins") {
		writeServiceError(w, http.StatusForbidden, "user does not have Homestead Manager access")
		return
	}
	token, _, err := creator.CreateSSOSession(remoteUser, router.clientIPForRequest(r), r.UserAgent())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	router.setSessionCookie(w, r, token)
	http.Redirect(w, r, "/", http.StatusFound)
}

func hasSSOGroup(header, target string) bool {
	want := strings.ToLower(strings.TrimSpace(target))
	if want == "" {
		return false
	}
	for _, item := range strings.Split(header, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == want {
			return true
		}
	}
	return false
}

// handleAuthLogin verifies the local admin password and issues an opaque session cookie.
func (router *Router) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	if !router.checkRateLimit(w, r, router.loginLimiter) {
		return
	}
	req, err := decodeJSON[authPasswordRequest](w, r)
	if err != nil {
		return
	}
	token, info, err := router.auth.Login(req.Password, router.clientIPForRequest(r), r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotInitialized):
			writeServiceError(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeServiceError(w, http.StatusUnauthorized, err.Error())
		default:
			writeInternalError(w, err)
		}
		return
	}
	router.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, authSessionResponse{Session: info})
}

// handleAuthLogout removes the current session server-side and clears the session cookie.
func (router *Router) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if router.auth != nil {
		_ = router.auth.Logout(router.readSessionCookie(r))
	}
	router.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleAuthMe returns metadata for the caller's active session.
func (router *Router) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	info, err := router.auth.ValidateSession(router.readSessionCookie(r))
	if err != nil {
		writeServiceError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, authSessionResponse{Session: info})
}

// handleAuthListSessions lists active non-expired sessions without exposing token hashes.
func (router *Router) handleAuthListSessions(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	currentID := ""
	if info, err := router.auth.ValidateSession(router.readSessionCookie(r)); err == nil {
		currentID = info.ID
	}
	writeJSON(w, http.StatusOK, authSessionsResponse{
		Sessions: router.auth.ListSessions(currentID),
	})
}

// handleAuthRevokeSession revokes one session by ID.
func (router *Router) handleAuthRevokeSession(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	sessionID := r.PathValue("id")
	if err := router.auth.RevokeSession(sessionID); err != nil {
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeServiceError(w, http.StatusNotFound, err.Error())
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleAuthRevokeAllSessions revokes all active sessions except the caller's current session.
func (router *Router) handleAuthRevokeAllSessions(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	currentID := ""
	if info, err := router.auth.ValidateSession(router.readSessionCookie(r)); err == nil {
		currentID = info.ID
	}
	if err := router.auth.RevokeAllSessions(currentID); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleAuthChangePassword updates the local admin password and revokes all other sessions.
func (router *Router) handleAuthChangePassword(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	if !router.checkRateLimit(w, r, router.loginLimiter) {
		return
	}
	req, err := decodeJSON[changePasswordRequest](w, r)
	if err != nil {
		return
	}
	currentID := ""
	if info, err := router.auth.ValidateSession(router.readSessionCookie(r)); err == nil {
		currentID = info.ID
	}
	if err := router.auth.ChangePassword(req.CurrentPassword, req.NewPassword, currentID); err != nil {
		switch {
		case errors.Is(err, auth.ErrWeakPassword):
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeServiceError(w, http.StatusUnauthorized, err.Error())
		default:
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
