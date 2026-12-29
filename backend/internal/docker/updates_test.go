package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"homestead/internal/system"
)

type fakeRegistryFetcher struct {
	digest string
	err    error
}

func (f fakeRegistryFetcher) FetchDigest(context.Context, imageRef) (string, error) {
	return f.digest, f.err
}

func TestParseImageRef(t *testing.T) {
	tests := []struct {
		raw      string
		registry string
		repo     string
		ref      string
		pinned   bool
		local    bool
	}{
		{raw: "busybox", registry: "registry-1.docker.io", repo: "library/busybox", ref: "latest"},
		{raw: "nginx:1.25-alpine", registry: "registry-1.docker.io", repo: "library/nginx", ref: "1.25-alpine"},
		{raw: "user/app:v2", registry: "registry-1.docker.io", repo: "user/app", ref: "v2"},
		{raw: "ghcr.io/org/svc:main", registry: "ghcr.io", repo: "org/svc", ref: "main"},
		{raw: "lscr.io/linuxserver/plex:latest", registry: "lscr.io", repo: "linuxserver/plex", ref: "latest"},
		{raw: "alpine@sha256:abcdef", pinned: true},
		{raw: "d9e853e87e55", pinned: true},
		{raw: "sha256:123456", local: true},
	}
	for _, test := range tests {
		t.Run(test.raw, func(t *testing.T) {
			got := parseImageRef(test.raw)
			if got.isPinned != test.pinned || got.isLocal != test.local {
				t.Fatalf("flags mismatch for %q: %+v", test.raw, got)
			}
			if !test.pinned && !test.local {
				if got.registry != test.registry || got.repository != test.repo || got.reference != test.ref {
					t.Fatalf("parseImageRef(%q) = %+v, want (%s, %s, %s)", test.raw, got, test.registry, test.repo, test.ref)
				}
			}
		})
	}
}

func TestUpdateEligibility(t *testing.T) {
	state := system.State{
		Apps: map[string]system.AppRecord{
			"market-app": {Source: "marketplace"},
			"custom-app": {Source: "custom"},
		},
	}
	tests := []struct {
		name       string
		project    string
		appName    string
		image      string
		hasCompose bool
		wantAllow  bool
		wantScope  string
	}{
		{name: "infrastructure", project: "homestead", image: "tecnativa/docker-socket-proxy:v0.4.1", hasCompose: true, wantAllow: false, wantScope: "none"},
		{name: "marketplace", project: "homestead-market-app", appName: "market-app", image: "nginx:alpine", hasCompose: true, wantAllow: false, wantScope: "none"},
		{name: "digest pinned", project: "pantry", image: "alpine@sha256:abc", hasCompose: true, wantAllow: false, wantScope: "none"},
		{name: "local image", project: "pantry", image: "sha256:abc", hasCompose: true, wantAllow: false, wantScope: "none"},
		{name: "standalone no compose", project: "", image: "nginx:latest", hasCompose: false, wantAllow: false, wantScope: "none"},
		{name: "custom app", project: "homestead-custom-app", appName: "custom-app", image: "nginx:latest", hasCompose: true, wantAllow: true, wantScope: "service"},
		{name: "foreign compose", project: "outside", image: "busybox:latest", hasCompose: true, wantAllow: true, wantScope: "service"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			allow, reason, scope := updateEligibility(test.project, test.appName, test.image, test.hasCompose, state)
			if allow != test.wantAllow || scope != test.wantScope {
				t.Fatalf("updateEligibility = (%t, %q, %q), want (%t, _, %q)", allow, reason, scope, test.wantAllow, test.wantScope)
			}
			if !allow && reason == "" {
				t.Fatal("disabled update must include a reason")
			}
		})
	}
}

func TestCheckAllUpdatesAndUpdateContainer(t *testing.T) {
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  app:\n    image: busybox:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labels := "com.docker.compose.project=outside,com.docker.compose.service=app," +
		"com.docker.compose.project.config_files=" + composeFile + ",com.docker.compose.project.working_dir=" + dir
	labelsJSON, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.service":              "app",
		"com.docker.compose.project.config_files": composeFile,
		"com.docker.compose.project.working_dir":  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	psLine, err := json.Marshal(dockerContainer{
		ID: "a1b2c3d4e5f6", Names: "updatable-app", Image: "busybox:latest", State: "running", Labels: labels,
	})
	if err != nil {
		t.Fatal(err)
	}

	var callsMu sync.Mutex
	var calls [][]string
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		joined := strings.Join(req.arguments, " ")
		callsMu.Lock()
		calls = append(calls, append([]string(nil), req.arguments...))
		callsMu.Unlock()
		switch {
		case strings.HasPrefix(joined, "ps --all --format json"):
			return psLine, nil
		case strings.HasPrefix(joined, "ps --all --filter"):
			return []byte("a1b2c3d4e5f6\n"), nil
		case strings.HasPrefix(joined, "inspect --format={{.Image}}"):
			return []byte("sha256:oldimage\n"), nil
		case strings.HasPrefix(joined, "inspect --format={{.Config.Image}}"):
			return []byte("busybox:latest\n"), nil
		case strings.HasPrefix(joined, "inspect --format={{json .Config.Labels}}"):
			return labelsJSON, nil
		case strings.HasPrefix(joined, "image inspect"):
			return []byte(`["busybox@sha256:1111"]`), nil
		default:
			return nil, nil
		}
	}})
	manager.registry = fakeRegistryFetcher{digest: "sha256:2222"}

	containers, err := manager.CheckAllUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 1 || containers[0].UpdateStatus != updateStatusAvailable || !containers[0].CanUpdate {
		t.Fatalf("expected available update, got %+v", containers)
	}

	manager.registry = fakeRegistryFetcher{digest: "sha256:1111"}
	containers, err = manager.CheckAllUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if containers[0].UpdateStatus != updateStatusUpToDate {
		t.Fatalf("expected up_to_date when digest matches, got %+v", containers[0])
	}

	if err := manager.UpdateContainer(context.Background(), "a1b2c3d4e5f6"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		foundPull := false
		foundUp := false
		callsMu.Lock()
		for _, call := range calls {
			joined := strings.Join(call, " ")
			if strings.Contains(joined, "pull app") {
				foundPull = true
			}
			if strings.Contains(joined, "up -d --no-deps app") {
				foundUp = true
			}
		}
		callsMu.Unlock()
		if foundPull && foundUp {
			lock := manager.projectLock("outside")
			if lock.TryLock() {
				lock.Unlock()
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	t.Fatalf("expected compose pull app and up -d --no-deps app, got %v", calls)
}

func TestUpdateContainerRejectsDisallowedTarget(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		if strings.Contains(strings.Join(req.arguments, " "), "Config.Image") {
			return []byte("alpine@sha256:abcdef\n"), nil
		}
		return []byte(`{"com.docker.compose.project":"homestead"}`), nil
	}})
	if err := manager.UpdateContainer(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrUpdateNotAllowed) {
		t.Fatalf("expected ErrUpdateNotAllowed, got %v", err)
	}
}

func TestParseBearerChallenge(t *testing.T) {
	params := parseBearerChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/busybox:pull"`)
	if params["realm"] != "https://auth.docker.io/token" || params["service"] != "registry.docker.io" {
		t.Fatalf("unexpected bearer params: %+v", params)
	}
}

func TestUpdateContainerRespectsSharedProjectLock(t *testing.T) {
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  app:\n    image: busybox:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labelsJSON, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "homestead-custom",
		"com.docker.compose.service":              "app",
		"com.docker.compose.project.config_files": composeFile,
		"com.docker.compose.project.working_dir":  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		if strings.Contains(strings.Join(req.arguments, " "), "Config.Image") {
			return []byte("busybox:latest\n"), nil
		}
		return labelsJSON, nil
	}})
	sharedLocks := system.NewProjectLocks()
	manager.SetProjectLocks(sharedLocks)

	lock := sharedLocks.Lock("homestead-custom")
	lock.Lock()
	defer lock.Unlock()

	if err := manager.UpdateContainer(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrUpdateInProgress) {
		t.Fatalf("expected ErrUpdateInProgress when shared project lock is held, got %v", err)
	}
}

func TestRegistrySSRFAndImageCoordGuards(t *testing.T) {
	disallowedIPs := []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0"}
	for _, raw := range disallowedIPs {
		ip := net.ParseIP(raw)
		if !isDisallowedRegistryIP(ip) {
			t.Errorf("expected %s to be blocked as disallowed registry IP", raw)
		}
	}
	if isDisallowedRegistryIP(net.ParseIP("1.1.1.1")) {
		t.Error("expected public IP 1.1.1.1 to be allowed")
	}
	for _, bad := range []string{"", "../secret", "repo?foo=bar", "tag#frag", "repo with spaces", "-leading-dash"} {
		if isValidImageCoord(bad) {
			t.Errorf("expected image coord %q to be rejected", bad)
		}
	}
	client := newRegistryClient()
	if _, err := client.FetchDigest(context.Background(), imageRef{
		raw: "localhost:5000/app:latest", registry: "localhost:5000", repository: "app", reference: "latest",
	}); err == nil {
		t.Fatal("expected localhost registry fetch to be rejected")
	}
}

func TestUpdateContainerRejectsFlagInjectionServiceLabel(t *testing.T) {
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  app:\n    image: busybox:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labelsJSON, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.service":              "--build",
		"com.docker.compose.project.config_files": composeFile,
		"com.docker.compose.project.working_dir":  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		if strings.Contains(strings.Join(req.arguments, " "), "Config.Image") {
			return []byte("busybox:latest\n"), nil
		}
		return labelsJSON, nil
	}})
	if err := manager.UpdateContainer(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrUpdateNotAllowed) {
		t.Fatalf("expected ErrUpdateNotAllowed for flag-like service name, got %v", err)
	}
}

func TestRunUpdateSchedulerLiveReloadAndOff(t *testing.T) {
	checked := make(chan struct{}, 8)
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, _ commandRequest) ([]byte, error) {
		select {
		case checked <- struct{}{}:
		default:
		}
		return []byte(""), nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		manager.RunUpdateScheduler(ctx, 0)
	}()

	time.Sleep(25 * time.Millisecond)
	if _, next := manager.UpdateCheckSchedule(); next != nil {
		t.Fatalf("expected no scheduled check when disabled, got %v", next)
	}

	manager.SetUpdateCheckInterval(20 * time.Millisecond)
	select {
	case <-checked:
	case <-time.After(time.Second):
		t.Fatal("expected scheduler to run after live interval enable")
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		last, _ := manager.UpdateCheckSchedule()
		if last != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if last, _ := manager.UpdateCheckSchedule(); last == nil {
		t.Fatal("expected lastCheckAllAt populated after scheduled run")
	}

	manager.SetUpdateCheckInterval(0)
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, next := manager.UpdateCheckSchedule(); next == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, next := manager.UpdateCheckSchedule(); next != nil {
		t.Fatalf("expected nextCheckAllAt cleared after setting interval to 0, got %v", next)
	}

	cancel()
	<-done
}
