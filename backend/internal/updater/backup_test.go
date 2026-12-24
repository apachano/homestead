package updater

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateBackupRestoreAndPrune(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	appDir := filepath.Join(dataDir, "apps", "nginx")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dataDir, "state.json")
	originalState := `{"schema_version":1,"server_name":"mycloud","is_configured":true,"apps":{},"imported_projects":{}}`
	if err := os.WriteFile(statePath, []byte(originalState), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marketPath := filepath.Join(root, "marketplace.json")
	if err := os.WriteFile(marketPath, []byte(`{"apps":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	backupPath, err := CreateBackup(BackupOptions{
		DataDir:         dataDir,
		MarketplaceFile: marketPath,
		FromVersion:     "0.1.0",
		ToVersion:       "0.2.0",
		Now:             time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup perm = %o, want 0600", info.Mode().Perm())
	}

	if err := os.WriteFile(statePath, []byte(`{"corrupted":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreStateFromBackup(backupPath, statePath, -1, -1); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != originalState {
		t.Fatalf("restored state = %q, want %q", string(restored), originalState)
	}

	// Verify pruning keeps only the newest 2 backups.
	backupDir := filepath.Join(dataDir, "backups")
	for idx := 0; idx < 4; idx++ {
		path := filepath.Join(backupDir, "pre-update-0.1.0-to-0.2.0-"+string(rune('1'+idx))+".tar.gz")
		if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(time.Duration(idx) * time.Minute)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	if err := PruneBackups(backupDir, 2); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("remaining backups = %d, want 2", len(entries))
	}
}
