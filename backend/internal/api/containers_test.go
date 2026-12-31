package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"homestead/internal/docker"
	"homestead/internal/system"
)

type fakeContainerLister struct {
	containers []docker.Container
	listErr    error
}

func (lister *fakeContainerLister) List(context.Context) ([]docker.Container, error) {
	return lister.containers, lister.listErr
}

type fakeContainerPower struct {
	startErr   error
	stopErr    error
	restartErr error
}

func (ops *fakeContainerPower) Start(context.Context, string) error {
	return ops.startErr
}

func (ops *fakeContainerPower) Stop(context.Context, string) error {
	return ops.stopErr
}

func (ops *fakeContainerPower) Restart(context.Context, string) error {
	return ops.restartErr
}

type fakeContainerDeleter struct {
	deleteResult docker.DeleteResult
	deleteErr    error
}

func (deleter *fakeContainerDeleter) Delete(context.Context, string) (docker.DeleteResult, error) {
	return deleter.deleteResult, deleter.deleteErr
}

type fakeImportManager struct {
	imports       []docker.ImportedApp
	listImportErr error
	delImportErr  error
	imported      system.ImportedProject
	project       string
	importErr     error
}

func (manager *fakeImportManager) ListImportedApps(context.Context) ([]docker.ImportedApp, error) {
	return manager.imports, manager.listImportErr
}

func (manager *fakeImportManager) DeleteImportedProject(context.Context, string) error {
	return manager.delImportErr
}

func (manager *fakeImportManager) Import(context.Context, string) (system.ImportedProject, string, error) {
	return manager.imported, manager.project, manager.importErr
}

type fakeImportComposeReader struct {
	compose string
	err     error
}

func (reader *fakeImportComposeReader) ReadImportedCompose(string) (string, error) {
	return reader.compose, reader.err
}

type fakeContainerLogReader struct {
	logs       string
	truncated  bool
	err        error
	timestamps bool
}

func (reader *fakeContainerLogReader) Logs(_ context.Context, _ string, timestamps bool) (string, bool, error) {
	reader.timestamps = timestamps
	return reader.logs, reader.truncated, reader.err
}

type fakeContainerInspector struct {
	details       docker.ContainerDetails
	detailsErr    error
	compose       string
	composeReason string
	composeErr    error
}

func (inspector *fakeContainerInspector) Details(context.Context, string) (docker.ContainerDetails, error) {
	return inspector.details, inspector.detailsErr
}

func (inspector *fakeContainerInspector) ReadContainerCompose(context.Context, string) (string, string, error) {
	return inspector.compose, inspector.composeReason, inspector.composeErr
}

type fakeContainerUpdateChecker struct {
	containers []docker.Container
	err        error
}

func (checker *fakeContainerUpdateChecker) CheckAllUpdates(context.Context) ([]docker.Container, error) {
	return checker.containers, checker.err
}

func (checker *fakeContainerUpdateChecker) CheckAppUpdates(context.Context, string) ([]docker.Container, error) {
	return checker.containers, checker.err
}

func (checker *fakeContainerUpdateChecker) RunUpdateScheduler(context.Context, time.Duration) {}

type fakeContainerUpdater struct {
	err error
}

func (updater *fakeContainerUpdater) UpdateContainer(context.Context, string) error {
	return updater.err
}

type fakeContainerManager struct {
	fakeContainerLister
	fakeContainerPower
	fakeContainerDeleter
	fakeContainerLogReader
	fakeContainerInspector
	fakeContainerUpdateChecker
	fakeContainerUpdater
	fakeImportManager
	fakeImportComposeReader
}

func newContainerTestRouter(t *testing.T, deps *fakeContainerManager) *Router {
	t.Helper()
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	router := &Router{
		state:               state,
		containerList:       &deps.fakeContainerLister,
		containerOps:        &deps.fakeContainerPower,
		containerDeleter:    &deps.fakeContainerDeleter,
		containerLogs:       &deps.fakeContainerLogReader,
		containerDetails:    &deps.fakeContainerInspector,
		containerChecker:    &deps.fakeContainerUpdateChecker,
		containerUpdater:    &deps.fakeContainerUpdater,
		imports:             &deps.fakeImportManager,
		importComposeReader: &deps.fakeImportComposeReader,
		mux:                 http.NewServeMux(),
	}
	router.routes()
	return router
}

func TestGetContainersHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		listErr    error
		wantStatus int
	}{
		{name: "success", wantStatus: http.StatusOK},
		{name: "Docker unavailable", listErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeContainerLister: fakeContainerLister{listErr: test.listErr},
			})
			request := httptest.NewRequest(http.MethodGet, "http://localhost/api/containers", nil)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("GET /api/containers status = %d, want %d", response.Code, test.wantStatus)
			}
		})
	}
}

func TestContainerLifecycleHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		endpoint   string
		startErr   error
		stopErr    error
		restartErr error
		wantStatus int
	}{
		{name: "start accepted", endpoint: "start", wantStatus: http.StatusAccepted},
		{name: "start invalid ID", endpoint: "start", startErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "start missing", endpoint: "start", startErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "start unavailable", endpoint: "start", startErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
		{name: "stop accepted", endpoint: "stop", wantStatus: http.StatusAccepted},
		{name: "stop invalid ID", endpoint: "stop", stopErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "stop missing", endpoint: "stop", stopErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "stop protected", endpoint: "stop", stopErr: docker.ErrProtectedContainer, wantStatus: http.StatusConflict},
		{name: "stop unavailable", endpoint: "stop", stopErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
		{name: "restart accepted", endpoint: "restart", wantStatus: http.StatusAccepted},
		{name: "restart invalid ID", endpoint: "restart", restartErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "restart missing", endpoint: "restart", restartErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "restart protected", endpoint: "restart", restartErr: docker.ErrProtectedContainer, wantStatus: http.StatusConflict},
		{name: "restart unavailable", endpoint: "restart", restartErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeContainerManager{
				fakeContainerPower: fakeContainerPower{
					startErr: test.startErr, stopErr: test.stopErr, restartErr: test.restartErr,
				},
			}
			router := newContainerTestRouter(t, fake)
			request := httptest.NewRequest(
				http.MethodPost, "http://localhost/api/containers/a1b2c3d4e5f6/"+test.endpoint, nil,
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("POST container %s status = %d, want %d: %s", test.endpoint, response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestImportContainerHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		importErr  error
		wantStatus int
	}{
		{name: "created", wantStatus: http.StatusCreated},
		{name: "invalid ID", importErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "missing container", importErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "already managed", importErr: docker.ErrAlreadyManaged, wantStatus: http.StatusConflict},
		{name: "invalid Compose", importErr: docker.ErrInvalidCompose, wantStatus: http.StatusUnprocessableEntity},
		{name: "not importable", importErr: docker.ErrNotImportable, wantStatus: http.StatusUnprocessableEntity},
		{name: "Docker unavailable", importErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeImportManager: fakeImportManager{
					imported:  system.ImportedProject{AppName: "outside"},
					project:   "outside",
					importErr: test.importErr,
				},
			})
			safeOff := false
			if _, err := router.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(
				http.MethodPost, "http://localhost/api/containers/a1b2c3d4e5f6/import", nil,
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("POST import status = %d, want %d: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestDeleteContainerHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		deleteErr  error
		wantStatus int
	}{
		{name: "deleted", wantStatus: http.StatusAccepted},
		{name: "invalid ID", deleteErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "missing", deleteErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "protected", deleteErr: docker.ErrProtectedContainer, wantStatus: http.StatusConflict},
		{name: "part of stack", deleteErr: docker.ErrPartOfStack, wantStatus: http.StatusConflict},
		{name: "unavailable", deleteErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeContainerDeleter: fakeContainerDeleter{deleteErr: test.deleteErr},
			})
			request := httptest.NewRequest(http.MethodDelete, "http://localhost/api/containers/a1b2c3d4e5f6", nil)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("DELETE container status = %d, want %d: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestGetImportComposeHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		compose    string
		err        error
		wantStatus int
	}{
		{name: "read-only compose", compose: "services:\n  web:\n    image: nginx\n", wantStatus: http.StatusOK},
		{name: "missing import", err: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "oversized compose", err: docker.ErrInvalidCompose, wantStatus: http.StatusUnprocessableEntity},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeImportComposeReader: fakeImportComposeReader{compose: test.compose, err: test.err},
			})
			request := httptest.NewRequest(http.MethodGet, "http://localhost/api/imports/pantry/compose", nil)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("GET import compose status = %d, want %d: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestContainerLogsHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		err        error
		wantStatus int
		wantTS     bool
	}{
		{name: "ok", wantStatus: http.StatusOK},
		{name: "timestamps enabled", query: "?timestamps=true", wantStatus: http.StatusOK, wantTS: true},
		{name: "invalid ID", err: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "missing", err: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "unavailable", err: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeContainerManager{
				fakeContainerLogReader: fakeContainerLogReader{logs: "line1\n", err: test.err},
			}
			router := newContainerTestRouter(t, fake)
			request := httptest.NewRequest(http.MethodGet, "http://localhost/api/containers/a1b2c3d4e5f6/logs"+test.query, nil)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("GET container logs status = %d, want %d: %s", response.Code, test.wantStatus, response.Body)
			}
			if fake.timestamps != test.wantTS {
				t.Fatalf("timestamps passed = %t, want %t", fake.timestamps, test.wantTS)
			}
		})
	}
}

func TestContainerDetailsAndComposeHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		detailsErr error
		composeErr error
		wantStatus int
	}{
		{name: "details ok", path: "details", wantStatus: http.StatusOK},
		{name: "details invalid ID", path: "details", detailsErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "details missing", path: "details", detailsErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "details unavailable", path: "details", detailsErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
		{name: "compose ok", path: "compose", wantStatus: http.StatusOK},
		{name: "compose invalid ID", path: "compose", composeErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "compose oversized", path: "compose", composeErr: docker.ErrInvalidCompose, wantStatus: http.StatusUnprocessableEntity},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeContainerInspector: fakeContainerInspector{
					detailsErr: test.detailsErr, composeErr: test.composeErr,
				},
			})
			request := httptest.NewRequest(http.MethodGet, "http://localhost/api/containers/a1b2c3d4e5f6/"+test.path, nil)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("GET container %s status = %d, want %d: %s", test.path, response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestContainerUpdateHTTPStatuses(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		checkErr   error
		updateErr  error
		wantStatus int
	}{
		{name: "check all ok", path: "/api/containers/check-updates", wantStatus: http.StatusOK},
		{name: "check all unavailable", path: "/api/containers/check-updates", checkErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
		{name: "check app ok", path: "/api/apps/media/check-updates", wantStatus: http.StatusOK},
		{name: "check app missing", path: "/api/apps/media/check-updates", checkErr: docker.ErrContainerNotFound, wantStatus: http.StatusNotFound},
		{name: "update accepted", path: "/api/containers/a1b2c3d4e5f6/update", wantStatus: http.StatusAccepted},
		{name: "update invalid ID", path: "/api/containers/a1b2c3d4e5f6/update", updateErr: docker.ErrInvalidContainerID, wantStatus: http.StatusBadRequest},
		{name: "update disallowed", path: "/api/containers/a1b2c3d4e5f6/update", updateErr: docker.ErrUpdateNotAllowed, wantStatus: http.StatusConflict},
		{name: "update busy", path: "/api/containers/a1b2c3d4e5f6/update", updateErr: docker.ErrUpdateInProgress, wantStatus: http.StatusConflict},
		{name: "update unavailable", path: "/api/containers/a1b2c3d4e5f6/update", updateErr: docker.ErrDockerUnavailable, wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := newContainerTestRouter(t, &fakeContainerManager{
				fakeContainerUpdateChecker: fakeContainerUpdateChecker{err: test.checkErr},
				fakeContainerUpdater:       fakeContainerUpdater{err: test.updateErr},
			})
			request := httptest.NewRequest(http.MethodPost, "http://localhost"+test.path, nil)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("POST %s status = %d, want %d: %s", test.path, response.Code, test.wantStatus, response.Body)
			}
		})
	}
}
