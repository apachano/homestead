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
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"homestead/internal/config"
	"homestead/internal/system"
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
	// ErrContainerNotFound indicates that a Docker container does not exist.
	ErrContainerNotFound = errors.New("Docker container not found")
	// ErrProtectedContainer indicates that a Homestead infrastructure container cannot be stopped or deleted.
	ErrProtectedContainer = errors.New("Homestead infrastructure container is protected")
	// ErrPartOfStack indicates that a container belongs to a multi-container managed stack and cannot be deleted alone.
	ErrPartOfStack = errors.New("container belongs to a multi-container stack and must be deleted as a stack")
	// ErrConflict indicates that another operation is already running on the same Compose project.
	ErrConflict = errors.New("operation already in progress")
	// ErrDockerUnavailable indicates that the Docker API rejected or failed a request.
	ErrDockerUnavailable = errors.New("Docker container API unavailable")
)

const (
	maxComposeFiles      = 10
	maxComposeBytes      = 1 << 20
	maxContainerLogLines = 200
	maxContainerLogBytes = 1 << 20
)

var (
	errOutputLimit     = errors.New("command output exceeds limit")
	errOutputTruncated = errors.New("command output truncated")
)

var (
	containerIDPattern = regexp.MustCompile(`^[a-f0-9]{12,64}$`)
	projectNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
)

// Container is the dashboard representation of one Docker container.
type Container struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	Image                string  `json:"image"`
	AppName              string  `json:"app_name"`
	ProjectName          string  `json:"project_name"`
	Origin               string  `json:"origin"`
	Status               string  `json:"status"`
	CanImport            bool    `json:"can_import"`
	CanDelete            bool    `json:"can_delete"`
	DeleteDisabledReason string  `json:"delete_disabled_reason"`
	CanUpdate            bool    `json:"can_update"`
	UpdateDisabledReason string  `json:"update_disabled_reason"`
	UpdateScope          string  `json:"update_scope"`
	UpdateStatus         string  `json:"update_status"`
	UpdateCheckedAt      string  `json:"update_checked_at,omitempty"`
	UpdateMessage        string  `json:"update_message,omitempty"`
	UpdateInProgress     bool    `json:"update_in_progress,omitempty"`
	CPUPercent           float64 `json:"cpu_percent"`
	MemoryBytes          uint64  `json:"memory_bytes"`
	NetworkRx            uint64  `json:"network_rx_bytes"`
	NetworkTx            uint64  `json:"network_tx_bytes"`
}

// ContainerDetails contains inspection metadata displayed in the container Details tab.
type ContainerDetails struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Image                string   `json:"image"`
	Status               string   `json:"status"`
	Origin               string   `json:"origin"`
	ProjectName          string   `json:"project_name"`
	ServiceName          string   `json:"service_name"`
	WorkingDir           string   `json:"working_dir"`
	ComposeFiles         []string `json:"compose_files"`
	Ports                []string `json:"ports"`
	RestartPolicy        string   `json:"restart_policy"`
	CanImport            bool     `json:"can_import"`
	CanDelete            bool     `json:"can_delete"`
	DeleteDisabledReason string   `json:"delete_disabled_reason"`
}

// DeleteResult reports whether container deletion completed or must delegate to compose.Manager.
type DeleteResult struct {
	DelegatedAppName string
}

// ImportedApp summarizes one imported Compose project and its discovered container count.
type ImportedApp struct {
	ProjectName    string `json:"project_name"`
	AppName        string `json:"app_name"`
	ContainerCount int    `json:"container_count"`
}

// Manager lists Docker containers and records imported Compose projects.
type Manager struct {
	cfg               config.Config
	state             *system.StateStore
	runner            commandRunner
	registry          registryDigestFetcher
	sourceCacheMu     sync.Mutex
	sourceCache       map[string]composeSourceCacheEntry
	updateMu          sync.RWMutex
	updateCache       map[string]cachedUpdateResult
	projectLocksMu    sync.Mutex
	projectLocks      *system.ProjectLocks
	schedulerMu       sync.Mutex
	schedulerInterval time.Duration
	schedulerCh       chan struct{}
	lastCheckAllAt    *time.Time
	nextCheckAllAt    *time.Time
}

// commandRequest holds the execution options for one Docker CLI command.
type commandRequest struct {
	timeout        time.Duration
	arguments      []string
	environment    []string
	directory      string
	name           string
	maxOutput      int
	combinedOutput bool
	allowTruncate  bool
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
	if request.maxOutput > 0 {
		output := &limitedBuffer{limit: request.maxOutput, allowTruncate: request.allowTruncate}
		var stderr bytes.Buffer
		command.Stdout = output
		if request.combinedOutput {
			command.Stderr = output
		} else {
			command.Stderr = &stderr
		}
		err := command.Run()
		if err != nil {
			if stderr.Len() > 0 {
				return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
			}
			if request.combinedOutput && output.Len() > 0 {
				return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output.Bytes())))
			}
			return nil, err
		}
		if output.Exceeded() {
			if request.allowTruncate {
				return output.Bytes(), errOutputTruncated
			}
			return nil, errOutputLimit
		}
		return output.Bytes(), nil
	}
	return command.Output()
}

// limitedBuffer captures command output safely across concurrent writers without retaining bytes beyond its limit.
type limitedBuffer struct {
	mutex         sync.Mutex
	buffer        bytes.Buffer
	limit         int
	exceeded      bool
	allowTruncate bool
}

// Write captures bytes up to the configured limit and reports overflow or truncates cleanly.
func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	writeLength := len(data)
	remaining := buffer.limit - buffer.buffer.Len()
	if remaining <= 0 {
		buffer.exceeded = buffer.exceeded || writeLength > 0
		if buffer.allowTruncate {
			return writeLength, nil
		}
		return 0, errOutputLimit
	}
	if len(data) > remaining {
		_, _ = buffer.buffer.Write(data[:remaining])
		buffer.exceeded = true
		if buffer.allowTruncate {
			return writeLength, nil
		}
		return remaining, errOutputLimit
	}
	return buffer.buffer.Write(data)
}

// Bytes returns a copy of the bounded command output.
func (buffer *limitedBuffer) Bytes() []byte {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return append([]byte(nil), buffer.buffer.Bytes()...)
}

// Len returns the number of captured bytes.
func (buffer *limitedBuffer) Len() int {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.Len()
}

// Exceeded reports whether input exceeded the configured byte limit.
func (buffer *limitedBuffer) Exceeded() bool {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.exceeded
}

// composeSourceFile records the metadata used to invalidate cached Compose parsing.
type composeSourceFile struct {
	path    string
	size    int64
	modTime time.Time
}

// composeSourceCacheEntry stores a parsed result for one resolved source file set.
type composeSourceCacheEntry struct {
	files       []composeSourceFile
	hasServices bool
}

// dockerContainer holds the subset of `docker ps` output used by the inventory.
type dockerContainer struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Labels string `json:"Labels"`
}

// NewManager creates a Docker container manager.
func NewManager(cfg config.Config, state *system.StateStore) *Manager {
	return &Manager{
		cfg: cfg, state: state, runner: execRunner{},
		registry:     newRegistryClient(),
		sourceCache:  make(map[string]composeSourceCacheEntry),
		updateCache:  make(map[string]cachedUpdateResult),
		projectLocks: system.NewProjectLocks(),
	}
}

// SetProjectLocks attaches a shared lock registry coordinated with compose.Manager.
func (manager *Manager) SetProjectLocks(locks *system.ProjectLocks) {
	if locks == nil {
		return
	}
	manager.projectLocksMu.Lock()
	manager.projectLocks = locks
	manager.projectLocksMu.Unlock()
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
	type rawEntry struct {
		raw         dockerContainer
		labels      map[string]string
		projectName string
		appName     string
		managed     bool
	}
	entries := make([]rawEntry, 0)
	projectCounts := make(map[string]int)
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
		appName, managed := manager.managedAppName(projectName, labels, state)
		if projectName != "" {
			projectCounts[projectName]++
		}
		entries = append(entries, rawEntry{
			raw: raw, labels: labels, projectName: projectName, appName: appName, managed: managed,
		})
	}
	result := make([]Container, 0, len(entries))
	for _, entry := range entries {
		canDelete, deleteReason := deleteEligibility(
			entry.projectName, entry.appName, entry.managed, entry.raw.State, projectCounts[entry.projectName],
		)
		canDelete, deleteReason = applyCoreDeleteProtection(canDelete, deleteReason, entry.labels, state.Settings.SafeMode)
		hasCompose := manager.hasComposeSource(entry.labels)
		canUpdate, updateReason, updateScope := updateEligibility(
			entry.projectName, entry.appName, entry.raw.Image, hasCompose, state,
		)
		canUpdate, updateReason, updateScope = applyCoreUpdateProtection(
			canUpdate, updateReason, updateScope, entry.labels, state.Settings.SafeMode,
		)
		cached := manager.cachedUpdate(entry.raw.ID)
		checkedAt := ""
		if !cached.checkedAt.IsZero() {
			checkedAt = cached.checkedAt.Format(time.RFC3339)
		}
		result = append(result, Container{
			ID: entry.raw.ID, Name: entry.raw.Names, Image: entry.raw.Image, AppName: entry.appName,
			ProjectName: entry.projectName, Origin: origin(entry.managed), Status: entry.raw.State,
			CanImport: !entry.managed && hasCompose,
			CanDelete: canDelete, DeleteDisabledReason: deleteReason,
			CanUpdate: canUpdate, UpdateDisabledReason: updateReason,
			UpdateScope: updateScope, UpdateStatus: cached.status,
			UpdateCheckedAt: checkedAt, UpdateMessage: cached.message,
			UpdateInProgress: manager.isContainerUpdating(entry.raw.ID),
		})
	}
	return result, nil
}

// deleteEligibility determines whether a single container may be deleted directly.
func deleteEligibility(projectName string, appName string, managed bool, status string, stackCount int) (bool, string) {
	if projectName == "homestead" {
		return false, "Homestead infrastructure containers cannot be deleted"
	}
	if status == "removing" {
		return false, "Container is already being removed"
	}
	if managed && appName != "" && stackCount > 1 {
		return false, fmt.Sprintf("Part of the %s stack (%d containers). Delete the whole app from the Apps section.", appName, stackCount)
	}
	return true, ""
}

// Start starts a container by its Docker ID, independent of its origin.
func (manager *Manager) Start(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	if _, err := manager.inspectLabels(ctx, id); err != nil {
		return err
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"start", id},
	}); err != nil {
		return dockerCommandError("start Docker container", err)
	}
	return nil
}

// Stop stops a container by its Docker ID, independent of its origin.
func (manager *Manager) Stop(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	labels, err := manager.inspectLabels(ctx, id)
	if err != nil {
		return err
	}
	if labels["com.docker.compose.project"] == "homestead" {
		return ErrProtectedContainer
	}
	if manager.state.Snapshot().Settings.SafeMode && isProtectedCoreLabels(labels) {
		return ErrProtectedContainer
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"stop", "--time", "10", id},
	}); err != nil {
		return dockerCommandError("stop Docker container", err)
	}
	return nil
}

// Restart restarts a container by its Docker ID, rejecting Homestead infrastructure containers.
func (manager *Manager) Restart(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	labels, err := manager.inspectLabels(ctx, id)
	if err != nil {
		return err
	}
	if labels["com.docker.compose.project"] == "homestead" {
		return ErrProtectedContainer
	}
	if manager.state.Snapshot().Settings.SafeMode && isProtectedCoreLabels(labels) {
		return ErrProtectedContainer
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"restart", "--time", "10", id},
	}); err != nil {
		return dockerCommandError("restart Docker container", err)
	}
	return nil
}

// Logs returns a bounded tail of combined stdout/stderr logs for any discovered container.
func (manager *Manager) Logs(ctx context.Context, id string, timestamps bool) (string, bool, error) {
	if !containerIDPattern.MatchString(id) {
		return "", false, ErrInvalidContainerID
	}
	args := []string{"logs", "--tail", fmt.Sprint(maxContainerLogLines)}
	if timestamps {
		args = append(args, "--timestamps")
	}
	args = append(args, id)
	output, err := manager.run(ctx, commandRequest{
		timeout:        10 * time.Second,
		arguments:      args,
		maxOutput:      maxContainerLogBytes,
		combinedOutput: true,
		allowTruncate:  true,
	})
	if err != nil {
		if errors.Is(err, errOutputTruncated) {
			return string(output), true, nil
		}
		return "", false, dockerCommandError("read Docker container logs", err)
	}
	return string(output), false, nil
}

// Details inspects a single container for non-secret metadata displayed in the unified modal.
func (manager *Manager) Details(ctx context.Context, id string) (ContainerDetails, error) {
	if !containerIDPattern.MatchString(id) {
		return ContainerDetails{}, ErrInvalidContainerID
	}
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second,
		arguments: []string{
			"inspect",
			"--format={{json .Id}}\n{{json .Name}}\n{{json .Config.Image}}\n{{json .State.Status}}\n{{json .Config.Labels}}\n{{json .NetworkSettings.Ports}}\n{{json .HostConfig.RestartPolicy.Name}}",
			id,
		},
	})
	if err != nil {
		return ContainerDetails{}, dockerCommandError("inspect Docker container details", err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) < 7 {
		return ContainerDetails{}, fmt.Errorf("%w: unexpected inspect details output", ErrDockerUnavailable)
	}
	var fullID, rawName, image, status, restartPolicy string
	var labels map[string]string
	var rawPorts map[string][]struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &fullID); err != nil {
		return ContainerDetails{}, fmt.Errorf("%w: decode container id: %v", ErrDockerUnavailable, err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &rawName); err != nil {
		return ContainerDetails{}, fmt.Errorf("%w: decode container name: %v", ErrDockerUnavailable, err)
	}
	if err := json.Unmarshal([]byte(lines[2]), &image); err != nil {
		return ContainerDetails{}, fmt.Errorf("%w: decode container image: %v", ErrDockerUnavailable, err)
	}
	if err := json.Unmarshal([]byte(lines[3]), &status); err != nil {
		return ContainerDetails{}, fmt.Errorf("%w: decode container status: %v", ErrDockerUnavailable, err)
	}
	if err := json.Unmarshal([]byte(lines[4]), &labels); err != nil {
		return ContainerDetails{}, fmt.Errorf("%w: decode container labels: %v", ErrDockerUnavailable, err)
	}
	if lines[5] != "" && lines[5] != "null" {
		if err := json.Unmarshal([]byte(lines[5]), &rawPorts); err != nil {
			return ContainerDetails{}, fmt.Errorf("%w: decode container ports: %v", ErrDockerUnavailable, err)
		}
	}
	if lines[6] != "" && lines[6] != "null" {
		if err := json.Unmarshal([]byte(lines[6]), &restartPolicy); err != nil {
			return ContainerDetails{}, fmt.Errorf("%w: decode container restart policy: %v", ErrDockerUnavailable, err)
		}
	}
	if labels == nil {
		labels = make(map[string]string)
	}

	projectName := labels["com.docker.compose.project"]
	state := manager.state.Snapshot()
	appName, managed := manager.managedAppName(projectName, labels, state)
	stackCount := 1
	if managed && appName != "" && projectName != "" {
		if count, countErr := manager.projectContainerCount(ctx, projectName); countErr == nil && count > 0 {
			stackCount = count
		}
	}
	canDelete, deleteReason := deleteEligibility(projectName, appName, managed, status, stackCount)
	canDelete, deleteReason = applyCoreDeleteProtection(canDelete, deleteReason, labels, state.Settings.SafeMode)

	composeFiles := make([]string, 0)
	if files, _, err := importSource(labels); err == nil {
		composeFiles = files
	} else if raw := strings.TrimSpace(labels["com.docker.compose.project.config_files"]); raw != "" {
		for _, entry := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(entry); trimmed != "" {
				composeFiles = append(composeFiles, trimmed)
			}
		}
	}

	ports := formatPortBindings(rawPorts)
	shortID := fullID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	return ContainerDetails{
		ID:                   shortID,
		Name:                 strings.TrimPrefix(rawName, "/"),
		Image:                image,
		Status:               status,
		Origin:               origin(managed),
		ProjectName:          projectName,
		ServiceName:          labels["com.docker.compose.service"],
		WorkingDir:           labels["com.docker.compose.project.working_dir"],
		ComposeFiles:         composeFiles,
		Ports:                ports,
		RestartPolicy:        restartPolicy,
		CanImport:            !managed && manager.hasComposeSource(labels),
		CanDelete:            canDelete,
		DeleteDisabledReason: deleteReason,
	}, nil
}

// ReadContainerCompose returns the read-only external Compose source for a container,
// or an empty document with an explanation when no accessible Compose file exists.
func (manager *Manager) ReadContainerCompose(ctx context.Context, id string) (string, string, error) {
	if !containerIDPattern.MatchString(id) {
		return "", "", ErrInvalidContainerID
	}
	containerName, labels, err := manager.inspectNameAndLabels(ctx, id)
	if err != nil {
		return "", "", err
	}
	files, _, err := importSource(labels)
	if err != nil {
		return "", "No accessible Compose file found for this container.", nil
	}
	expectedCoreCompose := manager.expectedCoreComposePath(containerName)
	isVerifiedCore := expectedCoreCompose != "" && len(files) == 1 && manager.sameCanonicalPath(files[0], expectedCoreCompose)
	isVerifiedInfra := strings.HasPrefix(containerName, "homestead-docker-socket-proxy")
	var builder strings.Builder
	remaining := int64(maxComposeBytes)
	for index, file := range files {
		if manager.isInsideHomesteadDataDir(file) && !isVerifiedCore {
			return "", "Compose file is inside Homestead's managed data directory.", nil
		}
		source, openErr := os.Open(file)
		if openErr != nil {
			return "", "No accessible Compose file found for this container.", nil
		}
		if len(files) > 1 {
			if index > 0 {
				builder.WriteString("\n")
			}
			builder.WriteString("# " + file + "\n")
		}
		data, readErr := io.ReadAll(io.LimitReader(source, remaining+1))
		_ = source.Close()
		if readErr != nil {
			return "", "Could not read Compose file for this container.", nil
		}
		if int64(len(data)) > remaining {
			return "", "", fmt.Errorf("%w: Compose source exceeds %d bytes", ErrInvalidCompose, maxComposeBytes)
		}
		builder.Write(data)
		remaining -= int64(len(data))
	}
	if isVerifiedCore || isVerifiedInfra {
		return builder.String(), "System container — read-only view of the managed docker-compose.yml.", nil
	}
	return builder.String(), "External container — edit the original file on disk", nil
}

// formatPortBindings formats Docker inspect port maps into sorted display strings.
func formatPortBindings(rawPorts map[string][]struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}) []string {
	ports := make([]string, 0)
	for containerPort, bindings := range rawPorts {
		if len(bindings) == 0 {
			continue
		}
		for _, binding := range bindings {
			host := binding.HostIP
			if host == "" {
				host = "0.0.0.0"
			}
			ports = append(ports, fmt.Sprintf("%s:%s -> %s", host, binding.HostPort, containerPort))
		}
	}
	sort.Strings(ports)
	return ports
}

// ReadImportedCompose returns the stored normalized Compose copy for an imported project.
func (manager *Manager) ReadImportedCompose(projectName string) (string, error) {
	if !projectNamePattern.MatchString(projectName) {
		return "", ErrContainerNotFound
	}
	imported, exists := manager.state.Snapshot().ImportedProjects[projectName]
	if !exists || !isSafePathSegment(imported.AppName) {
		return "", ErrContainerNotFound
	}
	composePath := filepath.Join(manager.cfg.DataDir, "imports", imported.AppName, "docker-compose.yml")
	sourceFile, err := os.Open(composePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrContainerNotFound
		}
		return "", fmt.Errorf("open imported Compose file: %w", err)
	}
	defer func() { _ = sourceFile.Close() }()
	data, err := io.ReadAll(io.LimitReader(sourceFile, maxComposeBytes+1))
	if err != nil {
		return "", fmt.Errorf("read imported Compose file: %w", err)
	}
	if len(data) > maxComposeBytes {
		return "", fmt.Errorf("%w: imported Compose file exceeds %d bytes", ErrInvalidCompose, maxComposeBytes)
	}
	return string(data), nil
}

// Delete removes an unmanaged or single-container imported container without deleting volumes.
// For a single-container Homestead-deployed app, it returns DelegatedAppName so the API routes
// deletion through compose.Manager to keep routes, workspace, and state synchronized.
func (manager *Manager) Delete(ctx context.Context, id string) (DeleteResult, error) {
	if !containerIDPattern.MatchString(id) {
		return DeleteResult{}, ErrInvalidContainerID
	}
	info, err := manager.inspectContainer(ctx, id)
	if err != nil {
		return DeleteResult{}, err
	}
	projectName := info.Labels["com.docker.compose.project"]
	if projectName == "homestead" {
		return DeleteResult{}, ErrProtectedContainer
	}
	if projectName != "" {
		lock := manager.projectLock(projectName)
		if !lock.TryLock() {
			return DeleteResult{}, ErrConflict
		}
		defer lock.Unlock()
	}
	state := manager.state.Snapshot()
	if state.Settings.SafeMode && isProtectedCoreLabels(info.Labels) {
		return DeleteResult{}, ErrProtectedContainer
	}
	if strings.HasPrefix(projectName, "homestead-") {
		appName := strings.TrimPrefix(projectName, "homestead-")
		if _, exists := state.Apps[appName]; exists && manager.isManagedAppContainer(appName, info.Labels) {
			count, err := manager.projectContainerCount(ctx, projectName)
			if err != nil {
				return DeleteResult{}, err
			}
			if count > 1 {
				return DeleteResult{}, ErrPartOfStack
			}
			return DeleteResult{DelegatedAppName: appName}, nil
		}
	}
	if imported, exists := state.ImportedProjects[projectName]; exists {
		count, err := manager.projectContainerCount(ctx, projectName)
		if err != nil {
			return DeleteResult{}, err
		}
		if count > 1 {
			return DeleteResult{}, ErrPartOfStack
		}
		if err := manager.stopAndRemoveContainer(ctx, id, info.Active); err != nil {
			return DeleteResult{}, err
		}
		if err := manager.cleanupImportedProject(projectName, imported.AppName); err != nil {
			return DeleteResult{}, err
		}
		return DeleteResult{}, nil
	}
	if err := manager.stopAndRemoveContainer(ctx, id, info.Active); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{}, nil
}

// ListImportedApps returns all imported Compose projects with their current container counts.
func (manager *Manager) ListImportedApps(ctx context.Context) ([]ImportedApp, error) {
	state := manager.state.Snapshot()
	counts := make(map[string]int)
	if len(state.ImportedProjects) > 0 {
		containers, err := manager.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, container := range containers {
			if container.ProjectName != "" {
				counts[container.ProjectName]++
			}
		}
	}
	apps := make([]ImportedApp, 0, len(state.ImportedProjects))
	for projectName, imported := range state.ImportedProjects {
		apps = append(apps, ImportedApp{
			ProjectName:    projectName,
			AppName:        imported.AppName,
			ContainerCount: counts[projectName],
		})
	}
	return apps, nil
}

// DeleteImportedProject removes every container belonging to an imported Compose project and
// clears Homestead's import record while preserving external Compose files and Docker volumes.
func (manager *Manager) DeleteImportedProject(ctx context.Context, projectName string) error {
	if !projectNamePattern.MatchString(projectName) {
		return ErrContainerNotFound
	}
	lock := manager.projectLock(projectName)
	if !lock.TryLock() {
		return ErrConflict
	}
	defer lock.Unlock()
	state := manager.state.Snapshot()
	imported, exists := state.ImportedProjects[projectName]
	if !exists {
		return ErrContainerNotFound
	}
	ids, err := manager.projectContainerIDs(ctx, projectName)
	if err != nil {
		return err
	}
	for _, id := range ids {
		info, err := manager.inspectContainer(ctx, id)
		if errors.Is(err, ErrContainerNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := manager.stopAndRemoveContainer(ctx, id, info.Active); err != nil {
			return err
		}
	}
	if err := manager.cleanupImportedProject(projectName, imported.AppName); err != nil {
		return err
	}
	return nil
}

// cleanupImportedProject removes the stored Compose copy before clearing the persisted import record.
func (manager *Manager) cleanupImportedProject(projectName, appName string) error {
	if !isSafePathSegment(appName) {
		return fmt.Errorf("invalid imported app directory name %q", appName)
	}
	importDir := filepath.Join(manager.cfg.DataDir, "imports", appName)
	if err := os.RemoveAll(importDir); err != nil {
		return fmt.Errorf("remove imported project directory %s: %w", importDir, err)
	}
	if err := manager.state.DeleteImportedProject(projectName); err != nil && !errors.Is(err, system.ErrNotFound) {
		return fmt.Errorf("delete imported project state %s: %w", projectName, err)
	}
	return nil
}

// isSafePathSegment ensures name is a single directory segment with no traversal.
func isSafePathSegment(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, `/\`) && filepath.Base(name) == name
}

// isInsideHomesteadSubdir reports whether file resides under <DataDir>/<subDir>.
func (manager *Manager) isInsideHomesteadSubdir(file, subDir string) bool {
	if manager.cfg.DataDir == "" {
		return false
	}
	target, err := canonicalPath(file)
	if err != nil {
		return false
	}
	root, rootErr := canonicalPath(filepath.Join(manager.cfg.DataDir, subDir))
	if rootErr != nil {
		return false
	}
	rel, relErr := filepath.Rel(root, target)
	return relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// isInsideHomesteadDataDir reports whether file resides under Homestead's managed data trees.
func (manager *Manager) isInsideHomesteadDataDir(file string) bool {
	for _, sub := range []string{"apps", "imports", "core", "backups"} {
		if manager.isInsideHomesteadSubdir(file, sub) {
			return true
		}
	}
	return false
}

// isManagedAppContainer verifies that a container's Compose metadata matches the persisted Homestead app workspace.
func (manager *Manager) isManagedAppContainer(appName string, labels map[string]string) bool {
	if appName == "" || appName == "." || appName == ".." || filepath.Base(appName) != appName {
		return false
	}
	if labels["com.docker.compose.project"] != "homestead-"+appName {
		return false
	}
	if strings.EqualFold(labels["com.docker.compose.oneoff"], "true") {
		return false
	}
	workingDir := labels["com.docker.compose.project.working_dir"]
	configFiles := labels["com.docker.compose.project.config_files"]
	service := labels["com.docker.compose.service"]
	if workingDir == "" || configFiles == "" || strings.Contains(configFiles, ",") || service == "" {
		return false
	}
	expectedDir := filepath.Join(manager.cfg.DataDir, "apps", appName)
	expectedFile := filepath.Join(expectedDir, "docker-compose.yml")
	if !sameCanonicalPath(workingDir, expectedDir) || !sameCanonicalPath(configFiles, expectedFile) {
		return false
	}
	return composeHasService(expectedFile, service)
}

// sameCanonicalPath reports whether two filesystem paths resolve to the same canonical location.
func sameCanonicalPath(left, right string) bool {
	canonicalLeft, err := canonicalPath(left)
	if err != nil {
		return false
	}
	canonicalRight, err := canonicalPath(right)
	if err != nil {
		return false
	}
	return canonicalLeft == canonicalRight
}

// canonicalPath resolves symlinks when available and returns a cleaned absolute path.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return filepath.Clean(abs), nil
	}
	return resolved, nil
}

// composeHasService reports whether composeFile parses cleanly within maxComposeBytes and defines service.
func composeHasService(composeFile, service string) bool {
	source, err := os.Open(composeFile)
	if err != nil {
		return false
	}
	defer func() { _ = source.Close() }()
	document, err := io.ReadAll(io.LimitReader(source, maxComposeBytes+1))
	if err != nil || len(document) > maxComposeBytes {
		return false
	}
	var parsed struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal(document, &parsed); err != nil {
		return false
	}
	_, exists := parsed.Services[service]
	return exists
}

type inspectedContainer struct {
	Labels map[string]string
	Active bool
}

// inspectContainer retrieves labels and active running/paused state for a container.
func (manager *Manager) inspectContainer(ctx context.Context, id string) (inspectedContainer, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second,
		arguments: []string{
			"inspect", "--format={{json .Config.Labels}}\n{{.State.Running}}\n{{.State.Paused}}", id,
		},
	})
	if err != nil {
		return inspectedContainer{}, dockerCommandError("inspect Docker container", err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) < 3 {
		return inspectedContainer{}, fmt.Errorf("%w: unexpected inspect output", ErrDockerUnavailable)
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(lines[0]), &labels); err != nil {
		return inspectedContainer{}, fmt.Errorf("%w: decode Docker container labels: %v", ErrDockerUnavailable, err)
	}
	if labels == nil {
		labels = make(map[string]string)
	}
	active := strings.TrimSpace(lines[1]) == "true" || strings.TrimSpace(lines[2]) == "true"
	return inspectedContainer{Labels: labels, Active: active}, nil
}

// stopAndRemoveContainer stops an active container gracefully and removes only the container.
func (manager *Manager) stopAndRemoveContainer(ctx context.Context, id string, active bool) error {
	if active {
		if _, err := manager.run(ctx, commandRequest{
			timeout: 30 * time.Second, arguments: []string{"stop", "--time", "10", id},
		}); err != nil {
			return dockerCommandError("stop Docker container", err)
		}
	}
	if _, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, arguments: []string{"rm", id},
	}); err != nil {
		return dockerCommandError("remove Docker container", err)
	}
	return nil
}

// projectContainerIDs lists container IDs belonging to a Docker Compose project label.
func (manager *Manager) projectContainerIDs(ctx context.Context, projectName string) ([]string, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second,
		arguments: []string{
			"ps", "--all", "--filter", "label=com.docker.compose.project=" + projectName, "--format", "{{.ID}}",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: list project containers: %w", ErrDockerUnavailable, err)
	}
	ids := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		id := strings.TrimSpace(line)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// projectContainerCount returns the number of containers in a Compose project.
func (manager *Manager) projectContainerCount(ctx context.Context, projectName string) (int, error) {
	ids, err := manager.projectContainerIDs(ctx, projectName)
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}

// ImportPreview inspects a Compose-backed Foreign container and previews what Import will copy and adopt.
func (manager *Manager) ImportPreview(ctx context.Context, id string) (ImportPreview, error) {
	if !containerIDPattern.MatchString(id) {
		return ImportPreview{}, ErrInvalidContainerID
	}
	labels, err := manager.inspectLabels(ctx, id)
	if err != nil {
		return ImportPreview{}, err
	}
	projectName := labels["com.docker.compose.project"]
	if !projectNamePattern.MatchString(projectName) {
		return ImportPreview{
			ContainerID:   id,
			CanImport:     false,
			BlockedReason: "Created without Docker Compose — standalone container import isn't supported yet.",
		}, nil
	}
	state := manager.state.Snapshot()
	if _, managed := manager.managedAppName(projectName, labels, state); managed {
		return ImportPreview{
			ContainerID:   id,
			ProjectName:   projectName,
			CanImport:     false,
			BlockedReason: "This Compose project is already managed by Homestead.",
		}, nil
	}
	composeFiles, projectDirectory, err := importSource(labels)
	if err != nil {
		return ImportPreview{
			ContainerID:   id,
			ProjectName:   projectName,
			CanImport:     false,
			BlockedReason: "Original Compose source file is missing or inaccessible from Homestead.",
		}, nil
	}
	arguments := []string{"compose", "--project-name", projectName, "--project-directory", projectDirectory}
	for _, composeFile := range composeFiles {
		arguments = append(arguments, "-f", composeFile)
	}
	arguments = append(arguments, "config", "--format", "yaml", "--no-interpolate", "--no-env-resolution")
	composeYAML, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, directory: projectDirectory, arguments: arguments, maxOutput: maxComposeBytes,
	})
	if err != nil || len(composeYAML) > maxComposeBytes || !validCompose(composeYAML) {
		return ImportPreview{
			ContainerID:   id,
			ProjectName:   projectName,
			SourceFiles:   composeFiles,
			ProjectDir:    projectDirectory,
			CanImport:     false,
			BlockedReason: "Could not resolve the Compose configuration for this project.",
		}, nil
	}
	resolved, err := resolveComposeForImport(composeYAML, projectDirectory)
	if err != nil {
		return ImportPreview{
			ContainerID:   id,
			ProjectName:   projectName,
			SourceFiles:   composeFiles,
			ProjectDir:    projectDirectory,
			CanImport:     false,
			BlockedReason: "Could not inspect Compose mounts and environment files.",
		}, nil
	}
	preview := ImportPreview{
		ContainerID:      id,
		ProjectName:      projectName,
		SuggestedAppName: deriveImportedAppName(projectName, state.Apps),
		SourceFiles:      composeFiles,
		ProjectDir:       projectDirectory,
		ResolvedMounts:   resolved.resolvedMounts,
		HostFeatures:     resolved.hostFeatures,
		RestartPolicy:    resolved.restartPolicy,
		CanImport:        true,
	}
	for _, ef := range resolved.envFiles {
		preview.EnvFiles = append(preview.EnvFiles, ef.sourcePath)
	}
	if resolved.hasBuild {
		preview.CanImport = false
		preview.BlockedReason = "Compose projects using build: contexts cannot be imported because build sources are not copied."
	}
	return preview, nil
}

// Import copies a Compose-backed Foreign project into <DataDir>/apps/<appName>/ so it becomes a
// first-class Managed app while preserving its original Compose project name (zero recreation).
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
	lock := manager.projectLock(projectName)
	if !lock.TryLock() {
		return system.ImportedProject{}, "", ErrConflict
	}
	defer lock.Unlock()
	state := manager.state.Snapshot()
	if _, managed := manager.managedAppName(projectName, labels, state); managed {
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
	arguments = append(arguments, "config", "--format", "yaml", "--no-interpolate", "--no-env-resolution")
	composeYAML, err := manager.run(ctx, commandRequest{
		timeout: 30 * time.Second, directory: projectDirectory, arguments: arguments, maxOutput: maxComposeBytes,
	})
	if err != nil {
		if errors.Is(err, errOutputLimit) {
			return system.ImportedProject{}, "", ErrInvalidCompose
		}
		return system.ImportedProject{}, "", fmt.Errorf("resolve imported Compose project: %w", err)
	}
	if len(composeYAML) > maxComposeBytes || !validCompose(composeYAML) {
		return system.ImportedProject{}, "", ErrInvalidCompose
	}
	resolved, err := resolveComposeForImport(composeYAML, projectDirectory)
	if err != nil {
		return system.ImportedProject{}, "", ErrInvalidCompose
	}
	if resolved.hasBuild {
		return system.ImportedProject{}, "", fmt.Errorf("%w: Compose projects using build: contexts cannot be imported", ErrNotImportable)
	}

	appName := deriveImportedAppName(projectName, state.Apps)
	directory := filepath.Join(manager.cfg.DataDir, "apps", appName)
	if err := os.MkdirAll(filepath.Dir(directory), 0o700); err != nil {
		return system.ImportedProject{}, "", fmt.Errorf("create apps directory: %w", err)
	}
	if err := os.Mkdir(directory, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return system.ImportedProject{}, "", ErrAlreadyManaged
		}
		return system.ImportedProject{}, "", fmt.Errorf("create app directory: %w", err)
	}
	for _, ef := range resolved.envFiles {
		targetPath := filepath.Join(directory, filepath.FromSlash(ef.targetRel))
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
			return system.ImportedProject{}, "", removeImportDirectory(directory, fmt.Errorf("create env dir: %w", err))
		}
		content, readErr := os.ReadFile(ef.sourcePath)
		if readErr != nil {
			return system.ImportedProject{}, "", removeImportDirectory(directory, fmt.Errorf("read referenced env file: %w", readErr))
		}
		if writeErr := os.WriteFile(targetPath, content, 0o600); writeErr != nil {
			return system.ImportedProject{}, "", removeImportDirectory(directory, fmt.Errorf("copy referenced env file: %w", writeErr))
		}
	}
	composePath := filepath.Join(directory, "docker-compose.yml")
	if err := os.WriteFile(composePath, resolved.yamlBytes, 0o600); err != nil {
		return system.ImportedProject{}, "", removeImportDirectory(directory, fmt.Errorf("store imported Compose file: %w", err))
	}

	status := "running"
	if inspected, inspectErr := manager.inspectContainer(ctx, id); inspectErr == nil && !inspected.Active {
		status = "stopped"
	}
	record := system.AppRecord{
		Domain:              appName,
		Port:                0,
		Routes:              []system.Route{},
		Status:              status,
		Source:              "custom",
		Origin:              "import",
		ComposeProject:      projectName,
		OriginalComposeFile: composeFiles[0],
	}
	if err := manager.state.PutApp(appName, record); err != nil {
		if errors.Is(err, system.ErrConflict) {
			return system.ImportedProject{}, "", removeImportDirectory(directory, ErrAlreadyManaged)
		}
		return system.ImportedProject{}, "", removeImportDirectory(
			directory,
			fmt.Errorf("record imported Managed app: %w", err),
		)
	}
	return system.ImportedProject{AppName: appName}, projectName, nil
}

// expectedCoreComposePath returns the canonical Compose path owned by a named core container.
func (manager *Manager) expectedCoreComposePath(containerName string) string {
	if manager.cfg.DataDir == "" {
		return ""
	}
	switch containerName {
	case "homestead-caddy":
		return filepath.Join(manager.cfg.DataDir, "core", "docker-compose.yml")
	case "homestead-rauthy":
		return filepath.Join(manager.cfg.DataDir, "core", "rauthy", "docker-compose.yml")
	default:
		return ""
	}
}

// sameCanonicalPath reports whether two paths resolve to the same canonical filesystem path.
func (manager *Manager) sameCanonicalPath(left, right string) bool {
	leftCanonical, err := canonicalPath(left)
	if err != nil {
		return false
	}
	rightCanonical, err := canonicalPath(right)
	if err != nil {
		return false
	}
	return leftCanonical == rightCanonical
}

// inspectNameAndLabels reads a container's daemon-unique name and labels in one docker inspect call.
func (manager *Manager) inspectNameAndLabels(ctx context.Context, id string) (string, map[string]string, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second, arguments: []string{"inspect", "--format={{.Name}}\n{{json .Config.Labels}}", id},
	})
	if err != nil {
		return "", nil, dockerCommandError("inspect Docker container", err)
	}
	nameLine, labelsRaw, ok := bytes.Cut(bytes.TrimSpace(output), []byte("\n"))
	if !ok {
		return "", nil, fmt.Errorf("%w: decode Docker container metadata", ErrDockerUnavailable)
	}
	var labels map[string]string
	if err := json.Unmarshal(labelsRaw, &labels); err != nil {
		return "", nil, fmt.Errorf("%w: decode Docker container labels: %v", ErrDockerUnavailable, err)
	}
	if labels == nil {
		labels = make(map[string]string)
	}
	return strings.TrimPrefix(strings.TrimSpace(string(nameLine)), "/"), labels, nil
}

// inspectLabels retrieves the Docker labels for a container.
func (manager *Manager) inspectLabels(ctx context.Context, id string) (map[string]string, error) {
	output, err := manager.run(ctx, commandRequest{
		timeout: 10 * time.Second, arguments: []string{"inspect", "--format={{json .Config.Labels}}", id},
	})
	if err != nil {
		return nil, dockerCommandError("inspect Docker container", err)
	}
	var labels map[string]string
	if err := json.Unmarshal(output, &labels); err != nil {
		return nil, fmt.Errorf("%w: decode Docker container labels: %v", ErrDockerUnavailable, err)
	}
	if labels == nil {
		labels = make(map[string]string)
	}
	return labels, nil
}

// dockerCommandError maps Docker CLI failures to stable API-facing errors.
func dockerCommandError(action string, err error) error {
	errorText := err.Error()
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && len(exitError.Stderr) > 0 {
		errorText += " " + string(exitError.Stderr)
	}
	lowerError := strings.ToLower(errorText)
	if strings.Contains(lowerError, "no such container") || strings.Contains(lowerError, "no such object") {
		return fmt.Errorf("%w: %s", ErrContainerNotFound, action)
	}
	return fmt.Errorf("%w: %s: %w", ErrDockerUnavailable, action, err)
}

// isCoreComposeProject reports whether a Compose project name belongs to a managed core bundle.
func isCoreComposeProject(projectName string) bool {
	return projectName == "core" || projectName == "rauthy"
}

// isCoreApplianceRole reports whether labels mark a bundled core-proxy or core-auth service.
func isCoreApplianceRole(labels map[string]string) bool {
	role := labels["io.appliance.role"]
	return role == "core-proxy" || role == "core-auth"
}

// isProtectedCoreLabels reports whether labels identify a managed core proxy or SSO container.
func isProtectedCoreLabels(labels map[string]string) bool {
	return isCoreApplianceRole(labels) || isCoreComposeProject(labels["com.docker.compose.project"])
}

// applyCoreDeleteProtection marks bundled core-proxy/core-auth containers non-deletable while Safe Mode is on.
func applyCoreDeleteProtection(canDelete bool, reason string, labels map[string]string, safeMode bool) (bool, string) {
	if safeMode && isProtectedCoreLabels(labels) {
		return false, "Protected by Safe Mode; turn off Safe Mode in Settings -> Security & Core to remove it"
	}
	return canDelete, reason
}

// applyCoreUpdateProtection marks bundled core-proxy/core-auth containers non-updatable while Safe Mode is on.
func applyCoreUpdateProtection(canUpdate bool, reason, scope string, labels map[string]string, safeMode bool) (bool, string, string) {
	if safeMode && isProtectedCoreLabels(labels) {
		return false, "Managed by Safe Mode — updates are controlled by Homestead", updateScopeNone
	}
	return canUpdate, reason, scope
}

// managedAppName resolves a Compose project or bundled appliance label to a managed Homestead entry.
func (manager *Manager) managedAppName(projectName string, labels map[string]string, state system.State) (string, bool) {
	if projectName == "homestead" {
		return "", true
	}
	for appName, app := range state.Apps {
		if system.EffectiveComposeProject(appName, app) == projectName {
			return appName, true
		}
	}
	if labels["io.appliance.managed"] == "true" {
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
	fileStates := make([]composeSourceFile, 0, len(files))
	for _, file := range files {
		fileInfo, err := os.Stat(file)
		if err != nil {
			return false
		}
		fileStates = append(fileStates, composeSourceFile{
			path: file, size: fileInfo.Size(), modTime: fileInfo.ModTime(),
		})
	}
	cacheKey := strings.Join(files, "\x00")
	manager.sourceCacheMu.Lock()
	if cached, exists := manager.sourceCache[cacheKey]; exists && sameComposeSourceFiles(cached.files, fileStates) {
		manager.sourceCacheMu.Unlock()
		return cached.hasServices
	}
	manager.sourceCacheMu.Unlock()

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
			hasServices = false
			break
		}
		hasServices = hasServices || len(composeFile.Services) > 0
	}
	manager.sourceCacheMu.Lock()
	if manager.sourceCache == nil {
		manager.sourceCache = make(map[string]composeSourceCacheEntry)
	}
	manager.sourceCache[cacheKey] = composeSourceCacheEntry{files: fileStates, hasServices: hasServices}
	manager.sourceCacheMu.Unlock()
	return hasServices
}

// sameComposeSourceFiles compares resolved paths and metadata for cache invalidation.
func sameComposeSourceFiles(left, right []composeSourceFile) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// run executes a Docker CLI command with a bounded context and minimal environment.
func (manager *Manager) run(ctx context.Context, request commandRequest) ([]byte, error) {
	commandContext, cancel := context.WithTimeout(ctx, request.timeout)
	defer cancel()
	request.name = "docker"
	request.environment = config.DockerEnv(manager.cfg.DockerHost)
	output, err := manager.runner.Output(commandContext, request)
	if err != nil {
		if errors.Is(err, errOutputTruncated) {
			return output, err
		}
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
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil {
			return nil, "", ErrNotImportable
		}
		relative, err := filepath.Rel(projectDirectory, resolved)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil, "", ErrNotImportable
		}
		if extension := strings.ToLower(filepath.Ext(resolved)); extension != ".yml" && extension != ".yaml" {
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
	if len(base) > 23 {
		base = strings.Trim(base[:23], "-")
	}
	hash := sha256.Sum256([]byte(projectName))
	return base + "-" + hex.EncodeToString(hash[:4])
}
