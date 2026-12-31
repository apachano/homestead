package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/system"
	"homestead/internal/updater"
)

type managerIntervalSetter interface {
	SetInterval(time.Duration)
}

type managerNextCheckReader interface {
	NextCheckAt() *time.Time
}

type containerIntervalSetter interface {
	SetUpdateCheckInterval(time.Duration)
}

type containerScheduleReader interface {
	UpdateCheckSchedule() (*time.Time, *time.Time)
}

// settingsRuntime exposes read-only host configuration and status alongside editable settings.
type settingsRuntime struct {
	Version                string     `json:"version"`
	Commit                 string     `json:"commit"`
	BuildTime              string     `json:"build_time"`
	Hostnames              []string   `json:"hostnames"`
	APIAddr                string     `json:"api_addr"`
	ProxyAddr              string     `json:"proxy_addr"`
	AdminInterfaces        []string   `json:"admin_interfaces"`
	AdminSubnets           []string   `json:"admin_subnets"`
	LogLevel               string     `json:"log_level"`
	UpdatesEnabled         bool       `json:"updates_enabled"`
	UpdaterAvailable       bool       `json:"updater_available"`
	DockerReachable        bool       `json:"docker_reachable"`
	ManagerLastCheckedAt   *time.Time `json:"manager_last_checked_at,omitempty"`
	ManagerNextCheckAt     *time.Time `json:"manager_next_check_at,omitempty"`
	ContainerLastCheckedAt *time.Time `json:"container_last_checked_at,omitempty"`
	ContainerNextCheckAt   *time.Time `json:"container_next_check_at,omitempty"`
}

// publicSettings exposes only editable preference fields on /api/settings (omitting core_proxy and auth secrets).
type publicSettings struct {
	ManagerUpdateCheckInterval   string `json:"manager_update_check_interval"`
	ContainerUpdateCheckInterval string `json:"container_update_check_interval"`
	ShowUpdateBanners            bool   `json:"show_update_banners"`
	DefaultTheme                 string `json:"default_theme"`
	SafeMode                     bool   `json:"safe_mode"`
}

// settingsResponse is the JSON payload returned by GET and PATCH /api/settings.
type settingsResponse struct {
	ServerName    string          `json:"server_name"`
	IsConfigured  bool            `json:"is_configured"`
	UpdateChannel string          `json:"update_channel"`
	Settings      publicSettings  `json:"settings"`
	Runtime       settingsRuntime `json:"runtime"`
}

// settingsPatchRequest is the JSON payload accepted by PATCH /api/settings.
type settingsPatchRequest struct {
	ServerName                   *string `json:"server_name"`
	UpdateChannel                *string `json:"update_channel"`
	ManagerUpdateCheckInterval   *string `json:"manager_update_check_interval"`
	ContainerUpdateCheckInterval *string `json:"container_update_check_interval"`
	ShowUpdateBanners            *bool   `json:"show_update_banners"`
	DefaultTheme                 *string `json:"default_theme"`
	SafeMode                     *bool   `json:"safe_mode"`
}

// toPatch converts the decoded wire payload into a system.SettingsPatch.
func (request settingsPatchRequest) toPatch() system.SettingsPatch {
	return system.SettingsPatch{
		ServerName:                   request.ServerName,
		UpdateChannel:                request.UpdateChannel,
		ManagerUpdateCheckInterval:   request.ManagerUpdateCheckInterval,
		ContainerUpdateCheckInterval: request.ContainerUpdateCheckInterval,
		ShowUpdateBanners:            request.ShowUpdateBanners,
		DefaultTheme:                 request.DefaultTheme,
		SafeMode:                     request.SafeMode,
	}
}

// handleGetSettings returns persisted manager preferences and read-only host runtime details.
func (router *Router) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, router.buildSettingsResponse(r.Context()))
}

// handlePatchSettings validates and atomically persists partial settings updates.
func (router *Router) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	request, err := decodeJSON[settingsPatchRequest](w, r)
	if err != nil {
		return
	}
	patch := request.toPatch()
	if err := system.ValidateSettingsPatch(patch); err != nil {
		writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if patch.UpdateChannel != nil {
		if !router.requireUpdatesEnabled(w) {
			return
		}
		if router.updates.isRunning() {
			writeServiceError(w, http.StatusConflict, "cannot change update channel while an update is in progress")
			return
		}
	}
	if patch.ServerName != nil {
		snap := router.state.Snapshot()
		nextName := strings.ToLower(strings.TrimSpace(*patch.ServerName))
		if snap.Settings.SafeMode && nextName != strings.ToLower(strings.TrimSpace(snap.ServerName)) {
			writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before changing the server hostname")
			return
		}
	}
	if patch.SafeMode != nil && *patch.SafeMode {
		coreState := system.NormalizeCoreProxy(router.state.Snapshot().Settings.CoreProxy)
		if coreState.ProxyMode != system.ProxyModeCaddy || coreState.AuthProvider != system.AuthProviderRauthy || coreState.Decoupled {
			writeServiceError(w, http.StatusUnprocessableEntity, "Safe Mode requires managed Caddy and Rauthy to be active; use /api/core/safe-mode/enable to turn them on together")
			return
		}
	}
	if _, err := router.state.UpdateSettings(patch); err != nil {
		if errors.Is(err, system.ErrInvalidInput) {
			writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeInternalError(w, err)
		return
	}
	if patch.UpdateChannel != nil {
		router.notifyUpdateChannelChanged(r.Context(), *patch.UpdateChannel)
	}
	if patch.ManagerUpdateCheckInterval != nil {
		if duration, parseErr := system.ParseCheckInterval(*patch.ManagerUpdateCheckInterval); parseErr == nil {
			if setter, ok := router.checker.(managerIntervalSetter); ok {
				setter.SetInterval(duration)
			}
		}
	}
	if patch.ContainerUpdateCheckInterval != nil {
		var duration time.Duration
		if *patch.ContainerUpdateCheckInterval != "off" {
			if parsed, parseErr := system.ParseCheckInterval(*patch.ContainerUpdateCheckInterval); parseErr == nil {
				duration = parsed
			}
		}
		if setter, ok := router.containerChecker.(containerIntervalSetter); ok {
			setter.SetUpdateCheckInterval(duration)
		}
	}
	writeJSON(w, http.StatusOK, router.buildSettingsResponse(r.Context()))
}

// buildSettingsResponse assembles editable settings with read-only host and updater status.
func (router *Router) buildSettingsResponse(ctx context.Context) settingsResponse {
	state := router.state.Snapshot()
	info := buildinfo.Current()
	hostnames := buildHostnames(state, router.cfg.LocalSuffix)

	adminInterfaces := make([]string, len(router.cfg.AdminInterfaces))
	copy(adminInterfaces, router.cfg.AdminInterfaces)
	adminSubnets := make([]string, 0, len(router.cfg.AdminSubnets))
	for _, prefix := range router.cfg.AdminSubnets {
		adminSubnets = append(adminSubnets, prefix.String())
	}

	updaterAvailable := false
	if router.updater != nil {
		if snap, err := router.updater.Status(ctx); err == nil {
			updaterAvailable = snap.UpdaterAvailable
		} else if !errors.Is(err, updater.ErrUpdaterUnavailable) {
			slog.Warn("could not read updater status for settings", "error", err)
		}
	}

	var managerLastCheckedAt, managerNextCheckAt *time.Time
	if router.checker != nil {
		_, managerLastCheckedAt, _ = router.checker.CachedStatus()
		if reader, ok := router.checker.(managerNextCheckReader); ok {
			managerNextCheckAt = reader.NextCheckAt()
		}
	}
	var containerLastCheckedAt, containerNextCheckAt *time.Time
	if reader, ok := router.containerChecker.(containerScheduleReader); ok {
		containerLastCheckedAt, containerNextCheckAt = reader.UpdateCheckSchedule()
	}

	normalized := system.NormalizeSettings(state.Settings)
	return settingsResponse{
		ServerName:    state.ServerName,
		IsConfigured:  state.IsConfigured,
		UpdateChannel: router.activeUpdateChannel(),
		Settings: publicSettings{
			ManagerUpdateCheckInterval:   normalized.ManagerUpdateCheckInterval,
			ContainerUpdateCheckInterval: normalized.ContainerUpdateCheckInterval,
			ShowUpdateBanners:            normalized.ShowUpdateBanners,
			DefaultTheme:                 normalized.DefaultTheme,
			SafeMode:                     normalized.SafeMode,
		},
		Runtime: settingsRuntime{
			Version:                info.Version,
			Commit:                 info.Commit,
			BuildTime:              info.BuildTime,
			Hostnames:              hostnames,
			APIAddr:                router.cfg.APIAddr,
			ProxyAddr:              router.cfg.ProxyAddr,
			AdminInterfaces:        adminInterfaces,
			AdminSubnets:           adminSubnets,
			LogLevel:               router.cfg.LogLevel,
			UpdatesEnabled:         router.cfg.UpdateEnabled,
			UpdaterAvailable:       updaterAvailable,
			DockerReachable:        dockerReachable(router.cfg.DockerHost),
			ManagerLastCheckedAt:   managerLastCheckedAt,
			ManagerNextCheckAt:     managerNextCheckAt,
			ContainerLastCheckedAt: containerLastCheckedAt,
			ContainerNextCheckAt:   containerNextCheckAt,
		},
	}
}

// buildHostnames returns the active local hostnames derived from persisted server and app state.
func buildHostnames(state system.State, localSuffix ...string) []string {
	suffix := ""
	if len(localSuffix) > 0 {
		suffix = localSuffix[0]
	}
	serverName := state.ServerName
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	hostnames := make([]string, 0, len(state.Apps)+1)
	hostnames = append(hostnames, system.ApplyLocalSuffix(serverName, suffix)+".local")
	for _, app := range state.Apps {
		hostnames = append(hostnames, system.ApplyLocalSuffix(app.Domain, suffix)+".local")
	}
	return hostnames
}

// notifyUpdateChannelChanged updates the background manifest checker and refreshes it immediately.
func (router *Router) notifyUpdateChannelChanged(ctx context.Context, channel string) {
	if router.checker == nil {
		return
	}
	router.checker.SetChannel(channel, router.manifestURLForChannel(channel))
	if _, err := router.checker.CheckNow(ctx); err != nil {
		slog.Warn("update check after channel change failed", "channel", channel, "error", err)
	}
}
