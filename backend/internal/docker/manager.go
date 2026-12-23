// Package docker discovers and manages containers through the configured Docker proxy.
package docker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"homestead/internal/config"
	"homestead/internal/system"

	"gopkg.in/yaml.v3"
)

var (
	// ErrInvalidContainerID indicates a container ID that is not a Docker hex ID.
	ErrInvalidContainerID = errors.New("invalid container ID")
	// ErrNotImportable indicates that the container has no accessible Compose source.
	ErrNotImportable = errors.New("container has no accessible Compose source")
	// ErrAlreadyManaged indicates that the Compose project is already tracked by Homestead.
	ErrAlreadyManaged = errors.New("Compose project is already managed")
	// ErrInvalidCompose indicates that the source cannot be resolved as a Compose project.
	ErrInvalidCompose = errors.New("invalid Compose project")
	// ErrDockerUnavailable indicates that the Docker API rejected or failed a request.
	ErrDockerUnavailable = errors.New("Docker container API unavailable")
)

const (
	maxComposeFiles = 10
	maxComposeBytes = 1 << 20
)

var (
	containerIDPattern = regexp.MustCompile(`^[a-f0-9]{12,64}$`)
	projectNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
)

// Container is the dashboard representation of one Docker container.
type Container struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AppName     string  `json:"app_name"`
	ProjectName string  `json:"project_name"`
	Origin      string  `json:"origin"`
	Status      string  `json:"status"`
	CanImport   bool    `json:"can_import"`
	CPUPercent  float64 `json:"cpu_percent"`
	MemoryBytes uint64  `json:"memory_bytes"`
	NetworkRx   uint64  `json:"network_rx_bytes"`
	NetworkTx   uint64  `json:"network_tx_bytes"`
}

// Manager lists Docker containers and records imported Compose projects.
type Manager struct {
	cfg    config.Config
	state  *system.StateStore
	runner commandRunner
}

// commandRequest holds the execution options for one Docker CLI command.
type commandRequest struct {
	timeout     time.Duration
	arguments   []string
	environment []string
	directory   string
	name        string
}

// commandRunner executes a command and returns its standard output.
type commandRunner interface {
	Output(context.Context, commandRequest) ([]byte, error)
}

// execRunner executes commands as child processes.
type execRunner struct{}

// Output runs a command with the supplied execution options.
func (execRunner) Output(ctx context.Context, request commandRequest) ([]byte, error) {
	command := exec.CommandContext(ctx, request.name, request.arguments...)
	command.Env = request.environment
	if request.directory != "" {
		command.Dir = request.directory
	}
	return command.Output()
}

// dockerContainer holds the subset of `docker ps` output used by the inventory.
type dockerContainer struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	State  string `json:"State"`
	Labels string `json:"Labels"`
}

// NewManager creates a Docker container manager.
func NewManager(cfg config.Config, state *system.StateStore) *Manager {
	return &Manager{cfg: cfg, state: state, runner: execRunner{}}
}

// List returns running and stopped containers, including those not created by Homestead.
func (manager *Manager) List(ctx context.Context) ([]Container, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second, arguments: []string{"ps", "--all", "--format", "json"},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: list Docker containers: %w", ErrDockerUnavailable, err)
	}

	state := manager.state.Snapshot()
	result := make([]Container, 0)
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var raw dockerContainer
		if err := decoder.Decode(&raw); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode Docker container list: %w", err)
		}
		if raw.ID == "" || raw.Names == "" {
			continue
		}
		labels := parseLabels(raw.Labels)
		projectName := labels["com.docker.compose.project"]
		appName, managed := manager.managedAppName(projectName, state)
		result = append(result, Container{
			ID: raw.ID, Name: raw.Names, AppName: appName,
			ProjectName: projectName, Origin: origin(managed), Status: raw.State,
			CanImport: !managed && manager.hasComposeSource(labels),
		})
	}
	return result, nil
}

// Start starts a container by its Docker ID, independent of its origin.
func (manager *Manager) Start(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"start", id},
	}); err != nil {
		return fmt.Errorf("start Docker container: %w", err)
	}
	return nil
}

// Stop stops a container by its Docker ID, independent of its origin.
func (manager *Manager) Stop(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"stop", "--time", "10", id},
	}); err != nil {
		return fmt.Errorf("stop Docker container: %w", err)
	}
	return nil
}

// Import stores a normalized, existing Compose project in Homestead without recreating it.
func (manager *Manager) Import(ctx context.Context, id string) (system.ImportedProject, string, error) {
	if !containerIDPattern.MatchString(id) {
		return system.ImportedProject{}, "", ErrInvalidContainerID
	}
	labels, err := manager.inspectLabels(ctx, id)
	if err != nil {
		return system.ImportedProject{}, "", err
	}
	projectName := labels["com.docker.compose.project"]
	if !projectNamePattern.MatchString(projectName) {
		return system.ImportedProject{}, "", ErrNotImportable
	}
	state := manager.state.Snapshot()
	if _, managed := manager.managedAppName(projectName, state); managed {
		return system.ImportedProject{}, "", ErrAlreadyManaged
	}

	composeFiles, projectDirectory, err := importSource(labels)
	if err != nil {
		return system.ImportedProject{}, "", err
	}
	arguments := []string{"compose", "--project-name", projectName, "--project-directory", projectDirectory}
	for _, composeFile := range composeFiles {
		arguments = append(arguments, "-f", composeFile)
	}
	arguments = append(arguments, "config", "--format", "yaml")
	composeYAML, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, directory: projectDirectory, arguments: arguments,
	})
	if err != nil {
		return system.ImportedProject{}, "", fmt.Errorf("resolve imported Compose project: %w", err)
	}
	if len(composeYAML) > maxComposeBytes || !validCompose(composeYAML) {
		return system.ImportedProject{}, "", ErrInvalidCompose
	}

	project := system.ImportedProject{AppName: importDirectoryName(projectName)}
	directory := filepath.Join(manager.cfg.DataDir, "imports", project.AppName)
	if err := os.MkdirAll(filepath.Dir(directory), 0o700); err != nil {
		return system.ImportedProject{}, "", fmt.Errorf("create import directory: %w", err)
	}
	if err := os.Mkdir(directory, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return system.ImportedProject{}, "", ErrAlreadyManaged
		}
		return system.ImportedProject{}, "", fmt.Errorf("create project directory: %w", err)
	}
	composePath := filepath.Join(directory, "docker-compose.yml")
	if err := os.WriteFile(composePath, composeYAML, 0o600); err != nil {
		return system.ImportedProject{}, "", removeImportDirectory(directory, fmt.Errorf("store imported Compose file: %w", err))
	}
	if err := manager.state.PutImportedProject(projectName, project); err != nil {
		if errors.Is(err, system.ErrConflict) {
			return system.ImportedProject{}, "", removeImportDirectory(directory, ErrAlreadyManaged)
		}
		return system.ImportedProject{}, "", removeImportDirectory(
			directory,
			fmt.Errorf("record imported Compose project: %w", err),
		)
	}
	return project, projectName, nil
}

// inspectLabels retrieves the Docker labels for a container.
func (manager *Manager) inspectLabels(ctx context.Context, id string) (map[string]string, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second, arguments: []string{"inspect", "--format={{json .Config.Labels}}", id},
	})
	if err != nil {
		return nil, fmt.Errorf("inspect Docker container: %w", err)
	}
	var labels map[string]string
	if err := json.Unmarshal(output, &labels); err != nil || labels == nil {
		return nil, ErrNotImportable
	}
	return labels, nil
}

// managedAppName resolves a Compose project to a persisted Homestead app or import.
func (manager *Manager) managedAppName(projectName string, state system.State) (string, bool) {
	if projectName == "homestead" {
		return "", true
	}
	if strings.HasPrefix(projectName, "homestead-") {
		appName := strings.TrimPrefix(projectName, "homestead-")
		if _, exists := state.Apps[appName]; exists {
			return appName, true
		}
	}
	if imported, exists := state.ImportedProjects[projectName]; exists {
		return imported.AppName, true
	}
	return "", false
}

// hasComposeSource reports whether accessible Compose files describe at least one service.
func (manager *Manager) hasComposeSource(labels map[string]string) bool {
	files, _, err := importSource(labels)
	if err != nil {
		return false
	}
	hasServices := false
	totalBytes := int64(0)
	for _, file := range files {
		source, err := os.Open(file)
		if err != nil {
			return false
		}
		document, readErr := io.ReadAll(io.LimitReader(source, maxComposeBytes+1))
		closeErr := source.Close()
		if readErr != nil || closeErr != nil || len(document) > maxComposeBytes {
			return false
		}
		totalBytes += int64(len(document))
		if totalBytes > maxComposeBytes {
			return false
		}
		var composeFile struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if err := yaml.Unmarshal(document, &composeFile); err != nil {
			return false
		}
		hasServices = hasServices || len(composeFile.Services) > 0
	}
	return hasServices
}

// run executes a Docker CLI command with a bounded context and minimal environment.
func (manager *Manager) run(ctx context.Context, request commandRequest) ([]byte, error) {
	commandContext, cancel := context.WithTimeout(ctx, request.timeout)
	defer cancel()
	request.name = "docker"
	request.environment = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"DOCKER_HOST=" + manager.cfg.DockerHost,
	}
	output, err := manager.runner.Output(commandContext, request)
	if err != nil {
		return nil, err
	}
	return output, nil
}

// parseLabels parses Docker's comma-separated label output, preserving Compose file lists.
func parseLabels(raw string) map[string]string {
	labels := make(map[string]string)
	lastKey := ""
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(part, "=")
		if ok {
			labels[key] = value
			lastKey = key
		} else if lastKey == "com.docker.compose.project.config_files" {
			labels[lastKey] += "," + part
		} else {
			lastKey = ""
		}
	}
	return labels
}

// removeImportDirectory cleans up an incomplete import and retains the original error.
func removeImportDirectory(directory string, cause error) error {
	if err := os.RemoveAll(directory); err != nil {
		return fmt.Errorf("%w; failed to remove partial import: %v", cause, err)
	}
	return cause
}

// importSource resolves and bounds the Compose source files named by Docker labels.
func importSource(labels map[string]string) ([]string, string, error) {
	rawFiles := strings.Split(labels["com.docker.compose.project.config_files"], ",")
	if len(rawFiles) == 0 || len(rawFiles) > maxComposeFiles || rawFiles[0] == "" {
		return nil, "", ErrNotImportable
	}
	projectDirectory := labels["com.docker.compose.project.working_dir"]
	if projectDirectory == "" {
		projectDirectory = filepath.Dir(rawFiles[0])
	}
	absoluteDirectory, err := filepath.Abs(projectDirectory)
	if err != nil {
		return nil, "", ErrNotImportable
	}
	directoryInfo, err := os.Stat(absoluteDirectory)
	if err != nil || !directoryInfo.IsDir() {
		return nil, "", ErrNotImportable
	}
	projectDirectory, err = filepath.EvalSymlinks(absoluteDirectory)
	if err != nil {
		return nil, "", ErrNotImportable
	}

	files := make([]string, 0, len(rawFiles))
	totalBytes := int64(0)
	for _, rawFile := range rawFiles {
		file := strings.TrimSpace(rawFile)
		if file == "" {
			return nil, "", ErrNotImportable
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(projectDirectory, file)
		}
		if extension := strings.ToLower(filepath.Ext(file)); extension != ".yml" && extension != ".yaml" {
			return nil, "", ErrNotImportable
		}
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil {
			return nil, "", ErrNotImportable
		}
		fileInfo, err := os.Stat(resolved)
		if err != nil || !fileInfo.Mode().IsRegular() {
			return nil, "", ErrNotImportable
		}
		totalBytes += fileInfo.Size()
		if totalBytes > maxComposeBytes {
			return nil, "", ErrNotImportable
		}
		files = append(files, resolved)
	}
	return files, projectDirectory, nil
}

// validCompose reports whether normalized YAML contains at least one service.
func validCompose(composeYAML []byte) bool {
	var document struct {
		Services map[string]interface{} `yaml:"services"`
	}
	return yaml.Unmarshal(composeYAML, &document) == nil && len(document.Services) > 0
}

// origin maps the persisted ownership decision to its API representation.
func origin(managed bool) string {
	if managed {
		return "homestead"
	}
	return "foreign"
}

// importDirectoryName derives a filesystem-safe, collision-resistant import directory name.
func importDirectoryName(projectName string) string {
	var sanitized strings.Builder
	for _, character := range strings.ToLower(projectName) {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') {
			sanitized.WriteRune(character)
		} else {
			sanitized.WriteByte('-')
		}
	}
	base := strings.Trim(sanitized.String(), "-")
	if len(base) > 24 {
		base = strings.Trim(base[:24], "-")
	}
	hash := sha256.Sum256([]byte(projectName))
	return base + "-" + hex.EncodeToString(hash[:4])
}
