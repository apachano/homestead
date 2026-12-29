package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/system"
	"homestead/internal/updater"
)

type fakeUpdaterClient struct {
	status updater.StatusSnapshot
	err    error
	called chan updater.Request
}

func (f *fakeUpdaterClient) Status(context.Context) (updater.StatusSnapshot, error) {
	return f.status, f.err
}

func (f *fakeUpdaterClient) StreamAction(_ context.Context, req updater.Request, onEvent func(updater.ProgressEvent)) (updater.StatusSnapshot, error) {
	if onEvent != nil {
		onEvent(updater.ProgressEvent{Stage: updater.StageSucceeded, Message: "done", Version: req.Version, Timestamp: time.Now().UTC()})
	}
	if f.called != nil {
		f.called <- req
	}
	return f.status, f.err
}

type fakeUpdateChecker struct {
	available *updater.AvailableUpdate
	checkedAt time.Time
	errMsg    string
	channel   string
	url       string
}

func (f *fakeUpdateChecker) CheckNow(context.Context) (*updater.AvailableUpdate, error) {
	return f.available, nil
}

func (f *fakeUpdateChecker) CachedStatus() (*updater.AvailableUpdate, *time.Time, string) {
	if f.checkedAt.IsZero() {
		return f.available, nil, f.errMsg
	}
	ts := f.checkedAt
	return f.available, &ts, f.errMsg
}

func (f *fakeUpdateChecker) SetChannel(channel string, manifestURL string) {
	f.channel = channel
	f.url = manifestURL
}

func newTestRouterWithUpdates(t *testing.T, client UpdaterClient, checker UpdateChecker) (*Router, *compose.Manager) {
	t.Helper()
	dir := t.TempDir()
	state, err := system.NewStateStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	marketPath := filepath.Join(dir, "marketplace.json")
	if err := os.WriteFile(marketPath, []byte(`{"apps":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:         dir,
		MarketplaceFile: marketPath,
		APIAddr:         "127.0.0.1:8080",
		ProxyAddr:       ":80",
		UpdateEnabled:   true,
		UpdateChannel:   "stable",
	}
	manager := compose.NewManager(cfg, state)
	router, err := NewRouter(cfg, state, manager)
	if err != nil {
		t.Fatal(err)
	}
	router.ConfigureUpdates(client, checker)
	return router, manager
}

func TestHandleHealthAndSystemVersion(t *testing.T) {
	origVersion := buildinfo.Version
	buildinfo.Version = "0.1.0"
	defer func() { buildinfo.Version = origVersion }()

	router, _ := newTestRouterWithUpdates(t, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var health healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health.Status != "ok" || health.Version != "0.1.0" || !health.StateLoaded {
		t.Fatalf("unexpected health response: %+v", health)
	}

	sysReq := httptest.NewRequest(http.MethodGet, "/api/system", nil)
	sysReq.Host = "127.0.0.1:8080"
	sysRec := httptest.NewRecorder()
	router.ServeHTTP(sysRec, sysReq)
	var sys systemResponse
	if err := json.Unmarshal(sysRec.Body.Bytes(), &sys); err != nil {
		t.Fatal(err)
	}
	if sys.Version != "0.1.0" || sys.UpdateChannel != "stable" {
		t.Fatalf("unexpected system response: %+v", sys)
	}
}

func TestHandleUpdateStatusAndApply(t *testing.T) {
	called := make(chan updater.Request, 1)
	client := &fakeUpdaterClient{
		status: updater.StatusSnapshot{
			CurrentVersion:   "0.1.0",
			PreviousVersion:  "0.0.9",
			UpdaterAvailable: true,
		},
		called: called,
	}
	checker := &fakeUpdateChecker{
		available: &updater.AvailableUpdate{Version: "0.2.0", ReleaseNotes: "notes", DownloadSize: 1234, Channel: "stable"},
		checkedAt: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
	}
	router, _ := newTestRouterWithUpdates(t, client, checker)

	statusReq := httptest.NewRequest(http.MethodGet, "/api/updates/status", nil)
	statusReq.Host = "127.0.0.1:8080"
	statusRec := httptest.NewRecorder()
	router.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status HTTP = %d, body = %s", statusRec.Code, statusRec.Body.String())
	}
	var status updateStatusResponse
	if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.UpdaterAvailable || status.AvailableUpdate == nil || status.AvailableUpdate.Version != "0.2.0" {
		t.Fatalf("unexpected update status: %+v", status)
	}

	applyReq := httptest.NewRequest(http.MethodPost, "/api/updates/apply", bytes.NewBufferString(`{"version":"0.2.0"}`))
	applyReq.Host = "127.0.0.1:8080"
	applyReq.Header.Set("Content-Type", "application/json")
	applyRec := httptest.NewRecorder()
	router.ServeHTTP(applyRec, applyReq)
	if applyRec.Code != http.StatusAccepted {
		t.Fatalf("apply HTTP = %d, body = %s", applyRec.Code, applyRec.Body.String())
	}
	select {
	case req := <-called:
		if req.Action != "apply" || req.Version != "0.2.0" {
			t.Fatalf("unexpected updater request: %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for updater StreamAction")
	}
}

func TestHandleUpdateApplyValidationAndBusyConflict(t *testing.T) {
	client := &fakeUpdaterClient{status: updater.StatusSnapshot{UpdaterAvailable: true}}
	router, manager := newTestRouterWithUpdates(t, client, nil)

	badReq := httptest.NewRequest(http.MethodPost, "/api/updates/apply", bytes.NewBufferString(`{"version":"not-semver"}`))
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid version HTTP = %d, want 422", badRec.Code)
	}

	// Simulate an active app lifecycle lock via a fake docker command held open until cleanup.
	if err := os.MkdirAll(filepath.Join(router.cfg.DataDir, "apps", "media"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := router.state.PutApp("media", system.AppRecord{Domain: "media", Port: 8096, Status: "stopped"}); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	startedPath := filepath.Join(binDir, "started")
	releasePath := filepath.Join(binDir, "release")
	fakeDocker := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\n: > \"" + startedPath + "\"\nwhile [ ! -f \"" + releasePath + "\" ]; do sleep 0.01; done\n"
	if err := writeExecutable(fakeDocker, script); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := manager.Start("media"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(releasePath, []byte("done"), 0o600)
		deadline := time.Now().Add(2 * time.Second)
		for manager.IsBusy("media") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	})
	startDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(startDeadline) {
		if _, err := os.Stat(startedPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(startedPath); err != nil {
		t.Fatal("fake docker command did not start in time")
	}

	conflictReq := httptest.NewRequest(http.MethodPost, "/api/updates/apply", bytes.NewBufferString(`{"version":"0.2.0"}`))
	conflictReq.Host = "127.0.0.1:8080"
	conflictReq.Header.Set("Content-Type", "application/json")
	conflictRec := httptest.NewRecorder()
	router.ServeHTTP(conflictRec, conflictReq)
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("busy app HTTP = %d, want 409 (body=%s)", conflictRec.Code, conflictRec.Body.String())
	}
}

func writeExecutable(path string, script string) error {
	return os.WriteFile(path, []byte(script), 0o700)
}

func TestHandleUpdateChannelSwitchAndValidation(t *testing.T) {
	called := make(chan updater.Request, 1)
	client := &fakeUpdaterClient{
		status: updater.StatusSnapshot{CurrentVersion: "0.0.0", UpdaterAvailable: true},
		called: called,
	}
	checker := &fakeUpdateChecker{}
	router, _ := newTestRouterWithUpdates(t, client, checker)

	badReq := httptest.NewRequest(http.MethodPatch, "/api/updates/channel", bytes.NewBufferString(`{"channel":"nightly"}`))
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid channel HTTP = %d, want 422", badRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodPatch, "/api/updates/channel", bytes.NewBufferString(`{"channel":"beta"}`))
	okReq.Host = "127.0.0.1:8080"
	okReq.Header.Set("Content-Type", "application/json")
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("switch channel HTTP = %d, body = %s", okRec.Code, okRec.Body.String())
	}
	var status updateStatusResponse
	if err := json.Unmarshal(okRec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.UpdateChannel != "beta" || checker.channel != "beta" || checker.url != config.DefaultBetaUpdateManifestURL {
		t.Fatalf("unexpected channel switch result: status=%+v checker=%+v", status, checker)
	}
	if router.state.Snapshot().UpdateChannel != "beta" {
		t.Fatalf("expected persisted update_channel beta, got %q", router.state.Snapshot().UpdateChannel)
	}

	// Apply forwards the persisted channel to homestead-updater.
	applyReq := httptest.NewRequest(http.MethodPost, "/api/updates/apply", bytes.NewBufferString(`{"version":"0.1.0-beta.1"}`))
	applyReq.Host = "127.0.0.1:8080"
	applyReq.Header.Set("Content-Type", "application/json")
	applyRec := httptest.NewRecorder()
	router.ServeHTTP(applyRec, applyReq)
	if applyRec.Code != http.StatusAccepted {
		t.Fatalf("apply HTTP = %d, body = %s", applyRec.Code, applyRec.Body.String())
	}
	select {
	case req := <-called:
		if req.Channel != "beta" {
			t.Fatalf("expected apply channel beta, got %q", req.Channel)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for updater request")
	}
}
