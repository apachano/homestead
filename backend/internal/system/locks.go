package system

import (
	"sort"
	"strings"
	"sync"
)

// ProjectLocks coordinates per-Compose-project mutexes across backend managers so
// stack-level and single-container Compose operations never run concurrently on the same project.
type ProjectLocks struct {
	mutex sync.Mutex
	locks map[string]*sync.Mutex
}

// NewProjectLocks creates an empty per-project lock registry.
func NewProjectLocks() *ProjectLocks {
	return &ProjectLocks{locks: make(map[string]*sync.Mutex)}
}

// Lock returns the stable mutex associated with projectName.
func (registry *ProjectLocks) Lock(projectName string) *sync.Mutex {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	if registry.locks == nil {
		registry.locks = make(map[string]*sync.Mutex)
	}
	if lock, exists := registry.locks[projectName]; exists {
		return lock
	}
	lock := &sync.Mutex{}
	registry.locks[projectName] = lock
	return lock
}

// IsLocked reports whether projectName's mutex is currently held.
func (registry *ProjectLocks) IsLocked(projectName string) bool {
	lock := registry.Lock(projectName)
	if !lock.TryLock() {
		return true
	}
	lock.Unlock()
	return false
}

// ActiveWithPrefix returns sorted locked project names matching prefix, with prefix stripped.
func (registry *ProjectLocks) ActiveWithPrefix(prefix string) []string {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	active := make([]string, 0)
	for name, lock := range registry.locks {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if !lock.TryLock() {
			active = append(active, strings.TrimPrefix(name, prefix))
			continue
		}
		lock.Unlock()
	}
	sort.Strings(active)
	return active
}
