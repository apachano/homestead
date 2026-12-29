package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"homestead/internal/system"
)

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

// handleCoreEnable marks the managed core proxy enabled and clears any prior decoupled state.
// Runtime Caddy container orchestration and :80/:443 handoff are wired in v0.4.0 PR 3.
func (router *Router) handleCoreEnable(w http.ResponseWriter, _ *http.Request) {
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

// handleCoreDisable marks the managed core proxy disabled without deleting user containers or volumes.
func (router *Router) handleCoreDisable(w http.ResponseWriter, _ *http.Request) {
	enabled := false
	if _, err := router.state.UpdateCoreProxy(system.CoreProxyPatch{
		Enabled: &enabled,
	}); err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, router.buildCoreStatusResponse())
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
