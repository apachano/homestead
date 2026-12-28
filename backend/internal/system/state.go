// Package system stores the manager's persistent configuration and app state.
package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// dnsLabelPattern restricts app, domain, server, and catalog identifiers to lowercase DNS labels.
var dnsLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// IsValidDNSLabel reports whether value is a safe lowercase DNS label (1-32 characters).
func IsValidDNSLabel(value string) bool {
	return dnsLabelPattern.MatchString(value)
}

var (
	// ErrNotFound indicates a missing application or state record.
	ErrNotFound = errors.New("not found")
	// ErrConflict indicates that an application operation is already in progress.
	ErrConflict = errors.New("conflict")
)

// AppRecord describes persisted application metadata.
type AppRecord struct {
	Domain             string `json:"domain"`
	Port               int    `json:"port"`
	Status             string `json:"status"`
	LastError          string `json:"last_error"`
	UpdateError        string `json:"update_error,omitempty"`
	Source             string `json:"source,omitempty"`
	MarketplaceID      string `json:"marketplace_id,omitempty"`
	MarketplaceVersion string `json:"marketplace_version,omitempty"`
}

// ImportedProject records a Compose project adopted from an existing container.
type ImportedProject struct {
	AppName string `json:"app_name"`
}

// CurrentSchemaVersion is the current state.json schema version.
const CurrentSchemaVersion = 1

// State is the persisted Homestead state.
type State struct {
	SchemaVersion    int                        `json:"schema_version"`
	ServerName       string                     `json:"server_name"`
	IsConfigured     bool                       `json:"is_configured"`
	UpdateChannel    string                     `json:"update_channel,omitempty"`
	Apps             map[string]AppRecord       `json:"apps"`
	ImportedProjects map[string]ImportedProject `json:"imported_projects"`
}

// StateStore provides synchronized, atomic state persistence.
type StateStore struct {
	path  string
	mutex sync.RWMutex
	state State
}

// NewStateStore loads state or creates the default state.
func NewStateStore(path string) (*StateStore, error) {
	store := &StateStore{
		path: path,
		state: State{
			SchemaVersion:    CurrentSchemaVersion,
			Apps:             make(map[string]AppRecord),
			ImportedProjects: make(map[string]ImportedProject),
		},
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := store.Save(store.state); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store.state); err != nil {
		return nil, fmt.Errorf("decode state: %w", err)
	}
	if store.state.SchemaVersion == 0 {
		store.state.SchemaVersion = CurrentSchemaVersion
	}
	if store.state.Apps == nil {
		store.state.Apps = make(map[string]AppRecord)
	}
	if store.state.ImportedProjects == nil {
		store.state.ImportedProjects = make(map[string]ImportedProject)
	}
	return store, nil
}

// Snapshot returns a copy of the current state.
func (store *StateStore) Snapshot() State {
	store.mutex.RLock()
	defer store.mutex.RUnlock()
	result := State{
		SchemaVersion:    store.state.SchemaVersion,
		ServerName:       store.state.ServerName,
		IsConfigured:     store.state.IsConfigured,
		UpdateChannel:    store.state.UpdateChannel,
		Apps:             make(map[string]AppRecord, len(store.state.Apps)),
		ImportedProjects: make(map[string]ImportedProject, len(store.state.ImportedProjects)),
	}
	for name, app := range store.state.Apps {
		result.Apps[name] = app
	}
	for projectName, project := range store.state.ImportedProjects {
		result.ImportedProjects[projectName] = project
	}
	return result
}

// RenameServer updates the server name.
func (store *StateStore) RenameServer(name string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previousName := store.state.ServerName
	previousConfigured := store.state.IsConfigured
	store.state.ServerName = name
	store.state.IsConfigured = true
	if err := store.saveLocked(store.state); err != nil {
		store.state.ServerName = previousName
		store.state.IsConfigured = previousConfigured
		return err
	}
	return nil
}

// SetUpdateChannel persists the selected manager update channel.
func (store *StateStore) SetUpdateChannel(channel string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previousChannel := store.state.UpdateChannel
	store.state.UpdateChannel = channel
	if err := store.saveLocked(store.state); err != nil {
		store.state.UpdateChannel = previousChannel
		return err
	}
	return nil
}

// PutApp persists an application record.
func (store *StateStore) PutApp(name string, app AppRecord) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previous, existed := store.state.Apps[name]
	store.state.Apps[name] = app
	if err := store.saveLocked(store.state); err != nil {
		if existed {
			store.state.Apps[name] = previous
		} else {
			delete(store.state.Apps, name)
		}
		return err
	}
	return nil
}

// DeleteApp removes an application record.
func (store *StateStore) DeleteApp(name string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previous, exists := store.state.Apps[name]
	if !exists {
		return ErrNotFound
	}
	delete(store.state.Apps, name)
	if err := store.saveLocked(store.state); err != nil {
		store.state.Apps[name] = previous
		return err
	}
	return nil
}

// PutImportedProject stores the Homestead ownership record for a Compose project.
func (store *StateStore) PutImportedProject(projectName string, project ImportedProject) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.state.ImportedProjects == nil {
		store.state.ImportedProjects = make(map[string]ImportedProject)
	}
	if _, exists := store.state.ImportedProjects[projectName]; exists {
		return ErrConflict
	}
	store.state.ImportedProjects[projectName] = project
	if err := store.saveLocked(store.state); err != nil {
		delete(store.state.ImportedProjects, projectName)
		return err
	}
	return nil
}

// DeleteImportedProject removes an imported Compose project record.
func (store *StateStore) DeleteImportedProject(projectName string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previous, exists := store.state.ImportedProjects[projectName]
	if !exists {
		return ErrNotFound
	}
	delete(store.state.ImportedProjects, projectName)
	if err := store.saveLocked(store.state); err != nil {
		store.state.ImportedProjects[projectName] = previous
		return err
	}
	return nil
}

// Save atomically replaces the state file.
func (store *StateStore) Save(state State) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if err := store.saveLocked(state); err != nil {
		return err
	}
	store.state = state
	return nil
}

// saveLocked atomically writes state; callers must hold the store mutex.
func (store *StateStore) saveLocked(state State) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(filepath.Dir(store.path), ".state-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, store.path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(store.path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
