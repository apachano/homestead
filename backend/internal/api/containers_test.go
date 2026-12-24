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

type fakeContainerManager struct {
	containers    []docker.Container
	listErr       error
	startErr      error
	stopErr       error
	deleteResult  docker.DeleteResult
	deleteErr     error
	imports       []docker.ImportedApp
	listImportErr error
	delImportErr  error
	imported      system.ImportedProject
	project       string
	importErr     error
}

func (manager *fakeContainerManager) List(context.Context) ([]docker.Container, error) {
	return manager.containers, manager.listErr
}

func (manager *fakeContainerManager) Start(context.Context, string) error {
	return manager.startErr
}

func (manager *fakeContainerManager) Stop(context.Context, string) error {
	return manager.stopErr
}

func (manager *fakeContainerManager) Delete(context.Context, string) (docker.DeleteResult, error) {
	return manager.deleteResult, manager.deleteErr
}

func (manager *fakeContainerManager) ListImportedApps(context.Context) ([]docker.ImportedApp, error) {
	return manager.imports, manager.listImportErr
}

func (manager *fakeContainerManager) DeleteImportedProject(context.Context, string) error {
	return manager.delImportErr
}

func (manager *fakeContainerManager) Import(context.Context, string) (system.ImportedProject, string, error) {
	return manager.imported, manager.project, manager.importErr
}

func newContainerTestRouter(t *testing.T, containers *fakeContainerManager) *Router {
	t.Helper()
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	router := &Router{
		state: state, docker: containers, mux: http.NewServeMux(),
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
			router := newContainerTestRouter(t, &fakeContainerManager{listErr: test.listErr})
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
			fake := &fakeContainerManager{startErr: test.startErr, stopErr: test.stopErr}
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
				imported:  system.ImportedProject{AppName: "outside"},
				project:   "outside",
				importErr: test.importErr,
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
			router := newContainerTestRouter(t, &fakeContainerManager{deleteErr: test.deleteErr})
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
