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
    "version": "1.1.0",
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

func TestAppsReportsMarketplaceUpgradeAvailabilityAndEndpoints(t *testing.T) {
	router, state := newMarketplaceTestRouter(t)
	if err := state.PutApp("nginx-demo", system.AppRecord{
		Domain: "nginx-demo", Port: 8082, Status: "running",
		Source: "marketplace", MarketplaceID: "nginx-demo", MarketplaceVersion: "1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("custom-app", system.AppRecord{
		Domain: "custom", Port: 8083, Status: "running", Source: "custom",
	}); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(router.cfg.DataDir, "apps", "nginx-demo")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "docker-compose.yml"), []byte("services:\n  web:\n    image: nginx:1.25\n    ports:\n      - \"127.0.0.1:8082:80\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify /api/apps exposes upgrade availability for outdated marketplace app.
	listReq := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/apps", nil)
	listRes := httptest.NewRecorder()
	router.ServeHTTP(listRes, listReq)
	if listRes.Code != http.StatusOK {
		t.Fatalf("GET /api/apps status = %d, want 200", listRes.Code)
	}
	var listed []appResponse
	if err := json.Unmarshal(listRes.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var marketApp appResponse
	for _, app := range listed {
		if app.AppName == "nginx-demo" {
			marketApp = app
		}
	}
	if !marketApp.MarketplaceUpgradeAvailable || marketApp.MarketplaceLatestVersion != "1.1.0" {
		t.Fatalf("expected upgrade available 1.0.0 -> 1.1.0, got %+v", marketApp)
	}

	// Reject upgrade on custom app with 409.
	customUpgrade := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/custom-app/upgrade-marketplace", nil)
	customUpgrade.Header.Set("Content-Type", "application/json")
	customUpgradeRes := httptest.NewRecorder()
	router.ServeHTTP(customUpgradeRes, customUpgrade)
	if customUpgradeRes.Code != http.StatusConflict {
		t.Fatalf("upgrade custom status = %d, want 409", customUpgradeRes.Code)
	}

	// Reject upgrade on missing app with 404.
	missingUpgrade := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/missing/upgrade-marketplace", nil)
	missingUpgrade.Header.Set("Content-Type", "application/json")
	missingUpgradeRes := httptest.NewRecorder()
	router.ServeHTTP(missingUpgradeRes, missingUpgrade)
	if missingUpgradeRes.Code != http.StatusNotFound {
		t.Fatalf("upgrade missing status = %d, want 404", missingUpgradeRes.Code)
	}

	// Upgrade marketplace app succeeds asynchronously with 202.
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	upgradeReq := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/nginx-demo/upgrade-marketplace", nil)
	upgradeReq.Header.Set("Content-Type", "application/json")
	upgradeRes := httptest.NewRecorder()
	router.ServeHTTP(upgradeRes, upgradeReq)
	if upgradeRes.Code != http.StatusAccepted {
		t.Fatalf("upgrade status = %d, want 202: %s", upgradeRes.Code, upgradeRes.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app := state.Snapshot().Apps["nginx-demo"]
		if app.Status == "running" && app.MarketplaceVersion == "1.1.0" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := state.Snapshot().Apps["nginx-demo"]; got.MarketplaceVersion != "1.1.0" {
		t.Fatalf("expected upgraded version 1.1.0, got %+v", got)
	}

	// Reject equal or older catalog version with 409 Conflict.
	equalUpgrade := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/nginx-demo/upgrade-marketplace", nil)
	equalUpgrade.Header.Set("Content-Type", "application/json")
	equalUpgradeRes := httptest.NewRecorder()
	router.ServeHTTP(equalUpgradeRes, equalUpgrade)
	if equalUpgradeRes.Code != http.StatusConflict {
		t.Fatalf("equal version upgrade status = %d, want 409: %s", equalUpgradeRes.Code, equalUpgradeRes.Body.String())
	}

	// Detach (Migrate to Managed) is blocked while Safe Mode is ON.
	blockedDetach := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/nginx-demo/detach", nil)
	blockedDetach.Header.Set("Content-Type", "application/json")
	blockedDetachRes := httptest.NewRecorder()
	router.ServeHTTP(blockedDetachRes, blockedDetach)
	if blockedDetachRes.Code != http.StatusForbidden {
		t.Fatalf("detach with Safe Mode on status = %d, want 403: %s", blockedDetachRes.Code, blockedDetachRes.Body.String())
	}

	// Turn Safe Mode off, then detach converts marketplace -> custom (Managed).
	safeOff := false
	if _, err := state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	detachReq := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/nginx-demo/detach", nil)
	detachReq.Header.Set("Content-Type", "application/json")
	detachRes := httptest.NewRecorder()
	router.ServeHTTP(detachRes, detachReq)
	if detachRes.Code != http.StatusOK {
		t.Fatalf("detach status = %d, want 200: %s", detachRes.Code, detachRes.Body.String())
	}
	detached := state.Snapshot().Apps["nginx-demo"]
	if detached.Source != "custom" || detached.MarketplaceID != "" {
		t.Fatalf("expected detached custom app, got %+v", detached)
	}

	// Second detach returns 409.
	detachAgain := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/apps/nginx-demo/detach", nil)
	detachAgain.Header.Set("Content-Type", "application/json")
	detachAgainRes := httptest.NewRecorder()
	router.ServeHTTP(detachAgainRes, detachAgain)
	if detachAgainRes.Code != http.StatusConflict {
		t.Fatalf("second detach status = %d, want 409", detachAgainRes.Code)
	}
}
