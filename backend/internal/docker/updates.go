package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"homestead/internal/system"
)

const (
	// DefaultContainerUpdateCheckInterval is how often background registry digest checks run.
	DefaultContainerUpdateCheckInterval = 24 * time.Hour
	maxBearerTokenBodyBytes             = 64 << 10
	maxRegistryRedirects                = 5

	updateStatusUnknown     = "unknown"
	updateStatusUpToDate    = "up_to_date"
	updateStatusAvailable   = "available"
	updateStatusUnavailable = "unavailable"

	updateScopeNone    = "none"
	updateScopeService = "service"

	manifestAcceptHeader = "application/vnd.oci.image.index.v1+json, " +
		"application/vnd.docker.distribution.manifest.list.v2+json, " +
		"application/vnd.oci.image.manifest.v1+json, " +
		"application/vnd.docker.distribution.manifest.v2+json"
)

var (
	// ErrUpdateNotAllowed indicates a container cannot be updated via single-container image refresh.
	ErrUpdateNotAllowed = errors.New("container update is not allowed")
	// ErrUpdateInProgress indicates an update is already running for that Compose project.
	ErrUpdateInProgress = errors.New("update already in progress for this Compose project")

	serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	imageCoordPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:-]{0,255}$`)
)

// imageRef is a parsed container image reference used for registry v2 HEAD manifest checks.
type imageRef struct {
	raw        string
	registry   string
	repository string
	reference  string
	isPinned   bool
	isLocal    bool
}

// cachedUpdateResult stores the most recent registry digest check result for one container.
type cachedUpdateResult struct {
	status    string
	checkedAt time.Time
	message   string
	updating  bool
}

// registryDigestFetcher resolves the remote manifest digest for a parsed image reference.
type registryDigestFetcher interface {
	FetchDigest(ctx context.Context, ref imageRef) (string, error)
}

// registryClient performs lightweight registry v2 HTTP HEAD manifest checks (zero layer downloads).
type registryClient struct {
	httpClient *http.Client
}

// newRegistryClient returns a timeout-bounded, SSRF-protected registry client.
func newRegistryClient() *registryClient {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid registry address: %w", err)
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ipAddr := range ips {
				if isDisallowedRegistryIP(ipAddr.IP) {
					return nil, fmt.Errorf("registry host %q resolves to disallowed IP %s", host, ipAddr.IP)
				}
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("registry host %q resolved to no addresses", host)
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSHandshakeTimeout: 5 * time.Second,
	}
	return &registryClient{
		httpClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRegistryRedirects {
					return errors.New("too many registry redirects")
				}
				if req.URL.Scheme != "https" {
					return errors.New("registry redirect downgraded from HTTPS")
				}
				return nil
			},
		},
	}
}

// isDisallowedRegistryIP rejects loopback, RFC1918/ULA, link-local, multicast, and unspecified IPs.
func isDisallowedRegistryIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// isValidImageCoord ensures registry/repository/reference values cannot inject URL paths, queries, or traversals.
func isValidImageCoord(value string) bool {
	if value == "" || !imageCoordPattern.MatchString(value) {
		return false
	}
	if strings.Contains(value, "..") || strings.ContainsAny(value, "?#\\ \t\r\n") {
		return false
	}
	return true
}

// parseImageRef parses Docker image strings into registry v2 coordinates.
func parseImageRef(raw string) imageRef {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "sha256:") {
		return imageRef{raw: trimmed, isLocal: true}
	}
	if at := strings.Index(trimmed, "@"); at >= 0 {
		return imageRef{raw: trimmed, isPinned: true}
	}
	if containerIDPattern.MatchString(trimmed) {
		return imageRef{raw: trimmed, isPinned: true}
	}
	name := trimmed
	tag := "latest"
	lastSlash := strings.LastIndex(trimmed, "/")
	lastColon := strings.LastIndex(trimmed, ":")
	if lastColon > lastSlash {
		name = trimmed[:lastColon]
		tag = trimmed[lastColon+1:]
	}
	var registry, repo string
	if slash := strings.Index(name, "/"); slash < 0 {
		registry = "registry-1.docker.io"
		repo = "library/" + name
	} else {
		first := name[:slash]
		rest := name[slash+1:]
		if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
			registry = first
			repo = rest
		} else {
			registry = "registry-1.docker.io"
			repo = name
		}
	}
	if registry == "docker.io" || registry == "index.docker.io" {
		registry = "registry-1.docker.io"
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
	}
	return imageRef{
		raw:        trimmed,
		registry:   registry,
		repository: repo,
		reference:  tag,
	}
}

// FetchDigest performs a registry v2 HEAD manifest check, handling anonymous Bearer token auth.
func (client *registryClient) FetchDigest(ctx context.Context, ref imageRef) (string, error) {
	if !isValidImageCoord(ref.registry) || !isValidImageCoord(ref.repository) || !isValidImageCoord(ref.reference) {
		return "", fmt.Errorf("invalid image reference %q", ref.raw)
	}
	if strings.EqualFold(ref.registry, "localhost") {
		return "", fmt.Errorf("disallowed registry host %q", ref.registry)
	}
	manifestURL := fmt.Sprintf("https://%s/v2/%s/manifests/%s", ref.registry, ref.repository, ref.reference)
	resp, err := client.doHead(ctx, manifestURL, "")
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		token, tokenErr := client.fetchBearerToken(ctx, resp.Header.Get("Www-Authenticate"))
		if tokenErr != nil {
			return "", fmt.Errorf("registry authentication required: %w", tokenErr)
		}
		resp, err = client.doHead(ctx, manifestURL, token)
		if err != nil {
			return "", err
		}
		_ = resp.Body.Close()
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry returned HTTP %d for %s", resp.StatusCode, ref.raw)
	}
	digest := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest"))
	if digest == "" {
		return "", fmt.Errorf("registry omitted Docker-Content-Digest for %s", ref.raw)
	}
	return digest, nil
}

// doHead sends a registry v2 HEAD manifest request with an optional Bearer token.
func (client *registryClient) doHead(ctx context.Context, manifestURL, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", manifestAcceptHeader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return client.httpClient.Do(req)
}

// fetchBearerToken exchanges a WWW-Authenticate Bearer challenge for a pull token.
func (client *registryClient) fetchBearerToken(ctx context.Context, challenge string) (string, error) {
	params := parseBearerChallenge(challenge)
	realm := params["realm"]
	if realm == "" {
		return "", errors.New("missing realm")
	}
	parsed, err := url.Parse(realm)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", errors.New("invalid token realm")
	}
	query := parsed.Query()
	if service := params["service"]; service != "" {
		query.Set("service", service)
	}
	if scope := params["scope"]; scope != "" {
		query.Set("scope", scope)
	}
	parsed.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBearerTokenBodyBytes)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.Token != "" {
		return payload.Token, nil
	}
	if payload.AccessToken != "" {
		return payload.AccessToken, nil
	}
	return "", errors.New("token endpoint returned empty token")
}

// parseBearerChallenge extracts realm/service/scope pairs from a WWW-Authenticate header.
func parseBearerChallenge(header string) map[string]string {
	result := make(map[string]string)
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(header)), "bearer ") {
		return result
	}
	rest := strings.TrimSpace(header[len("Bearer "):])
	for _, part := range strings.Split(rest, ",") {
		key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		result[strings.ToLower(strings.TrimSpace(key))] = strings.Trim(strings.TrimSpace(val), `"`)
	}
	return result
}

// updateEligibility determines whether a container supports image refresh and why not otherwise.
func updateEligibility(
	projectName string,
	appName string,
	image string,
	hasCompose bool,
	state system.State,
) (bool, string, string) {
	if projectName == "homestead" || isCoreComposeProject(projectName) {
		return false, "Homestead infrastructure containers cannot be updated here", updateScopeNone
	}
	if app, exists := state.Apps[appName]; exists && strings.HasPrefix(projectName, "homestead-") && app.Source == "marketplace" {
		return false, "Managed by Marketplace — use app upgrades or detach to customize", updateScopeNone
	}
	ref := parseImageRef(image)
	if ref.isPinned {
		return false, "Image is pinned by SHA-256 digest", updateScopeNone
	}
	if ref.isLocal {
		return false, "Local image has no remote registry tag", updateScopeNone
	}
	if projectName == "" || !hasCompose {
		return false, "No accessible Compose file found — recreate manually to update", updateScopeNone
	}
	return true, "", updateScopeService
}

// SetUpdateCheckInterval updates the background container digest check interval.
// A duration of 0 disables automatic checks while keeping manual checks available.
func (manager *Manager) SetUpdateCheckInterval(interval time.Duration) {
	manager.schedulerMu.Lock()
	manager.schedulerInterval = interval
	ch := manager.ensureSchedulerChanLocked()
	manager.schedulerMu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// UpdateCheckSchedule returns the last completed and next scheduled container check timestamps.
func (manager *Manager) UpdateCheckSchedule() (*time.Time, *time.Time) {
	manager.schedulerMu.Lock()
	defer manager.schedulerMu.Unlock()
	var lastCopy, nextCopy *time.Time
	if manager.lastCheckAllAt != nil {
		copied := *manager.lastCheckAllAt
		lastCopy = &copied
	}
	if manager.nextCheckAllAt != nil {
		copied := *manager.nextCheckAllAt
		nextCopy = &copied
	}
	return lastCopy, nextCopy
}

// ensureSchedulerChanLocked lazily initializes the reload signal channel. Callers must hold schedulerMu.
func (manager *Manager) ensureSchedulerChanLocked() chan struct{} {
	if manager.schedulerCh == nil {
		manager.schedulerCh = make(chan struct{}, 1)
	}
	return manager.schedulerCh
}

// RunUpdateScheduler periodically checks all discovered containers for newer registry digests.
// Passing interval <= 0 starts paused until SetUpdateCheckInterval supplies a positive duration.
func (manager *Manager) RunUpdateScheduler(ctx context.Context, interval time.Duration) {
	manager.schedulerMu.Lock()
	manager.schedulerInterval = interval
	reloadCh := manager.ensureSchedulerChanLocked()
	manager.schedulerMu.Unlock()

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
			manager.schedulerMu.Lock()
			manager.nextCheckAllAt = nil
			manager.schedulerMu.Unlock()
			return
		}
		next := time.Now().UTC().Add(dur)
		manager.schedulerMu.Lock()
		manager.nextCheckAllAt = &next
		manager.schedulerMu.Unlock()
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
		manager.schedulerMu.Lock()
		manager.nextCheckAllAt = nil
		manager.schedulerMu.Unlock()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-reloadCh:
			manager.schedulerMu.Lock()
			nextInterval := manager.schedulerInterval
			manager.schedulerMu.Unlock()
			armTimer(nextInterval)
		case <-timerCh:
			if _, err := manager.CheckAllUpdates(ctx); err != nil {
				slog.Warn("scheduled container update check failed", "error", err)
			}
			now := time.Now().UTC()
			manager.schedulerMu.Lock()
			manager.lastCheckAllAt = &now
			nextInterval := manager.schedulerInterval
			manager.schedulerMu.Unlock()
			armTimer(nextInterval)
		}
	}
}

// CheckAllUpdates checks remote registry digests for all updatable discovered containers.
func (manager *Manager) CheckAllUpdates(ctx context.Context) ([]Container, error) {
	containers, err := manager.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, container := range containers {
		if ctx.Err() != nil {
			break
		}
		if !container.CanUpdate {
			continue
		}
		manager.checkContainerDigest(ctx, container.ID, container.Image)
	}
	return manager.List(ctx)
}

// CheckAppUpdates checks remote registry digests for containers belonging to one managed app.
func (manager *Manager) CheckAppUpdates(ctx context.Context, appName string) ([]Container, error) {
	if !system.IsValidDNSLabel(appName) {
		return nil, ErrContainerNotFound
	}
	projectName := "homestead-" + appName
	containers, err := manager.List(ctx)
	if err != nil {
		return nil, err
	}
	matched := make([]Container, 0)
	for _, container := range containers {
		if container.ProjectName != projectName {
			continue
		}
		if container.CanUpdate {
			manager.checkContainerDigest(ctx, container.ID, container.Image)
		}
		matched = append(matched, container)
	}
	if len(matched) == 0 {
		return nil, ErrContainerNotFound
	}
	return manager.List(ctx)
}

// checkContainerDigest compares a container's local RepoDigests against the remote registry HEAD digest.
func (manager *Manager) checkContainerDigest(ctx context.Context, containerID, image string) {
	now := time.Now().UTC()
	ref := parseImageRef(image)
	if ref.isPinned {
		manager.setCachedUpdate(containerID, cachedUpdateResult{
			status: updateStatusUnavailable, checkedAt: now, message: "Image is pinned by SHA-256 digest",
		})
		return
	}
	if ref.isLocal {
		manager.setCachedUpdate(containerID, cachedUpdateResult{
			status: updateStatusUnavailable, checkedAt: now, message: "Local image has no remote registry tag",
		})
		return
	}
	localDigests, err := manager.localRepoDigests(ctx, containerID)
	if err != nil {
		manager.setCachedUpdate(containerID, cachedUpdateResult{
			status: updateStatusUnavailable, checkedAt: now, message: "Could not inspect local image digest",
		})
		return
	}
	if len(localDigests) == 0 {
		manager.setCachedUpdate(containerID, cachedUpdateResult{
			status: updateStatusUnavailable, checkedAt: now, message: "Local image has no registry digest",
		})
		return
	}
	fetcher := manager.registry
	if fetcher == nil {
		fetcher = newRegistryClient()
	}
	remoteDigest, err := fetcher.FetchDigest(ctx, ref)
	if err != nil {
		manager.setCachedUpdate(containerID, cachedUpdateResult{
			status: updateStatusUnavailable, checkedAt: now, message: err.Error(),
		})
		return
	}
	for _, local := range localDigests {
		if strings.HasSuffix(local, "@"+remoteDigest) || local == remoteDigest {
			manager.setCachedUpdate(containerID, cachedUpdateResult{
				status: updateStatusUpToDate, checkedAt: now,
			})
			return
		}
	}
	manager.setCachedUpdate(containerID, cachedUpdateResult{
		status: updateStatusAvailable, checkedAt: now,
	})
}

// localRepoDigests returns RepoDigests for the image backing a container ID.
func (manager *Manager) localRepoDigests(ctx context.Context, containerID string) ([]string, error) {
	imgIDRaw, err := manager.run(ctx, commandRequest{
		timeout:   10 * time.Second,
		arguments: []string{"inspect", "--format={{.Image}}", containerID},
	})
	if err != nil {
		return nil, err
	}
	imgID := strings.TrimSpace(string(imgIDRaw))
	if imgID == "" {
		return nil, errors.New("container has empty image ID")
	}
	digestsRaw, err := manager.run(ctx, commandRequest{
		timeout:   10 * time.Second,
		arguments: []string{"image", "inspect", "--format={{json .RepoDigests}}", imgID},
	})
	if err != nil {
		return nil, err
	}
	var digests []string
	if err := json.Unmarshal(bytesOrEmpty(digestsRaw), &digests); err != nil {
		return nil, err
	}
	return digests, nil
}

// bytesOrEmpty substitutes "[]" when Docker emits empty output.
func bytesOrEmpty(raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("[]")
	}
	return []byte(trimmed)
}

// setCachedUpdate records a digest check result for a container ID safely.
func (manager *Manager) setCachedUpdate(containerID string, result cachedUpdateResult) {
	manager.updateMu.Lock()
	defer manager.updateMu.Unlock()
	if manager.updateCache == nil {
		manager.updateCache = make(map[string]cachedUpdateResult)
	}
	manager.updateCache[containerID] = result
}

// cachedUpdate returns the most recent digest check result for a container ID.
func (manager *Manager) cachedUpdate(containerID string) cachedUpdateResult {
	manager.updateMu.RLock()
	defer manager.updateMu.RUnlock()
	if manager.updateCache == nil {
		return cachedUpdateResult{status: updateStatusUnknown}
	}
	res, ok := manager.updateCache[containerID]
	if !ok {
		return cachedUpdateResult{status: updateStatusUnknown}
	}
	return res
}

// setContainerUpdating marks a container ID as actively updating so UI badges reflect it across polls.
func (manager *Manager) setContainerUpdating(containerID string, updating bool) {
	manager.updateMu.Lock()
	defer manager.updateMu.Unlock()
	if manager.updateCache == nil {
		manager.updateCache = make(map[string]cachedUpdateResult)
	}
	entry := manager.updateCache[containerID]
	if entry.status == "" {
		entry.status = updateStatusUnknown
	}
	entry.updating = updating
	manager.updateCache[containerID] = entry
}

// isContainerUpdating reports whether a container currently has an active image update running.
func (manager *Manager) isContainerUpdating(containerID string) bool {
	manager.updateMu.RLock()
	defer manager.updateMu.RUnlock()
	return manager.updateCache[containerID].updating
}

// InvalidateAndRefreshProject clears cached update statuses for a Compose project and re-checks them.
func (manager *Manager) InvalidateAndRefreshProject(projectName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ids, err := manager.projectContainerIDs(ctx, projectName)
	if err != nil {
		slog.Warn("could not list project containers to refresh update cache", "project", projectName, "error", err)
		return
	}
	manager.updateMu.Lock()
	for _, id := range ids {
		delete(manager.updateCache, id)
	}
	manager.updateMu.Unlock()
	if strings.HasPrefix(projectName, "homestead-") {
		appName := strings.TrimPrefix(projectName, "homestead-")
		if _, err := manager.CheckAppUpdates(ctx, appName); err != nil {
			slog.Warn("could not refresh app update cache after stack update", "app", appName, "error", err)
		}
	}
}

// projectLock returns the shared per-project mutex serializing Compose operations.
func (manager *Manager) projectLock(projectName string) *sync.Mutex {
	manager.projectLocksMu.Lock()
	registry := manager.projectLocks
	if registry == nil {
		registry = system.NewProjectLocks()
		manager.projectLocks = registry
	}
	manager.projectLocksMu.Unlock()
	return registry.Lock(projectName)
}

// UpdateContainer asynchronously pulls and recreates a single Compose service using --no-deps.
func (manager *Manager) UpdateContainer(ctx context.Context, id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrInvalidContainerID
	}
	labels, err := manager.inspectLabels(ctx, id)
	if err != nil {
		return err
	}
	projectName := labels["com.docker.compose.project"]
	serviceName := labels["com.docker.compose.service"]
	imageRaw, err := manager.run(ctx, commandRequest{
		timeout:   10 * time.Second,
		arguments: []string{"inspect", "--format={{.Config.Image}}", id},
	})
	if err != nil {
		return dockerCommandError("inspect Docker container image", err)
	}
	image := strings.TrimSpace(string(imageRaw))
	state := manager.state.Snapshot()
	appName, _ := manager.managedAppName(projectName, labels, state)
	files, workingDir, sourceErr := importSource(labels)
	canUpdate, reason, scope := updateEligibility(projectName, appName, image, sourceErr == nil, state)
	canUpdate, reason, _ = applyCoreUpdateProtection(canUpdate, reason, scope, labels, state.Settings.SafeMode)
	if !canUpdate {
		return fmt.Errorf("%w: %s", ErrUpdateNotAllowed, reason)
	}
	if !projectNamePattern.MatchString(projectName) {
		return fmt.Errorf("%w: container has invalid com.docker.compose.project label", ErrUpdateNotAllowed)
	}
	if !serviceNamePattern.MatchString(serviceName) {
		return fmt.Errorf("%w: container has invalid or missing com.docker.compose.service label", ErrUpdateNotAllowed)
	}
	lock := manager.projectLock(projectName)
	if !lock.TryLock() {
		return ErrUpdateInProgress
	}
	manager.setContainerUpdating(id, true)
	go func() {
		defer lock.Unlock()
		defer manager.setContainerUpdating(id, false)
		runCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		baseArgs := []string{"compose", "--project-name", projectName, "--project-directory", workingDir}
		for _, f := range files {
			baseArgs = append(baseArgs, "-f", filepath.Clean(f))
		}
		pullArgs := append(append([]string(nil), baseArgs...), "pull", serviceName)
		if _, pullErr := manager.run(runCtx, commandRequest{
			timeout: 5 * time.Minute, directory: workingDir, arguments: pullArgs,
		}); pullErr != nil {
			slog.Error("container image pull failed", "project", projectName, "service", serviceName, "error", pullErr)
			return
		}
		upArgs := append(append([]string(nil), baseArgs...), "up", "-d", "--no-deps", serviceName)
		if _, upErr := manager.run(runCtx, commandRequest{
			timeout: 5 * time.Minute, directory: workingDir, arguments: upArgs,
		}); upErr != nil {
			slog.Error("container recreate failed", "project", projectName, "service", serviceName, "error", upErr)
			return
		}
		// Refresh cached digest for any recreated container matching this project & service.
		checkCtx, checkCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer checkCancel()
		if ids, listErr := manager.projectContainerIDs(checkCtx, projectName); listErr == nil {
			for _, candidateID := range ids {
				if cLabels, err := manager.inspectLabels(checkCtx, candidateID); err == nil &&
					cLabels["com.docker.compose.service"] == serviceName {
					manager.checkContainerDigest(checkCtx, candidateID, image)
				}
			}
		}
	}()
	return nil
}
