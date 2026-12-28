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
