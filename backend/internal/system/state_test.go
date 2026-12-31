package system

import (
	"encoding/json"
	"errors"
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
	safeOff := false
	if _, err := store.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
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
	safeOff := false
	if _, err := store.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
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
	want := DefaultSettings()
	want.SafeMode = false
	want.CoreProxy.Enabled = false
	want.CoreProxy.SSOEnabled = false
	want.CoreProxy.ProxyMode = ProxyModeBuiltin
	want.CoreProxy.AuthProvider = AuthProviderNone
	if snap.Settings != want {
		t.Fatalf("migrated settings = %+v, want %+v", snap.Settings, want)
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
	safeOff := false

	// Changing server_name while Safe Mode is enabled is rejected even when safe_mode=false is combined.
	if _, err := store.UpdateSettings(SettingsPatch{ServerName: &name, SafeMode: &safeOff}); !errors.Is(err, ErrSafeModeLocked) {
		t.Fatalf("expected ErrSafeModeLocked on combined rename+disable, got %v", err)
	}
	if !store.Snapshot().Settings.SafeMode || store.Snapshot().ServerName != DefaultServerName {
		t.Fatalf("expected state unchanged after rejected combined patch: %+v", store.Snapshot())
	}
	if _, err := store.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}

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

func TestStateStoreFreshVsMigratedV3DefaultsAndSafeModePersistence(t *testing.T) {
	freshPath := filepath.Join(t.TempDir(), "state.json")
	freshStore, err := NewStateStore(freshPath)
	if err != nil {
		t.Fatal(err)
	}
	fresh := freshStore.Snapshot()
	if fresh.SchemaVersion != 3 {
		t.Fatalf("fresh schema_version = %d, want 3", fresh.SchemaVersion)
	}
	if !fresh.Settings.SafeMode || !fresh.Settings.CoreProxy.Enabled || !fresh.Settings.Auth.RequireAuth || fresh.Settings.Auth.Initialized {
		t.Fatalf("unexpected fresh v3 defaults: %+v", fresh.Settings)
	}

	// Explicit safe_mode=false persists across reload on v3.
	safeOff := false
	if _, err := freshStore.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStateStore(freshPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Snapshot().Settings.SafeMode {
		t.Fatal("expected safe_mode=false to persist across v3 reload")
	}

	// Migrated v2 store preserves existing settings, sets safe_mode=false (since Caddy/Rauthy are not enabled yet),
	// proxy_mode=builtin, and auth_provider=none.
	v2Path := filepath.Join(t.TempDir(), "v2-state.json")
	v2 := `{"schema_version":2,"server_name":"cosmos","is_configured":true,"update_channel":"stable","settings":{"manager_update_check_interval":"12h","container_update_check_interval":"off","show_update_banners":false,"default_theme":"light"},"apps":{"media":{"domain":"media","port":8096,"status":"running","last_error":""}},"imported_projects":{}}`
	if err := os.WriteFile(v2Path, []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	migratedStore, err := NewStateStore(v2Path)
	if err != nil {
		t.Fatal(err)
	}
	migrated := migratedStore.Snapshot()
	if migrated.SchemaVersion != 3 {
		t.Fatalf("migrated schema_version = %d, want 3", migrated.SchemaVersion)
	}
	if migrated.Settings.SafeMode {
		t.Fatal("expected migrated v2->v3 store to default safe_mode=false until Caddy and Rauthy are enabled")
	}
	if migrated.Settings.CoreProxy.Enabled || migrated.Settings.CoreProxy.ProxyMode != ProxyModeBuiltin || migrated.Settings.CoreProxy.AuthProvider != AuthProviderNone {
		t.Fatalf("unexpected migrated v2->v3 core proxy defaults: %+v", migrated.Settings.CoreProxy)
	}
	if !migrated.Settings.Auth.RequireAuth {
		t.Fatal("expected migrated v2->v3 store to default auth.require_auth=true")
	}
	if migrated.Settings.DefaultTheme != "light" || migrated.Settings.ShowUpdateBanners || migrated.Settings.ManagerUpdateCheckInterval != "12h" || migrated.Settings.ContainerUpdateCheckInterval != "off" {
		t.Fatalf("lost v2 settings during migration: %+v", migrated.Settings)
	}

	// Verify the migrated v3 state was actually persisted to disk.
	rawBytes, err := os.ReadFile(v2Path)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk State
	if err := json.Unmarshal(rawBytes, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.SchemaVersion != 3 || onDisk.Settings.SafeMode || onDisk.Settings.CoreProxy.Enabled || !onDisk.Settings.Auth.RequireAuth {
		t.Fatalf("migrated v3 state was not persisted to disk: %+v", onDisk)
	}
}

func TestStateStoreCoreProxyDriftAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := NewStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("homestead.local {\n  reverse_proxy 127.0.0.1:8080\n}\n")
	hash := HashManagedConfig(content)
	decoupled := true
	reason := "manual"
	updated, err := store.UpdateCoreProxy(CoreProxyPatch{
		Decoupled:       &decoupled,
		DecoupledReason: &reason,
		ManagedHash:     &hash,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.HasCoreDrift(content) {
		t.Fatal("expected matching content to report no drift")
	}
	if !updated.HasCoreDrift([]byte("edited")) {
		t.Fatal("expected modified content to report drift")
	}
	if (CoreProxySettings{}).HasCoreDrift(content) {
		t.Fatal("expected empty managed hash to report no drift")
	}

	// Replace state.json with a directory to force save failure and verify rollback.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := store.UpdateCoreProxy(CoreProxyPatch{Enabled: &disabled}); err == nil {
		t.Fatal("expected save failure when state path is a directory")
	}
	if !store.Snapshot().Settings.CoreProxy.Enabled {
		t.Fatal("expected core_proxy.enabled to revert on failed save")
	}
}

func TestStateStoreOnChangeFiresAfterMutations(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	var lastServer string
	var lastAppCount int
	store.SetOnChange(func(snap State) {
		calls++
		lastServer = snap.ServerName
		lastAppCount = len(snap.Apps)
	})
	safeOff := false
	if _, err := store.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	calls = 0
	if err := store.RenameServer("cosmos"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("media", AppRecord{Domain: "media", Port: 8096, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteApp("media"); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || lastServer != "cosmos" || lastAppCount != 0 {
		t.Fatalf("unexpected onChange history: calls=%d server=%q apps=%d", calls, lastServer, lastAppCount)
	}
}

func TestStateStoreNotifyChangeDropsStaleOutOfOrderSnapshots(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	cb := func(snap State) {
		seen = append(seen, snap.ServerName)
	}
	// Deliver seq 2 before seq 1 — seq 1 must be ignored so stale state cannot win.
	store.notifyChange(2, State{ServerName: "newest"}, cb)
	store.notifyChange(1, State{ServerName: "stale"}, cb)
	store.notifyChange(3, State{ServerName: "final"}, cb)

	if len(seen) != 2 || seen[0] != "newest" || seen[1] != "final" {
		t.Fatalf("seen = %v, want [newest final]", seen)
	}
}

func TestStateStoreNotifyChangeAllowsReentrantMutation(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	safeOff := false
	if _, err := store.UpdateSettings(SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	var seen []string
	triggered := false
	store.SetOnChange(func(snap State) {
		seen = append(seen, snap.ServerName)
		if !triggered {
			triggered = true
			if err := store.RenameServer("nested"); err != nil {
				t.Errorf("reentrant RenameServer failed: %v", err)
			}
		}
	})
	if err := store.RenameServer("outer"); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != "outer" || seen[1] != "nested" {
		t.Fatalf("seen = %v, want [outer nested]", seen)
	}
}
