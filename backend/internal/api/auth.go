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

// recoveryCodeStore is implemented by auth.Store to issue, verify, and rotate break-glass recovery codes.
type recoveryCodeStore interface {
	SetupWithRecoveryCode(clientIP, userAgent string) (string, auth.SessionInfo, string, error)
	LoginWithRecoveryCode(code, clientIP, userAgent string) (string, auth.SessionInfo, error)
	RegenerateRecoveryCode(keepSessionID string) (string, error)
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
	Password     string `json:"password,omitempty"`
	RecoveryCode string `json:"recovery_code,omitempty"`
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
	Session      auth.SessionInfo `json:"session"`
	RecoveryCode string           `json:"recovery_code,omitempty"`
}

type recoveryCodeResponse struct {
	RecoveryCode string `json:"recovery_code"`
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
	if (path == "/api/auth/sso/login" || path == "/api/auth/oidc/login" || path == "/api/auth/oidc/callback") && method == http.MethodGet {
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

// handleAuthSetup configures initial authentication once:
//   - When SSO (Rauthy or external) is active, it bootstraps Rauthy with an Argon2id hash of the
//     supplied password (plaintext is never stored) and stores a one-time break-glass recovery code
//     in auth.json, returning it once in the response.
//   - When auth_provider is "none", it stores the supplied password as the local admin password.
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
	// Resolve target provider before creating auth.json so we store the right break-glass credential.
	prevCore := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
	targetProxy := prevCore.ProxyMode
	targetProvider := prevCore.AuthProvider
	targetSafeMode := router.state.Snapshot().Settings.SafeMode
	if req.SafeMode != nil {
		targetSafeMode = *req.SafeMode
		if !targetSafeMode {
			if req.ProxyMode == system.ProxyModeCaddy || req.ProxyMode == system.ProxyModeBuiltin || req.ProxyMode == system.ProxyModeExternal {
				targetProxy = req.ProxyMode
			}
			if req.AuthProvider == system.AuthProviderRauthy || req.AuthProvider == system.AuthProviderExternal || req.AuthProvider == system.AuthProviderNone {
				targetProvider = req.AuthProvider
			}
		} else {
			targetProxy = system.ProxyModeCaddy
			targetProvider = system.AuthProviderRauthy
		}
	}
	useSSO := targetProvider == system.AuthProviderRauthy || targetProvider == system.AuthProviderExternal
	if len(req.Password) < auth.MinPasswordLength || len(req.Password) > auth.MaxPasswordBytes {
		writeServiceError(w, http.StatusUnprocessableEntity, auth.ErrWeakPassword.Error())
		return
	}

	var token string
	var info auth.SessionInfo
	var recoveryCode string
	if useSSO {
		rcStore, ok := router.auth.(recoveryCodeStore)
		if !ok {
			writeServiceError(w, http.StatusServiceUnavailable, "recovery code store is not configured")
			return
		}
		token, info, recoveryCode, err = rcStore.SetupWithRecoveryCode(router.clientIPForRequest(r), r.UserAgent())
	} else {
		token, info, err = router.auth.Setup(req.Password, router.clientIPForRequest(r), r.UserAgent())
	}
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

	lifecycleCtx, cancel := coreLifecycleContext(r)
	defer cancel()
	if req.SafeMode != nil {
		if _, setErr := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &targetSafeMode}); setErr != nil {
			slog.Warn("could not persist setup safe_mode choice", "error", setErr)
		}
		if nextCore, updateErr := router.state.UpdateCoreProxy(system.CoreProxyPatch{
			ProxyMode:    &targetProxy,
			AuthProvider: &targetProvider,
		}); updateErr != nil {
			slog.Warn("could not persist setup core mode choices", "error", updateErr)
		} else {
			// Skip starting Rauthy inside reconcileCoreModes so we bootstrap it once below with the chosen password hash.
			reconcileNext := nextCore
			if targetProvider == system.AuthProviderRauthy {
				reconcileNext.AuthProvider = prevCore.AuthProvider
			}
			if recErr := router.reconcileCoreModes(lifecycleCtx, prevCore, reconcileNext, "", ""); recErr != nil {
				slog.Warn("could not reconcile core services after setup mode choices", "error", recErr)
			}
		}
	}
	if targetProvider == system.AuthProviderRauthy {
		if ctrl, hasCtrl := router.coreManager.(ssoController); hasCtrl {
			bootstrapHash, hashErr := auth.HashPassword(req.Password)
			if hashErr != nil {
				slog.Warn("could not hash Rauthy bootstrap password", "error", hashErr)
			} else if err := ctrl.EnableSSO(lifecycleCtx, req.Email, bootstrapHash); err != nil {
				slog.Warn("could not start Rauthy after setup", "error", err)
			}
		}
	}
	router.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, authSessionResponse{Session: info, RecoveryCode: recoveryCode})
}

// handleAuthSSOLogin accepts a loopback-trusted forward_auth identity (Remote-User / Remote-Groups / Remote-Roles)
// from Rauthy or an external SSO provider and mints a normal Homestead Manager session cookie.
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
	authorized := hasSSOGroup(r.Header.Get("Remote-Groups"), requiredGroup) ||
		hasSSOGroup(r.Header.Get("Remote-Groups"), "admins") ||
		(coreSettings.AuthProvider == system.AuthProviderRauthy && hasSSOGroup(r.Header.Get("Remote-Roles"), "rauthy_admin"))
	if !authorized {
		if manifest, err := core.LoadCoreManifest(system.AuthProviderRauthy); err == nil && manifest.Provides.SSO != nil && coreSettings.AuthProvider == system.AuthProviderRauthy {
			for _, role := range manifest.Provides.SSO.ManagerRoles {
				if hasSSOGroup(r.Header.Get("Remote-Roles"), role) {
					authorized = true
					break
				}
			}
		}
	}
	if !authorized {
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

// handleAuthLogin verifies the local admin password or break-glass recovery code and issues a session cookie.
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
	var token string
	var info auth.SessionInfo
	if strings.TrimSpace(req.RecoveryCode) != "" {
		rcStore, ok := router.auth.(recoveryCodeStore)
		if !ok {
			writeServiceError(w, http.StatusServiceUnavailable, "recovery code login is not configured")
			return
		}
		token, info, err = rcStore.LoginWithRecoveryCode(req.RecoveryCode, router.clientIPForRequest(r), r.UserAgent())
	} else {
		token, info, err = router.auth.Login(req.Password, router.clientIPForRequest(r), r.UserAgent())
	}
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

// handleAuthRegenerateRecovery rotates the break-glass recovery code and returns the new code once.
func (router *Router) handleAuthRegenerateRecovery(w http.ResponseWriter, r *http.Request) {
	if router.auth == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "authentication store is not configured")
		return
	}
	rcStore, ok := router.auth.(recoveryCodeStore)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "recovery code rotation is not configured")
		return
	}
	currentID := ""
	if info, err := router.auth.ValidateSession(router.readSessionCookie(r)); err == nil {
		currentID = info.ID
	}
	code, err := rcStore.RegenerateRecoveryCode(currentID)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, recoveryCodeResponse{RecoveryCode: code})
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
