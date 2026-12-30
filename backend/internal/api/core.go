package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"homestead/internal/core"
	"homestead/internal/system"
)

// coreLifecycleTimeout bounds core container start/stop reconciliation after detaching from r.Context().
const coreLifecycleTimeout = 2 * time.Minute

// coreLifecycleContext detaches core proxy/auth lifecycle work from the HTTP request context so
// stopping or swapping the reverse proxy that carries the request never cancels its own transition.
func coreLifecycleContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), coreLifecycleTimeout)
}

// CoreProxyManager controls the managed Caddy reverse proxy runtime and public root CA reads.
type CoreProxyManager interface {
	Enable(context.Context) error
	Disable(context.Context) error
	ReadRootCA() ([]byte, error)
}

// autheliaController is implemented by core managers that also orchestrate Authelia.
type autheliaController interface {
	EnableAuthelia(context.Context) error
	DisableAuthelia(context.Context) error
}

// coreConfigSyncer is implemented by core managers that regenerate and reload Caddy config.
type coreConfigSyncer interface {
	SyncConfig(system.State)
}

// coreProxyActionController stops ("stop") or removes ("down") the managed proxy
// with explicit control over whether the built-in Go :80 fallback restarts.
type coreProxyActionController interface {
	DisableWithAction(ctx context.Context, restartBuiltin, removeContainer bool) error
}

// autheliaUserManager manages non-root file-based Authelia household user entries.
type autheliaUserManager interface {
	ListAutheliaUsers() ([]core.AutheliaUser, error)
	PutAutheliaUser(core.UpsertAutheliaUserRequest) (core.AutheliaUser, error)
	DeleteAutheliaUser(string) error
}

// ConfigureCore attaches the managed Caddy reverse proxy controller to the router.
func (router *Router) ConfigureCore(manager CoreProxyManager) {
	router.coreManager = manager
}

// managedCaddyfilePath returns the path to the Manager-owned Caddyfile under DataDir.
func (router *Router) managedCaddyfilePath() string {
	return filepath.Join(router.cfg.DataDir, "core", "Caddyfile")
}

// detectCoreDrift compares the on-disk managed Caddyfile against the recorded SHA-256 hash.
func (router *Router) detectCoreDrift(core system.CoreProxySettings) bool {
	if core.ManagedHash == "" {
		return false
	}
	data, err := os.ReadFile(router.managedCaddyfilePath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("could not read managed Caddyfile for drift check", "path", router.managedCaddyfilePath(), "error", err)
		}
		return true
	}
	return core.HasCoreDrift(data)
}

// coreStatusResponse reports Safe Mode, managed core proxy ownership, and auth bootstrap status.
type coreStatusResponse struct {
	SafeMode      bool                     `json:"safe_mode"`
	CoreProxy     system.CoreProxySettings `json:"core_proxy"`
	Auth          system.AuthSettings      `json:"auth"`
	DriftDetected bool                     `json:"drift_detected"`
}

// coreDecoupleRequest carries an optional reason when decoupling the managed core stack.
type coreDecoupleRequest struct {
	Reason string `json:"reason"`
}

type enableSafeModeRequest struct {
	ConfirmReplaceExternal bool `json:"confirm_replace_external"`
}

type updateCoreModesRequest struct {
	ProxyMode           *string                   `json:"proxy_mode"`
	AuthProvider        *string                   `json:"auth_provider"`
	TrustLoopbackProxy  *bool                     `json:"trust_loopback_proxy"`
	ExternalSSO         *system.ExternalSSOConfig `json:"external_sso"`
	ClearExternalSSO    bool                      `json:"clear_external_sso"`
	PreviousProxyAction string                    `json:"previous_proxy_action"`
}

// buildCoreStatusResponse snapshots persisted Safe Mode, core proxy, and auth bootstrap fields.
func (router *Router) buildCoreStatusResponse() coreStatusResponse {
	state := router.state.Snapshot()
	return coreStatusResponse{
		SafeMode:      state.Settings.SafeMode,
		CoreProxy:     state.Settings.CoreProxy,
		Auth:          state.Settings.Auth,
		DriftDetected: router.detectCoreDrift(state.Settings.CoreProxy),
	}
}

// handleCoreStatus returns the current Safe Mode, managed proxy, and auth bootstrap state.
func (router *Router) handleCoreStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleCoreEnable starts the managed Caddy reverse proxy when configured and clears decoupled state.
func (router *Router) handleCoreEnable(w http.ResponseWriter, r *http.Request) {
	if router.coreManager != nil {
		ctx, cancel := coreLifecycleContext(r)
		defer cancel()
		if err := router.coreManager.Enable(ctx); err != nil {
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
		return
	}
	enabled := true
	decoupled := false
	empty := ""
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		Enabled:         &enabled,
		Decoupled:       &decoupled,
		DecoupledReason: &empty,
	}); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleCoreDisable stops the managed Caddy reverse proxy without deleting user containers or volumes.
func (router *Router) handleCoreDisable(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before disabling Caddy")
		return
	}
	if router.coreManager != nil {
		ctx, cancel := coreLifecycleContext(r)
		defer cancel()
		if err := router.coreManager.Disable(ctx); err != nil {
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
		return
	}
	enabled := false
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		Enabled: &enabled,
	}); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleCoreRootCA serves Caddy's public local root CA certificate for device trust installation.
func (router *Router) handleCoreRootCA(w http.ResponseWriter, r *http.Request) {
	if !router.checkRateLimit(w, r, router.caLimiter) {
		return
	}
	if router.coreManager == nil {
		writeServiceError(w, http.StatusNotFound, core.ErrCANotReady.Error())
		return
	}
	cert, err := router.coreManager.ReadRootCA()
	if err != nil {
		if errors.Is(err, core.ErrCANotReady) {
			writeServiceError(w, http.StatusNotFound, core.ErrCANotReady.Error())
			return
		}
		writeInternalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="homestead-local-ca.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cert)
}

// handleAutheliaEnable starts the managed Authelia SSO/Passkey/2FA container and wires opt-in Caddy routes.
func (router *Router) handleAutheliaEnable(w http.ResponseWriter, r *http.Request) {
	controller, ok := router.coreManager.(autheliaController)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia manager is not configured")
		return
	}
	ctx, cancel := coreLifecycleContext(r)
	defer cancel()
	if err := controller.EnableAuthelia(ctx); err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleAutheliaDisable stops the managed Authelia container while preserving users and secrets.
func (router *Router) handleAutheliaDisable(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before disabling Authelia")
		return
	}
	controller, ok := router.coreManager.(autheliaController)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia manager is not configured")
		return
	}
	ctx, cancel := coreLifecycleContext(r)
	defer cancel()
	if err := controller.DisableAuthelia(ctx); err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleEnableSafeMode atomically turns on managed Caddy + Authelia (when needed) and enables Safe Mode.
// When either proxy or auth is currently "external", it requires confirm_replace_external=true.
func (router *Router) handleEnableSafeMode(w http.ResponseWriter, r *http.Request) {
	var req enableSafeModeRequest
	if r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeServiceError(w, http.StatusBadRequest, "could not read request body")
			return
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			decoded, decErr := decodeJSON[enableSafeModeRequest](w, r)
			if decErr != nil {
				return
			}
			req = decoded
		}
	}

	coreState := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
	replacingExternal := coreState.ProxyMode == system.ProxyModeExternal || coreState.AuthProvider == system.AuthProviderExternal
	if replacingExternal && !req.ConfirmReplaceExternal {
		writeServiceError(w, http.StatusConflict, "external proxy or SSO provider is configured; confirm replacement before enabling Safe Mode")
		return
	}

	lifecycleCtx, cancel := coreLifecycleContext(r)
	defer cancel()
	if router.coreManager != nil && (coreState.ProxyMode != system.ProxyModeCaddy || coreState.Decoupled) {
		if err := router.coreManager.Enable(lifecycleCtx); err != nil {
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	if controller, ok := router.coreManager.(autheliaController); ok && coreState.AuthProvider != system.AuthProviderAuthelia {
		if err := controller.EnableAuthelia(lifecycleCtx); err != nil {
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
	}

	caddyMode := system.ProxyModeCaddy
	autheliaMode := system.AuthProviderAuthelia
	decoupled := false
	empty := ""
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		ProxyMode:        &caddyMode,
		AuthProvider:     &autheliaMode,
		Decoupled:        &decoupled,
		DecoupledReason:  &empty,
		ClearExternalSSO: true,
	}); err != nil {
		writeInternalError(w, err)
		return
	}
	safeOn := true
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOn}); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleUpdateCoreModes configures proxy_mode, auth_provider, and external SSO/proxy options,
// reconciling running Caddy/Authelia containers and reloading Caddy when active.
// Changes away from defaults require Safe Mode to be turned off first.
func (router *Router) handleUpdateCoreModes(w http.ResponseWriter, r *http.Request) {
	req, err := decodeJSON[updateCoreModesRequest](w, r)
	if err != nil {
		return
	}
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before changing proxy or auth provider modes")
		return
	}
	if req.ProxyMode != nil {
		switch *req.ProxyMode {
		case system.ProxyModeCaddy, system.ProxyModeBuiltin, system.ProxyModeExternal:
		default:
			writeServiceError(w, http.StatusUnprocessableEntity, "proxy_mode must be caddy, builtin, or external")
			return
		}
	}
	if req.AuthProvider != nil {
		switch *req.AuthProvider {
		case system.AuthProviderAuthelia, system.AuthProviderExternal, system.AuthProviderNone:
		default:
			writeServiceError(w, http.StatusUnprocessableEntity, "auth_provider must be authelia, external, or none")
			return
		}
	}
	if req.PreviousProxyAction != "" && req.PreviousProxyAction != "stop" && req.PreviousProxyAction != "remove" {
		writeServiceError(w, http.StatusUnprocessableEntity, "previous_proxy_action must be stop or remove")
		return
	}
	if err := system.ValidateExternalSSOConfig(req.ExternalSSO); err != nil {
		writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	prev := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
	patch := system.CoreProxyPatch{
		ProxyMode:          req.ProxyMode,
		AuthProvider:       req.AuthProvider,
		TrustLoopbackProxy: req.TrustLoopbackProxy,
		ExternalSSO:        req.ExternalSSO,
		ClearExternalSSO:   req.ClearExternalSSO,
	}
	updated, err := router.state.UpdateCoreProxy(patch)
	if err != nil {
		if errors.Is(err, system.ErrInvalidInput) {
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeInternalError(w, err)
		return
	}
	lifecycleCtx, cancel := coreLifecycleContext(r)
	defer cancel()
	if err := router.reconcileCoreModes(lifecycleCtx, prev, updated, req.PreviousProxyAction); err != nil {
		// Restore previous persisted state so state and running containers do not diverge.
		_, _ = router.state.UpdateCoreProxy(coreProxyRestorePatch(prev))
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// coreProxyRestorePatch builds a patch restoring a prior CoreProxySettings snapshot.
func coreProxyRestorePatch(prev system.CoreProxySettings) system.CoreProxyPatch {
	patch := system.CoreProxyPatch{
		Enabled:            &prev.Enabled,
		AutheliaEnabled:    &prev.AutheliaEnabled,
		ProxyMode:          &prev.ProxyMode,
		AuthProvider:       &prev.AuthProvider,
		TrustLoopbackProxy: &prev.TrustLoopbackProxy,
		Decoupled:          &prev.Decoupled,
		DecoupledReason:    &prev.DecoupledReason,
		ManagedHash:        &prev.ManagedHash,
	}
	if prev.ExternalSSO != nil {
		patch.ExternalSSO = prev.ExternalSSO
	} else {
		patch.ClearExternalSSO = true
	}
	return patch
}

// reconcileCoreModes brings Caddy and Authelia containers and live Caddy config in sync
// with a mode transition, rolling back started/stopped services if a later step fails.
func (router *Router) reconcileCoreModes(ctx context.Context, prev, next system.CoreProxySettings, previousProxyAction string) error {
	var proxyChangedTo string
	if router.coreManager != nil && (prev.ProxyMode != next.ProxyMode || (next.ProxyMode == system.ProxyModeCaddy && prev.Decoupled)) {
		if next.ProxyMode == system.ProxyModeCaddy {
			if err := router.coreManager.Enable(ctx); err != nil {
				return err
			}
			proxyChangedTo = system.ProxyModeCaddy
		} else if prev.ProxyMode == system.ProxyModeCaddy {
			restartBuiltin := next.ProxyMode == system.ProxyModeBuiltin
			removeContainer := previousProxyAction != "stop"
			if actionCtrl, ok := router.coreManager.(coreProxyActionController); ok {
				if err := actionCtrl.DisableWithAction(ctx, restartBuiltin, removeContainer); err != nil {
					return err
				}
			} else if err := router.coreManager.Disable(ctx); err != nil {
				return err
			}
			proxyChangedTo = next.ProxyMode
		}
	}
	if ctrl, ok := router.coreManager.(autheliaController); ok && prev.AuthProvider != next.AuthProvider {
		var authErr error
		if next.AuthProvider == system.AuthProviderAuthelia {
			authErr = ctrl.EnableAuthelia(ctx)
		} else if prev.AuthProvider == system.AuthProviderAuthelia {
			authErr = ctrl.DisableAuthelia(ctx)
		}
		if authErr != nil {
			// Roll back the proxy transition so containers remain aligned with prev.
			switch proxyChangedTo {
			case system.ProxyModeCaddy:
				_ = router.coreManager.Disable(context.Background())
			case system.ProxyModeBuiltin, system.ProxyModeExternal:
				if prev.ProxyMode == system.ProxyModeCaddy {
					_ = router.coreManager.Enable(context.Background())
				}
			}
			return authErr
		}
	}
	if next.ProxyMode == system.ProxyModeCaddy && !next.Decoupled {
		if syncer, ok := router.coreManager.(coreConfigSyncer); ok {
			syncer.SyncConfig(router.state.Snapshot())
		}
	}
	return nil
}

// handleAutheliaListUsers returns configured Authelia household users without password hashes.
func (router *Router) handleAutheliaListUsers(w http.ResponseWriter, _ *http.Request) {
	usersMgr, ok := router.coreManager.(autheliaUserManager)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia user manager is not configured")
		return
	}
	users, err := usersMgr.ListAutheliaUsers()
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			writeServiceError(w, http.StatusServiceUnavailable, "Authelia user database is not readable; verify core/authelia directory ownership matches Homestead Manager")
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"users": users})
}

// handleAutheliaPutUser creates or updates an Authelia household user entry atomically.
func (router *Router) handleAutheliaPutUser(w http.ResponseWriter, r *http.Request) {
	usersMgr, ok := router.coreManager.(autheliaUserManager)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia user manager is not configured")
		return
	}
	req, err := decodeJSON[core.UpsertAutheliaUserRequest](w, r)
	if err != nil {
		return
	}
	user, err := usersMgr.PutAutheliaUser(req)
	if err != nil {
		if errors.Is(err, core.ErrInvalidUser) {
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if errors.Is(err, os.ErrPermission) {
			writeServiceError(w, http.StatusServiceUnavailable, "Authelia user database is not writable; verify core/authelia directory ownership matches Homestead Manager")
			return
		}
		writeInternalError(w, err)
		return
	}
	// If Authelia is enabled (e.g. upgraded server that deferred startup until first user),
	// ensure the container is running now that users_database.yml is non-empty.
	if router.state.Snapshot().Settings.CoreProxy.AutheliaEnabled {
		if ctrl, ok := router.coreManager.(autheliaController); ok {
			if err := ctrl.EnableAuthelia(r.Context()); err != nil {
				slog.Warn("could not start Authelia after saving user", "username", user.Username, "error", err)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"user": user})
}

// handleAutheliaDeleteUser removes a user from Authelia's users_database.yml.
func (router *Router) handleAutheliaDeleteUser(w http.ResponseWriter, r *http.Request) {
	usersMgr, ok := router.coreManager.(autheliaUserManager)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia user manager is not configured")
		return
	}
	if err := usersMgr.DeleteAutheliaUser(r.PathValue("username")); err != nil {
		switch {
		case errors.Is(err, core.ErrInvalidUser):
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, core.ErrUserNotFound):
			writeServiceError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, os.ErrPermission):
			writeServiceError(w, http.StatusServiceUnavailable, "Authelia user database is not writable; verify core/authelia directory ownership matches Homestead Manager")
		default:
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCoreDecouple transfers core proxy ownership to manual control with zero data loss.
func (router *Router) handleCoreDecouple(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before decoupling Caddy")
		return
	}
	reason := "manual"
	if r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeServiceError(w, http.StatusBadRequest, "could not read request body")
			return
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			req, err := decodeJSON[coreDecoupleRequest](w, r)
			if err != nil {
				return
			}
			if trimmed := strings.TrimSpace(req.Reason); trimmed != "" {
				if len(trimmed) > 200 {
					writeServiceError(w, http.StatusUnprocessableEntity, "reason must be at most 200 characters")
					return
				}
				reason = trimmed
			}
		}
	}
	decoupled := true
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		Decoupled:       &decoupled,
		DecoupledReason: &reason,
	}); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}
