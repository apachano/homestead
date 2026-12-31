// Package api serves the manager's HTTP API, embedded UI, and local proxy.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"homestead/internal/auth"
	"homestead/internal/buildinfo"
	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/core"
	"homestead/internal/docker"
	"homestead/internal/marketplace"
	"homestead/internal/system"
)

// embeddedStatic is the built frontend embedded into the manager binary.
//
//go:embed static
var embeddedStatic embed.FS

// StaticFS returns the embedded frontend filesystem.
func StaticFS() fs.FS {
	staticFS, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return fs.FS(nil)
	}
	return staticFS
}

// Router serves the JSON API and embedded web application.
type Router struct {
	cfg                 config.Config
	state               *system.StateStore
	manager             *compose.Manager
	containerList       containerLister
	containerOps        containerPower
	containerDeleter    containerDeleter
	containerLogs       containerLogReader
	containerDetails    containerInspector
	containerChecker    containerUpdateChecker
	containerUpdater    containerUpdater
	imports             importManager
	importComposeReader importComposeReader
	catalog             marketplace.Catalog
	mux                 *http.ServeMux
	static              http.Handler
	lanAccess           *LANAccess
	coreManager         CoreProxyManager
	auth                AuthStore
	setupLimiter        *auth.Limiter
	loginLimiter        *auth.Limiter
	caLimiter           *auth.Limiter
	updater             UpdaterClient
	checker             UpdateChecker
	updates             *updateBroker
}

// containerLister retrieves discovered Docker containers for inventory and telemetry.
type containerLister interface {
	List(context.Context) ([]docker.Container, error)
}

// containerPower performs non-destructive container lifecycle operations.
type containerPower interface {
	Start(context.Context, string) error
	Stop(context.Context, string) error
	Restart(context.Context, string) error
}

// containerDeleter removes single unmanaged or single-container imported containers.
type containerDeleter interface {
	Delete(context.Context, string) (docker.DeleteResult, error)
}

// containerLogReader fetches a bounded tail of logs for a single Docker container.
type containerLogReader interface {
	Logs(context.Context, string, bool) (string, bool, error)
}

// containerInspector reads inspection details and read-only Compose sources for a container.
type containerInspector interface {
	Details(context.Context, string) (docker.ContainerDetails, error)
	ReadContainerCompose(context.Context, string) (string, string, error)
}

// containerUpdateChecker runs registry digest checks for discovered containers and app stacks.
type containerUpdateChecker interface {
	CheckAllUpdates(context.Context) ([]docker.Container, error)
	CheckAppUpdates(context.Context, string) ([]docker.Container, error)
	RunUpdateScheduler(context.Context, time.Duration)
}

// containerUpdater refreshes a single container via docker compose pull && up -d --no-deps.
type containerUpdater interface {
	UpdateContainer(context.Context, string) error
}

// importManager lists, imports, and deletes Homestead-tracked Compose projects.
type importManager interface {
	ListImportedApps(context.Context) ([]docker.ImportedApp, error)
	DeleteImportedProject(context.Context, string) error
	Import(context.Context, string) (system.ImportedProject, string, error)
}

// importPreviewer is implemented by import managers that support dry-run import inspection.
type importPreviewer interface {
	ImportPreview(context.Context, string) (docker.ImportPreview, error)
}

// importComposeReader reads the stored normalized Compose document for an imported project.
type importComposeReader interface {
	ReadImportedCompose(string) (string, error)
}

// NewRouter creates the API router.
func NewRouter(cfg config.Config, state *system.StateStore, manager *compose.Manager, access ...*LANAccess) (*Router, error) {
	catalog, err := marketplace.Load(cfg.MarketplaceFile, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	lanAccessChecker := NewLANAccess(cfg, nil)
	if len(access) > 0 && access[0] != nil {
		lanAccessChecker = access[0]
	}
	dockerManager := docker.NewManager(cfg, state)
	sharedLocks := system.NewProjectLocks()
	dockerManager.SetProjectLocks(sharedLocks)
	if manager != nil {
		manager.SetProjectLocks(sharedLocks)
		manager.SetOnProjectUpdated(func(projectName string) {
			go dockerManager.InvalidateAndRefreshProject(projectName)
		})
	}
	router := &Router{
		cfg: cfg, state: state, manager: manager,
		containerList: dockerManager, containerOps: dockerManager, containerDeleter: dockerManager,
		containerLogs: dockerManager, containerDetails: dockerManager,
		containerChecker: dockerManager, containerUpdater: dockerManager,
		imports: dockerManager, importComposeReader: dockerManager,
		catalog: catalog, mux: http.NewServeMux(), lanAccess: lanAccessChecker,
		setupLimiter: auth.NewLimiter(5, 15*time.Minute),
		loginLimiter: auth.NewLimiter(10, 15*time.Minute),
		caLimiter:    auth.NewLimiter(30, time.Minute),
		updates:      newUpdateBroker(),
	}
	router.routes()
	return router, nil
}

// ConfigureUpdates attaches the privileged updater client and background manifest checker.
func (router *Router) ConfigureUpdates(client UpdaterClient, checker UpdateChecker) {
	router.updater = client
	router.checker = checker
}

// StartContainerUpdateScheduler starts the periodic registry digest check loop using the router's Docker manager.
func (router *Router) StartContainerUpdateScheduler(ctx context.Context, interval time.Duration) {
	if router.containerChecker == nil {
		return
	}
	go router.containerChecker.RunUpdateScheduler(ctx, interval)
}

// routes registers the API endpoints served by this router.
func (router *Router) routes() {
	router.mux.HandleFunc("GET /api/health", router.handleHealth)
	router.mux.HandleFunc("GET /api/system", router.handleSystem)
	router.mux.HandleFunc("POST /api/system/rename", router.handleRename)
	router.mux.HandleFunc("GET /api/settings", router.handleGetSettings)
	router.mux.HandleFunc("PATCH /api/settings", router.handlePatchSettings)
	router.mux.HandleFunc("GET /api/core/status", router.handleCoreStatus)
	router.mux.HandleFunc("POST /api/core/enable", router.handleCoreEnable)
	router.mux.HandleFunc("POST /api/core/disable", router.handleCoreDisable)
	router.mux.HandleFunc("POST /api/core/decouple", router.handleCoreDecouple)
	router.mux.HandleFunc("POST /api/core/safe-mode/enable", router.handleEnableSafeMode)
	router.mux.HandleFunc("POST /api/core/modes", router.handleUpdateCoreModes)
	router.mux.HandleFunc("POST /api/core/sso/enable", router.handleSSOEnable)
	router.mux.HandleFunc("POST /api/core/sso/disable", router.handleSSODisable)
	router.mux.HandleFunc("POST /api/core/system/{id}/promote", router.handlePromoteSystemApp)
	router.mux.HandleFunc("GET /api/core/ca.crt", router.handleCoreRootCA)
	router.mux.HandleFunc("GET /api/auth/status", router.handleAuthStatus)
	router.mux.HandleFunc("POST /api/auth/setup", router.handleAuthSetup)
	router.mux.HandleFunc("POST /api/auth/login", router.handleAuthLogin)
	router.mux.HandleFunc("GET /api/auth/oidc/login", router.handleAuthOIDCLogin)
	router.mux.HandleFunc("GET /api/auth/oidc/callback", router.handleAuthOIDCCallback)
	router.mux.HandleFunc("POST /api/auth/logout", router.handleAuthLogout)
	router.mux.HandleFunc("GET /api/auth/me", router.handleAuthMe)
	router.mux.HandleFunc("GET /api/auth/sessions", router.handleAuthListSessions)
	router.mux.HandleFunc("DELETE /api/auth/sessions/{id}", router.handleAuthRevokeSession)
	router.mux.HandleFunc("POST /api/auth/sessions/revoke-all", router.handleAuthRevokeAllSessions)
	router.mux.HandleFunc("POST /api/auth/password", router.handleAuthChangePassword)
	router.mux.HandleFunc("POST /api/auth/recovery/regenerate", router.handleAuthRegenerateRecovery)
	router.mux.HandleFunc("GET /api/updates/status", router.handleUpdateStatus)
	router.mux.HandleFunc("POST /api/updates/check", router.handleUpdateCheck)
	router.mux.HandleFunc("PATCH /api/updates/channel", router.handleUpdateChannel)
	router.mux.HandleFunc("POST /api/updates/apply", router.handleUpdateApply)
	router.mux.HandleFunc("POST /api/updates/rollback", router.handleUpdateRollback)
	router.mux.HandleFunc("GET /api/updates/events", router.handleUpdateEvents)
	router.mux.HandleFunc("GET /api/apps", router.handleApps)
	router.mux.HandleFunc("GET /api/imports", router.handleImports)
	router.mux.HandleFunc("GET /api/imports/{project}/compose", router.handleGetImportCompose)
	router.mux.HandleFunc("DELETE /api/imports/{project}", router.handleDeleteImport)
	router.mux.HandleFunc("GET /api/containers", router.handleContainers)
	router.mux.HandleFunc("POST /api/containers/check-updates", router.handleCheckContainerUpdates)
	router.mux.HandleFunc("POST /api/containers/{id}/start", router.handleStartContainer)
	router.mux.HandleFunc("POST /api/containers/{id}/stop", router.handleStopContainer)
	router.mux.HandleFunc("POST /api/containers/{id}/restart", router.handleRestartContainer)
	router.mux.HandleFunc("POST /api/containers/{id}/update", router.handleUpdateContainer)
	router.mux.HandleFunc("GET /api/containers/{id}/logs", router.handleContainerLogs)
	router.mux.HandleFunc("GET /api/containers/{id}/details", router.handleContainerDetails)
	router.mux.HandleFunc("GET /api/containers/{id}/compose", router.handleGetContainerCompose)
	router.mux.HandleFunc("DELETE /api/containers/{id}", router.handleDeleteContainer)
	router.mux.HandleFunc("GET /api/containers/{id}/import-preview", router.handleImportPreview)
	router.mux.HandleFunc("POST /api/containers/{id}/import", router.handleImportContainer)
	router.mux.HandleFunc("GET /api/apps/{name}/logs", router.handleAppLogs)
	router.mux.HandleFunc("GET /api/apps/{name}/compose", router.handleGetAppCompose)
	router.mux.HandleFunc("PUT /api/apps/{name}/compose", router.handleUpdateAppCompose)
	router.mux.HandleFunc("POST /api/apps/{name}/check-updates", router.handleCheckAppUpdates)
	router.mux.HandleFunc("POST /api/apps/{name}/update", router.handleUpdateApp)
	router.mux.HandleFunc("POST /api/apps/{name}/upgrade-marketplace", router.handleUpgradeMarketplaceApp)
	router.mux.HandleFunc("POST /api/apps/{name}/detach", router.handleDetachApp)
	router.mux.HandleFunc("POST /api/apps", router.handleDeploy)
	router.mux.HandleFunc("GET /api/marketplace", router.handleMarketplace)
	router.mux.HandleFunc("POST /api/marketplace/{id}/install", router.handleMarketplaceInstall)
	router.mux.HandleFunc("POST /api/apps/{name}/start", router.handleStart)
	router.mux.HandleFunc("POST /api/apps/{name}/stop", router.handleStop)
	router.mux.HandleFunc("POST /api/apps/{name}/restart", router.handleRestart)
	router.mux.HandleFunc("DELETE /api/apps/{name}", router.handleDelete)
	router.mux.HandleFunc("PATCH /api/apps/{name}/mdns", router.handleUpdateDomain)
	router.mux.HandleFunc("GET /api/telemetry", router.handleTelemetry)
}

// Static enables serving an embedded frontend build.
func (router *Router) Static(staticFS fs.FS) {
	router.static = http.FileServer(http.FS(staticFS))
}

// ServeHTTP checks request restrictions and authentication before dispatching API or static routes.
func (router *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !router.checkRequest(w, r) {
		return
	}
	if !router.requireAuth(w, r) {
		return
	}
	if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/assets/") {
		if router.static != nil {
			router.static.ServeHTTP(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "Homestead Manager"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") && (r.Method == http.MethodGet || r.Method == http.MethodHead) && isSPARoute(r.URL.Path) {
		if router.static != nil {
			spaReq := r.Clone(r.Context())
			spaURL := *r.URL
			spaURL.Path = "/"
			spaURL.RawPath = ""
			spaReq.URL = &spaURL
			router.static.ServeHTTP(w, spaReq)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "Homestead Manager"})
		return
	}
	router.mux.ServeHTTP(w, r)
}

// isSPARoute reports whether a path belongs to the client-side SolidJS router.
func isSPARoute(path string) bool {
	return path == "/marketplace" || strings.HasPrefix(path, "/marketplace/") ||
		path == "/settings" || strings.HasPrefix(path, "/settings/") ||
		strings.HasPrefix(path, "/apps/") ||
		strings.HasPrefix(path, "/containers/") ||
		path == "/updates" ||
		path == "/users" ||
		path == "/ca" ||
		path == "/login" ||
		path == "/setup"
}

// checkRequest applies the host, origin, and content-type restrictions.
func (router *Router) checkRequest(w http.ResponseWriter, r *http.Request) bool {
	host := requestHostname(r.Host)
	state := router.state.Snapshot()
	coreProxyEnabled := state.Settings.CoreProxy.TrustsLoopbackProxy()
	if !router.isAllowedRequestPortWithProxy(r, coreProxyEnabled) {
		writeServiceError(w, http.StatusForbidden, "host not allowed")
		return false
	}
	allowedHost := host == "localhost" || host == "127.0.0.1"
	serverName := state.ServerName
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	adminHost := host == system.ApplyLocalSuffix(serverName, router.cfg.LocalSuffix)+".local"
	allowedHost = allowedHost || adminHost
	if !allowedHost {
		if ip, ok := parseRequestIP(host); ok {
			networks, err := router.lanAccess.networks()
			if err != nil {
				writeInternalError(w, err)
				return false
			}
			allowedHost = isLocalLANIP(ip, networks)
		}
	}
	if !allowedHost {
		writeServiceError(w, http.StatusForbidden, "host not allowed")
		return false
	}
	if router.lanAccess != nil && coreProxyEnabled && len(r.Header.Values("X-Real-IP")) > 0 {
		remoteAddr := effectiveRemoteAddr(r.RemoteAddr, r.Header, coreProxyEnabled)
		allowed, err := router.lanAccess.isLANAdminRequest(host, remoteAddr, adminHost)
		if err != nil {
			writeInternalError(w, err)
			return false
		}
		if !allowed {
			writeServiceError(w, http.StatusForbidden, "admin access is restricted to the server's private LAN")
			return false
		}
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if !router.isAllowedOriginWithProxy(origin, r, coreProxyEnabled) {
			writeServiceError(w, http.StatusForbidden, "origin not allowed")
			return false
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			writeServiceError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return false
		}
	}
	return true
}

// isAllowedRequestPort ensures a request uses an omitted port or a configured listener port.
func (router *Router) isAllowedRequestPort(r *http.Request) bool {
	return router.isAllowedRequestPortWithProxy(r, router.state.Snapshot().Settings.CoreProxy.Enabled)
}

// isAllowedRequestPortWithProxy permits port 443 when the managed Caddy HTTPS proxy is enabled.
func (router *Router) isAllowedRequestPortWithProxy(r *http.Request, coreProxyEnabled bool) bool {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		if r.Host == "" {
			return false
		}
		if !strings.Contains(r.Host, ":") {
			if strings.HasPrefix(r.Host, "[") || strings.HasSuffix(r.Host, "]") {
				return false
			}
			return true
		}
		if strings.HasPrefix(r.Host, "[") && strings.HasSuffix(r.Host, "]") {
			_, ok := parseRequestIP(requestHostname(r.Host))
			return ok
		}
		_, ok := parseRequestIP(r.Host)
		return ok
	}
	if host == "" {
		return false
	}
	if port == "80" || (coreProxyEnabled && port == "443") {
		return true
	}
	apiPort := listenerPort(router.cfg.APIAddr)
	proxyPort := listenerPort(router.cfg.ProxyAddr)
	return port != "" &&
		((apiPort != "" && port == apiPort) || (proxyPort != "" && port == proxyPort))
}

// listenerPort extracts the port component from a listener address.
func listenerPort(address string) string {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return ""
	}
	return port
}

// isAllowedOrigin compares origin scheme and effective port with the request host.
func (router *Router) isAllowedOrigin(origin string, r *http.Request) bool {
	return router.isAllowedOriginWithProxy(origin, r, router.state.Snapshot().Settings.CoreProxy.Enabled)
}

// isAllowedOriginWithProxy trusts X-Forwarded-Proto: https only from loopback when Caddy is enabled.
func (router *Router) isAllowedOriginWithProxy(origin string, r *http.Request, coreProxyEnabled bool) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" ||
		parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if coreProxyEnabled && requestIP(r.RemoteAddr).IsLoopback() {
		protos := r.Header.Values("X-Forwarded-Proto")
		if len(protos) == 1 && strings.EqualFold(strings.TrimSpace(protos[0]), "https") {
			scheme = "https"
		}
	}
	if parsed.Scheme != scheme {
		return false
	}
	originHost := requestHostname(parsed.Host)
	requestHost := requestHostname(r.Host)
	if originHost != requestHost {
		return false
	}

	originPort := parsed.Port()
	if originPort == "" {
		if scheme == "http" {
			originPort = "80"
		} else {
			originPort = "443"
		}
	}
	_, requestPort, err := net.SplitHostPort(r.Host)
	if err != nil {
		requestPort = ""
	}
	if requestPort == "" {
		if scheme == "http" {
			requestPort = "80"
		} else {
			requestPort = "443"
		}
	}
	return originPort == requestPort
}

// systemResponse is the JSON representation returned by GET /api/system.
type systemResponse struct {
	ServerName      string   `json:"server_name"`
	IsConfigured    bool     `json:"is_configured"`
	Hostnames       []string `json:"hostnames"`
	DockerReachable bool     `json:"docker_reachable"`
	Version         string   `json:"version"`
	Commit          string   `json:"commit"`
	BuildTime       string   `json:"build_time"`
	UpdateChannel   string   `json:"update_channel"`
	LocalSuffix     string   `json:"local_suffix,omitempty"`
}

// handleSystem returns persistent settings and current Docker reachability.
func (router *Router) handleSystem(w http.ResponseWriter, r *http.Request) {
	state := router.state.Snapshot()
	info := buildinfo.Current()
	writeJSON(w, http.StatusOK, systemResponse{
		ServerName: state.ServerName, IsConfigured: state.IsConfigured,
		Hostnames: buildHostnames(state, router.cfg.LocalSuffix), DockerReachable: dockerReachable(router.cfg.DockerHost),
		Version: info.Version, Commit: info.Commit, BuildTime: info.BuildTime,
		UpdateChannel: router.activeUpdateChannel(), LocalSuffix: router.cfg.LocalSuffix,
	})
}

// renameRequest contains the new server label supplied to the rename endpoint.
type renameRequest struct {
	ServerName string `json:"server_name"`
}

// Validate ensures the requested server name is a safe DNS label.
func (request renameRequest) Validate() error {
	if !system.IsValidDNSLabel(request.ServerName) {
		return errors.New("server_name must be a lowercase DNS label")
	}
	return nil
}

// handleRename validates and persists a new server name.
func (router *Router) handleRename(w http.ResponseWriter, r *http.Request) {
	request, err := decodeJSON[renameRequest](w, r)
	if err != nil {
		return
	}
	if err := request.Validate(); err != nil {
		writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := router.state.RenameServer(request.ServerName); err != nil {
		if errors.Is(err, system.ErrSafeModeLocked) {
			writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before changing the server hostname")
			return
		}
		writeInternalError(w, err)
		return
	}
	router.handleSystem(w, r)
}

// appResponse is the JSON representation of one managed application.
type appResponse struct {
	AppName                     string `json:"app_name"`
	Domain                      string `json:"domain"`
	Port                        int    `json:"port"`
	Status                      string `json:"status"`
	LastError                   string `json:"last_error"`
	UpdateError                 string `json:"update_error,omitempty"`
	OperationInProgress         bool   `json:"operation_in_progress"`
	Source                      string `json:"source,omitempty"`
	Origin                      string `json:"origin,omitempty"`
	ComposeProject              string `json:"compose_project,omitempty"`
	OriginalComposeFile         string `json:"original_compose_file,omitempty"`
	RestartPolicy               string `json:"restart_policy,omitempty"`
	MarketplaceID               string `json:"marketplace_id,omitempty"`
	MarketplaceVersion          string `json:"marketplace_version,omitempty"`
	MarketplaceLatestVersion    string `json:"marketplace_latest_version,omitempty"`
	MarketplaceUpgradeAvailable bool   `json:"marketplace_upgrade_available,omitempty"`
	RequireSSO                  bool   `json:"require_sso,omitempty"`
}

// handleApps returns summaries for all persisted application stacks.
func (router *Router) handleApps(w http.ResponseWriter, r *http.Request) {
	state := router.state.Snapshot()
	apps := make([]appResponse, 0, len(state.Apps))
	for name, app := range state.Apps {
		source := app.Source
		if source == "" {
			source = "custom"
		}
		origin := app.Origin
		if origin == "" {
			if source == "marketplace" {
				origin = "marketplace"
			} else {
				origin = "deploy"
			}
		}
		resp := appResponse{
			AppName: name, Domain: app.Domain, Port: app.Port,
			Status: app.Status, LastError: app.LastError,
			UpdateError:         app.UpdateError,
			OperationInProgress: router.manager.IsBusy(name),
			Source:              source,
			Origin:              origin,
			ComposeProject:      system.EffectiveComposeProject(name, app),
			OriginalComposeFile: app.OriginalComposeFile,
			RestartPolicy:       router.manager.ReadRestartPolicy(name),
			MarketplaceID:       app.MarketplaceID,
			MarketplaceVersion:  app.MarketplaceVersion,
			RequireSSO:          app.RequireSSO,
		}
		if source == "marketplace" && app.MarketplaceID != "" {
			if entry, found := router.catalog.Find(app.MarketplaceID); found {
				resp.MarketplaceLatestVersion = entry.Version
				resp.MarketplaceUpgradeAvailable = marketplace.IsNewerVersion(app.MarketplaceVersion, entry.Version)
			}
		}
		apps = append(apps, resp)
	}
	writeJSON(w, http.StatusOK, apps)
}

// handleImports returns imported Compose projects with their current container counts.
func (router *Router) handleImports(w http.ResponseWriter, r *http.Request) {
	imports, err := router.imports.ListImportedApps(r.Context())
	if err != nil {
		slog.Error("could not list imported Compose projects", "error", err)
		if errors.Is(err, docker.ErrDockerUnavailable) {
			writeServiceError(w, http.StatusServiceUnavailable, "Docker container listing is unavailable")
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, imports)
}

// handleGetImportCompose returns the stored normalized Compose file for an imported project (read-only).
func (router *Router) handleGetImportCompose(w http.ResponseWriter, r *http.Request) {
	document, err := router.importComposeReader.ReadImportedCompose(r.PathValue("project"))
	if err != nil {
		switch {
		case errors.Is(err, docker.ErrContainerNotFound):
			writeServiceError(w, http.StatusNotFound, "imported project not found")
		case errors.Is(err, docker.ErrInvalidCompose):
			writeServiceError(w, http.StatusUnprocessableEntity, "stored Compose file exceeds size limit")
		default:
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, compose.ComposeFile{
		Compose:        document,
		Source:         "imported",
		Writable:       false,
		ReadOnlyReason: "Imported project — edit the original file on disk",
	})
}

// handleDeleteImport removes an imported project's containers and Homestead record.
func (router *Router) handleDeleteImport(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	if err := router.imports.DeleteImportedProject(r.Context(), project); err != nil {
		if errors.Is(err, docker.ErrContainerNotFound) {
			writeServiceError(w, http.StatusNotFound, "imported project not found")
			return
		}
		writeDockerError(w, err, "could not delete imported Compose project", "project", project)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deleted"})
}

// handleDeleteContainer removes a single unmanaged or single-container imported container,
// or delegates a single-container Homestead app deletion to compose.Manager.
// checkSafeModeCoreProtection fails closed under Safe Mode when a lifecycle or delete call
// targets docker-socket-proxy or the fixed homestead-caddy / homestead-rauthy containers.
func (router *Router) checkSafeModeCoreProtection(w http.ResponseWriter, r *http.Request, id, action string) bool {
	safeMode := router.state.Snapshot().Settings.SafeMode
	if router.containerList == nil {
		if safeMode {
			writeServiceError(w, http.StatusServiceUnavailable, "could not verify Safe Mode container protection")
			return false
		}
		return true
	}
	containers, listErr := router.containerList.List(r.Context())
	if listErr != nil {
		if safeMode {
			writeDockerError(w, listErr, "could not verify Safe Mode container protection", "container_id", id)
			return false
		}
		return true
	}
	for _, c := range containers {
		if c.ID == id || strings.HasPrefix(c.ID, id) {
			name := strings.TrimPrefix(c.Name, "/")
			if strings.HasPrefix(name, "homestead-docker-socket-proxy") {
				var verb string
				switch action {
				case "stop":
					verb = "stopped"
				case "restart":
					verb = "restarted"
				case "remove":
					verb = "removed"
				default:
					verb = action + "d"
				}
				writeServiceError(w, http.StatusForbidden, "docker-socket-proxy is a required system container and cannot be "+verb)
				return false
			}
			if name == core.CaddyContainerName || name == "homestead-rauthy" {
				appID := "caddy"
				if name == "homestead-rauthy" {
					appID = "rauthy"
				}
				if safeMode {
					writeServiceError(w, http.StatusForbidden, "Safe Mode protects "+name+"; turn off Safe Mode in Settings -> Security & Core to "+action+" it")
					return false
				}
				if promotedApp, promoted := router.state.Snapshot().Apps[appID]; !promoted || promotedApp.Origin != "system" {
					writeServiceError(w, http.StatusForbidden, "Migrate "+appID+" from System to Marketplace before modifying or removing it")
					return false
				}
			}
			break
		}
	}
	return true
}

func (router *Router) handleDeleteContainer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !router.checkSafeModeCoreProtection(w, r, id, "remove") {
		return
	}
	result, err := router.containerDeleter.Delete(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "Docker container delete failed", "container_id", id)
		return
	}
	if result.DelegatedAppName != "" {
		if err := router.manager.Delete(result.DelegatedAppName); err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "deleting"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deleted"})
}

// handleContainers returns all discovered Docker containers and their origin.
func (router *Router) handleContainers(w http.ResponseWriter, r *http.Request) {
	containers, err := router.containerList.List(r.Context())
	if err != nil {
		slog.Error("could not list Docker containers", "error", err)
		if errors.Is(err, docker.ErrDockerUnavailable) {
			writeServiceError(
				w,
				http.StatusServiceUnavailable,
				"Docker container listing is unavailable. Check that the socket proxy is running and allows container listing.",
			)
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, containers)
}

// handleStartContainer starts any discovered container by its Docker ID.
func (router *Router) handleStartContainer(w http.ResponseWriter, r *http.Request) {
	router.containerLifecycle(w, r, router.containerOps.Start)
}

// handleStopContainer stops any discovered non-protected container by its Docker ID.
func (router *Router) handleStopContainer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !router.checkSafeModeCoreProtection(w, r, id, "stop") {
		return
	}
	router.containerLifecycle(w, r, router.containerOps.Stop)
}

// handleRestartContainer restarts any discovered non-protected container by its Docker ID.
func (router *Router) handleRestartContainer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !router.checkSafeModeCoreProtection(w, r, id, "restart") {
		return
	}
	router.containerLifecycle(w, r, router.containerOps.Restart)
}

// containerLifecycle applies a container lifecycle operation and writes its HTTP response.
func (router *Router) containerLifecycle(
	w http.ResponseWriter,
	r *http.Request,
	operation func(context.Context, string) error,
) {
	id := r.PathValue("id")
	if err := operation(r.Context(), id); err != nil {
		writeDockerError(w, err, "Docker container operation failed", "container_id", id)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

// handleImportPreview inspects a Compose-backed Foreign container without modifying state.
func (router *Router) handleImportPreview(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before importing foreign containers")
		return
	}
	previewer, ok := router.imports.(importPreviewer)
	if !ok {
		writeServiceError(w, http.StatusServiceUnavailable, "import preview is not configured")
		return
	}
	id := r.PathValue("id")
	preview, err := previewer.ImportPreview(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "could not preview Docker Compose import", "container_id", id)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// handleImportContainer copies an existing, valid Compose project into Homestead Managed apps.
func (router *Router) handleImportContainer(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before importing foreign containers")
		return
	}
	id := r.PathValue("id")
	project, projectName, err := router.imports.Import(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "could not import Docker Compose project", "container_id", id)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		"status": "imported", "project_name": projectName, "app_name": project.AppName,
	})
}

// appLogsResponse contains bounded log text and indicates whether it was truncated.
type appLogsResponse struct {
	Logs      string `json:"logs"`
	Truncated bool   `json:"truncated"`
}

// handleContainerDetails returns non-secret inspection details for one container.
func (router *Router) handleContainerDetails(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	details, err := router.containerDetails.Details(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "could not inspect Docker container details", "container_id", id)
		return
	}
	writeJSON(w, http.StatusOK, details)
}

// handleGetContainerCompose returns the read-only Compose source for an unmanaged container, or blank if unavailable.
func (router *Router) handleGetContainerCompose(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	document, reason, err := router.containerDetails.ReadContainerCompose(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "could not read Docker container Compose", "container_id", id)
		return
	}
	writeJSON(w, http.StatusOK, compose.ComposeFile{
		Compose:        document,
		Source:         "foreign",
		Writable:       false,
		ReadOnlyReason: reason,
	})
}

// handleContainerLogs returns a bounded tail of combined logs for any container by Docker ID.
func (router *Router) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	timestamps := r.URL.Query().Get("timestamps") == "true"
	logs, truncated, err := router.containerLogs.Logs(r.Context(), id, timestamps)
	if err != nil {
		writeDockerError(w, err, "could not read Docker container logs", "container_id", id)
		return
	}
	writeJSON(w, http.StatusOK, appLogsResponse{Logs: logs, Truncated: truncated})
}

// handleAppLogs returns a bounded tail of an application's Compose logs.
func (router *Router) handleAppLogs(w http.ResponseWriter, r *http.Request) {
	timestamps := r.URL.Query().Get("timestamps") == "true"
	logs, truncated, err := router.manager.Logs(r.Context(), r.PathValue("name"), timestamps)
	if err != nil {
		if errors.Is(err, compose.ErrNotFound) {
			writeManagerError(w, err)
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, appLogsResponse{Logs: logs, Truncated: truncated})
}

// handleGetAppCompose returns an app's stored Compose YAML and editability metadata.
func (router *Router) handleGetAppCompose(w http.ResponseWriter, r *http.Request) {
	file, err := router.manager.ReadCompose(r.PathValue("name"))
	if err != nil {
		if errors.Is(err, compose.ErrNotFound) {
			writeManagerError(w, err)
			return
		}
		writeInternalError(w, err)
		return
	}
	if file.Writable && router.state.Snapshot().Settings.SafeMode {
		file.Writable = false
		file.ReadOnlyReason = "Safe Mode is enabled — turn off Safe Mode to edit Compose files"
	}
	writeJSON(w, http.StatusOK, file)
}

// updateComposeRequest contains the replacement Compose YAML submitted by PUT /api/apps/{name}/compose.
type updateComposeRequest struct {
	Compose string `json:"compose"`
}

// handleUpdateAppCompose validates and asynchronously applies an updated Compose file for a Managed app.
func (router *Router) handleUpdateAppCompose(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before editing Compose files")
		return
	}
	request, err := decodeJSON[updateComposeRequest](w, r)
	if err != nil {
		return
	}
	if err := router.manager.UpdateCompose(r.PathValue("name"), request.Compose); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "updating"})
}

// handleDeploy validates a Compose request and schedules its deployment.
func (router *Router) handleDeploy(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before deploying custom Compose stacks")
		return
	}
	request, err := decodeJSON[compose.DeployRequest](w, r)
	if err != nil {
		return
	}
	if err := router.manager.Deploy(request); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deploying"})
}

// handleMarketplace returns the approved app listings without their Compose templates.
func (router *Router) handleMarketplace(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, router.catalog.Apps)
}

// handleMarketplaceInstall deploys an app selected from the local approved catalog.
func (router *Router) handleMarketplaceInstall(w http.ResponseWriter, r *http.Request) {
	app, exists := router.catalog.Find(r.PathValue("id"))
	if !exists {
		writeServiceError(w, http.StatusNotFound, "marketplace app not found")
		return
	}
	if _, installed := router.state.Snapshot().Apps[app.AppName]; installed {
		writeServiceError(w, http.StatusConflict, "app is already installed")
		return
	}
	request := compose.DeployRequest{
		AppName: app.AppName,
		Compose: app.Compose,
		Domain:  app.Domain,
		Port:    app.Port,
	}
	meta := compose.AppMetadata{
		Source:             "marketplace",
		MarketplaceID:      app.ID,
		MarketplaceVersion: app.Version,
	}
	if err := router.manager.DeployWithMetadata(request, meta); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"status":   "deploying",
		"app_name": app.AppName,
	})
}

// handleStart schedules an application start operation.
func (router *Router) handleStart(w http.ResponseWriter, r *http.Request) {
	router.lifecycle(w, r, router.manager.Start)
}

// handleStop schedules an application stop operation.
func (router *Router) handleStop(w http.ResponseWriter, r *http.Request) {
	router.lifecycle(w, r, router.manager.Stop)
}

// handleCheckContainerUpdates checks remote registry digests for all updatable containers.
func (router *Router) handleCheckContainerUpdates(w http.ResponseWriter, r *http.Request) {
	containers, err := router.containerChecker.CheckAllUpdates(r.Context())
	if err != nil {
		slog.Error("could not check container updates", "error", err)
		if errors.Is(err, docker.ErrDockerUnavailable) {
			writeServiceError(w, http.StatusServiceUnavailable, "Docker container update check is unavailable")
			return
		}
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, containers)
}

// handleCheckAppUpdates checks remote registry digests for containers in one managed app stack.
func (router *Router) handleCheckAppUpdates(w http.ResponseWriter, r *http.Request) {
	containers, err := router.containerChecker.CheckAppUpdates(r.Context(), r.PathValue("name"))
	if err != nil {
		switch {
		case errors.Is(err, docker.ErrContainerNotFound):
			writeServiceError(w, http.StatusNotFound, "app containers not found")
		case errors.Is(err, docker.ErrDockerUnavailable):
			writeServiceError(w, http.StatusServiceUnavailable, "Docker container update check is unavailable")
		default:
			slog.Error("could not check app updates", "app", r.PathValue("name"), "error", err)
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, containers)
}

// handleUpdateContainer asynchronously refreshes a single container via docker compose pull && up -d --no-deps.
func (router *Router) handleUpdateContainer(w http.ResponseWriter, r *http.Request) {
	if err := router.containerUpdater.UpdateContainer(r.Context(), r.PathValue("id")); err != nil {
		switch {
		case errors.Is(err, docker.ErrInvalidContainerID):
			writeServiceError(w, http.StatusBadRequest, "invalid container ID")
		case errors.Is(err, docker.ErrContainerNotFound):
			writeServiceError(w, http.StatusNotFound, "container not found")
		case errors.Is(err, docker.ErrUpdateNotAllowed):
			writeServiceError(w, http.StatusConflict, err.Error())
		case errors.Is(err, docker.ErrUpdateInProgress):
			writeServiceError(w, http.StatusConflict, "update already in progress for this Compose project")
		case errors.Is(err, docker.ErrDockerUnavailable):
			writeServiceError(w, http.StatusServiceUnavailable, "Docker container update is unavailable")
		default:
			slog.Error("could not start container update", "container_id", r.PathValue("id"), "error", err)
			writeInternalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "updating"})
}

// handleUpdateApp asynchronously pulls and recreates a Managed app stack.
func (router *Router) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before updating Managed apps")
		return
	}
	if err := router.manager.Update(r.PathValue("name")); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "updating"})
}

// handleUpgradeMarketplaceApp asynchronously replaces a Marketplace app's Compose file from the catalog.
func (router *Router) handleUpgradeMarketplaceApp(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	app, exists := router.state.Snapshot().Apps[name]
	if !exists {
		writeServiceError(w, http.StatusNotFound, "app not found")
		return
	}
	if app.Source != "marketplace" {
		writeServiceError(w, http.StatusConflict, compose.ErrNotMarketplace.Error())
		return
	}
	entry, found := router.catalog.Find(app.MarketplaceID)
	if !found {
		writeServiceError(w, http.StatusNotFound, "marketplace catalog entry not found")
		return
	}
	if !marketplace.IsNewerVersion(app.MarketplaceVersion, entry.Version) {
		writeServiceError(w, http.StatusConflict, "app is already up to date with the Marketplace catalog")
		return
	}
	if err := router.manager.UpgradeMarketplace(name, entry.Compose, entry.ID, entry.Version); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"status":  "updating",
		"version": entry.Version,
	})
}

// handleDetachApp migrates a Marketplace app into a Managed app (one-way).
func (router *Router) handleDetachApp(w http.ResponseWriter, r *http.Request) {
	if router.state.Snapshot().Settings.SafeMode {
		writeServiceError(w, http.StatusForbidden, "turn off Safe Mode before migrating apps to Managed")
		return
	}
	if err := router.manager.Detach(r.PathValue("name")); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "detached", "source": "custom"})
}

// handleRestart schedules an application restart operation.
func (router *Router) handleRestart(w http.ResponseWriter, r *http.Request) {
	router.lifecycle(w, r, router.manager.Restart)
}

// lifecycle applies a start or stop operation and writes its HTTP result.
func (router *Router) lifecycle(w http.ResponseWriter, r *http.Request, operation func(string) error) {
	name := r.PathValue("name")
	if err := operation(name); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

// handleDelete schedules removal of an application's containers and state.
func (router *Router) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := router.manager.Delete(r.PathValue("name")); err != nil {
		writeManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deleting"})
}

// updateDomainRequest contains an app's requested local domain, port, and optional SSO toggle.
type updateDomainRequest struct {
	Domain     string `json:"domain"`
	Port       int    `json:"port"`
	RequireSSO *bool  `json:"require_sso"`
}

// handleUpdateDomain validates and persists an app's route metadata.
func (router *Router) handleUpdateDomain(w http.ResponseWriter, r *http.Request) {
	request, err := decodeJSON[updateDomainRequest](w, r)
	if err != nil {
		return
	}
	name := r.PathValue("name")
	if err := router.manager.UpdateDomain(name, request.Domain, request.Port); err != nil {
		writeManagerError(w, err)
		return
	}
	if request.RequireSSO != nil {
		if err := router.manager.UpdateAppSSO(name, *request.RequireSSO); err != nil {
			writeManagerError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// decodeJSON size-limits a request body, rejects unknown fields, and rejects trailing tokens.
func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var result T
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeServiceError(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			writeServiceError(w, http.StatusBadRequest, "invalid JSON payload")
		}
		var zero T
		return zero, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeServiceError(w, http.StatusBadRequest, "invalid JSON payload")
		var zero T
		return zero, errors.New("unexpected trailing JSON data")
	}
	return result, nil
}

// writeJSON encodes a JSON response with the supplied HTTP status.
func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// writeServiceError writes the standard structured error response.
func writeServiceError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]string{"code": http.StatusText(status), "message": message},
	})
}

// writeInternalError hides internal details from API clients.
func writeInternalError(w http.ResponseWriter, err error) {
	slog.Error("internal error", "error", err)
	writeServiceError(w, http.StatusInternalServerError, "internal error")
}

// writeManagerError maps known manager errors to their HTTP status codes.
func writeManagerError(w http.ResponseWriter, err error) {
	if errors.Is(err, compose.ErrConflict) {
		writeServiceError(w, http.StatusConflict, "operation already in progress")
		return
	}
	if errors.Is(err, compose.ErrReadOnly) {
		writeServiceError(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, compose.ErrNotMarketplace) {
		writeServiceError(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, compose.ErrNotFound) {
		writeServiceError(w, http.StatusNotFound, "app not found")
		return
	}
	writeServiceError(w, http.StatusUnprocessableEntity, err.Error())
}

// writeDockerError maps known docker.Manager sentinel errors to HTTP responses.
func writeDockerError(w http.ResponseWriter, err error, logMessage string, logArgs ...any) {
	switch {
	case errors.Is(err, docker.ErrInvalidContainerID):
		writeServiceError(w, http.StatusBadRequest, "invalid container ID")
	case errors.Is(err, docker.ErrContainerNotFound):
		writeServiceError(w, http.StatusNotFound, "container not found")
	case errors.Is(err, docker.ErrProtectedContainer):
		writeServiceError(w, http.StatusConflict, "Homestead infrastructure containers are protected")
	case errors.Is(err, docker.ErrPartOfStack):
		writeServiceError(w, http.StatusConflict, "container belongs to a multi-container stack; delete the whole app instead")
	case errors.Is(err, docker.ErrAlreadyManaged):
		writeServiceError(w, http.StatusConflict, "Compose project is already managed")
	case errors.Is(err, docker.ErrConflict):
		writeServiceError(w, http.StatusConflict, "operation already in progress")
	case errors.Is(err, docker.ErrNotImportable):
		writeServiceError(w, http.StatusUnprocessableEntity, "container has no accessible Compose file")
	case errors.Is(err, docker.ErrInvalidCompose):
		writeServiceError(w, http.StatusUnprocessableEntity, "Compose project is not valid")
	case errors.Is(err, docker.ErrDockerUnavailable):
		writeServiceError(w, http.StatusServiceUnavailable, "Docker container operation is unavailable")
	default:
		args := append(logArgs, "error", err)
		slog.Error(logMessage, args...)
		writeInternalError(w, err)
	}
}

const dockerProbeTimeout = 3 * time.Second

// dockerReachable checks whether the Docker CLI can query the configured endpoint within a bounded timeout.
func dockerReachable(dockerHost string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), dockerProbeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "docker", "info")
	command.Env = config.DockerEnv(dockerHost)
	return command.Run() == nil
}

// handleTelemetry streams periodic full container snapshots over SSE.
func (router *Router) handleTelemetry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeServiceError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	sendSnapshot := func() {
		snapshot, err := router.telemetrySnapshot(r.Context())
		if err != nil {
			slog.Error("could not read Docker telemetry snapshot", "error", err)
			return
		}
		payload, err := json.Marshal(snapshot)
		if err != nil {
			slog.Error("could not encode Docker telemetry snapshot", "error", err)
			return
		}
		if err := writeSSEData(w, flusher, payload); err != nil {
			return
		}
	}
	sendSnapshot()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			sendSnapshot()
		case <-heartbeat.C:
			if err := writeSSEKeepalive(w, flusher); err != nil {
				return
			}
		}
	}
}

// telemetrySnapshot streams the same origin-inclusive set exposed by the REST API.
func (router *Router) telemetrySnapshot(ctx context.Context) ([]docker.Container, error) {
	return router.containerList.List(ctx)
}
