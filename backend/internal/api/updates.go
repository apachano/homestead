package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/config"
	"homestead/internal/updater"
)

// UpdaterClient is the API-facing subset of the privileged homestead-updater client.
type UpdaterClient interface {
	Status(ctx context.Context) (updater.StatusSnapshot, error)
	StreamAction(ctx context.Context, req updater.Request, onEvent func(updater.ProgressEvent)) (updater.StatusSnapshot, error)
}

// UpdateChecker is the API-facing subset of the background release manifest checker.
type UpdateChecker interface {
	CheckNow(ctx context.Context) (*updater.AvailableUpdate, error)
	CachedStatus() (*updater.AvailableUpdate, *time.Time, string)
	SetChannel(channel string, manifestURL string)
}

// updateBroker fans out progress events to connected SSE clients safely.
type updateBroker struct {
	mutex     sync.RWMutex
	clients   map[chan updater.ProgressEvent]struct{}
	lastEvent *updater.ProgressEvent
	running   bool
}

// newUpdateBroker creates an update progress broker.
func newUpdateBroker() *updateBroker {
	return &updateBroker{clients: make(map[chan updater.ProgressEvent]struct{})}
}

// subscribe registers a buffered client channel and returns an unsubscribe cleanup function.
func (broker *updateBroker) subscribe() (<-chan updater.ProgressEvent, *updater.ProgressEvent, func()) {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	channel := make(chan updater.ProgressEvent, 16)
	broker.clients[channel] = struct{}{}
	var last *updater.ProgressEvent
	if broker.lastEvent != nil {
		copied := *broker.lastEvent
		last = &copied
	}
	unsubscribe := func() {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		if _, exists := broker.clients[channel]; exists {
			delete(broker.clients, channel)
			close(channel)
		}
	}
	return channel, last, unsubscribe
}

// publish broadcasts a progress event without blocking slow subscribers.
func (broker *updateBroker) publish(event updater.ProgressEvent) {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	copied := event
	broker.lastEvent = &copied
	for channel := range broker.clients {
		select {
		case channel <- event:
		default:
		}
	}
}

// beginOperation marks an update/rollback running if none is currently active.
func (broker *updateBroker) beginOperation() bool {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	if broker.running {
		return false
	}
	broker.running = true
	return true
}

// endOperation clears the in-flight operation flag.
func (broker *updateBroker) endOperation() {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	broker.running = false
}

// isRunning reports whether an update or rollback goroutine is active.
func (broker *updateBroker) isRunning() bool {
	broker.mutex.RLock()
	defer broker.mutex.RUnlock()
	return broker.running
}

// healthResponse mirrors updater.HealthSnapshot returned by GET /api/health.
type healthResponse struct {
	Status           string `json:"status"`
	Version          string `json:"version"`
	Commit           string `json:"commit"`
	StateLoaded      bool   `json:"state_loaded"`
	DockerReachable  bool   `json:"docker_reachable"`
	ActiveOperations int    `json:"active_operations"`
}

// updateStatusResponse is returned by GET /api/updates/status.
type updateStatusResponse struct {
	CurrentVersion   string                   `json:"current_version"`
	PreviousVersion  string                   `json:"previous_version"`
	UpdateChannel    string                   `json:"update_channel"`
	UpdatesEnabled   bool                     `json:"updates_enabled"`
	UpdaterAvailable bool                     `json:"updater_available"`
	InProgress       bool                     `json:"in_progress"`
	ActiveOperations []string                 `json:"active_operations"`
	AvailableUpdate  *updater.AvailableUpdate `json:"available_update,omitempty"`
	LastResult       *updater.LastResult      `json:"last_result,omitempty"`
	LastCheckedAt    *time.Time               `json:"last_checked_at,omitempty"`
	CheckError       string                   `json:"check_error,omitempty"`
}

// applyUpdateRequest specifies the target version requested by POST /api/updates/apply.
type applyUpdateRequest struct {
	Version string `json:"version"`
}

// updateChannelRequest specifies the release channel selected via PATCH /api/updates/channel.
type updateChannelRequest struct {
	Channel string `json:"channel"`
}

// activeUpdateChannel returns the persisted channel when valid, otherwise startup config.
func (router *Router) activeUpdateChannel() string {
	if saved := router.state.Snapshot().UpdateChannel; saved == "stable" || saved == "beta" {
		return saved
	}
	return router.cfg.UpdateChannel
}

// manifestURLForChannel resolves the default manifest URL unless a custom mirror is configured.
func (router *Router) manifestURLForChannel(channel string) string {
	if router.cfg.UpdateManifestURL == "" ||
		router.cfg.UpdateManifestURL == config.DefaultUpdateManifestURL ||
		router.cfg.UpdateManifestURL == config.DefaultBetaUpdateManifestURL {
		return config.DefaultManifestURLForChannel(channel)
	}
	return router.cfg.UpdateManifestURL
}

// handleHealth reports local readiness, build version, Docker reachability, and active ops.
func (router *Router) handleHealth(w http.ResponseWriter, _ *http.Request) {
	info := buildinfo.Current()
	active := router.manager.ActiveOperations()
	writeJSON(w, http.StatusOK, healthResponse{
		Status:           "ok",
		Version:          info.Version,
		Commit:           info.Commit,
		StateLoaded:      router.state != nil,
		DockerReachable:  dockerReachable(router.cfg.DockerHost),
		ActiveOperations: len(active),
	})
}

// handleUpdateStatus merges privileged updater state with the cached manifest check.
func (router *Router) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	info := buildinfo.Current()
	response := updateStatusResponse{
		CurrentVersion:   info.Version,
		UpdateChannel:    router.activeUpdateChannel(),
		UpdatesEnabled:   router.cfg.UpdateEnabled,
		ActiveOperations: router.manager.ActiveOperations(),
		InProgress:       router.updates.isRunning(),
	}
	if router.updater != nil {
		snap, err := router.updater.Status(r.Context())
		if err == nil {
			response.UpdaterAvailable = snap.UpdaterAvailable
			if snap.CurrentVersion != "" {
				response.CurrentVersion = snap.CurrentVersion
			}
			response.PreviousVersion = snap.PreviousVersion
			response.LastResult = snap.LastResult
		} else if !errors.Is(err, updater.ErrUpdaterUnavailable) {
			slog.Warn("could not read updater status", "error", err)
		}
	}
	if router.checker != nil {
		available, checkedAt, checkErr := router.checker.CachedStatus()
		response.AvailableUpdate = available
		response.LastCheckedAt = checkedAt
		response.CheckError = checkErr
	}
	writeJSON(w, http.StatusOK, response)
}

// requireUpdatesEnabled writes a 409 error and returns false when self-updates are disabled.
func (router *Router) requireUpdatesEnabled(w http.ResponseWriter) bool {
	if !router.cfg.UpdateEnabled {
		writeServiceError(w, http.StatusConflict, "updates are disabled on this server")
		return false
	}
	return true
}

// handleUpdateCheck triggers an immediate signed manifest check.
func (router *Router) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !router.requireUpdatesEnabled(w) {
		return
	}
	if router.checker == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "update checker is not configured")
		return
	}
	if _, err := router.checker.CheckNow(r.Context()); err != nil {
		slog.Warn("manual update check failed", "error", err)
	}
	router.handleUpdateStatus(w, r)
}

// handleUpdateChannel persists a new update channel and triggers an immediate check.
func (router *Router) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	if !router.requireUpdatesEnabled(w) {
		return
	}
	if router.updates.isRunning() {
		writeServiceError(w, http.StatusConflict, "cannot change update channel while an update is in progress")
		return
	}
	request, err := decodeJSON[updateChannelRequest](w, r)
	if err != nil {
		return
	}
	if request.Channel != "stable" && request.Channel != "beta" {
		writeServiceError(w, http.StatusUnprocessableEntity, "channel must be stable or beta")
		return
	}
	if err := router.state.SetUpdateChannel(request.Channel); err != nil {
		writeInternalError(w, err)
		return
	}
	if router.checker != nil {
		router.checker.SetChannel(request.Channel, router.manifestURLForChannel(request.Channel))
		if _, err := router.checker.CheckNow(r.Context()); err != nil {
			slog.Warn("update check after channel change failed", "channel", request.Channel, "error", err)
		}
	}
	router.handleUpdateStatus(w, r)
}

// handleUpdateApply initiates a signed manager update via homestead-updater.
func (router *Router) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if !router.requireUpdatesEnabled(w) {
		return
	}
	request, err := decodeJSON[applyUpdateRequest](w, r)
	if err != nil {
		return
	}
	if request.Version == "" {
		writeServiceError(w, http.StatusUnprocessableEntity, "version is required")
		return
	}
	if _, err := updater.NormalizeVersion(request.Version); err != nil {
		writeServiceError(w, http.StatusUnprocessableEntity, "invalid version format")
		return
	}
	router.startUpdaterAction(w, updater.Request{
		Action:  "apply",
		Version: request.Version,
		Channel: router.activeUpdateChannel(),
	})
}

// handleUpdateRollback initiates a rollback to the previous verified release.
func (router *Router) handleUpdateRollback(w http.ResponseWriter, _ *http.Request) {
	router.startUpdaterAction(w, updater.Request{Action: "rollback"})
}

// startUpdaterAction validates preconditions and dispatches an async updater socket call.
func (router *Router) startUpdaterAction(w http.ResponseWriter, req updater.Request) {
	if router.updater == nil {
		writeServiceError(w, http.StatusServiceUnavailable, "updater service is not configured")
		return
	}
	if len(router.manager.ActiveOperations()) > 0 {
		writeServiceError(w, http.StatusConflict, "wait for running application operations to finish before updating")
		return
	}
	if !router.updates.beginOperation() {
		writeServiceError(w, http.StatusConflict, "an update or rollback is already in progress")
		return
	}
	go func() {
		defer router.updates.endOperation()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_, err := router.updater.StreamAction(ctx, req, router.updates.publish)
		if err != nil {
			slog.Error("updater action failed", "action", req.Action, "version", req.Version, "error", err)
			router.updates.publish(updater.ProgressEvent{
				Stage:     updater.StageFailed,
				Message:   err.Error(),
				Version:   req.Version,
				Timestamp: time.Now().UTC(),
			})
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

// handleUpdateEvents streams update and rollback progress events over SSE.
func (router *Router) handleUpdateEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeServiceError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	channel, last, unsubscribe := router.updates.subscribe()
	defer unsubscribe()
	if last != nil {
		if err := writeSSEEvent(w, flusher, *last); err != nil {
			return
		}
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-channel:
			if !open {
				return
			}
			if err := writeSSEEvent(w, flusher, event); err != nil {
				return
			}
		case <-heartbeat.C:
			if err := writeSSEKeepalive(w, flusher); err != nil {
				return
			}
		}
	}
}

// writeSSEEvent encodes and flushes one update progress event as an SSE data frame.
func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event updater.ProgressEvent) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return writeSSEData(w, flusher, payload)
}

// writeSSEData writes and flushes a single SSE data frame.
func writeSSEData(w http.ResponseWriter, flusher http.Flusher, payload []byte) error {
	if _, err := w.Write([]byte("data: " + string(payload) + "\n\n")); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

// writeSSEKeepalive writes and flushes an SSE comment heartbeat frame.
func writeSSEKeepalive(w http.ResponseWriter, flusher http.Flusher) error {
	if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
