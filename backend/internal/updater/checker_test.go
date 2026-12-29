package updater

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"
)

type fakeFetcher struct {
	files map[string][]byte
}

func (f fakeFetcher) Fetch(_ context.Context, rawURL string, _ int64) ([]byte, error) {
	data, ok := f.files[rawURL]
	if !ok {
		return nil, fmt.Errorf("missing %s", rawURL)
	}
	return data, nil
}

func TestCheckerDetectsNewerRelease(t *testing.T) {
	pub, priv := testKeyPair(t)
	raw, sig := signedTestManifest(t, priv, nil)
	manifestURL := "https://github.com/apachano/homestead/releases/latest/download/manager-release.json"
	checker := NewChecker(CheckerOptions{
		CurrentVersion: "0.1.0",
		Channel:        "stable",
		ManifestURL:    manifestURL,
		Interval:       time.Hour,
		TrustedKeys:    []ed25519.PublicKey{pub},
		Platform:       "linux/amd64",
		Fetcher:        fakeFetcher{files: map[string][]byte{manifestURL: raw, manifestURL + ".sig": []byte(sig)}},
		Now:            func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	update, err := checker.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if update == nil || update.Version != "0.2.0" {
		t.Fatalf("expected update 0.2.0, got %+v", update)
	}

	// Same version reports no update available.
	sameChecker := NewChecker(CheckerOptions{
		CurrentVersion: "0.2.0",
		Channel:        "stable",
		ManifestURL:    manifestURL,
		TrustedKeys:    []ed25519.PublicKey{pub},
		Platform:       "linux/amd64",
		Fetcher:        fakeFetcher{files: map[string][]byte{manifestURL: raw, manifestURL + ".sig": []byte(sig)}},
		Now:            func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})
	update, err = sameChecker.CheckNow(context.Background())
	if err != nil || update != nil {
		t.Fatalf("expected nil update for current version, got (%+v, %v)", update, err)
	}
}

func TestCheckerSetChannelClearsCachedState(t *testing.T) {
	pub, priv := testKeyPair(t)
	raw, sig := signedTestManifest(t, priv, func(m *Manifest) {
		m.Channel = "beta"
		m.Version = "0.1.0-beta.1"
	})
	stableURL := "https://github.com/apachano/homestead/releases/latest/download/manager-release.json"
	betaURL := "https://github.com/apachano/homestead/releases/download/channel-beta/manager-release-beta.json"
	checker := NewChecker(CheckerOptions{
		CurrentVersion: "0.0.0",
		Channel:        "stable",
		ManifestURL:    stableURL,
		Interval:       time.Hour,
		TrustedKeys:    []ed25519.PublicKey{pub},
		Platform:       "linux/amd64",
		Fetcher:        fakeFetcher{files: map[string][]byte{betaURL: raw, betaURL + ".sig": []byte(sig)}},
		Now:            func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	if _, err := checker.CheckNow(context.Background()); err == nil {
		t.Fatal("expected error checking missing stable manifest")
	}
	checker.SetChannel("beta", betaURL)
	if _, _, checkErr := checker.CachedStatus(); checkErr != "" {
		t.Fatalf("expected cleared error after channel switch, got %q", checkErr)
	}
	update, err := checker.CheckNow(context.Background())
	if err != nil || update == nil || update.Version != "0.1.0-beta.1" {
		t.Fatalf("expected beta update 0.1.0-beta.1, got (%+v, %v)", update, err)
	}
}

type blockingFetcher struct {
	started chan struct{}
	release chan struct{}
	files   map[string][]byte
}

func (f blockingFetcher) Fetch(_ context.Context, rawURL string, _ int64) ([]byte, error) {
	select {
	case <-f.started:
	default:
		close(f.started)
	}
	<-f.release
	data, ok := f.files[rawURL]
	if !ok {
		return nil, fmt.Errorf("missing %s", rawURL)
	}
	return data, nil
}

func TestCheckerIgnoresStaleFetchAfterChannelSwitch(t *testing.T) {
	pub, priv := testKeyPair(t)
	raw, sig := signedTestManifest(t, priv, nil)
	stableURL := "https://github.com/apachano/homestead/releases/latest/download/manager-release.json"
	betaURL := "https://github.com/apachano/homestead/releases/download/channel-beta/manager-release-beta.json"
	started := make(chan struct{})
	release := make(chan struct{})
	checker := NewChecker(CheckerOptions{
		CurrentVersion: "0.1.0",
		Channel:        "stable",
		ManifestURL:    stableURL,
		Interval:       time.Hour,
		TrustedKeys:    []ed25519.PublicKey{pub},
		Platform:       "linux/amd64",
		Fetcher: blockingFetcher{
			started: started,
			release: release,
			files:   map[string][]byte{stableURL: raw, stableURL + ".sig": []byte(sig)},
		},
		Now: func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = checker.CheckNow(context.Background())
	}()
	<-started
	checker.SetChannel("beta", betaURL)
	close(release)
	<-done

	update, checkedAt, checkErr := checker.CachedStatus()
	if update != nil || checkedAt != nil || checkErr != "" {
		t.Fatalf("stale fetch polluted cache after SetChannel: update=%+v checkedAt=%v err=%q", update, checkedAt, checkErr)
	}
}

type countingFetcher struct {
	calls chan struct{}
	files map[string][]byte
}

func (f countingFetcher) Fetch(_ context.Context, rawURL string, _ int64) ([]byte, error) {
	select {
	case f.calls <- struct{}{}:
	default:
	}
	data, ok := f.files[rawURL]
	if !ok {
		return nil, fmt.Errorf("missing %s", rawURL)
	}
	return data, nil
}

func TestCheckerSetIntervalReloadsLive(t *testing.T) {
	pub, priv := testKeyPair(t)
	raw, sig := signedTestManifest(t, priv, nil)
	manifestURL := "https://github.com/apachano/homestead/releases/latest/download/manager-release.json"
	calls := make(chan struct{}, 16)
	checker := NewChecker(CheckerOptions{
		CurrentVersion: "0.1.0",
		Channel:        "stable",
		ManifestURL:    manifestURL,
		Interval:       time.Hour,
		TrustedKeys:    []ed25519.PublicKey{pub},
		Platform:       "linux/amd64",
		Fetcher:        countingFetcher{calls: calls, files: map[string][]byte{manifestURL: raw, manifestURL + ".sig": []byte(sig)}},
		Now:            func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()

	// Wait for initial check (2 fetches: manifest + sig).
	<-calls
	checker.SetInterval(20 * time.Millisecond)

	// Confirm subsequent scheduled check fires promptly without restarting Run.
	select {
	case <-calls:
	case <-time.After(time.Second):
		t.Fatal("expected live interval reload to trigger scheduled check")
	}

	checker.SetInterval(0)
	deadline := time.Now().Add(500 * time.Millisecond)
	for checker.NextCheckAt() != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if checker.NextCheckAt() != nil {
		t.Fatal("expected NextCheckAt() to be nil when interval is 0")
	}

	cancel()
	<-done
}
