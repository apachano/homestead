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

	"homestead/internal/core"
	"homestead/internal/system"
)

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
		if err := router.coreManager.Enable(r.Context()); err != nil {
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
	if router.coreManager != nil {
		if err := router.coreManager.Disable(r.Context()); err != nil {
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
	if err := controller.EnableAuthelia(r.Context()); err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
}

// handleAutheliaDisable stops the managed Authelia container while preserving users and secrets.
func (router *Router) handleAutheliaDisable(w http.ResponseWriter, r *http.Request) {
	controller, ok := router.coreManager.(autheliaController)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "Authelia manager is not configured")
		return
	}
	if err := controller.DisableAuthelia(r.Context()); err != nil {
		writeServiceError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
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
		writeInternalError(w, err)
		return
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
		default:
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCoreDecouple transfers core proxy ownership to manual control with zero data loss.
func (router *Router) handleCoreDecouple(w http.ResponseWriter, r *http.Request) {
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
