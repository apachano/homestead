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

func TestStateStoreRevertsInMemoryOnSaveFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RenameServer("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("web", AppRecord{Domain: "web", Port: 8080, Status: "running"}); err != nil {
		t.Fatal(err)
	}

	// Replace state.json with a directory so os.Rename fails deterministically.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := store.RenameServer("beta"); err == nil {
		t.Fatal("expected RenameServer to fail when state path is a directory")
	}
	if err := store.SetUpdateChannel("beta"); err == nil {
		t.Fatal("expected SetUpdateChannel to fail")
	}
	if err := store.PutApp("api", AppRecord{Domain: "api", Port: 8081, Status: "running"}); err == nil {
		t.Fatal("expected PutApp to fail")
	}
	if err := store.DeleteApp("web"); err == nil {
		t.Fatal("expected DeleteApp to fail")
	}

	snap := store.Snapshot()
	if snap.ServerName != "alpha" {
		t.Fatalf("ServerName mutated on failed save: got %q, want alpha", snap.ServerName)
	}
	if snap.UpdateChannel != "" {
		t.Fatalf("UpdateChannel mutated on failed save: got %q", snap.UpdateChannel)
	}
	if _, exists := snap.Apps["api"]; exists {
		t.Fatal("PutApp left new app in memory after failed save")
	}
	if _, exists := snap.Apps["web"]; !exists {
		t.Fatal("DeleteApp removed existing app from memory after failed save")
	}
}

func TestStateStoreMigratesV1ToV2WithDefaultSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	v1 := `{"schema_version":1,"server_name":"cosmos","is_configured":true,"update_channel":"beta","apps":{"web":{"domain":"web","port":8080,"status":"running","last_error":""}},"imported_projects":{"pantry":{"app_name":"pantry-1234"}}}`
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	snap := store.Snapshot()
	if snap.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", snap.SchemaVersion, CurrentSchemaVersion)
	}
	if snap.ServerName != "cosmos" || !snap.IsConfigured || snap.UpdateChannel != "beta" {
		t.Fatalf("lost v1 fields: %+v", snap)
	}
	if snap.Settings != DefaultSettings() {
		t.Fatalf("migrated settings = %+v, want %+v", snap.Settings, DefaultSettings())
	}
	if _, ok := snap.Apps["web"]; !ok {
		t.Fatal("lost app record during v1->v2 migration")
	}
	if _, ok := snap.ImportedProjects["pantry"]; !ok {
		t.Fatal("lost imported project during v1->v2 migration")
	}
}

func TestStateStoreUpdateSettingsValidationAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	showBanners := false
	interval := "12h"
	containerInterval := "off"
	theme := DefaultThemeLight
	channel := "beta"
	name := "homelab"

	updated, err := store.UpdateSettings(SettingsPatch{
		ServerName:                   &name,
		UpdateChannel:                &channel,
		ManagerUpdateCheckInterval:   &interval,
		ContainerUpdateCheckInterval: &containerInterval,
		ShowUpdateBanners:            &showBanners,
		DefaultTheme:                 &theme,
	})
	if err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	if updated.ServerName != "homelab" || !updated.IsConfigured || updated.UpdateChannel != "beta" {
		t.Fatalf("unexpected updated identity: %+v", updated)
	}
	if updated.Settings.ManagerUpdateCheckInterval != "12h" ||
		updated.Settings.ContainerUpdateCheckInterval != "off" ||
		updated.Settings.ShowUpdateBanners ||
		updated.Settings.DefaultTheme != "light" {
		t.Fatalf("unexpected updated settings: %+v", updated.Settings)
	}

	reloaded, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Snapshot().Settings.ShowUpdateBanners {
		t.Fatal("expected show_update_banners=false to persist across reload")
	}

	// Custom valid intervals within 15m-30d (including day shorthand) are accepted.
	for _, validInterval := range []string{"15m", "90m", "3d", "30d"} {
		val := validInterval
		if _, err := store.UpdateSettings(SettingsPatch{ManagerUpdateCheckInterval: &val}); err != nil {
			t.Fatalf("expected valid custom manager interval %q, got %v", validInterval, err)
		}
		if _, err := store.UpdateSettings(SettingsPatch{ContainerUpdateCheckInterval: &val}); err != nil {
			t.Fatalf("expected valid custom container interval %q, got %v", validInterval, err)
		}
	}

	invalid := "bad"
	invalidName := "Bad_Name"
	tooShort := "5m"
	tooLong := "31d"
	cases := []struct {
		name  string
		patch SettingsPatch
	}{
		{"invalid server_name", SettingsPatch{ServerName: &invalidName}},
		{"invalid update_channel", SettingsPatch{UpdateChannel: &invalid}},
		{"invalid manager interval", SettingsPatch{ManagerUpdateCheckInterval: &invalid}},
		{"manager interval too short", SettingsPatch{ManagerUpdateCheckInterval: &tooShort}},
		{"manager interval too long", SettingsPatch{ManagerUpdateCheckInterval: &tooLong}},
		{"invalid container interval", SettingsPatch{ContainerUpdateCheckInterval: &invalid}},
		{"container interval too short", SettingsPatch{ContainerUpdateCheckInterval: &tooShort}},
		{"container interval too long", SettingsPatch{ContainerUpdateCheckInterval: &tooLong}},
		{"invalid theme", SettingsPatch{DefaultTheme: &invalid}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.UpdateSettings(tc.patch); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	// Replace state.json with a directory to force save failure and verify rollback.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	newName := "other"
	newTheme := DefaultThemeDark
	if _, err := store.UpdateSettings(SettingsPatch{ServerName: &newName, DefaultTheme: &newTheme}); err == nil {
		t.Fatal("expected save failure when state path is a directory")
	}
	afterFail := store.Snapshot()
	if afterFail.ServerName != "homelab" || afterFail.Settings.DefaultTheme != "light" {
		t.Fatalf("in-memory settings diverged on failed save: %+v", afterFail)
	}
}

func TestParseCheckInterval(t *testing.T) {
	tests := []struct {
		raw     string
		wantOK  bool
		wantStr string
	}{
		{"15m", true, "15m0s"},
		{"6h", true, "6h0m0s"},
		{"2d", true, "48h0m0s"},
		{"30d", true, "720h0m0s"},
		{"0s", false, ""},
		{"14m", false, ""},
		{"31d", false, ""},
		{"0d", false, ""},
		{"-1h", false, ""},
		{"abc", false, ""},
	}
	for _, tc := range tests {
		got, err := ParseCheckInterval(tc.raw)
		if tc.wantOK && (err != nil || got.String() != tc.wantStr) {
			t.Fatalf("ParseCheckInterval(%q) = (%v, %v), want (%s, nil)", tc.raw, got, err, tc.wantStr)
		}
		if !tc.wantOK && err == nil {
			t.Fatalf("ParseCheckInterval(%q) succeeded (%v), want error", tc.raw, got)
		}
	}
}
