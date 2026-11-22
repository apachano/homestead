package compose

import (
	"testing"

	"homestead/internal/config"
)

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
