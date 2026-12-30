package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"homestead/internal/auth"
)

var (
	// ErrInvalidUser indicates a validation error when adding or updating an Authelia user.
	ErrInvalidUser = errors.New("invalid user")
	// ErrUserNotFound indicates the requested Authelia username does not exist.
	ErrUserNotFound = errors.New("user not found")

	autheliaUsernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)
	// autheliaGroupPattern matches UserModal's GROUP_NAME_PATTERN so UI and API enforce identical rules.
	autheliaGroupPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
)

type autheliaUsersFile struct {
	Users map[string]autheliaUserRecord `yaml:"users"`
}

type autheliaUserRecord struct {
	Disabled    bool     `yaml:"disabled"`
	DisplayName string   `yaml:"displayname"`
	Password    string   `yaml:"password"`
	Email       string   `yaml:"email"`
	Groups      []string `yaml:"groups,omitempty"`
}

// AutheliaUser is the non-secret view of an Authelia user account returned by the API.
type AutheliaUser struct {
	Username    string   `json:"username"`
	DisplayName string   `json:"display_name"`
	Email       string   `json:"email"`
	Groups      []string `json:"groups"`
	Disabled    bool     `json:"disabled"`
}

// UpsertAutheliaUserRequest creates or updates an Authelia user entry.
type UpsertAutheliaUserRequest struct {
	Username    string   `json:"username"`
	DisplayName string   `json:"display_name"`
	Email       string   `json:"email"`
	Password    string   `json:"password"`
	Groups      []string `json:"groups"`
	Disabled    bool     `json:"disabled"`
}

func autheliaUsersPath(dataDir string) string {
	return filepath.Join(AutheliaDir(dataDir), "users_database.yml")
}

// ListAutheliaUsers returns all configured Authelia users sorted by username without password hashes.
func (m *Manager) ListAutheliaUsers() ([]AutheliaUser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	db, err := readAutheliaUsersLocked(m.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(db.Users))
	for name := range db.Users {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]AutheliaUser, 0, len(names))
	for _, name := range names {
		rec := db.Users[name]
		groups := rec.Groups
		if groups == nil {
			groups = []string{}
		}
		out = append(out, AutheliaUser{
			Username:    name,
			DisplayName: rec.DisplayName,
			Email:       rec.Email,
			Groups:      groups,
			Disabled:    rec.Disabled,
		})
	}
	return out, nil
}

// PutAutheliaUser creates a new Authelia user or updates an existing entry atomically (mode 0600).
func (m *Manager) PutAutheliaUser(req UpsertAutheliaUserRequest) (AutheliaUser, error) {
	username := strings.ToLower(strings.TrimSpace(req.Username))
	if !autheliaUsernamePattern.MatchString(username) {
		return AutheliaUser{}, fmt.Errorf("%w: username must be 2-32 lowercase letters, digits, '.', '_', or '-'", ErrInvalidUser)
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = username
	}
	if len(displayName) > 80 {
		return AutheliaUser{}, fmt.Errorf("%w: display name must be at most 80 characters", ErrInvalidUser)
	}
	email := strings.TrimSpace(req.Email)
	if email == "" || !strings.Contains(email, "@") || len(email) > 120 {
		return AutheliaUser{}, fmt.Errorf("%w: a valid email address is required", ErrInvalidUser)
	}
	groups, err := normalizeGroups(req.Groups)
	if err != nil {
		return AutheliaUser{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	db, err := readAutheliaUsersLocked(m.cfg.DataDir)
	if err != nil {
		return AutheliaUser{}, err
	}
	existing, exists := db.Users[username]
	passwordHash := existing.Password
	if req.Password != "" || !exists {
		if len(req.Password) < auth.MinPasswordLength || len(req.Password) > auth.MaxPasswordBytes {
			return AutheliaUser{}, fmt.Errorf("%w: password must be between %d and %d characters", ErrInvalidUser, auth.MinPasswordLength, auth.MaxPasswordBytes)
		}
		passwordHash, err = auth.HashPassword(req.Password)
		if err != nil {
			return AutheliaUser{}, err
		}
	}
	db.Users[username] = autheliaUserRecord{
		Disabled:    req.Disabled,
		DisplayName: displayName,
		Password:    passwordHash,
		Email:       email,
		Groups:      groups,
	}
	if err := writeAutheliaUsersLocked(m.cfg.DataDir, db); err != nil {
		return AutheliaUser{}, err
	}
	return AutheliaUser{
		Username:    username,
		DisplayName: displayName,
		Email:       email,
		Groups:      groups,
		Disabled:    req.Disabled,
	}, nil
}

// DeleteAutheliaUser removes a user from Authelia's users_database.yml atomically.
func (m *Manager) DeleteAutheliaUser(username string) error {
	key := strings.ToLower(strings.TrimSpace(username))
	if !autheliaUsernamePattern.MatchString(key) {
		return fmt.Errorf("%w: invalid username", ErrInvalidUser)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	db, err := readAutheliaUsersLocked(m.cfg.DataDir)
	if err != nil {
		return err
	}
	if _, exists := db.Users[key]; !exists {
		return ErrUserNotFound
	}
	delete(db.Users, key)
	return writeAutheliaUsersLocked(m.cfg.DataDir, db)
}

func readAutheliaUsersLocked(dataDir string) (autheliaUsersFile, error) {
	path := autheliaUsersPath(dataDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return autheliaUsersFile{Users: make(map[string]autheliaUserRecord)}, nil
		}
		return autheliaUsersFile{}, fmt.Errorf("read authelia users database: %w", err)
	}
	var db autheliaUsersFile
	if err := yaml.Unmarshal(raw, &db); err != nil {
		return autheliaUsersFile{}, fmt.Errorf("parse authelia users database: %w", err)
	}
	if db.Users == nil {
		db.Users = make(map[string]autheliaUserRecord)
	}
	return db, nil
}

func writeAutheliaUsersLocked(dataDir string, db autheliaUsersFile) error {
	dir := AutheliaDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create authelia dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secure authelia dir: %w", err)
	}
	payload, err := yaml.Marshal(db)
	if err != nil {
		return fmt.Errorf("encode authelia users database: %w", err)
	}
	return writeFileAtomic(autheliaUsersPath(dataDir), payload, 0o600)
}

func normalizeGroups(input []string) ([]string, error) {
	seen := make(map[string]bool)
	out := make([]string, 0, len(input))
	for _, g := range input {
		trimmed := strings.ToLower(strings.TrimSpace(g))
		if trimmed == "" {
			continue
		}
		if !autheliaGroupPattern.MatchString(trimmed) {
			return nil, fmt.Errorf("%w: group %q must be 1-32 lowercase letters, numbers, dots, underscores, or hyphens", ErrInvalidUser, trimmed)
		}
		if seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out, nil
}
