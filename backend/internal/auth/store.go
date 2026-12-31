// Package auth provides minimal, self-contained local admin authentication and rate limiting.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	// SessionCookieName is the opaque session cookie used for Homestead Manager authentication.
	SessionCookieName = "homestead_session"
	// MinPasswordLength is the minimum accepted local admin password length.
	MinPasswordLength = 10
	// MaxPasswordBytes bounds password input before Argon2id derivation.
	MaxPasswordBytes = 256
	// SessionIdleTTL expires unused sessions after 7 days.
	SessionIdleTTL = 7 * 24 * time.Hour
	// SessionAbsoluteTTL expires sessions after 30 days regardless of activity.
	SessionAbsoluteTTL = 30 * 24 * time.Hour
	// MaxConcurrentSessions caps stored sessions, evicting the least-recently-used entry.
	MaxConcurrentSessions = 20

	// recoveryAlphabet omits visually ambiguous characters (0, O, 1, I).
	recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	recoveryLength   = 16

	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

var (
	// ErrAlreadyInitialized is returned when Setup is called after a password is already configured.
	ErrAlreadyInitialized = errors.New("admin password is already configured")
	// ErrNotInitialized is returned when login or password change is attempted before setup.
	ErrNotInitialized = errors.New("admin password has not been configured yet")
	// ErrInvalidCredentials is returned for wrong passwords.
	ErrInvalidCredentials = errors.New("invalid password")
	// ErrInvalidSession is returned for missing, unknown, or expired session tokens.
	ErrInvalidSession = errors.New("invalid or expired session")
	// ErrSessionNotFound is returned when revoking an unknown session ID.
	ErrSessionNotFound = errors.New("session not found")
	// ErrWeakPassword is returned when a password fails length bounds.
	ErrWeakPassword = errors.New("password must be between 10 and 256 characters")
)

type authFile struct {
	PasswordHash string          `json:"password_hash,omitempty"`
	UpdatedAt    time.Time       `json:"updated_at,omitempty"`
	Sessions     []sessionRecord `json:"sessions,omitempty"`
}

type sessionRecord struct {
	ID         string    `json:"id"`
	TokenHash  string    `json:"token_hash"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	ClientIP   string    `json:"client_ip,omitempty"`
	UserAgent  string    `json:"user_agent,omitempty"`
}

// SessionInfo is the non-secret view of an active session returned to clients.
type SessionInfo struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	ClientIP   string    `json:"client_ip,omitempty"`
	UserAgent  string    `json:"user_agent,omitempty"`
	Current    bool      `json:"current"`
}

// Store persists the single local admin Argon2id hash and SHA-256-hashed session tokens in a 0600 file.
type Store struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
	data authFile
}

// NewStore opens or initializes an auth store at path with strict 0600 file permissions.
func NewStore(path string) (*Store, error) {
	store := &Store{
		path: path,
		now:  time.Now,
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return nil, fmt.Errorf("read auth store: %w", err)
	}
	if err := json.Unmarshal(raw, &store.data); err != nil {
		return nil, fmt.Errorf("parse auth store: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("secure auth store permissions: %w", err)
	}
	return store, nil
}

// Initialized reports whether a local admin password has been configured.
func (s *Store) Initialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.PasswordHash != ""
}

// Setup configures the initial admin password (once) and returns a fresh session token and metadata.
func (s *Store) Setup(password, clientIP, userAgent string) (string, SessionInfo, error) {
	if err := validatePassword(password); err != nil {
		return "", SessionInfo{}, err
	}
	return s.setupWithSecret(password, clientIP, userAgent)
}

// SetupWithRecoveryCode initializes auth.json with a freshly generated, Argon2id-hashed break-glass
// recovery code (XXXX-XXXX-XXXX-XXXX) and returns the plaintext code once alongside a session.
func (s *Store) SetupWithRecoveryCode(clientIP, userAgent string) (string, SessionInfo, string, error) {
	code, err := GenerateRecoveryCode()
	if err != nil {
		return "", SessionInfo{}, "", err
	}
	token, info, err := s.setupWithSecret(NormalizeRecoveryCode(code), clientIP, userAgent)
	if err != nil {
		return "", SessionInfo{}, "", err
	}
	return token, info, code, nil
}

func (s *Store) setupWithSecret(secret, clientIP, userAgent string) (string, SessionInfo, error) {
	hash, err := HashPassword(secret)
	if err != nil {
		return "", SessionInfo{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.PasswordHash != "" {
		return "", SessionInfo{}, ErrAlreadyInitialized
	}
	prev := s.cloneData()
	now := s.now().UTC()
	s.data.PasswordHash = hash
	s.data.UpdatedAt = now
	s.data.Sessions = nil
	token, info, err := s.createSessionLocked(now, clientIP, userAgent)
	if err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	return token, info, nil
}

// RegenerateRecoveryCode replaces the stored break-glass Argon2id hash with a newly generated
// recovery code, revoking all sessions except keepSessionID.
func (s *Store) RegenerateRecoveryCode(keepSessionID string) (string, error) {
	code, err := GenerateRecoveryCode()
	if err != nil {
		return "", err
	}
	nextHash, err := HashPassword(NormalizeRecoveryCode(code))
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	s.data.PasswordHash = nextHash
	s.data.UpdatedAt = s.now().UTC()
	kept := make([]sessionRecord, 0, 1)
	for _, rec := range s.data.Sessions {
		if keepSessionID != "" && rec.ID == keepSessionID {
			kept = append(kept, rec)
		}
	}
	s.data.Sessions = kept
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return "", err
	}
	return code, nil
}

// LoginWithRecoveryCode normalizes a formatted recovery code and delegates to Login.
func (s *Store) LoginWithRecoveryCode(code, clientIP, userAgent string) (string, SessionInfo, error) {
	return s.Login(NormalizeRecoveryCode(code), clientIP, userAgent)
}

// GenerateRecoveryCode returns a random formatted XXXX-XXXX-XXXX-XXXX break-glass code (80 bits entropy).
func GenerateRecoveryCode() (string, error) {
	buf := make([]byte, recoveryLength)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate recovery code: %w", err)
	}
	var b strings.Builder
	b.Grow(recoveryLength + 3)
	for i, v := range buf {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
	}
	return b.String(), nil
}

// NormalizeRecoveryCode strips dashes/spaces and uppercases a recovery code for consistent verification.
func NormalizeRecoveryCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' || r == '\t' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Login verifies the local admin password and issues a new opaque session token.
func (s *Store) Login(password, clientIP, userAgent string) (string, SessionInfo, error) {
	if len(password) == 0 || len(password) > MaxPasswordBytes {
		return "", SessionInfo{}, ErrInvalidCredentials
	}
	s.mu.Lock()
	storedHash := s.data.PasswordHash
	s.mu.Unlock()
	if storedHash == "" {
		return "", SessionInfo{}, ErrNotInitialized
	}
	ok, err := verifyPassword(password, storedHash)
	if err != nil || !ok {
		return "", SessionInfo{}, ErrInvalidCredentials
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.PasswordHash == "" {
		return "", SessionInfo{}, ErrNotInitialized
	}
	if subtle.ConstantTimeCompare([]byte(s.data.PasswordHash), []byte(storedHash)) != 1 {
		return "", SessionInfo{}, ErrInvalidCredentials
	}
	prev := s.cloneData()
	now := s.now().UTC()
	s.pruneExpiredLocked(now)
	token, info, err := s.createSessionLocked(now, clientIP, userAgent)
	if err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	return token, info, nil
}

// CreateSSOSession issues an opaque Manager session for a verified upstream SSO identity
// (such as a Rauthy admin or user in homestead-managers).
func (s *Store) CreateSSOSession(username, clientIP, userAgent string) (string, SessionInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	now := s.now().UTC()
	s.pruneExpiredLocked(now)
	label := strings.TrimSpace(userAgent)
	if username != "" {
		if label != "" {
			label = "SSO:" + username + " · " + label
		} else {
			label = "SSO:" + username
		}
	}
	token, info, err := s.createSessionLocked(now, clientIP, label)
	if err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return "", SessionInfo{}, err
	}
	return token, info, nil
}

// ValidateSession checks a raw session cookie token and refreshes LastSeenAt if stale by >5m.
func (s *Store) ValidateSession(rawToken string) (SessionInfo, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return SessionInfo{}, ErrInvalidSession
	}
	tokenHash := hashToken(rawToken)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	pruned := s.pruneExpiredLocked(now)
	for i := range s.data.Sessions {
		rec := &s.data.Sessions[i]
		if subtle.ConstantTimeCompare([]byte(rec.TokenHash), []byte(tokenHash)) == 1 {
			dirty := pruned
			if now.Sub(rec.LastSeenAt) >= 5*time.Minute {
				rec.LastSeenAt = now
				dirty = true
			}
			info := toSessionInfo(*rec, true)
			if dirty {
				_ = s.saveLocked()
			}
			return info, nil
		}
	}
	if pruned {
		_ = s.saveLocked()
	}
	return SessionInfo{}, ErrInvalidSession
}

// Logout removes the session matching rawToken if present.
func (s *Store) Logout(rawToken string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	tokenHash := hashToken(rawToken)
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	filtered := make([]sessionRecord, 0, len(s.data.Sessions))
	removed := false
	for _, rec := range s.data.Sessions {
		if subtle.ConstantTimeCompare([]byte(rec.TokenHash), []byte(tokenHash)) == 1 {
			removed = true
			continue
		}
		filtered = append(filtered, rec)
	}
	if !removed {
		return nil
	}
	s.data.Sessions = filtered
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return err
	}
	return nil
}

// ChangePassword verifies currentPassword, replaces the Argon2id hash, and revokes all sessions except keepSessionID.
func (s *Store) ChangePassword(currentPassword, newPassword, keepSessionID string) error {
	if len(currentPassword) == 0 || len(currentPassword) > MaxPasswordBytes {
		return ErrInvalidCredentials
	}
	if err := validatePassword(newPassword); err != nil {
		return err
	}
	s.mu.Lock()
	storedHash := s.data.PasswordHash
	s.mu.Unlock()
	if storedHash == "" {
		return ErrNotInitialized
	}
	ok, err := verifyPassword(currentPassword, storedHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	nextHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.PasswordHash == "" || subtle.ConstantTimeCompare([]byte(s.data.PasswordHash), []byte(storedHash)) != 1 {
		return ErrInvalidCredentials
	}
	prev := s.cloneData()
	s.data.PasswordHash = nextHash
	s.data.UpdatedAt = s.now().UTC()
	kept := make([]sessionRecord, 0, 1)
	for _, rec := range s.data.Sessions {
		if keepSessionID != "" && rec.ID == keepSessionID {
			kept = append(kept, rec)
		}
	}
	s.data.Sessions = kept
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return err
	}
	return nil
}

// ListSessions returns active, non-expired sessions sorted by most recent activity without exposing token hashes.
func (s *Store) ListSessions(currentSessionID string) []SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if s.pruneExpiredLocked(now) {
		_ = s.saveLocked()
	}
	out := make([]SessionInfo, 0, len(s.data.Sessions))
	for _, rec := range s.data.Sessions {
		out = append(out, toSessionInfo(rec, currentSessionID != "" && rec.ID == currentSessionID))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastSeenAt.After(out[j].LastSeenAt)
	})
	return out
}

// RevokeSession removes a single session by its public ID.
func (s *Store) RevokeSession(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	filtered := make([]sessionRecord, 0, len(s.data.Sessions))
	found := false
	for _, rec := range s.data.Sessions {
		if rec.ID == sessionID {
			found = true
			continue
		}
		filtered = append(filtered, rec)
	}
	if !found {
		return ErrSessionNotFound
	}
	s.data.Sessions = filtered
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return err
	}
	return nil
}

// RevokeAllSessions revokes every session except keepSessionID (if non-empty).
func (s *Store) RevokeAllSessions(keepSessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	kept := make([]sessionRecord, 0, 1)
	for _, rec := range s.data.Sessions {
		if keepSessionID != "" && rec.ID == keepSessionID {
			kept = append(kept, rec)
		}
	}
	s.data.Sessions = kept
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return err
	}
	return nil
}

// Reset clears the admin password hash and all sessions (used by -reset-auth SSH recovery).
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.cloneData()
	s.data = authFile{}
	if err := s.saveLocked(); err != nil {
		s.data = prev
		return err
	}
	return nil
}

func (s *Store) createSessionLocked(now time.Time, clientIP, userAgent string) (string, SessionInfo, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", SessionInfo{}, fmt.Errorf("generate session token: %w", err)
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return "", SessionInfo{}, fmt.Errorf("generate session id: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	ua := strings.TrimSpace(userAgent)
	if runes := []rune(ua); len(runes) > 160 {
		ua = string(runes[:160])
	}
	rec := sessionRecord{
		ID:         hex.EncodeToString(idBytes),
		TokenHash:  hashToken(token),
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(SessionAbsoluteTTL),
		ClientIP:   strings.TrimSpace(clientIP),
		UserAgent:  ua,
	}
	s.data.Sessions = append(s.data.Sessions, rec)
	if len(s.data.Sessions) > MaxConcurrentSessions {
		sort.Slice(s.data.Sessions, func(i, j int) bool {
			return s.data.Sessions[i].LastSeenAt.Before(s.data.Sessions[j].LastSeenAt)
		})
		s.data.Sessions = s.data.Sessions[len(s.data.Sessions)-MaxConcurrentSessions:]
	}
	return token, toSessionInfo(rec, true), nil
}

func (s *Store) pruneExpiredLocked(now time.Time) bool {
	kept := make([]sessionRecord, 0, len(s.data.Sessions))
	pruned := false
	for _, rec := range s.data.Sessions {
		if now.After(rec.ExpiresAt) || now.Sub(rec.LastSeenAt) > SessionIdleTTL {
			pruned = true
			continue
		}
		kept = append(kept, rec)
	}
	s.data.Sessions = kept
	return pruned
}

func (s *Store) cloneData() authFile {
	cloned := s.data
	if len(s.data.Sessions) > 0 {
		cloned.Sessions = make([]sessionRecord, len(s.data.Sessions))
		copy(cloned.Sessions, s.data.Sessions)
	}
	return cloned
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create auth dir: %w", err)
	}
	payload, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("encode auth store: %w", err)
	}
	payload = append(payload, '\n')
	temp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp auth file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(payload); err != nil {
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
	if err := os.Rename(tempPath, s.path); err != nil {
		return err
	}
	if dirFile, err := os.Open(dir); err == nil {
		syncErr := dirFile.Sync()
		_ = dirFile.Close()
		if syncErr != nil {
			return syncErr
		}
	}
	return nil
}

func toSessionInfo(rec sessionRecord, current bool) SessionInfo {
	return SessionInfo{
		ID:         rec.ID,
		CreatedAt:  rec.CreatedAt,
		LastSeenAt: rec.LastSeenAt,
		ExpiresAt:  rec.ExpiresAt,
		ClientIP:   rec.ClientIP,
		UserAgent:  rec.UserAgent,
		Current:    current,
	}
}

func validatePassword(password string) error {
	if len(password) < MinPasswordLength || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}
	return nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// HashPassword derives an Argon2id PHC-encoded password hash using a 16-byte random salt.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func verifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, fmt.Errorf("unsupported password hash format")
	}
	var memory, iterations uint32
	var threads uint8
	for _, item := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(item, "=", 2)
		if len(kv) != 2 {
			return false, fmt.Errorf("invalid argon2id parameter")
		}
		val, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false, fmt.Errorf("invalid argon2id parameter value: %w", err)
		}
		switch kv[0] {
		case "m":
			memory = uint32(val)
		case "t":
			iterations = uint32(val)
		case "p":
			if val == 0 || val > math.MaxUint8 {
				return false, fmt.Errorf("invalid argon2id parallelism value")
			}
			threads = uint8(val)
		}
	}
	if memory == 0 || iterations == 0 || threads == 0 {
		return false, fmt.Errorf("incomplete argon2id parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
