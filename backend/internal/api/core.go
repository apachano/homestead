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

// ssoController is implemented by core managers that orchestrate the managed SSO app bundle.
type ssoController interface {
	EnableSSO(ctx context.Context, bootstrapEmail, bootstrapPasswordHash string) error
	DisableSSO(ctx context.Context, removeContainer bool) error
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
	SSOAdminURL   string                   `json:"sso_admin_url,omitempty"`
	SSOAccountURL string                   `json:"sso_account_url,omitempty"`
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
	PreviousAuthAction  string                    `json:"previous_auth_action"`
}

// buildCoreStatusResponse snapshots persisted Safe Mode, redacted core proxy, and auth bootstrap fields.
func (router *Router) buildCoreStatusResponse() coreStatusResponse {
	state := router.state.Snapshot()
	resp := coreStatusResponse{
		SafeMode:      state.Settings.SafeMode,
		CoreProxy:     state.Settings.CoreProxy.Redacted(),
		Auth:          state.Settings.Auth,
		DriftDetected: router.detectCoreDrift(state.Settings.CoreProxy),
	}
	if resp.CoreProxy.AuthProvider == system.AuthProviderRauthy {
		ssoHost := system.ApplyLocalSuffix(system.AuthProviderRauthy, router.cfg.LocalSuffix)
		resp.SSOAdminURL = "https://" + ssoHost + ".local/auth/v1/admin"
		resp.SSOAccountURL = "https://" + ssoHost + ".local/auth/v1/account"
	}
	return resp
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
			slog.Warn("failed to enable managed Caddy", "error", err)
			writeServiceError(w, http.StatusBadGateway, "could not start managed reverse proxy; check server logs")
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
			slog.Warn("failed to disable managed Caddy", "error", err)
			writeServiceError(w, http.StatusBadGateway, "could not stop managed reverse proxy; check server logs")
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

// handleSSOEnable starts the managed SSO container (Rauthy) and wires opt-in Caddy routes.
func (router *Router) handleSSOEnable(w http.ResponseWriter, r *http.Request) {
	controller, ok := router.coreManager.(ssoController)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "SSO manager is not configured")
		return
	}
	ctx, cancel := coreLifecycleContext(r)
	defer cancel()
	if err := controller.EnableSSO(ctx, "", ""); err != nil {
		slog.Warn("failed to enable managed SSO", "error", err)
		writeServiceError(w, http.StatusBadGateway, "could not start managed SSO service; check server logs")
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleSSODisable stops or removes the managed SSO container while preserving data and secrets.
func (router *Router) handleSSODisable(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before disabling SSO")
		return
	}
	controller, ok := router.coreManager.(ssoController)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "SSO manager is not configured")
		return
	}
	ctx, cancel := coreLifecycleContext(r)
	defer cancel()
	if err := controller.DisableSSO(ctx, true); err != nil {
		slog.Warn("failed to disable managed SSO", "error", err)
		writeServiceError(w, http.StatusBadGateway, "could not stop managed SSO service; check server logs")
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleEnableSafeMode atomically turns on managed Caddy + Rauthy (when needed) and enables Safe Mode.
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
	enabledCaddy := false
	enabledSSO := false
	updatedCore := false
	rollback := func() {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer rbCancel()
		if updatedCore {
			if _, rbErr := router.state.UpdateCoreProxy(coreProxyRestorePatch(coreState)); rbErr != nil {
				slog.Warn("could not restore core proxy state during Safe Mode rollback", "error", rbErr)
			}
		}
		if enabledSSO {
			if controller, ok := router.coreManager.(ssoController); ok {
				if rbErr := controller.DisableSSO(rbCtx, false); rbErr != nil {
					slog.Warn("could not roll back Rauthy during Safe Mode enable failure", "error", rbErr)
				}
			}
		}
		if enabledCaddy && router.coreManager != nil {
			if rbErr := router.coreManager.Disable(rbCtx); rbErr != nil {
				slog.Warn("could not roll back Caddy during Safe Mode enable failure", "error", rbErr)
			}
		}
	}
	if router.coreManager != nil && (coreState.ProxyMode != system.ProxyModeCaddy || coreState.Decoupled) {
		if err := router.coreManager.Enable(lifecycleCtx); err != nil {
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
		enabledCaddy = true
	}
	if controller, ok := router.coreManager.(ssoController); ok && coreState.AuthProvider != system.AuthProviderRauthy {
		if err := controller.EnableSSO(lifecycleCtx, "", ""); err != nil {
			rollback()
			writeServiceError(w, http.StatusBadGateway, err.Error())
			return
		}
		enabledSSO = true
	}

	caddyMode := system.ProxyModeCaddy
	rauthyMode := system.AuthProviderRauthy
	decoupled := false
	empty := ""
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		ProxyMode:        &caddyMode,
		AuthProvider:     &rauthyMode,
		Decoupled:        &decoupled,
		DecoupledReason:  &empty,
		ClearExternalSSO: true,
	}); err != nil {
		rollback()
		writeInternalError(w, err)
		return
	}
	updatedCore = true
	safeOn := true
	if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOn}); err != nil {
		rollback()
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleUpdateCoreModes configures proxy_mode, auth_provider, and external SSO/proxy options,
// reconciling running Caddy/SSO containers and reloading Caddy when active.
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
		case system.AuthProviderRauthy, system.AuthProviderExternal, system.AuthProviderNone:
		default:
			writeServiceError(w, http.StatusUnprocessableEntity, "auth_provider must be rauthy, external, or none")
			return
		}
	}
	if req.PreviousProxyAction != "" && req.PreviousProxyAction != "stop" && req.PreviousProxyAction != "remove" {
		writeServiceError(w, http.StatusUnprocessableEntity, "previous_proxy_action must be stop or remove")
		return
	}
	if req.PreviousAuthAction != "" && req.PreviousAuthAction != "stop" && req.PreviousAuthAction != "remove" {
		writeServiceError(w, http.StatusUnprocessableEntity, "previous_auth_action must be stop or remove")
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
	if err := router.reconcileCoreModes(lifecycleCtx, prev, updated, req.PreviousProxyAction, req.PreviousAuthAction); err != nil {
		// Restore previous persisted state so state and running containers do not diverge.
		_, _ = router.state.UpdateCoreProxy(coreProxyRestorePatch(prev))
		slog.Warn("core mode reconciliation failed", "error", err)
		writeServiceError(w, http.StatusBadGateway, "could not apply proxy or SSO mode change; previous state restored")
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// coreProxyRestorePatch builds a patch restoring a prior CoreProxySettings snapshot.
func coreProxyRestorePatch(prev system.CoreProxySettings) system.CoreProxyPatch {
	patch := system.CoreProxyPatch{
		Enabled:            &prev.Enabled,
		SSOEnabled:         &prev.SSOEnabled,
		ProxyMode:          &prev.ProxyMode,
		AuthProvider:       &prev.AuthProvider,
		AppID:              &prev.AppID,
		Adapter:            &prev.Adapter,
		AdminURL:           &prev.AdminURL,
		SSOAppID:           &prev.SSOAppID,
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

// reconcileCoreModes brings Caddy and SSO containers and live Caddy config in sync
// with a mode transition, rolling back started/stopped services if a later step fails.
func (router *Router) reconcileCoreModes(ctx context.Context, prev, next system.CoreProxySettings, previousProxyAction, previousAuthAction string) error {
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
	if ctrl, ok := router.coreManager.(ssoController); ok && prev.AuthProvider != next.AuthProvider {
		var authErr error
		if next.AuthProvider == system.AuthProviderRauthy {
			authErr = ctrl.EnableSSO(ctx, "", "")
		} else if prev.AuthProvider == system.AuthProviderRauthy {
			removeAuth := previousAuthAction != "stop"
			authErr = ctrl.DisableSSO(ctx, removeAuth)
		}
		if authErr != nil {
			// Roll back the proxy transition so containers remain aligned with prev.
			rbCtx, rbCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer rbCancel()
			switch proxyChangedTo {
			case system.ProxyModeCaddy:
				if rbErr := router.coreManager.Disable(rbCtx); rbErr != nil {
					slog.Warn("could not roll back Caddy enable after SSO failure", "error", rbErr)
				}
			case system.ProxyModeBuiltin, system.ProxyModeExternal:
				if prev.ProxyMode == system.ProxyModeCaddy {
					if rbErr := router.coreManager.Enable(rbCtx); rbErr != nil {
						slog.Warn("could not roll back Caddy disable after SSO failure", "error", rbErr)
					}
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

type promoteSystemAppRequest struct {
	Confirm bool `json:"confirm"`
}

// handlePromoteSystemApp performs the explicit System -> Marketplace migration step for
// caddy or rauthy when Safe Mode is off. docker-socket-proxy stays System permanently.
func (router *Router) handlePromoteSystemApp(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if strings.HasPrefix(id, "docker-socket-proxy") || (id != "caddy" && id != "rauthy") {
		writeServiceError(w, http.StatusForbidden, "only caddy or rauthy can be migrated from System to Marketplace; docker-socket-proxy stays locked")
		return
	}
	snap := router.state.Snapshot()
	if snap.Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before migrating System apps to Marketplace")
		return
	}
	req, err := decodeJSON[promoteSystemAppRequest](w, r)
	if err != nil {
		return
	}
	if !req.Confirm {
		writeServiceError(w, http.StatusUnprocessableEntity, "explicit confirmation is required to migrate a System app to Marketplace")
		return
	}
	if _, exists := snap.Apps[id]; exists {
		writeServiceError(w, http.StatusConflict, id+" is already migrated to Marketplace")
		return
	}

	var srcDir, projectName string
	switch id {
	case "caddy":
		srcDir = core.CaddyDir(router.cfg.DataDir)
		projectName = "core"
	case "rauthy":
		srcDir = core.SSODir(router.cfg.DataDir, system.AuthProviderRauthy)
		projectName = "rauthy"
	}
	composeSrc := filepath.Join(srcDir, "docker-compose.yml")
	rawCompose, readErr := os.ReadFile(composeSrc)
	if readErr != nil {
		writeServiceError(w, http.StatusNotFound, "could not find Compose file for "+id)
		return
	}
	dstDir := filepath.Join(router.cfg.DataDir, "apps", id)
	if err := os.MkdirAll(filepath.Dir(dstDir), 0o700); err != nil {
		writeInternalError(w, err)
		return
	}
	if err := os.Mkdir(dstDir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			writeServiceError(w, http.StatusConflict, id+" app directory already exists")
			return
		}
		writeInternalError(w, err)
		return
	}
	cleanupDir := func() {
		if rmErr := os.RemoveAll(dstDir); rmErr != nil {
			slog.Warn("could not clean up partial System promotion dir", "dir", dstDir, "error", rmErr)
		}
	}
	if err := os.WriteFile(filepath.Join(dstDir, "docker-compose.yml"), rawCompose, 0o600); err != nil {
		cleanupDir()
		writeInternalError(w, err)
		return
	}
	if envData, envErr := os.ReadFile(filepath.Join(srcDir, ".env")); envErr == nil {
		if writeErr := os.WriteFile(filepath.Join(dstDir, ".env"), envData, 0o600); writeErr != nil {
			cleanupDir()
			writeInternalError(w, writeErr)
			return
		}
	} else if !errors.Is(envErr, os.ErrNotExist) {
		cleanupDir()
		writeInternalError(w, envErr)
		return
	}
	status := "stopped"
	if router.containerList != nil {
		containers, listErr := router.containerList.List(r.Context())
		if listErr != nil {
			cleanupDir()
			writeServiceError(w, http.StatusServiceUnavailable, "could not verify "+id+" container status; retry once Docker is reachable")
			return
		}
		targetName := core.CaddyContainerName
		if id == "rauthy" {
			targetName = "homestead-rauthy"
		}
		for _, c := range containers {
			if strings.TrimPrefix(c.Name, "/") == targetName {
				if c.Status == "running" {
					status = "running"
				}
				break
			}
		}
	}
	record := system.AppRecord{
		Domain:              id,
		Port:                0,
		Routes:              []system.Route{},
		Status:              status,
		Source:              "marketplace",
		Origin:              "system",
		ComposeProject:      projectName,
		MarketplaceID:       id,
		OriginalComposeFile: composeSrc,
	}
	if err := router.state.PutApp(id, record); err != nil {
		cleanupDir()
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "promoted",
		"app_name": id,
		"source":   "marketplace",
	})
}
