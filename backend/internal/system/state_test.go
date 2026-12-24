package system

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStateStorePersistsAndUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RenameServer("home"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("nginx", AppRecord{Domain: "portal", Port: 8080, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutImportedProject("media-stack", ImportedProject{AppName: "media-stack-ab12cd34"}); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	state := reloaded.Snapshot()
	if state.ServerName != "home" || !state.IsConfigured {
		t.Fatalf("unexpected state: %+v", state)
	}
	if app := state.Apps["nginx"]; app.Domain != "portal" || app.Port != 8080 {
		t.Fatalf("unexpected app: %+v", app)
	}
	if imported := state.ImportedProjects["media-stack"]; imported.AppName != "media-stack-ab12cd34" {
		t.Fatalf("unexpected imported project: %+v", imported)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded State
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", decoded.SchemaVersion, CurrentSchemaVersion)
	}
}

// TestStateStoreDefaultsLegacySchemaVersion verifies pre-versioned state files remain readable.
func TestStateStoreDefaultsLegacySchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"server_name":"legacy","is_configured":true,"apps":{},"imported_projects":{}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	state := store.Snapshot()
	if state.SchemaVersion != CurrentSchemaVersion || state.ServerName != "legacy" {
		t.Fatalf("unexpected migrated state: %+v", state)
	}
}

func TestStateStoreDeleteImportedProjectAndAppSource(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("nginx", AppRecord{
		Domain: "nginx", Port: 8082, Status: "running",
		Source: "marketplace", MarketplaceID: "nginx-demo", MarketplaceVersion: "1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutImportedProject("pantry", ImportedProject{AppName: "pantry-1234"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteImportedProject("pantry"); err != nil {
		t.Fatal(err)
	}
	snap := store.Snapshot()
	if _, exists := snap.ImportedProjects["pantry"]; exists {
		t.Fatal("expected imported project to be removed")
	}
	if got := snap.Apps["nginx"]; got.Source != "marketplace" || got.MarketplaceVersion != "1.0.0" {
		t.Fatalf("unexpected app metadata: %+v", got)
	}
	if err := store.DeleteImportedProject("missing"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
