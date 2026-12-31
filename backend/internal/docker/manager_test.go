package docker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

type fakeCommandRunner struct {
	mu     sync.Mutex
	output func(context.Context, commandRequest) ([]byte, error)
	calls  [][]string
}

func TestImportRejectsAlreadyManagedComposeProject(t *testing.T) {
	labels, err := json.Marshal(map[string]string{"com.docker.compose.project": "outside"})
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		_ context.Context,
		request commandRequest,
	) ([]byte, error) {
		if request.arguments[0] != "inspect" {
			t.Fatalf("unexpected Docker command: %v", request.arguments)
		}
		return labels, nil
	}})
	if err := manager.state.PutImportedProject("outside", system.ImportedProject{AppName: "outside"}); err != nil {
		t.Fatal(err)
	}

	_, _, err = manager.Import(context.Background(), "a1b2c3d4e5f6")
	if !errors.Is(err, ErrAlreadyManaged) {
		t.Fatalf("Import error = %v, want ErrAlreadyManaged", err)
	}
}

func TestDeleteEligibilityAndStackGuards(t *testing.T) {
	tests := []struct {
		name      string
		project   string
		appName   string
		managed   bool
		status    string
		count     int
		wantAllow bool
	}{
		{name: "infrastructure protected", project: "homestead", managed: true, status: "running", count: 1, wantAllow: false},
		{name: "removing disabled", project: "outside", status: "removing", count: 1, wantAllow: false},
		{name: "multi-container managed stack disabled", project: "pantry", appName: "pantry-abc", managed: true, status: "running", count: 2, wantAllow: false},
		{name: "single-container managed app allowed", project: "homestead-web", appName: "web", managed: true, status: "running", count: 1, wantAllow: true},
		{name: "foreign container allowed", project: "outside", status: "running", count: 2, wantAllow: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, reason := deleteEligibility(test.project, test.appName, test.managed, test.status, test.count)
			if got != test.wantAllow {
				t.Fatalf("deleteEligibility = %t (reason=%q), want %t", got, reason, test.wantAllow)
			}
			if !got && reason == "" {
				t.Fatal("disabled delete must include a human-readable reason")
			}
		})
	}
}

func TestDeleteForeignContainerDoesNotPassVolumesFlag(t *testing.T) {
	var calls [][]string
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		calls = append(calls, req.arguments)
		if req.arguments[0] == "inspect" {
			return []byte("{}\ntrue\nfalse\n"), nil
		}
		return nil, nil
	}})

	if _, err := manager.Delete(context.Background(), "a1b2c3d4e5f6"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[1][0] != "stop" || calls[2][0] != "rm" {
		t.Fatalf("unexpected Docker commands: %v", calls)
	}
	for _, arg := range calls[2] {
		if arg == "-v" || arg == "--volumes" {
			t.Fatalf("foreign container delete must not pass volume removal flag: %v", calls[2])
		}
	}
}

func TestDeleteMultiContainerImportedStackRejected(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
		switch req.arguments[0] {
		case "inspect":
			return []byte("{\"com.docker.compose.project\":\"pantry\"}\ntrue\nfalse\n"), nil
		case "ps":
			return []byte("aaa111222333\nbbb444555666\n"), nil
		default:
			t.Fatalf("unexpected command: %v", req.arguments)
			return nil, nil
		}
	}})
	if err := manager.state.PutImportedProject("pantry", system.ImportedProject{AppName: "pantry-abc12345"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Delete(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrPartOfStack) {
		t.Fatalf("expected ErrPartOfStack, got %v", err)
	}
}

func TestDeleteDelegatesOnlyVerifiedManagedAppContainers(t *testing.T) {
	newAppManager := func(t *testing.T, output func(context.Context, commandRequest) ([]byte, error)) (*Manager, string, string) {
		t.Helper()
		manager := newTestManager(t, &fakeCommandRunner{output: output})
		if err := manager.state.PutApp("web", system.AppRecord{Domain: "web", Port: 8080, Status: "running"}); err != nil {
			t.Fatal(err)
		}
		appDir := filepath.Join(manager.cfg.DataDir, "apps", "web")
		if err := os.MkdirAll(appDir, 0o700); err != nil {
			t.Fatal(err)
		}
		composeFile := filepath.Join(appDir, "docker-compose.yml")
		if err := os.WriteFile(composeFile, []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return manager, appDir, composeFile
	}

	t.Run("verified single-container managed app delegates", func(t *testing.T) {
		var inspectPayload []byte
		manager, appDir, composeFile := newAppManager(t, func(_ context.Context, req commandRequest) ([]byte, error) {
			if req.arguments[0] == "inspect" {
				return inspectPayload, nil
			}
			if req.arguments[0] == "ps" {
				return []byte("a1b2c3d4e5f6\n"), nil
			}
			t.Fatalf("unexpected Docker command: %v", req.arguments)
			return nil, nil
		})
		labelsJSON, err := json.Marshal(map[string]string{
			"com.docker.compose.project":              "homestead-web",
			"com.docker.compose.project.working_dir":  appDir,
			"com.docker.compose.project.config_files": composeFile,
			"com.docker.compose.service":              "app",
			"com.docker.compose.oneoff":               "False",
		})
		if err != nil {
			t.Fatal(err)
		}
		inspectPayload = append(labelsJSON, []byte("\ntrue\nfalse\n")...)

		result, err := manager.Delete(context.Background(), "a1b2c3d4e5f6")
		if err != nil {
			t.Fatalf("Delete returned unexpected error: %v", err)
		}
		if result.DelegatedAppName != "web" {
			t.Fatalf("DelegatedAppName = %q, want %q", result.DelegatedAppName, "web")
		}
	})

	spoofCases := []struct {
		name   string
		labels func(appDir, composeFile string) map[string]string
	}{
		{
			name: "missing workspace metadata",
			labels: func(_, _ string) map[string]string {
				return map[string]string{"com.docker.compose.project": "homestead-web"}
			},
		},
		{
			name: "mismatched working dir",
			labels: func(_, composeFile string) map[string]string {
				return map[string]string{
					"com.docker.compose.project":              "homestead-web",
					"com.docker.compose.project.working_dir":  t.TempDir(),
					"com.docker.compose.project.config_files": composeFile,
					"com.docker.compose.service":              "app",
				}
			},
		},
		{
			name: "unknown compose service",
			labels: func(appDir, composeFile string) map[string]string {
				return map[string]string{
					"com.docker.compose.project":              "homestead-web",
					"com.docker.compose.project.working_dir":  appDir,
					"com.docker.compose.project.config_files": composeFile,
					"com.docker.compose.service":              "spoofed",
				}
			},
		},
		{
			name: "oneoff container",
			labels: func(appDir, composeFile string) map[string]string {
				return map[string]string{
					"com.docker.compose.project":              "homestead-web",
					"com.docker.compose.project.working_dir":  appDir,
					"com.docker.compose.project.config_files": composeFile,
					"com.docker.compose.service":              "app",
					"com.docker.compose.oneoff":               "True",
				}
			},
		},
	}

	for _, test := range spoofCases {
		t.Run(test.name, func(t *testing.T) {
			var calls [][]string
			var inspectPayload []byte
			manager, appDir, composeFile := newAppManager(t, func(_ context.Context, req commandRequest) ([]byte, error) {
				calls = append(calls, req.arguments)
				if req.arguments[0] == "inspect" {
					return inspectPayload, nil
				}
				return nil, nil
			})
			labelsJSON, err := json.Marshal(test.labels(appDir, composeFile))
			if err != nil {
				t.Fatal(err)
			}
			inspectPayload = append(labelsJSON, []byte("\ntrue\nfalse\n")...)

			result, err := manager.Delete(context.Background(), "a1b2c3d4e5f6")
			if err != nil {
				t.Fatalf("Delete returned unexpected error: %v", err)
			}
			if result.DelegatedAppName != "" {
				t.Fatalf("expected no delegation for %s, got %q", test.name, result.DelegatedAppName)
			}
			if len(calls) != 3 || calls[1][0] != "stop" || calls[2][0] != "rm" {
				t.Fatalf("expected stop+rm only for spoofed container, got %v", calls)
			}
		})
	}
}

func TestDeleteImportedProjectPropagatesCleanupErrors(t *testing.T) {
	t.Run("filesystem removal error", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
			if req.arguments[0] == "inspect" {
				return []byte("{\"com.docker.compose.project\":\"pantry\"}\nfalse\nfalse\n"), nil
			}
			if req.arguments[0] == "ps" {
				return []byte("a1b2c3d4e5f6\n"), nil
			}
			return nil, nil
		}})
		if err := manager.state.PutImportedProject("pantry", system.ImportedProject{AppName: "pantry-abc12345"}); err != nil {
			t.Fatal(err)
		}
		importDir := filepath.Join(manager.cfg.DataDir, "imports", "pantry-abc12345")
		if err := os.MkdirAll(importDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(importDir, "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(importDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(importDir, 0o700) })

		if _, err := manager.Delete(context.Background(), "a1b2c3d4e5f6"); err == nil {
			t.Fatal("expected Delete to propagate import directory removal error")
		}
		if _, exists := manager.state.Snapshot().ImportedProjects["pantry"]; !exists {
			t.Fatal("imported project record must remain when directory removal fails")
		}
	})

	t.Run("state deletion error", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		state, err := system.NewStateStore(filepath.Join(stateDir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		manager := &Manager{
			cfg:   config.Config{DockerHost: "tcp://127.0.0.1:2375", DataDir: filepath.Join(root, "data")},
			state: state,
			runner: &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
				if req.arguments[0] == "inspect" {
					return []byte("{\"com.docker.compose.project\":\"pantry\"}\nfalse\nfalse\n"), nil
				}
				if req.arguments[0] == "ps" {
					return []byte("a1b2c3d4e5f6\n"), nil
				}
				return nil, nil
			}},
		}
		if err := manager.state.PutImportedProject("pantry", system.ImportedProject{AppName: "pantry-abc12345"}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(stateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })

		if err := manager.DeleteImportedProject(context.Background(), "pantry"); err == nil {
			t.Fatal("expected DeleteImportedProject to propagate state persistence error")
		}
	})
}

func TestImportRejectsInvalidAndOversizedComposeOutput(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labels, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.project.config_files": composeFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		output []byte
		err    error
	}{
		{name: "invalid Compose", output: []byte("services: {}\n")},
		{name: "output limit", err: errOutputLimit},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager := newTestManager(t, &fakeCommandRunner{output: func(
				_ context.Context,
				request commandRequest,
			) ([]byte, error) {
				if request.arguments[0] == "inspect" {
					return labels, nil
				}
				return test.output, test.err
			}})

			_, _, err := manager.Import(context.Background(), "a1b2c3d4e5f6")
			if !errors.Is(err, ErrInvalidCompose) {
				t.Fatalf("Import error = %v, want ErrInvalidCompose", err)
			}
		})
	}
}

func TestExecRunnerBoundsStdoutWhileStreaming(t *testing.T) {
	output, err := (execRunner{}).Output(context.Background(), commandRequest{
		name: "/bin/sh", arguments: []string{"-c", "head -c 100 /dev/zero"},
		environment: []string{"PATH=/usr/bin:/bin"}, maxOutput: 16,
	})
	if !errors.Is(err, errOutputLimit) {
		t.Fatalf("Output length = %d, error = %v; want errOutputLimit", len(output), err)
	}
	if len(output) != 0 {
		t.Fatalf("Output returned %d bytes after exceeding its limit, want no output", len(output))
	}
}

func (runner *fakeCommandRunner) Output(ctx context.Context, request commandRequest) ([]byte, error) {
	runner.mu.Lock()
	runner.calls = append(runner.calls, append([]string(nil), request.arguments...))
	runner.mu.Unlock()
	return runner.output(ctx, request)
}

func TestImportSourceRejectsUnsafeComposePaths(t *testing.T) {
	root := t.TempDir()
	workingDirectory := filepath.Join(root, "project")
	if err := os.Mkdir(workingDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	nonYAML := filepath.Join(workingDirectory, "compose.txt")
	if err := os.WriteFile(nonYAML, []byte("not Compose"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(workingDirectory, "compose.yml")
	if err := os.Symlink(nonYAML, symlink); err != nil {
		t.Fatal(err)
	}
	outsideDirectory := filepath.Join(root, "outside")
	if err := os.Mkdir(outsideDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideCompose := filepath.Join(outsideDirectory, "compose.yml")
	if err := os.WriteFile(outsideCompose, []byte("services: {}"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		file string
	}{
		{name: "symlink to non-YAML target", file: symlink},
		{name: "parent traversal", file: filepath.Join("..", "outside", "compose.yml")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := importSource(map[string]string{
				"com.docker.compose.project.config_files": test.file,
				"com.docker.compose.project.working_dir":  workingDirectory,
			})
			if !errors.Is(err, ErrNotImportable) {
				t.Fatalf("importSource error = %v, want ErrNotImportable", err)
			}
		})
	}
}

func TestImportDirectoryNameStaysWithinAppNameLimit(t *testing.T) {
	name := importDirectoryName(strings.Repeat("a", 63))
	if len(name) > 32 {
		t.Fatalf("import directory name length = %d, want <= 32: %q", len(name), name)
	}
}

func TestListIncludesForeignAndStoppedContainers(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		if strings.Join(request.arguments, " ") != "ps --all --format json" {
			t.Fatalf("unexpected Docker command: %v", request.arguments)
		}
		containers := []dockerContainer{
			{
				ID: "111111111111", Names: "managed-web", State: "running",
				Labels: "com.docker.compose.project=homestead-media",
			},
			{
				ID: "222222222222", Names: "foreign-web", State: "exited",
				Labels: "com.docker.compose.project=outside,com.docker.compose.project.config_files=" + composeFile +
					",com.docker.compose.project.working_dir=" + filepath.Dir(composeFile),
			},
			{ID: "333333333333", Names: "plain-container", State: "running"},
			{ID: "444444444444", Names: "homestead-docker-socket-proxy", State: "running", Labels: "com.docker.compose.project=homestead"},
			{
				ID: "555555555555", Names: "imported-web", State: "running",
				Labels: "com.docker.compose.project=adopted,com.docker.compose.project.config_files=" + composeFile +
					",com.docker.compose.project.working_dir=" + filepath.Dir(composeFile),
			},
		}
		var output strings.Builder
		for _, container := range containers {
			encoded, err := json.Marshal(container)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(encoded)
			output.WriteByte('\n')
		}
		return []byte(output.String()), nil
	}}
	manager := newTestManager(t, runner)
	if err := manager.state.PutApp("media", system.AppRecord{Status: "running"}); err != nil {
		t.Fatal(err)
	}

	containers, err := manager.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 5 {
		t.Fatalf("got %d containers, want 5", len(containers))
	}
	if containers[0].Origin != "homestead" || containers[0].AppName != "media" {
		t.Fatalf("unexpected managed container: %+v", containers[0])
	}
	if containers[1].Origin != "foreign" || !containers[1].CanImport || containers[1].Status != "exited" {
		t.Fatalf("unexpected foreign Compose container: %+v", containers[1])
	}
	if containers[2].Origin != "foreign" || containers[2].CanImport {
		t.Fatalf("unexpected plain container: %+v", containers[2])
	}
	if containers[3].Origin != "homestead" || containers[3].AppName != "" || containers[3].CanImport {
		t.Fatalf("unexpected Homestead infrastructure container: %+v", containers[3])
	}
	if err := manager.state.PutImportedProject("adopted", system.ImportedProject{AppName: "adopted-app"}); err != nil {
		t.Fatal(err)
	}
	containers, err = manager.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if containers[4].Origin != "homestead" || containers[4].AppName != "adopted-app" || containers[4].CanImport {
		t.Fatalf("unexpected imported Homestead project: %+v", containers[4])
	}
}

func TestListIdentifiesDockerAPIUnavailable(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		context.Context,
		commandRequest,
	) ([]byte, error) {
		return nil, errors.New("container listing is disabled")
	}})

	_, err := manager.List(context.Background())
	if !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("List error = %v, want ErrDockerUnavailable", err)
	}
}

func TestStartAndStopUseContainerIDs(t *testing.T) {
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		if request.arguments[0] == "inspect" {
			return []byte("null"), nil
		}
		return nil, nil
	}}
	manager := newTestManager(t, runner)
	const containerID = "a1b2c3d4e5f6"

	if err := manager.Start(context.Background(), containerID); err != nil {
		t.Fatal(err)
	}
	if err := manager.Stop(context.Background(), containerID); err != nil {
		t.Fatal(err)
	}
	if strings.Join(runner.calls[1], " ") != "start "+containerID {
		t.Fatalf("unexpected start command: %v", runner.calls[1])
	}
	if strings.Join(runner.calls[3], " ") != "stop --time 10 "+containerID {
		t.Fatalf("unexpected stop command: %v", runner.calls[3])
	}
}

func TestStopProtectsHomesteadInfrastructureContainers(t *testing.T) {
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		if request.arguments[0] != "inspect" {
			t.Fatalf("unexpected Docker command: %v", request.arguments)
		}
		return []byte(`{"com.docker.compose.project":"homestead"}`), nil
	}}
	manager := newTestManager(t, runner)

	if err := manager.Stop(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Stop error = %v, want ErrProtectedContainer", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("Docker commands = %v, want inspect only", runner.calls)
	}
}

func TestContainerLifecycleMapsMissingContainers(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		context.Context,
		commandRequest,
	) ([]byte, error) {
		return nil, errors.New("Error: No such object: a1b2c3d4e5f6")
	}})

	err := manager.Start(context.Background(), "a1b2c3d4e5f6")
	if !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("Start error = %v, want ErrContainerNotFound", err)
	}
}

func TestImportStoresAndTracksComposeProject(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labels, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.project.config_files": composeFile,
		"com.docker.compose.project.working_dir":  filepath.Dir(composeFile),
	})
	if err != nil {
		t.Fatal(err)
	}
	const normalizedCompose = "name: outside\nservices:\n  web:\n    image: nginx\n"
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		switch request.arguments[0] {
		case "inspect":
			return labels, nil
		case "compose":
			if strings.Join(request.arguments[:3], " ") != "compose --project-name outside" {
				t.Fatalf("Compose project name was not preserved: %v", request.arguments)
			}
			for _, argument := range []string{"--no-interpolate", "--no-env-resolution"} {
				if !strings.Contains(strings.Join(request.arguments, " "), argument) {
					t.Errorf("Compose config command omitted %q: %v", argument, request.arguments)
				}
			}
			if request.maxOutput != maxComposeBytes {
				t.Errorf("Compose output limit = %d, want %d", request.maxOutput, maxComposeBytes)
			}
			return []byte(normalizedCompose), nil
		default:
			t.Fatalf("unexpected Docker command: %v", request.arguments)
			return nil, nil
		}
	}}
	manager := newTestManager(t, runner)

	project, projectName, err := manager.Import(context.Background(), "a1b2c3d4e5f6")
	if err != nil {
		t.Fatal(err)
	}
	if projectName != "outside" {
		t.Fatalf("project name = %q, want outside", projectName)
	}
	composePath := filepath.Join(manager.cfg.DataDir, "apps", project.AppName, "docker-compose.yml")
	storedCompose, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(storedCompose), "image: nginx") {
		t.Fatalf("stored Compose missing service image:\n%s", storedCompose)
	}
	fileInfo, err := os.Stat(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("Compose permissions = %o, want 600", fileInfo.Mode().Perm())
	}
	app, exists := manager.state.Snapshot().Apps[project.AppName]
	if !exists {
		t.Fatalf("imported app was not persisted in Apps: %+v", manager.state.Snapshot().Apps)
	}
	if app.Origin != "import" || app.Source != "custom" || app.ComposeProject != projectName || app.OriginalComposeFile != composeFile {
		t.Fatalf("unexpected imported AppRecord: %+v", app)
	}
}

func TestImportRejectsContainersWithoutComposeSource(t *testing.T) {
	labels, err := json.Marshal(map[string]string{"com.docker.compose.project": "outside"})
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		_ context.Context,
		request commandRequest,
	) ([]byte, error) {
		if request.arguments[0] != "inspect" {
			t.Fatalf("unexpected Docker command: %v", request.arguments)
		}
		return labels, nil
	}})

	_, _, err = manager.Import(context.Background(), "a1b2c3d4e5f6")
	if !errors.Is(err, ErrNotImportable) {
		t.Fatalf("Import error = %v, want ErrNotImportable", err)
	}
}

func TestImportKeepsDockerFailuresDistinctFromInvalidCompose(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labels, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.project.config_files": composeFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		_ context.Context,
		request commandRequest,
	) ([]byte, error) {
		if request.arguments[0] == "inspect" {
			return labels, nil
		}
		return nil, errors.New("Docker is unavailable")
	}})

	_, _, err = manager.Import(context.Background(), "a1b2c3d4e5f6")
	if err == nil || errors.Is(err, ErrInvalidCompose) {
		t.Fatalf("Import error = %v, want a Docker command failure", err)
	}
}

func TestParseLabelsPreservesMultipleComposeFiles(t *testing.T) {
	labels := parseLabels(
		"com.docker.compose.project=outside," +
			"com.docker.compose.project.config_files=/srv/compose/base.yml,/srv/compose/override.yml," +
			"com.docker.compose.project.working_dir=/srv/compose",
	)
	if got, want := labels["com.docker.compose.project.config_files"], "/srv/compose/base.yml,/srv/compose/override.yml"; got != want {
		t.Fatalf("config_files = %q, want %q", got, want)
	}
}

func TestListDoesNotOfferImportForInvalidComposeSource(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &fakeCommandRunner{output: func(_ context.Context, _ commandRequest) ([]byte, error) {
		labels := "com.docker.compose.project=outside,com.docker.compose.project.config_files=" + composeFile
		encoded, err := json.Marshal(dockerContainer{
			ID: "222222222222", Names: "invalid-compose", State: "running", Labels: labels,
		})
		if err != nil {
			t.Fatal(err)
		}
		return encoded, nil
	}}
	manager := newTestManager(t, runner)

	containers, err := manager.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 1 || containers[0].CanImport {
		t.Fatalf("invalid Compose source should not be importable: %+v", containers)
	}
}

func TestStartRejectsInvalidContainerID(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(
		context.Context,
		commandRequest,
	) ([]byte, error) {
		t.Fatal("Docker command ran for an invalid ID")
		return nil, nil
	}})

	if err := manager.Start(context.Background(), "not-an-id"); !errors.Is(err, ErrInvalidContainerID) {
		t.Fatalf("Start error = %v, want ErrInvalidContainerID", err)
	}
}

func TestRestartContainerGuardsAndCommand(t *testing.T) {
	t.Run("rejects invalid container ID", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
			t.Fatal("Docker command should not run for invalid ID")
			return nil, nil
		}})
		if err := manager.Restart(context.Background(), "bad"); !errors.Is(err, ErrInvalidContainerID) {
			t.Fatalf("Restart error = %v, want ErrInvalidContainerID", err)
		}
	})

	t.Run("rejects protected infrastructure container", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
			if req.arguments[0] != "inspect" {
				t.Fatalf("unexpected command: %v", req.arguments)
			}
			return []byte(`{"com.docker.compose.project":"homestead"}`), nil
		}})
		if err := manager.Restart(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
			t.Fatalf("Restart error = %v, want ErrProtectedContainer", err)
		}
	})

	t.Run("runs docker restart with timeout", func(t *testing.T) {
		var calls [][]string
		manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
			calls = append(calls, req.arguments)
			if req.arguments[0] == "inspect" {
				return []byte(`{}`), nil
			}
			return nil, nil
		}})
		if err := manager.Restart(context.Background(), "a1b2c3d4e5f6"); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 2 || strings.Join(calls[1], " ") != "restart --time 10 a1b2c3d4e5f6" {
			t.Fatalf("unexpected Docker commands: %v", calls)
		}
	})
}

func TestReadImportedCompose(t *testing.T) {
	manager := newTestManager(t, &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
		return nil, nil
	}})
	if _, err := manager.ReadImportedCompose("missing"); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("expected ErrContainerNotFound, got %v", err)
	}
	if err := manager.state.PutImportedProject("pantry", system.ImportedProject{AppName: "pantry-abc12345"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(manager.cfg.DataDir, "imports", "pantry-abc12345")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	want := "services:\n  db:\n    image: postgres:16\n"
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := manager.ReadImportedCompose("pantry")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("ReadImportedCompose = %q, want %q", got, want)
	}
}

func TestContainerLogsGuardsTimestampsAndTruncation(t *testing.T) {
	t.Run("rejects invalid container ID", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
			t.Fatal("Docker command should not run for invalid ID")
			return nil, nil
		}})
		if _, _, err := manager.Logs(context.Background(), "not-hex", false); !errors.Is(err, ErrInvalidContainerID) {
			t.Fatalf("Logs error = %v, want ErrInvalidContainerID", err)
		}
	})

	t.Run("passes tail and timestamps flags", func(t *testing.T) {
		var gotArgs []string
		manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
			gotArgs = req.arguments
			if !req.combinedOutput || !req.allowTruncate {
				t.Fatalf("expected combinedOutput and allowTruncate to be true: %+v", req)
			}
			return []byte("2026-12-24T12:00:00Z hello\n"), nil
		}})
		logs, truncated, err := manager.Logs(context.Background(), "a1b2c3d4e5f6", true)
		if err != nil {
			t.Fatal(err)
		}
		if truncated || !strings.Contains(logs, "hello") {
			t.Fatalf("unexpected logs result: logs=%q truncated=%t", logs, truncated)
		}
		if got := strings.Join(gotArgs, " "); got != "logs --tail 200 --timestamps a1b2c3d4e5f6" {
			t.Fatalf("args = %q, want logs --tail 200 --timestamps a1b2c3d4e5f6", got)
		}
	})

	t.Run("reports truncation cleanly", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
			return []byte("partial"), errOutputTruncated
		}})
		logs, truncated, err := manager.Logs(context.Background(), "a1b2c3d4e5f6", false)
		if err != nil || !truncated || logs != "partial" {
			t.Fatalf("Logs() = (%q, %t, %v), want (\"partial\", true, nil)", logs, truncated, err)
		}
	})
}

func TestExecRunnerCombinesAndTruncatesLogs(t *testing.T) {
	output, err := (execRunner{}).Output(context.Background(), commandRequest{
		name:           "/bin/sh",
		arguments:      []string{"-c", "echo out; echo err >&2; head -c 100 /dev/zero"},
		environment:    []string{"PATH=/usr/bin:/bin"},
		maxOutput:      12,
		combinedOutput: true,
		allowTruncate:  true,
	})
	if !errors.Is(err, errOutputTruncated) {
		t.Fatalf("error = %v, want errOutputTruncated", err)
	}
	if len(output) != 12 || !strings.Contains(string(output), "out") || !strings.Contains(string(output), "err") {
		t.Fatalf("unexpected combined truncated output: %q (len=%d)", string(output), len(output))
	}
}

func TestLimitedBufferConcurrentWritesRaceSafe(t *testing.T) {
	buffer := &limitedBuffer{limit: 64, allowTruncate: true}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := buffer.Write([]byte("hello ")); err != nil {
					t.Errorf("unexpected write error: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	if buffer.Len() != 64 || !buffer.Exceeded() || len(buffer.Bytes()) != 64 {
		t.Fatalf("unexpected buffer state: len=%d exceeded=%t bytes=%d", buffer.Len(), buffer.Exceeded(), len(buffer.Bytes()))
	}
}

func TestContainerDetailsAndCompose(t *testing.T) {
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yml")
	composeYAML := "services:\n  web:\n    image: nginx:alpine\n"
	if err := os.WriteFile(composeFile, []byte(composeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	labelsJSON, err := json.Marshal(map[string]string{
		"com.docker.compose.project":              "outside",
		"com.docker.compose.service":              "web",
		"com.docker.compose.project.working_dir":  dir,
		"com.docker.compose.project.config_files": composeFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("returns non-secret details and Compose source", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(_ context.Context, req commandRequest) ([]byte, error) {
			joined := strings.Join(req.arguments, " ")
			if strings.Contains(joined, ".NetworkSettings.Ports") {
				return []byte(`"a1b2c3d4e5f67890"` + "\n" + `"/outside-web"` + "\n" + `"nginx:alpine"` + "\n" + `"running"` + "\n" + string(labelsJSON) + "\n" + `{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}]}` + "\n" + `"unless-stopped"` + "\n"), nil
			}
			if strings.Contains(joined, "{{.Name}}") {
				return append([]byte("/outside-web\n"), labelsJSON...), nil
			}
			return labelsJSON, nil
		}})
		details, err := manager.Details(context.Background(), "a1b2c3d4e5f6")
		if err != nil {
			t.Fatal(err)
		}
		if details.ID != "a1b2c3d4e5f6" || details.Name != "outside-web" || details.ServiceName != "web" || !details.CanImport {
			t.Fatalf("unexpected details: %+v", details)
		}
		if len(details.Ports) != 1 || details.Ports[0] != "127.0.0.1:8080 -> 80/tcp" {
			t.Fatalf("unexpected ports: %+v", details.Ports)
		}
		if len(details.ComposeFiles) != 1 || details.ComposeFiles[0] != composeFile {
			t.Fatalf("unexpected compose files: %+v", details.ComposeFiles)
		}
		content, reason, err := manager.ReadContainerCompose(context.Background(), "a1b2c3d4e5f6")
		if err != nil || content != composeYAML || reason == "" {
			t.Fatalf("ReadContainerCompose = (%q, %q, %v)", content, reason, err)
		}
	})

	t.Run("returns blank Compose and reason for standalone container", func(t *testing.T) {
		manager := newTestManager(t, &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
			return []byte("/standalone-app\n{}"), nil
		}})
		content, reason, err := manager.ReadContainerCompose(context.Background(), "a1b2c3d4e5f6")
		if err != nil || content != "" || reason == "" {
			t.Fatalf("expected blank Compose with reason, got (%q, %q, %v)", content, reason, err)
		}
	})

	t.Run("returns read-only Compose for managed core system apps only", func(t *testing.T) {
		dataDir := t.TempDir()
		coreDir := filepath.Join(dataDir, "core")
		appDir := filepath.Join(dataDir, "apps", "demo")
		if err := os.MkdirAll(coreDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(appDir, 0o700); err != nil {
			t.Fatal(err)
		}
		coreCompose := filepath.Join(coreDir, "docker-compose.yml")
		coreYAML := "services:\n  caddy:\n    image: caddy:2.10-alpine\n"
		appCompose := filepath.Join(appDir, "docker-compose.yml")
		if err := os.WriteFile(coreCompose, []byte(coreYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(appCompose, []byte("services:\n  demo:\n    image: nginx\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		makeManager := func(name string, labels map[string]string) *Manager {
			raw, err := json.Marshal(labels)
			if err != nil {
				t.Fatal(err)
			}
			payload := append([]byte("/"+name+"\n"), raw...)
			return &Manager{
				cfg: config.Config{DataDir: dataDir, DockerHost: "tcp://127.0.0.1:2375"},
				runner: &fakeCommandRunner{output: func(context.Context, commandRequest) ([]byte, error) {
					return payload, nil
				}},
			}
		}
		coreManager := makeManager("homestead-caddy", map[string]string{
			"com.docker.compose.project":              "core",
			"com.docker.compose.project.working_dir":  coreDir,
			"com.docker.compose.project.config_files": coreCompose,
			"com.docker.compose.service":              "caddy",
			"io.appliance.managed":                    "true",
			"io.appliance.role":                       "core-proxy",
		})
		got, reason, err := coreManager.ReadContainerCompose(context.Background(), "a1b2c3d4e5f6")
		if err != nil || got != coreYAML || !strings.Contains(reason, "System container") {
			t.Fatalf("core ReadContainerCompose = (%q, %q, %v)", got, reason, err)
		}
		spoofNameManager := makeManager("evil-web", map[string]string{
			"com.docker.compose.project":              "core",
			"com.docker.compose.project.working_dir":  coreDir,
			"com.docker.compose.project.config_files": coreCompose,
			"com.docker.compose.service":              "caddy",
			"io.appliance.managed":                    "true",
			"io.appliance.role":                       "core-proxy",
		})
		got, _, err = spoofNameManager.ReadContainerCompose(context.Background(), "a1b2c3d4e5f6")
		if err != nil || got != "" {
			t.Fatalf("expected spoofed label container access to core Compose to be blocked, got (%q, %v)", got, err)
		}
		spoofPathManager := makeManager("homestead-caddy", map[string]string{
			"com.docker.compose.project":              "homestead-demo",
			"com.docker.compose.project.working_dir":  appDir,
			"com.docker.compose.project.config_files": appCompose,
			"com.docker.compose.service":              "demo",
			"io.appliance.managed":                    "true",
			"io.appliance.role":                       "core-proxy",
		})
		got, _, err = spoofPathManager.ReadContainerCompose(context.Background(), "a1b2c3d4e5f6")
		if err != nil || got != "" {
			t.Fatalf("expected homestead-caddy access to apps/ Compose to be blocked, got (%q, %v)", got, err)
		}
	})
}

func TestApplianceManagedLabelAndSafeModeDeleteProtection(t *testing.T) {
	runner := &fakeCommandRunner{output: func(_ context.Context, _ commandRequest) ([]byte, error) {
		encoded, err := json.Marshal(dockerContainer{
			ID:     "999999999999",
			Names:  "homestead-rauthy",
			Image:  "ghcr.io/sebadob/rauthy:0.38.5",
			State:  "running",
			Labels: "com.docker.compose.project=rauthy,io.appliance.managed=true,io.appliance.role=core-auth",
		})
		if err != nil {
			t.Fatal(err)
		}
		return encoded, nil
	}}
	manager := newTestManager(t, runner)
	containers, err := manager.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 1 {
		t.Fatalf("expected 1 container, got %d", len(containers))
	}
	if containers[0].Origin != "homestead" || containers[0].CanImport {
		t.Fatalf("expected homestead-rauthy classified as managed and non-importable: %+v", containers[0])
	}
	if containers[0].CanDelete || !strings.Contains(containers[0].DeleteDisabledReason, "Safe Mode") {
		t.Fatalf("expected Safe Mode delete protection on core-auth container: %+v", containers[0])
	}
	if containers[0].CanUpdate || !strings.Contains(containers[0].UpdateDisabledReason, "Safe Mode") {
		t.Fatalf("expected Safe Mode update protection on core-auth container: %+v", containers[0])
	}
	safeOff := false
	if _, err := manager.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	containers, err = manager.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !containers[0].CanDelete {
		t.Fatalf("expected core-auth container deletable when Safe Mode is off: %+v", containers[0])
	}
	if strings.Contains(containers[0].UpdateDisabledReason, "Safe Mode") {
		t.Fatalf("expected Safe Mode update protection lifted when Safe Mode is off: %+v", containers[0])
	}
}

func TestStopProtectsCoreApplianceWhenSafeModeOn(t *testing.T) {
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		if request.arguments[0] == "inspect" {
			labelsJSON := `{"com.docker.compose.project":"rauthy","io.appliance.managed":"true","io.appliance.role":"core-auth"}`
			if strings.Contains(strings.Join(request.arguments, " "), ".State.Running") {
				return []byte(labelsJSON + "\ntrue\nfalse\n"), nil
			}
			return []byte(labelsJSON), nil
		}
		return nil, nil
	}}
	manager := newTestManager(t, runner)
	if err := manager.Stop(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Stop error with Safe Mode on = %v, want ErrProtectedContainer", err)
	}
	if err := manager.Restart(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Restart error with Safe Mode on = %v, want ErrProtectedContainer", err)
	}
	if _, err := manager.Delete(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Delete error with Safe Mode on = %v, want ErrProtectedContainer", err)
	}
	if len(runner.calls) != 3 {
		t.Fatalf("Docker commands with Safe Mode on = %v, want 3 inspects only", runner.calls)
	}
	safeOff := false
	if _, err := manager.state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Stop(context.Background(), "a1b2c3d4e5f6"); err != nil {
		t.Fatalf("Stop error with Safe Mode off = %v, want nil", err)
	}
	if len(runner.calls) != 5 || runner.calls[4][0] != "stop" {
		t.Fatalf("expected inspect+stop with Safe Mode off, got %v", runner.calls)
	}
}

func TestCoreComposeProjectsProtectedWithoutRoleLabel(t *testing.T) {
	if canUpdate, _, _ := updateEligibility("core", "", "caddy:2", true, system.State{}); canUpdate {
		t.Fatal("expected core compose project ineligible for direct container updates")
	}
	if canUpdate, _, _ := updateEligibility("rauthy", "", "ghcr.io/sebadob/rauthy:0.38.5", true, system.State{}); canUpdate {
		t.Fatal("expected rauthy compose project ineligible for direct container updates")
	}
	runner := &fakeCommandRunner{output: func(_ context.Context, request commandRequest) ([]byte, error) {
		if request.arguments[0] == "inspect" {
			labelsJSON := `{"com.docker.compose.project":"core"}`
			if strings.Contains(strings.Join(request.arguments, " "), ".State.Running") {
				return []byte(labelsJSON + "\ntrue\nfalse\n"), nil
			}
			return []byte(labelsJSON), nil
		}
		return nil, nil
	}}
	manager := newTestManager(t, runner)
	if err := manager.Stop(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Stop on core project without role label = %v, want ErrProtectedContainer", err)
	}
	if err := manager.Restart(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Restart on core project without role label = %v, want ErrProtectedContainer", err)
	}
	if _, err := manager.Delete(context.Background(), "a1b2c3d4e5f6"); !errors.Is(err, ErrProtectedContainer) {
		t.Fatalf("Delete on core project without role label = %v, want ErrProtectedContainer", err)
	}
}

func newTestManager(t *testing.T, runner commandRunner) *Manager {
	t.Helper()
	root := t.TempDir()
	state, err := system.NewStateStore(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Manager{
		cfg:   config.Config{DockerHost: "tcp://127.0.0.1:2375", DataDir: filepath.Join(root, "data")},
		state: state, runner: runner,
	}
}
