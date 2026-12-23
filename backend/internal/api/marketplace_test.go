package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/marketplace"
	"homestead/internal/system"
)

const apiTestCatalog = `{
  "apps": [{
    "id": "nginx-demo",
    "name": "Nginx",
    "description": "A lightweight web server.",
    "category": "Web",
    "app_name": "nginx-demo",
    "domain": "nginx-demo",
    "port": 8082,
    "compose": "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
  }]
}`

func newMarketplaceTestRouter(t *testing.T) (*Router, *system.StateStore) {
	t.Helper()
	root := t.TempDir()
	catalogPath := filepath.Join(root, "marketplace.json")
	if err := os.WriteFile(catalogPath, []byte(apiTestCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:         dataDir,
		MarketplaceFile: catalogPath,
		DockerHost:      "tcp://127.0.0.1:2375",
		APIAddr:         "127.0.0.1:8080",
		ProxyAddr:       ":80",
	}
	manager := compose.NewManager(cfg, state)
	router, err := NewRouter(cfg, state, manager)
	if err != nil {
		t.Fatal(err)
	}
	return router, state
}

func TestMarketplaceListOmitsComposeTemplates(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	request := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/marketplace", nil)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("marketplace status = %d, want %d", response.Code, http.StatusOK)
	}
	var apps []marketplace.App
	if err := json.Unmarshal(response.Body.Bytes(), &apps); err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].ID != "nginx-demo" {
		t.Fatalf("marketplace response = %#v", apps)
	}
	if bytes.Contains(response.Body.Bytes(), []byte(`"compose"`)) {
		t.Fatal("marketplace response must not expose the server-owned Compose template")
	}
}

func TestMarketplaceInstallDeploysOnlyTheApprovedEntry(t *testing.T) {
	router, state := newMarketplaceTestRouter(t)
	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	if err := os.WriteFile(fakeDocker, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	request := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/marketplace/nginx-demo/install", nil)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("install status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body.String())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if app, exists := state.Snapshot().Apps["nginx-demo"]; exists && app.Status == "running" {
			repeat := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/marketplace/nginx-demo/install", nil)
			repeat.Header.Set("Content-Type", "application/json")
			repeatResponse := httptest.NewRecorder()
			router.ServeHTTP(repeatResponse, repeat)
			if repeatResponse.Code != http.StatusConflict {
				t.Fatalf("duplicate install status = %d, want %d", repeatResponse.Code, http.StatusConflict)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("marketplace app was not deployed by the fake Docker command")
}

func TestMarketplaceInstallRejectsUnknownEntry(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	request := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/marketplace/unapproved/install", nil)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown catalog install status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

// TestAppLogsReturnsComposeOutput verifies the logs API response shape.
func TestAppLogsReturnsComposeOutput(t *testing.T) {
	router, state := newMarketplaceTestRouter(t)
	if err := state.PutApp("nginx-demo", system.AppRecord{
		Domain: "nginx-demo", Port: 8082, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(router.cfg.DataDir, "apps", "nginx-demo")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	if err := os.WriteFile(fakeDocker, []byte("#!/bin/sh\nprintf 'sample app logs\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	request := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/apps/nginx-demo/logs", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("logs status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var result appLogsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Logs != "sample app logs\n" || result.Truncated {
		t.Fatalf("logs response = %#v", result)
	}
}

// TestAppLogsRejectsUnknownApps verifies logs are only available for registered apps.
func TestAppLogsRejectsUnknownApps(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	request := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/apps/missing/logs", nil)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown app logs status = %d, want %d", response.Code, http.StatusNotFound)
	}
}
