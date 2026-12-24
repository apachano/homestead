package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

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

type fakeContainerLifecycle struct {
	startErr     error
	stopErr      error
	deleteResult docker.DeleteResult
	deleteErr    error
}

func (lifecycle *fakeContainerLifecycle) Start(context.Context, string) error {
	return lifecycle.startErr
}

func (lifecycle *fakeContainerLifecycle) Stop(context.Context, string) error {
	return lifecycle.stopErr
}

func (lifecycle *fakeContainerLifecycle) Delete(context.Context, string) (docker.DeleteResult, error) {
	return lifecycle.deleteResult, lifecycle.deleteErr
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

type fakeContainerManager struct {
	fakeContainerLister
	fakeContainerLifecycle
	fakeImportManager
}

func newContainerTestRouter(t *testing.T, deps *fakeContainerManager) *Router {
	t.Helper()
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	router := &Router{
		state:         state,
		containerList: &deps.fakeContainerLister,
		containers:    &deps.fakeContainerLifecycle,
		imports:       &deps.fakeImportManager,
		mux:           http.NewServeMux(),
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
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeContainerManager{
				fakeContainerLifecycle: fakeContainerLifecycle{startErr: test.startErr, stopErr: test.stopErr},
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
				fakeContainerLifecycle: fakeContainerLifecycle{deleteErr: test.deleteErr},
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
