package compose

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

// TestLogsReturnsComposeOutput verifies the command is limited to recent plain-text logs.
func TestLogsReturnsComposeOutput(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("media", system.AppRecord{Domain: "media", Port: 8096, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(dataDir, "apps", "media")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	if err := os.WriteFile(fakeDocker, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := NewManager(config.Config{DataDir: dataDir, DockerHost: "tcp://127.0.0.1:2375"}, state)
	logs, truncated, err := manager.Logs(context.Background(), "media")
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("short output should not be marked truncated")
	}
	for _, argument := range []string{"logs", "--tail", "200", "--no-color"} {
		if !strings.Contains(logs, argument) {
			t.Errorf("log command output %q does not contain %q", logs, argument)
		}
	}
}

// TestLimitedBufferReportsTruncation verifies log output cannot exceed its byte limit.
func TestLimitedBufferReportsTruncation(t *testing.T) {
	buffer := limitedBuffer{limit: 4}
	if _, err := buffer.Write([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	if buffer.String() != "abcd" || !buffer.truncated {
		t.Fatalf("limited output = %q, truncated = %t", buffer.String(), buffer.truncated)
	}
}

// TestLogsRejectsUnknownApp ensures arbitrary names cannot be used as Compose paths.
func TestLogsRejectsUnknownApp(t *testing.T) {
	manager := NewManager(config.Config{}, nil)
	_, _, err := manager.Logs(context.Background(), "../outside")
	if err != ErrNotFound {
		t.Fatalf("unknown app error = %v, want %v", err, ErrNotFound)
	}
}

// TestIsBusyReflectsPerAppLock verifies lifecycle lock state is observable.
func TestIsBusyReflectsPerAppLock(t *testing.T) {
	manager := NewManager(config.Config{}, nil)
	if manager.IsBusy("media") {
		t.Fatal("new app should not be busy")
	}

	lock := manager.lock("media")
	lock.Lock()
	if !manager.IsBusy("media") {
		t.Fatal("locked app should be busy")
	}
	lock.Unlock()

	if manager.IsBusy("media") {
		t.Fatal("unlocked app should not be busy")
	}
}

// TestActiveOperationsReturnsSortedLockedApps verifies busy locks are listed deterministically.
func TestActiveOperationsReturnsSortedLockedApps(t *testing.T) {
	manager := NewManager(config.Config{}, nil)
	if got := manager.ActiveOperations(); len(got) != 0 {
		t.Fatalf("expected no active operations, got %v", got)
	}
	lockZ := manager.lock("zeta")
	lockA := manager.lock("alpha")
	lockZ.Lock()
	lockA.Lock()
	defer lockZ.Unlock()
	defer lockA.Unlock()

	got := manager.ActiveOperations()
	if len(got) != 2 || got[0] != "alpha" || got[1] != "zeta" {
		t.Fatalf("ActiveOperations() = %v, want [alpha zeta]", got)
	}
}
