package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeService struct {
	restarts int
	err      error
}

func (s *fakeService) Restart(context.Context) error {
	s.restarts++
	return s.err
}

type fakeHealth struct {
	responses []HealthSnapshot
	err       error
	calls     int
}

func (h *fakeHealth) Check(context.Context) (HealthSnapshot, error) {
	if h.err != nil {
		return HealthSnapshot{}, h.err
	}
	if h.calls >= len(h.responses) {
		return h.responses[len(h.responses)-1], nil
	}
	resp := h.responses[h.calls]
	h.calls++
	return resp, nil
}

type fakeSmoke struct {
	version string
	err     error
}

func (s fakeSmoke) VerifyVersion(context.Context, string) (string, error) {
	return s.version, s.err
}

func buildReleaseTarball(t *testing.T, content []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "homestead-manager", Size: int64(len(content)), Mode: 0o755}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func setupTestEngineRoot(t *testing.T) EngineConfig {
	t.Helper()
	root := t.TempDir()
	baseDir := filepath.Join(root, "opt")
	oldDir := filepath.Join(baseDir, "releases", "0.1.0")
	dataDir := filepath.Join(root, "data")
	stateDir := filepath.Join(root, "updater")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "homestead-manager"), []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("releases", "0.1.0"), filepath.Join(baseDir, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "state.json"), []byte(`{"schema_version":1,"server_name":"mycloud","is_configured":true,"apps":{},"imported_projects":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return EngineConfig{
		BaseDir:         baseDir,
		StateDir:        stateDir,
		DataDir:         dataDir,
		Channel:         "stable",
		Platform:        "linux/amd64",
		ManifestURL:     "https://github.com/apachano/homestead/releases/latest/download/manager-release.json",
		HealthTimeout:   150 * time.Millisecond,
		HealthInterval:  10 * time.Millisecond,
		RequiredHealthy: 2,
		StateUID:        -1,
		StateGID:        -1,
	}
}

func TestEngineApplySuccess(t *testing.T) {
	pub, priv := testKeyPair(t)
	cfg := setupTestEngineRoot(t)
	cfg.TrustedKeys = []ed25519.PublicKey{pub}
	tarBytes, sum := buildReleaseTarball(t, []byte("new-bin-0.2.0"))
	artifactURL := "https://github.com/apachano/homestead/releases/download/v0.2.0/homestead-manager-linux-amd64.tar.gz"
	raw, sig := signedTestManifest(t, priv, func(m *Manifest) {
		m.Artifacts["linux/amd64"] = Artifact{URL: artifactURL, SHA256: sum, Size: int64(len(tarBytes))}
	})
	svc := &fakeService{}
	health := &fakeHealth{responses: []HealthSnapshot{
		{Status: "ok", Version: "0.1.0", StateLoaded: true, DockerReachable: true},
		{Status: "ok", Version: "0.2.0", StateLoaded: true, DockerReachable: true},
		{Status: "ok", Version: "0.2.0", StateLoaded: true, DockerReachable: true},
	}}
	engine := NewEngine(cfg, EngineDeps{
		Fetcher: fakeFetcher{files: map[string][]byte{
			cfg.ManifestURL: raw, cfg.ManifestURL + ".sig": []byte(sig), artifactURL: tarBytes,
		}},
		Service: svc,
		Health:  health,
		Smoke:   fakeSmoke{version: "0.2.0"},
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	status, err := engine.Apply(context.Background(), "0.2.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	if status.CurrentVersion != "0.2.0" || status.PreviousVersion != "0.1.0" {
		t.Fatalf("unexpected versions: %+v", status)
	}
	if svc.restarts != 1 || status.LastResult == nil || status.LastResult.State != StageSucceeded {
		t.Fatalf("unexpected result: restarts=%d status=%+v", svc.restarts, status)
	}
}

func TestEngineApplyRollsBackOnUnhealthyRelease(t *testing.T) {
	pub, priv := testKeyPair(t)
	cfg := setupTestEngineRoot(t)
	cfg.TrustedKeys = []ed25519.PublicKey{pub}
	tarBytes, sum := buildReleaseTarball(t, []byte("bad-bin-0.2.0"))
	artifactURL := "https://github.com/apachano/homestead/releases/download/v0.2.0/homestead-manager-linux-amd64.tar.gz"
	raw, sig := signedTestManifest(t, priv, func(m *Manifest) {
		m.Artifacts["linux/amd64"] = Artifact{URL: artifactURL, SHA256: sum, Size: int64(len(tarBytes))}
	})
	svc := &fakeService{}
	health := &fakeHealth{responses: []HealthSnapshot{
		{Status: "ok", Version: "0.1.0", StateLoaded: true, DockerReachable: true},
		{Status: "ok", Version: "0.2.0", StateLoaded: true, DockerReachable: false},
	}}
	engine := NewEngine(cfg, EngineDeps{
		Fetcher: fakeFetcher{files: map[string][]byte{
			cfg.ManifestURL: raw, cfg.ManifestURL + ".sig": []byte(sig), artifactURL: tarBytes,
		}},
		Service: svc,
		Health:  health,
		Smoke:   fakeSmoke{version: "0.2.0"},
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	status, err := engine.Apply(context.Background(), "0.2.0", nil)
	if err == nil {
		t.Fatal("expected rollback error, got nil")
	}
	if status.CurrentVersion != "0.1.0" || status.LastResult == nil || status.LastResult.State != StageRolledBack {
		t.Fatalf("expected rollback to 0.1.0, got %+v", status)
	}
	if svc.restarts != 2 {
		t.Fatalf("expected 2 restarts (apply + rollback), got %d", svc.restarts)
	}
}

func TestEngineRejectsWhenAppOperationsActive(t *testing.T) {
	pub, priv := testKeyPair(t)
	cfg := setupTestEngineRoot(t)
	cfg.TrustedKeys = []ed25519.PublicKey{pub}
	raw, sig := signedTestManifest(t, priv, nil)
	engine := NewEngine(cfg, EngineDeps{
		Fetcher: fakeFetcher{files: map[string][]byte{cfg.ManifestURL: raw, cfg.ManifestURL + ".sig": []byte(sig)}},
		Service: &fakeService{},
		Health:  &fakeHealth{responses: []HealthSnapshot{{Status: "ok", Version: "0.1.0", StateLoaded: true, ActiveOperations: 1}}},
		Smoke:   fakeSmoke{version: "0.2.0"},
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	_, err := engine.Apply(context.Background(), "0.2.0", nil)
	if !errors.Is(err, ErrActiveAppOperations) {
		t.Fatalf("expected ErrActiveAppOperations, got %v", err)
	}
}

func TestEngineManualRollback(t *testing.T) {
	cfg := setupTestEngineRoot(t)
	newDir := filepath.Join(cfg.BaseDir, "releases", "0.2.0")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapSymlinkAtomic(filepath.Join(cfg.BaseDir, "previous"), filepath.Join("releases", "0.1.0")); err != nil {
		t.Fatal(err)
	}
	if err := swapSymlinkAtomic(filepath.Join(cfg.BaseDir, "current"), filepath.Join("releases", "0.2.0")); err != nil {
		t.Fatal(err)
	}
	svc := &fakeService{}
	engine := NewEngine(cfg, EngineDeps{
		Service: svc,
		Health: &fakeHealth{responses: []HealthSnapshot{
			{Status: "ok", Version: "0.2.0", StateLoaded: true, DockerReachable: true},
			{Status: "ok", Version: "0.1.0", StateLoaded: true, DockerReachable: true},
			{Status: "ok", Version: "0.1.0", StateLoaded: true, DockerReachable: true},
		}},
		Now: func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	status, err := engine.Rollback(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if status.CurrentVersion != "0.1.0" || status.PreviousVersion != "0.2.0" {
		t.Fatalf("unexpected rollback versions: %+v", status)
	}
}

type ctxCapturingService struct {
	restarts int
	lastErr  error
	failAt   int
}

func (s *ctxCapturingService) Restart(ctx context.Context) error {
	s.restarts++
	s.lastErr = ctx.Err()
	if s.failAt > 0 && s.restarts == s.failAt {
		return errors.New("restart failed")
	}
	return nil
}

func TestEngineRollbackAfterFailureUsesFreshContext(t *testing.T) {
	cfg := setupTestEngineRoot(t)
	svc := &ctxCapturingService{}
	engine := NewEngine(cfg, EngineDeps{
		Service: svc,
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	status, err := engine.rollbackAfterFailure(canceledCtx, activateOptions{
		oldVersion: "0.1.0",
		newVersion: "0.2.0",
	}, errors.New("health check canceled"), nil)
	if err == nil {
		t.Fatal("expected rollback error")
	}
	if svc.restarts != 1 || svc.lastErr != nil {
		t.Fatalf("rollback restart should use fresh non-canceled context: restarts=%d ctxErr=%v", svc.restarts, svc.lastErr)
	}
	if status.CurrentVersion != "0.1.0" {
		t.Fatalf("expected rollback to restore 0.1.0, got %+v", status)
	}
}

func TestEngineManualRollbackRestoresSymlinksOnRestartFailure(t *testing.T) {
	cfg := setupTestEngineRoot(t)
	newDir := filepath.Join(cfg.BaseDir, "releases", "0.2.0")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapSymlinkAtomic(filepath.Join(cfg.BaseDir, "previous"), filepath.Join("releases", "0.1.0")); err != nil {
		t.Fatal(err)
	}
	if err := swapSymlinkAtomic(filepath.Join(cfg.BaseDir, "current"), filepath.Join("releases", "0.2.0")); err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(cfg, EngineDeps{
		Service: &ctxCapturingService{failAt: 1},
		Health:  &fakeHealth{responses: []HealthSnapshot{{Status: "ok", Version: "0.2.0", StateLoaded: true}}},
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	status, err := engine.Rollback(context.Background(), nil)
	if err == nil {
		t.Fatal("expected rollback restart failure")
	}
	if status.CurrentVersion != "0.2.0" || status.PreviousVersion != "0.1.0" {
		t.Fatalf("expected symlinks restored after failed rollback, got %+v", status)
	}
}

func TestEngineAcquireLockClearsStalePending(t *testing.T) {
	cfg := setupTestEngineRoot(t)
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pendingPath := filepath.Join(cfg.StateDir, "pending.json")
	if err := os.WriteFile(pendingPath, []byte(`{"old_version":"0.1.0","new_version":"0.2.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(cfg, EngineDeps{})
	unlock, err := engine.acquireLock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := os.Stat(pendingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale pending.json removed, stat err = %v", err)
	}
}
