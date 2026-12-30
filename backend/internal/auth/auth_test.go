package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreSetupLoginSessionsPasswordAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	if store.Initialized() {
		t.Fatal("expected new store to be uninitialized")
	}
	if _, _, err := store.Setup("short", "192.168.1.10", "TestAgent"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("expected ErrWeakPassword, got %v", err)
	}
	token1, info1, err := store.Setup("correct horse battery", "192.168.1.10", "Browser/1")
	if err != nil {
		t.Fatalf("Setup failed: %v", err)
	}
	if !store.Initialized() || token1 == "" || info1.ID == "" {
		t.Fatalf("unexpected setup result: init=%v info=%+v", store.Initialized(), info1)
	}
	// Verify file permissions are 0600 and plaintext token/password are absent on disk.
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := stat.Mode().Perm(); perm != 0o600 {
		t.Fatalf("auth.json perm = %o, want 600", perm)
	}
	rawBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawBytes)
	if strings.Contains(raw, "correct horse battery") || strings.Contains(raw, token1) {
		t.Fatal("auth.json leaked plaintext password or session token")
	}
	if !strings.Contains(raw, "$argon2id$") {
		t.Fatal("expected argon2id hash in auth.json")
	}

	// Repeat setup rejected.
	if _, _, err := store.Setup("another valid password", "192.168.1.10", "Browser/1"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("expected ErrAlreadyInitialized, got %v", err)
	}

	// Wrong password rejected; valid password issues second session.
	if _, _, err := store.Login("wrong password", "192.168.1.20", "Browser/2"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	token2, info2, err := store.Login("correct horse battery", "192.168.1.20", "Browser/2")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if _, err := store.ValidateSession(token2); err != nil {
		t.Fatalf("ValidateSession(token2) failed: %v", err)
	}

	sessions := store.ListSessions(info2.ID)
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions, want 2", len(sessions))
	}

	// Password change keeps current session and revokes the other.
	if err := store.ChangePassword("wrong", "brand new password!!", info2.ID); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on wrong current password, got %v", err)
	}
	if err := store.ChangePassword("correct horse battery", "brand new password!!", info2.ID); err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	if _, err := store.ValidateSession(token1); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected old session revoked after password change, got %v", err)
	}
	if _, err := store.ValidateSession(token2); err != nil {
		t.Fatalf("expected current session kept after password change, got %v", err)
	}

	// Idle expiry invalidates session after >7 days.
	now = now.Add(SessionIdleTTL + time.Minute)
	if _, err := store.ValidateSession(token2); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected idle session expired, got %v", err)
	}

	// Reset clears password and sessions cleanly across reload.
	if err := store.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Initialized() {
		t.Fatal("expected reloaded store to be uninitialized after Reset")
	}
}

func TestLimiterSlidingWindow(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	limiter := NewLimiter(2, time.Minute)
	limiter.now = func() time.Time { return now }

	if ok, _ := limiter.Allow("192.168.1.5"); !ok {
		t.Fatal("first attempt should be allowed")
	}
	if ok, _ := limiter.Allow("192.168.1.5"); !ok {
		t.Fatal("second attempt should be allowed")
	}
	if ok, retry := limiter.Allow("192.168.1.5"); ok || retry <= 0 {
		t.Fatalf("third attempt should be throttled: ok=%v retry=%v", ok, retry)
	}
	// Separate IP is unaffected.
	if ok, _ := limiter.Allow("192.168.1.6"); !ok {
		t.Fatal("distinct IP should not be throttled")
	}
	// Window expiry re-allows requests.
	now = now.Add(61 * time.Second)
	if ok, _ := limiter.Allow("192.168.1.5"); !ok {
		t.Fatal("request after window expiry should be allowed")
	}
}

func TestVerifyPasswordRejectsOutOfRangeParallelism(t *testing.T) {
	if _, err := verifyPassword("password", "$argon2id$v=19$m=65536,t=3,p=256$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA"); err == nil {
		t.Fatal("expected verifyPassword to reject parallelism > MaxUint8")
	}
	if _, err := verifyPassword("password", "$argon2id$v=19$m=65536,t=3,p=0$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA"); err == nil {
		t.Fatal("expected verifyPassword to reject parallelism == 0")
	}
}
