package docker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

type fakeCommandRunner struct {
	output func(context.Context, commandRequest) ([]byte, error)
	calls  [][]string
}

func (runner *fakeCommandRunner) Output(ctx context.Context, request commandRequest) ([]byte, error) {
	runner.calls = append(runner.calls, append([]string(nil), request.arguments...))
	return runner.output(ctx, request)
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
	if len(containers) != 4 {
		t.Fatalf("got %d containers, want 4", len(containers))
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
	runner := &fakeCommandRunner{output: func(_ context.Context, _ commandRequest) ([]byte, error) {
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
	if strings.Join(runner.calls[0], " ") != "start "+containerID {
		t.Fatalf("unexpected start command: %v", runner.calls[0])
	}
	if strings.Join(runner.calls[1], " ") != "stop --time 10 "+containerID {
		t.Fatalf("unexpected stop command: %v", runner.calls[1])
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
	composePath := filepath.Join(manager.cfg.DataDir, "imports", project.AppName, "docker-compose.yml")
	storedCompose, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(storedCompose) != normalizedCompose {
		t.Fatalf("stored Compose = %q, want %q", storedCompose, normalizedCompose)
	}
	fileInfo, err := os.Stat(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("Compose permissions = %o, want 600", fileInfo.Mode().Perm())
	}
	if manager.state.Snapshot().ImportedProjects[projectName] != project {
		t.Fatalf("project was not persisted: %+v", manager.state.Snapshot().ImportedProjects)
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
