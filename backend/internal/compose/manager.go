// Package compose validates and manages application Compose projects.
package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"homestead/internal/config"
	"homestead/internal/system"
)

// appNamePattern restricts app identifiers to safe lowercase DNS-label syntax.
var appNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

var (
	// ErrConflict indicates that an operation is already running for an app.
	ErrConflict = errors.New("conflict")
	// ErrNotFound indicates that an app does not exist.
	ErrNotFound = errors.New("not found")
)

const (
	maxAppLogBytes = 1 << 20
	maxAppLogLines = 200
)

// DeployRequest contains a compose deployment request.
type DeployRequest struct {
	AppName string `json:"app_name"`
	Compose string `json:"compose"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
}

// Validate validates deployment request fields.
// Validate checks that deployment request fields are safe to persist and execute.
func (request DeployRequest) Validate() error {
	if !appNamePattern.MatchString(request.AppName) {
		return fmt.Errorf("invalid app_name")
	}
	if !domainPattern.MatchString(request.Domain) {
		return fmt.Errorf("invalid domain")
	}
	if request.Port < 1 || request.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if strings.TrimSpace(request.Compose) == "" {
		return fmt.Errorf("compose cannot be empty")
	}
	return nil
}

// domainPattern restricts host labels to lowercase DNS-label syntax.
var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// Manager executes Docker Compose operations with per-app locks.
type Manager struct {
	cfg     config.Config
	state   *system.StateStore
	locks   map[string]*sync.Mutex
	lockMux sync.Mutex
}

// NewManager creates a compose manager.
func NewManager(cfg config.Config, state *system.StateStore) *Manager {
	return &Manager{cfg: cfg, state: state, locks: make(map[string]*sync.Mutex)}
}

// AppMetadata describes server-assigned ownership fields persisted with a deployed app.
type AppMetadata struct {
	Source             string
	MarketplaceID      string
	MarketplaceVersion string
}

// Deploy validates and asynchronously deploys a custom application.
func (manager *Manager) Deploy(request DeployRequest) error {
	return manager.DeployWithMetadata(request, AppMetadata{Source: "custom"})
}

// DeployWithMetadata validates and asynchronously deploys an application with server-owned metadata.
func (manager *Manager) DeployWithMetadata(request DeployRequest, meta AppMetadata) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := ValidatePolicy(request.AppName, request.Compose, manager.cfg.DataDir, request.Port); err != nil {
		return err
	}
	if meta.Source == "" {
		meta.Source = "custom"
	}
	lock := manager.lock(request.AppName)
	if !lock.TryLock() {
		return ErrConflict
	}
	go func() {
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		appDir := filepath.Join(manager.cfg.DataDir, "apps", request.AppName)
		if err := os.MkdirAll(appDir, 0o700); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		composePath := filepath.Join(appDir, "docker-compose.yml")
		if err := os.WriteFile(composePath, []byte(request.Compose), 0o600); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		_ = manager.state.PutApp(request.AppName, system.AppRecord{
			Domain: request.Domain, Port: request.Port, Status: "deploying",
			Source: meta.Source, MarketplaceID: meta.MarketplaceID, MarketplaceVersion: meta.MarketplaceVersion,
		})
		if err := manager.run(ctx, appDir, "up", "-d"); err != nil {
			manager.markFailed(request.AppName, err)
			return
		}
		_ = manager.state.PutApp(request.AppName, system.AppRecord{
			Domain: request.Domain, Port: request.Port, Status: "running",
			Source: meta.Source, MarketplaceID: meta.MarketplaceID, MarketplaceVersion: meta.MarketplaceVersion,
		})
	}()
	return nil
}

// Start starts an existing application.
func (manager *Manager) Start(name string) error {
	return manager.lifecycle(name, "starting", "running", "start")
}

// Stop stops an existing application.
func (manager *Manager) Stop(name string) error {
	return manager.lifecycle(name, "stopping", "stopped", "stop")
}

// Delete removes an application and retains state on teardown failure.
func (manager *Manager) Delete(name string) error {
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	go func() {
		defer lock.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		app.Status = "deleting"
		app.LastError = ""
		_ = manager.state.PutApp(name, app)
		appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
		if err := manager.run(ctx, appDir, "down", "--volumes", "--remove-orphans"); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
			_ = manager.state.PutApp(name, app)
			return
		}
		if err := os.RemoveAll(appDir); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
			_ = manager.state.PutApp(name, app)
			return
		}
		_ = manager.state.DeleteApp(name)
	}()
	return nil
}

// UpdateDomain updates persisted domain and port metadata.
func (manager *Manager) UpdateDomain(name, domain string, port int) error {
	if !domainPattern.MatchString(domain) {
		return fmt.Errorf("invalid domain")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	app.Domain = domain
	app.Port = port
	return manager.state.PutApp(name, app)
}

// Logs returns a bounded tail of an application's Compose logs.
func (manager *Manager) Logs(ctx context.Context, name string) (string, bool, error) {
	if !appNamePattern.MatchString(name) {
		return "", false, ErrNotFound
	}
	if _, exists := manager.app(name); !exists {
		return "", false, ErrNotFound
	}

	appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
	commandArgs := []string{
		"compose", "-p", "homestead-" + name,
		"-f", filepath.Join(appDir, "docker-compose.yml"),
		"logs", "--tail", fmt.Sprint(maxAppLogLines), "--no-color",
	}
	commandCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, "docker", commandArgs...)
	command.Dir = appDir
	command.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"DOCKER_HOST=" + manager.cfg.DockerHost,
	}
	output := limitedBuffer{limit: maxAppLogBytes}
	errorOutput := limitedBuffer{limit: 64 << 10}
	command.Stdout = &output
	command.Stderr = &errorOutput
	if err := command.Run(); err != nil {
		return "", output.truncated, fmt.Errorf("docker compose logs failed: %w: %s", err, errorOutput.String())
	}
	return output.String(), output.truncated, nil
}

// limitedBuffer stores at most its configured byte limit while consuming all writes.
type limitedBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

// Write stores the portion of data that fits and reports the original write length.
func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	writeLength := len(data)
	remaining := buffer.limit - buffer.Len()
	if remaining <= 0 {
		buffer.truncated = buffer.truncated || writeLength > 0
		return writeLength, nil
	}
	if len(data) > remaining {
		buffer.truncated = true
		data = data[:remaining]
	}
	if _, err := buffer.Buffer.Write(data); err != nil {
		return 0, err
	}
	return writeLength, nil
}

// lifecycle schedules a serialized start or stop operation for an existing app.
func (manager *Manager) lifecycle(name, transitional, finalStatus, action string) error {
	app, exists := manager.app(name)
	if !exists {
		return ErrNotFound
	}
	lock := manager.lock(name)
	if !lock.TryLock() {
		return ErrConflict
	}
	go func() {
		defer lock.Unlock()
		app.Status = transitional
		app.LastError = ""
		_ = manager.state.PutApp(name, app)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		appDir := filepath.Join(manager.cfg.DataDir, "apps", name)
		if err := manager.run(ctx, appDir, action); err != nil {
			app.Status = "failed"
			app.LastError = err.Error()
		} else {
			app.Status = finalStatus
		}
		_ = manager.state.PutApp(name, app)
	}()
	return nil
}

// app reads an app record from a consistent state snapshot.
func (manager *Manager) app(name string) (system.AppRecord, bool) {
	app, exists := manager.state.Snapshot().Apps[name]
	return app, exists
}

// lock returns the stable per-app mutex used to serialize lifecycle operations.
func (manager *Manager) lock(name string) *sync.Mutex {
	manager.lockMux.Lock()
	defer manager.lockMux.Unlock()
	if lock, exists := manager.locks[name]; exists {
		return lock
	}
	lock := &sync.Mutex{}
	manager.locks[name] = lock
	return lock
}

// IsBusy reports whether a lifecycle operation currently holds an app's lock.
func (manager *Manager) IsBusy(name string) bool {
	lock := manager.lock(name)
	if !lock.TryLock() {
		return true
	}
	lock.Unlock()
	return false
}

// ActiveOperations returns sorted app names whose lifecycle locks are currently held.
func (manager *Manager) ActiveOperations() []string {
	manager.lockMux.Lock()
	defer manager.lockMux.Unlock()
	active := make([]string, 0)
	for name, lock := range manager.locks {
		if !lock.TryLock() {
			active = append(active, name)
			continue
		}
		lock.Unlock()
	}
	sort.Strings(active)
	return active
}

// run executes Docker Compose with only the environment required to reach Docker.
func (manager *Manager) run(ctx context.Context, appDir string, args ...string) error {
	commandArgs := append([]string{"compose", "-p", "homestead-" + filepath.Base(appDir), "-f", filepath.Join(appDir, "docker-compose.yml")}, args...)
	command := exec.CommandContext(ctx, "docker", commandArgs...)
	command.Dir = appDir
	command.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"DOCKER_HOST=" + manager.cfg.DockerHost,
	}
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker compose failed: %w: %s", err, string(output))
	}
	return nil
}

// markFailed persists a failed status and the associated operation error.
func (manager *Manager) markFailed(name string, err error) {
	app, exists := manager.app(name)
	if !exists {
		app = system.AppRecord{}
	}
	app.Status = "failed"
	app.LastError = err.Error()
	_ = manager.state.PutApp(name, app)
}
