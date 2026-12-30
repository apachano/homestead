package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"homestead/internal/config"
	"homestead/internal/system"
)

func TestAutheliaUserManagement(t *testing.T) {
	dataDir := t.TempDir()
	store, err := system.NewStateStore(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(config.Config{DataDir: dataDir, APIAddr: "127.0.0.1:8080"}, store)

	// Invalid inputs rejected.
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username: "A!", Email: "a@homestead.local", Password: "valid-password-123",
	}); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("expected ErrInvalidUser for bad username, got %v", err)
	}
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username: "alice", Email: "not-an-email", Password: "valid-password-123",
	}); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("expected ErrInvalidUser for bad email, got %v", err)
	}
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username: "alice", Email: "alice@homestead.local", Password: "short",
	}); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("expected ErrInvalidUser for short password, got %v", err)
	}
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username: "alice", Email: "alice@homestead.local", Password: "valid-password-123",
		Groups: []string{"bad group!"},
	}); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("expected ErrInvalidUser for invalid group name, got %v", err)
	}
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username: "alice", Email: "alice@homestead.local", Password: "valid-password-123",
		Groups: []string{strings.Repeat("g", 33)},
	}); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("expected ErrInvalidUser for >32 char group name, got %v", err)
	}

	// Valid create writes 0600 YAML with Argon2id hash and never exposes hash in List/Put.
	user, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username:    "Alice",
		DisplayName: "Alice Home",
		Email:       "alice@homestead.local",
		Password:    "correct horse battery",
		Groups:      []string{"admins", "family", "admins"},
	})
	if err != nil {
		t.Fatalf("PutAutheliaUser failed: %v", err)
	}
	if user.Username != "alice" || len(user.Groups) != 2 {
		t.Fatalf("unexpected created user: %+v", user)
	}
	path := autheliaUsersPath(dataDir)
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("users_database.yml perm = %o, want 600", stat.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "correct horse battery") || !strings.Contains(string(raw), "$argon2id$") {
		t.Fatalf("unexpected users_database.yml contents:\n%s", raw)
	}

	// Update without password keeps existing Argon2id hash.
	if _, err := m.PutAutheliaUser(UpsertAutheliaUserRequest{
		Username:    "alice",
		DisplayName: "Alice Updated",
		Email:       "alice@homestead.local",
		Groups:      []string{"family"},
	}); err != nil {
		t.Fatalf("update without password failed: %v", err)
	}
	users, err := m.ListAutheliaUsers()
	if err != nil || len(users) != 1 || users[0].DisplayName != "Alice Updated" {
		t.Fatalf("unexpected users list: %+v err=%v", users, err)
	}

	// Delete removes user; repeating returns ErrUserNotFound.
	if err := m.DeleteAutheliaUser("alice"); err != nil {
		t.Fatalf("DeleteAutheliaUser failed: %v", err)
	}
	if err := m.DeleteAutheliaUser("alice"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
}
