package compose

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	withTS, _, err := manager.Logs(context.Background(), "media", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withTS, "--timestamps") {
		t.Errorf("log command output with timestamps %q does not contain --timestamps", withTS)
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

func TestReadAndUpdateComposeOwnershipAndRollback(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("custom-app", system.AppRecord{
		Domain: "custom", Port: 8080, Status: "running", Source: "custom",
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("market-app", system.AppRecord{
		Domain: "market", Port: 8081, Status: "running", Source: "marketplace", MarketplaceID: "nginx-demo",
	}); err != nil {
		t.Fatal(err)
	}
	originalYAML := "services:\n  web:\n    image: nginx:1.25-alpine\n"
	for _, name := range []string{"custom-app", "market-app"} {
		dir := filepath.Join(dataDir, "apps", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(originalYAML), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	manager := NewManager(config.Config{DataDir: dataDir, DockerHost: "tcp://127.0.0.1:2375"}, state)

	customFile, err := manager.ReadCompose("custom-app")
	if err != nil {
		t.Fatal(err)
	}
	if !customFile.Writable || customFile.Source != "custom" || customFile.Compose != originalYAML {
		t.Fatalf("unexpected custom compose metadata: %+v", customFile)
	}

	marketFile, err := manager.ReadCompose("market-app")
	if err != nil {
		t.Fatal(err)
	}
	if marketFile.Writable || marketFile.ReadOnlyReason == "" {
		t.Fatalf("marketplace compose must be read-only with reason: %+v", marketFile)
	}
	if err := manager.UpdateCompose("market-app", "services:\n  web:\n    image: nginx:latest\n"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("UpdateCompose(marketplace) = %v, want ErrReadOnly", err)
	}
	if err := manager.UpdateCompose("custom-app", "services:\n  web:\n    image: nginx\n    privileged: true\n"); err == nil {
		t.Fatal("expected policy violation to fail synchronously")
	}

	binDir := t.TempDir()
	callLog := filepath.Join(t.TempDir(), "calls.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + callLog + "\necho 'boom' >&2\nexit 1\n"
	failingDocker := filepath.Join(binDir, "docker")
	if err := os.WriteFile(failingDocker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	updatedYAML := "services:\n  web:\n    image: nginx:1.27-alpine\n"
	if err := manager.UpdateCompose("custom-app", updatedYAML); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for manager.IsBusy("custom-app") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	restored, err := os.ReadFile(filepath.Join(dataDir, "apps", "custom-app", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != originalYAML {
		t.Fatalf("Compose file was not restored after failure: got %q, want %q", string(restored), originalYAML)
	}
	if manager.state.Snapshot().Apps["custom-app"].Status != "failed" {
		t.Fatalf("expected failed status after compose up failure, got %q", manager.state.Snapshot().Apps["custom-app"].Status)
	}
	loggedCalls, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(loggedCalls), "up -d --remove-orphans"); got != 2 {
		t.Fatalf("expected initial apply + rollback reapply (2 calls), got %d:\n%s", got, string(loggedCalls))
	}
}

func TestRestartMissingAppReturnsNotFound(t *testing.T) {
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(config.Config{DataDir: t.TempDir(), DockerHost: "tcp://127.0.0.1:2375"}, state)
	if err := manager.Restart("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Restart(missing) = %v, want ErrNotFound", err)
	}
}

func TestUpdateRejectsMarketplaceAndMissingApps(t *testing.T) {
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("market-app", system.AppRecord{
		Domain: "market", Port: 8081, Status: "running", Source: "marketplace",
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(config.Config{DataDir: t.TempDir(), DockerHost: "tcp://127.0.0.1:2375"}, state)
	if err := manager.Update("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) = %v, want ErrNotFound", err)
	}
	if err := manager.Update("market-app"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Update(market-app) = %v, want ErrReadOnly", err)
	}
}
