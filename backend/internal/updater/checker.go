package updater

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"time"
)

// HTTPFetcher downloads bytes from an HTTPS URL with a size limit.
type HTTPFetcher interface {
	Fetch(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error)
}

// DefaultFetcher fetches release metadata over HTTPS while validating redirect hosts.
type DefaultFetcher struct {
	Client *http.Client
}

// NewDefaultFetcher returns an HTTPS client enforcing the release host allowlist.
func NewDefaultFetcher() *DefaultFetcher {
	return &DefaultFetcher{
		Client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("too many redirects")
				}
				return ValidateDownloadURL(req.URL.String())
			},
		},
	}
}

// Fetch downloads up to maxBytes from an allowlisted HTTPS URL.
func (fetcher *DefaultFetcher) Fetch(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	if err := ValidateDownloadURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := fetcher.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d fetching %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds %d bytes", rawURL, maxBytes)
	}
	return data, nil
}

// CheckerOptions configures the periodic release manifest checker.
type CheckerOptions struct {
	CurrentVersion string
	Channel        string
	ManifestURL    string
	Interval       time.Duration
	TrustedKeys    []ed25519.PublicKey
	Fetcher        HTTPFetcher
	Platform       string
	Now            func() time.Time
}

// Checker periodically fetches and caches verified update metadata.
type Checker struct {
	opts        CheckerOptions
	mutex       sync.RWMutex
	generation  uint64
	intervalCh  chan struct{}
	nextCheckAt *time.Time
	cached      cachedCheck
}

type cachedCheck struct {
	available     *AvailableUpdate
	lastCheckedAt *time.Time
	checkError    string
}

// NewChecker constructs a release checker with safe defaults.
func NewChecker(opts CheckerOptions) *Checker {
	if opts.Fetcher == nil {
		opts.Fetcher = NewDefaultFetcher()
	}
	if opts.Platform == "" {
		opts.Platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Checker{
		opts:       opts,
		intervalCh: make(chan struct{}, 1),
	}
}

// SetInterval updates the background polling cadence immediately without restarting the loop.
func (checker *Checker) SetInterval(interval time.Duration) {
	checker.mutex.Lock()
	checker.opts.Interval = interval
	ch := checker.ensureIntervalChanLocked()
	checker.mutex.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// NextCheckAt returns the next scheduled check timestamp, if active.
func (checker *Checker) NextCheckAt() *time.Time {
	checker.mutex.RLock()
	defer checker.mutex.RUnlock()
	if checker.nextCheckAt == nil {
		return nil
	}
	copied := *checker.nextCheckAt
	return &copied
}

// ensureIntervalChanLocked lazily initializes the reload signal channel. Callers must hold mutex.
func (checker *Checker) ensureIntervalChanLocked() chan struct{} {
	if checker.intervalCh == nil {
		checker.intervalCh = make(chan struct{}, 1)
	}
	return checker.intervalCh
}

// Run polls immediately and then on the configured interval until ctx is canceled.
// Interval changes delivered via SetInterval reset the active timer immediately.
func (checker *Checker) Run(ctx context.Context) {
	checker.mutex.Lock()
	manifestURL := checker.opts.ManifestURL
	interval := checker.opts.Interval
	intervalCh := checker.ensureIntervalChanLocked()
	checker.mutex.Unlock()
	if manifestURL == "" {
		return
	}
	if _, err := checker.CheckNow(ctx); err != nil {
		slog.Warn("initial update check failed", "error", err)
	}

	var timer *time.Timer
	var timerCh <-chan time.Time
	armTimer := func(dur time.Duration) {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		if dur <= 0 {
			timerCh = nil
			checker.setNextCheckAt(nil)
			return
		}
		next := checker.opts.Now().Add(dur)
		checker.setNextCheckAt(&next)
		if timer == nil {
			timer = time.NewTimer(dur)
		} else {
			timer.Reset(dur)
		}
		timerCh = timer.C
	}
	armTimer(interval)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
		checker.setNextCheckAt(nil)
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-intervalCh:
			checker.mutex.RLock()
			nextInterval := checker.opts.Interval
			checker.mutex.RUnlock()
			armTimer(nextInterval)
		case <-timerCh:
			if _, err := checker.CheckNow(ctx); err != nil {
				slog.Warn("scheduled update check failed", "error", err)
			}
			checker.mutex.RLock()
			nextInterval := checker.opts.Interval
			checker.mutex.RUnlock()
			armTimer(nextInterval)
		}
	}
}

// setNextCheckAt stores the next scheduled check timestamp safely under lock.
func (checker *Checker) setNextCheckAt(next *time.Time) {
	checker.mutex.Lock()
	defer checker.mutex.Unlock()
	if next == nil {
		checker.nextCheckAt = nil
		return
	}
	copied := *next
	checker.nextCheckAt = &copied
}

// CheckNow fetches, verifies, and caches whether a newer compatible release exists.
func (checker *Checker) CheckNow(ctx context.Context) (*AvailableUpdate, error) {
	now := checker.opts.Now()
	channel, manifestURL, currentVersion, platform, keys, generation := checker.snapshotConfigWithGen()
	if len(keys) == 0 {
		loaded, err := TrustedPublicKeys()
		if err != nil {
			checker.storeResult(generation, nil, now, err.Error())
			return nil, err
		}
		keys = loaded
	}
	rawManifest, err := checker.opts.Fetcher.Fetch(ctx, manifestURL, MaxManifestBytes)
	if err != nil {
		checker.storeResult(generation, nil, now, err.Error())
		return nil, err
	}
	rawSig, err := checker.opts.Fetcher.Fetch(ctx, manifestURL+".sig", 4096)
	if err != nil {
		checker.storeResult(generation, nil, now, err.Error())
		return nil, err
	}
	manifest, err := ParseAndVerifyManifest(VerifyOptions{
		RawManifest: rawManifest,
		Signature:   string(rawSig),
		TrustedKeys: keys,
		Channel:     channel,
		Now:         now,
	})
	if err != nil {
		checker.storeResult(generation, nil, now, err.Error())
		return nil, err
	}
	available, err := selectAvailableUpdate(manifest, currentVersion, platform)
	if err != nil {
		checker.storeResult(generation, nil, now, err.Error())
		return nil, err
	}
	checker.storeResult(generation, available, now, "")
	return available, nil
}

// SetChannel switches the active release channel and clears stale cached results.
func (checker *Checker) SetChannel(channel string, manifestURL string) {
	checker.mutex.Lock()
	defer checker.mutex.Unlock()
	if checker.opts.Channel == channel && checker.opts.ManifestURL == manifestURL {
		return
	}
	checker.opts.Channel = channel
	checker.opts.ManifestURL = manifestURL
	checker.generation++
	checker.cached = cachedCheck{}
}

// snapshotConfig reads mutable checker configuration under lock.
func (checker *Checker) snapshotConfig() (string, string, string, string, []ed25519.PublicKey) {
	channel, manifestURL, currentVersion, platform, keys, _ := checker.snapshotConfigWithGen()
	return channel, manifestURL, currentVersion, platform, keys
}

// snapshotConfigWithGen reads mutable checker configuration and cache generation under lock.
func (checker *Checker) snapshotConfigWithGen() (string, string, string, string, []ed25519.PublicKey, uint64) {
	checker.mutex.RLock()
	defer checker.mutex.RUnlock()
	return checker.opts.Channel, checker.opts.ManifestURL, checker.opts.CurrentVersion, checker.opts.Platform, checker.opts.TrustedKeys, checker.generation
}

// CachedStatus returns the latest cached update check results.
func (checker *Checker) CachedStatus() (*AvailableUpdate, *time.Time, string) {
	checker.mutex.RLock()
	defer checker.mutex.RUnlock()
	var updateCopy *AvailableUpdate
	if checker.cached.available != nil {
		copied := *checker.cached.available
		updateCopy = &copied
	}
	var timeCopy *time.Time
	if checker.cached.lastCheckedAt != nil {
		copied := *checker.cached.lastCheckedAt
		timeCopy = &copied
	}
	return updateCopy, timeCopy, checker.cached.checkError
}

// storeResult updates the cached check state safely under lock unless generation changed mid-flight.
func (checker *Checker) storeResult(generation uint64, available *AvailableUpdate, checkedAt time.Time, errMsg string) {
	checker.mutex.Lock()
	defer checker.mutex.Unlock()
	if checker.generation != generation {
		return
	}
	checker.cached = cachedCheck{
		available:     available,
		lastCheckedAt: &checkedAt,
		checkError:    errMsg,
	}
}

// selectAvailableUpdate compares manifest version against the running version.
func selectAvailableUpdate(manifest Manifest, currentVersion string, platform string) (*AvailableUpdate, error) {
	artifact, ok := manifest.Artifacts[platform]
	if !ok {
		return nil, fmt.Errorf("manifest has no artifact for %s", platform)
	}
	isNewer := currentVersion == "" || currentVersion == "dev"
	if !isNewer {
		cmp, err := CompareVersions(manifest.Version, currentVersion)
		if err != nil {
			return nil, fmt.Errorf("compare versions: %w", err)
		}
		isNewer = cmp > 0
	}
	if !isNewer {
		return nil, nil
	}
	return &AvailableUpdate{
		Version:      manifest.Version,
		ReleaseNotes: manifest.ReleaseNotes,
		ReleasedAt:   manifest.ReleasedAt,
		DownloadSize: artifact.Size,
		Channel:      manifest.Channel,
	}, nil
}
