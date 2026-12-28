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

func TestDetachMarketplaceApp(t *testing.T) {
	state, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("market-app", system.AppRecord{
		Domain: "market", Port: 8081, Status: "running",
		Source: "marketplace", MarketplaceID: "nginx-demo", MarketplaceVersion: "1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("custom-app", system.AppRecord{
		Domain: "custom", Port: 8082, Status: "running", Source: "custom",
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(config.Config{DataDir: t.TempDir(), DockerHost: "tcp://127.0.0.1:2375"}, state)

	if err := manager.Detach("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detach(missing) = %v, want ErrNotFound", err)
	}
	if err := manager.Detach("custom-app"); !errors.Is(err, ErrNotMarketplace) {
		t.Fatalf("Detach(custom-app) = %v, want ErrNotMarketplace", err)
	}
	if err := manager.Detach("market-app"); err != nil {
		t.Fatalf("Detach(market-app) unexpected error: %v", err)
	}
	updated := state.Snapshot().Apps["market-app"]
	if updated.Source != "custom" || updated.MarketplaceID != "" || updated.MarketplaceVersion != "" {
		t.Fatalf("detached app record = %+v, want custom with cleared marketplace fields", updated)
	}
	if err := manager.Detach("market-app"); !errors.Is(err, ErrNotMarketplace) {
		t.Fatalf("second Detach(market-app) = %v, want ErrNotMarketplace", err)
	}
}

func TestUpgradeMarketplaceSuccessAndRollback(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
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
	appDir := filepath.Join(dataDir, "apps", "nginx-demo")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldYAML := "services:\n  web:\n    image: nginx:1.25-alpine\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
	newYAML := "services:\n  web:\n    image: nginx:1.27-alpine\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
	composePath := filepath.Join(appDir, "docker-compose.yml")
	if err := os.WriteFile(composePath, []byte(oldYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	manager := NewManager(config.Config{DataDir: dataDir, DockerHost: "tcp://127.0.0.1:2375"}, state)
	var refreshed string
	manager.SetOnProjectUpdated(func(projectName string) {
		refreshed = projectName
	})

	if err := manager.UpgradeMarketplace("custom-app", newYAML, "nginx-demo", "1.1.0"); !errors.Is(err, ErrNotMarketplace) {
		t.Fatalf("UpgradeMarketplace(custom-app) = %v, want ErrNotMarketplace", err)
	}
	if err := manager.UpgradeMarketplace("nginx-demo", "services:\n  web:\n    image: nginx\n    privileged: true\n", "nginx-demo", "1.1.0"); err == nil {
		t.Fatal("expected policy violation to fail synchronously")
	}

	// Success case
	binDir := t.TempDir()
	okDocker := filepath.Join(binDir, "docker")
	if err := os.WriteFile(okDocker, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := manager.UpgradeMarketplace("nginx-demo", newYAML, "nginx-demo", "1.1.0"); err != nil {
		t.Fatalf("UpgradeMarketplace success path failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for manager.IsBusy("nginx-demo") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	gotApp := state.Snapshot().Apps["nginx-demo"]
	if gotApp.Status != "running" || gotApp.MarketplaceVersion != "1.1.0" {
		t.Fatalf("upgraded app record = %+v, want running v1.1.0", gotApp)
	}
	gotYAML, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotYAML) != newYAML {
		t.Fatalf("compose file after upgrade = %q, want %q", string(gotYAML), newYAML)
	}
	if refreshed != "homestead-nginx-demo" {
		t.Fatalf("expected onProjectUpdated hook for homestead-nginx-demo, got %q", refreshed)
	}

	// Rollback case when docker compose up fails once and rollback reapply succeeds
	failUpDir := t.TempDir()
	failUpLog := filepath.Join(failUpDir, "calls.log")
	failOnceMarker := filepath.Join(failUpDir, "failed-once")
	failUpScript := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + failUpLog + "\ncase \"$*\" in\n  *\" up \"*)\n    if [ ! -f " + failOnceMarker + " ]; then\n      touch " + failOnceMarker + "\n      echo 'up failed' >&2\n      exit 1\n    fi\n    ;;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(failUpDir, "docker"), []byte(failUpScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", failUpDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	brokenYAML := "services:\n  web:\n    image: nginx:broken\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
	if err := manager.UpgradeMarketplace("nginx-demo", brokenYAML, "nginx-demo", "1.2.0"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for manager.IsBusy("nginx-demo") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	restoredYAML, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restoredYAML) != newYAML {
		t.Fatalf("expected rollback to restore %q, got %q", newYAML, string(restoredYAML))
	}
	failedApp := state.Snapshot().Apps["nginx-demo"]
	if failedApp.Status != "running" || failedApp.MarketplaceVersion != "1.1.0" || failedApp.UpdateError == "" {
		t.Fatalf("rolled-back upgrade should stay running v1.1.0 with update_error: %+v", failedApp)
	}
	calls, err := os.ReadFile(failUpLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(calls), "up -d --remove-orphans"); count != 2 {
		t.Fatalf("expected initial apply + rollback reapply (2 calls), got %d:\n%s", count, string(calls))
	}

	// Pull failure case (missing image tag) keeps running status and produces readable message
	failPullDir := t.TempDir()
	failPullScript := "#!/bin/sh\necho 'app Pulling Error failed to resolve reference \"docker.io/library/alpine:does-not-exist-uat\": not found' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(failPullDir, "docker"), []byte(failPullScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", failPullDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	missingImgYAML := "services:\n  web:\n    image: alpine:does-not-exist-uat\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
	if err := manager.UpgradeMarketplace("nginx-demo", missingImgYAML, "nginx-demo", "1.3.0"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for manager.IsBusy("nginx-demo") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	pullFailedApp := state.Snapshot().Apps["nginx-demo"]
	if pullFailedApp.Status != "running" || pullFailedApp.MarketplaceVersion != "1.1.0" {
		t.Fatalf("pull failure should stay running v1.1.0: %+v", pullFailedApp)
	}
	if !strings.Contains(pullFailedApp.UpdateError, `alpine:does-not-exist-uat`) || !strings.Contains(pullFailedApp.UpdateError, "still running") {
		t.Fatalf("expected readable pull error, got %q", pullFailedApp.UpdateError)
	}

	// Rollback on a previously stopped app preserves stopped state (up --no-start + stop)
	stoppedApp := state.Snapshot().Apps["nginx-demo"]
	stoppedApp.Status = "stopped"
	stoppedApp.UpdateError = ""
	if err := state.PutApp("nginx-demo", stoppedApp); err != nil {
		t.Fatal(err)
	}
	stoppedDir := t.TempDir()
	stoppedLog := filepath.Join(stoppedDir, "calls.log")
	stoppedMarker := filepath.Join(stoppedDir, "failed-once")
	stoppedScript := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + stoppedLog + "\ncase \"$*\" in\n  *\" up -d \"*)\n    if [ ! -f " + stoppedMarker + " ]; then\n      touch " + stoppedMarker + "\n      echo 'up failed' >&2\n      exit 1\n    fi\n    ;;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(stoppedDir, "docker"), []byte(stoppedScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stoppedDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := manager.UpgradeMarketplace("nginx-demo", brokenYAML, "nginx-demo", "1.4.0"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for manager.IsBusy("nginx-demo") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	gotStopped := state.Snapshot().Apps["nginx-demo"]
	if gotStopped.Status != "stopped" || gotStopped.MarketplaceVersion != "1.1.0" {
		t.Fatalf("stopped app rollback should stay stopped at v1.1.0: %+v", gotStopped)
	}
	stoppedCalls, err := os.ReadFile(stoppedLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stoppedCalls), "up --no-start --remove-orphans") || !strings.Contains(string(stoppedCalls), "stop") {
		t.Fatalf("expected stopped rollback to run up --no-start and stop, got:\n%s", string(stoppedCalls))
	}

	// Lock ordering: UpgradeMarketplace rejects immediately with ErrConflict when lock is held (e.g. concurrent detach)
	held := manager.lock("nginx-demo")
	held.Lock()
	defer held.Unlock()
	if err := manager.UpgradeMarketplace("nginx-demo", newYAML, "nginx-demo", "1.5.0"); !errors.Is(err, ErrConflict) {
		t.Fatalf("UpgradeMarketplace while locked = %v, want ErrConflict", err)
	}
}

func TestRecoverStuckStatesAndRouteCollisions(t *testing.T) {
	dataDir := t.TempDir()
	state, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("stuck-app", system.AppRecord{
		Domain: "stuck", Port: 8090, Status: "updating",
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.PutApp("healthy-app", system.AppRecord{
		Domain: "healthy", Port: 8091, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(config.Config{DataDir: dataDir, DockerHost: "tcp://127.0.0.1:2375"}, state)
	manager.RecoverStuckStates()

	recovered := state.Snapshot().Apps["stuck-app"]
	if recovered.Status != "failed" || !strings.Contains(recovered.LastError, "updating") {
		t.Fatalf("unexpected recovered app: %+v", recovered)
	}
	if healthy := state.Snapshot().Apps["healthy-app"]; healthy.Status != "running" {
		t.Fatalf("healthy app should remain running, got %+v", healthy)
	}

	if err := manager.UpdateDomain("stuck-app", "healthy", 8090); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected domain collision ErrConflict, got %v", err)
	}
	if err := manager.UpdateDomain("stuck-app", "stuck", 8091); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected port collision ErrConflict, got %v", err)
	}
	if err := manager.UpdateDomain("stuck-app", "stuck-new", 8092); err != nil {
		t.Fatalf("expected non-colliding UpdateDomain to succeed, got %v", err)
	}

	validCompose := "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"127.0.0.1:8095:80\"\n"
	if err := manager.Deploy(DeployRequest{AppName: "dup-app", Domain: "healthy", Port: 8095, Compose: validCompose}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected deploy domain collision ErrConflict, got %v", err)
	}
}
