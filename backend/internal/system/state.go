// Package system stores the manager's persistent configuration and app state.
package system

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// dnsLabelPattern restricts app, domain, server, and catalog identifiers to lowercase DNS labels.
var dnsLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// IsValidDNSLabel reports whether value is a safe lowercase DNS label (1-32 characters).
func IsValidDNSLabel(value string) bool {
	return dnsLabelPattern.MatchString(value)
}

var (
	// ErrNotFound indicates a missing application or state record.
	ErrNotFound = errors.New("not found")
	// ErrConflict indicates that an application operation is already in progress.
	ErrConflict = errors.New("conflict")
	// ErrInvalidInput indicates a settings or identifier validation failure.
	ErrInvalidInput = errors.New("invalid input")
	// ErrSafeModeLocked indicates an operation is blocked while Safe Mode is enabled.
	ErrSafeModeLocked = errors.New("safe mode is enabled")
)

const (
	// DefaultServerName is the default hostname label used before a user renames the server.
	DefaultServerName = "homestead"
	// DefaultManagerUpdateCheckInterval is the default polling cadence for manager updates.
	DefaultManagerUpdateCheckInterval = "6h"
	// DefaultContainerUpdateCheckInterval is the default polling cadence for container digest checks.
	DefaultContainerUpdateCheckInterval = "24h"
	// DefaultThemeDark is the default dark UI color scheme.
	DefaultThemeDark = "dark"
	// DefaultThemeLight is the light UI color scheme.
	DefaultThemeLight = "light"
	// MinUpdateCheckInterval bounds custom polling intervals to prevent aggressive registry/GitHub traffic.
	MinUpdateCheckInterval = 15 * time.Minute
	// MaxUpdateCheckInterval bounds custom polling intervals to a sensible maximum.
	MaxUpdateCheckInterval = 30 * 24 * time.Hour

	// ProxyModeCaddy runs Homestead's managed Caddy container on :80/:443 with local HTTPS.
	ProxyModeCaddy = "caddy"
	// ProxyModeBuiltin runs Homestead's simple built-in Go HTTP proxy on :80.
	ProxyModeBuiltin = "builtin"
	// ProxyModeExternal leaves :80/:443 free for a user-managed reverse proxy (e.g. Traefik/NPM).
	ProxyModeExternal = "external"

	// AuthProviderRauthy runs Homestead's managed Rauthy container for OIDC, Passkeys, and forward_auth SSO.
	AuthProviderRauthy = "rauthy"
	// AuthProviderExternal delegates forward_auth SSO to a user-managed provider (e.g. Authentik).
	AuthProviderExternal = "external"
	// AuthProviderNone disables household SSO (Manager local admin login remains active).
	AuthProviderNone = "none"

	// DefaultManagerGroup is the SSO group allowed to sign into Homestead Manager.
	DefaultManagerGroup = "homestead-managers"
)

var (
	dayDurationPattern = regexp.MustCompile(`^(\d+)d$`)
	httpTokenPattern   = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	hostnamePattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
)

// containsControlOrCaddyToken rejects ASCII/Unicode control characters, whitespace controls, and Caddy syntax.
func containsControlOrCaddyToken(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) || (unicode.IsSpace(r) && r != ' ') {
			return true
		}
		switch r {
		case '{', '}', ';', '#', '"', '\'', '`', '\\', '$':
			return true
		}
	}
	return false
}

// ValidateExternalSSOConfig checks external forward_auth fields to prevent Caddy directive
// injection and reject non-HTTP(S) portal URLs before persisting or rendering configuration.
func ValidateExternalSSOConfig(cfg *ExternalSSOConfig) error {
	if cfg == nil {
		return nil
	}
	if addr := strings.TrimSpace(cfg.ForwardAuthAddr); addr != "" {
		if containsControlOrCaddyToken(addr) || strings.ContainsAny(addr, " \t") {
			return fmt.Errorf("%w: forward_auth_addr must be a valid host:port target", ErrInvalidInput)
		}
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return fmt.Errorf("%w: forward_auth_addr must be a valid host:port target", ErrInvalidInput)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("%w: forward_auth_addr port must be between 1 and 65535", ErrInvalidInput)
		}
		if net.ParseIP(host) == nil && !hostnamePattern.MatchString(host) {
			return fmt.Errorf("%w: forward_auth_addr host is invalid", ErrInvalidInput)
		}
	}
	if uri := strings.TrimSpace(cfg.ForwardAuthURI); uri != "" {
		if containsControlOrCaddyToken(uri) || strings.ContainsAny(uri, " \t") || !strings.HasPrefix(uri, "/") {
			return fmt.Errorf("%w: forward_auth_uri must be a relative path starting with /", ErrInvalidInput)
		}
		parsed, err := url.ParseRequestURI(uri)
		if err != nil || parsed.Scheme != "" || parsed.Host != "" {
			return fmt.Errorf("%w: forward_auth_uri must be a relative path starting with /", ErrInvalidInput)
		}
	}
	for _, header := range cfg.CopyHeaders {
		h := strings.TrimSpace(header)
		if h == "" || !httpTokenPattern.MatchString(h) {
			return fmt.Errorf("%w: copy_headers entries must be valid HTTP header names", ErrInvalidInput)
		}
	}
	if group := strings.TrimSpace(cfg.ManagerGroup); group != "" {
		if containsControlOrCaddyToken(group) || len(group) > 64 {
			return fmt.Errorf("%w: manager_group contains invalid characters", ErrInvalidInput)
		}
	}
	if issuerURL := strings.TrimSpace(cfg.IssuerURL); issuerURL != "" {
		if containsControlOrCaddyToken(issuerURL) || strings.ContainsAny(issuerURL, " \t") {
			return fmt.Errorf("%w: issuer_url must be a valid http or https URL", ErrInvalidInput)
		}
		parsed, err := url.Parse(issuerURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("%w: issuer_url must use http:// or https://", ErrInvalidInput)
		}
		if parsed.Scheme == "http" && !cfg.AllowInsecure {
			return fmt.Errorf("%w: issuer_url must use https:// unless allow_insecure is enabled", ErrInvalidInput)
		}
	}
	if portalURL := strings.TrimSpace(cfg.AdminPortalURL); portalURL != "" {
		if containsControlOrCaddyToken(portalURL) || strings.ContainsAny(portalURL, " \t") {
			return fmt.Errorf("%w: admin_portal_url must be a valid http or https URL", ErrInvalidInput)
		}
		parsed, err := url.Parse(portalURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("%w: admin_portal_url must use http:// or https://", ErrInvalidInput)
		}
	}
	return nil
}

// ExternalSSOConfig holds standard OIDC (and optional legacy forward_auth) settings for a user-managed SSO provider.
type ExternalSSOConfig struct {
	IssuerURL       string   `json:"issuer_url,omitempty"`
	ClientID        string   `json:"client_id,omitempty"`
	ClientSecret    string   `json:"client_secret,omitempty"`
	HasClientSecret bool     `json:"has_client_secret,omitempty"`
	AllowInsecure   bool     `json:"allow_insecure,omitempty"`
	ForwardAuthAddr string   `json:"forward_auth_addr,omitempty"`
	ForwardAuthURI  string   `json:"forward_auth_uri,omitempty"`
	CopyHeaders     []string `json:"copy_headers,omitempty"`
	ManagerGroup    string   `json:"manager_group,omitempty"`
	AdminPortalURL  string   `json:"admin_portal_url,omitempty"`
}

// Redacted returns a copy of cfg with ClientSecret cleared and HasClientSecret derived.
func (cfg ExternalSSOConfig) Redacted() ExternalSSOConfig {
	out := cfg
	out.HasClientSecret = strings.TrimSpace(cfg.ClientSecret) != ""
	out.ClientSecret = ""
	if len(cfg.CopyHeaders) > 0 {
		out.CopyHeaders = append([]string(nil), cfg.CopyHeaders...)
	}
	return out
}

// Redacted returns a copy of CoreProxySettings safe to serialize in HTTP API responses.
func (settings CoreProxySettings) Redacted() CoreProxySettings {
	out := settings
	if settings.ExternalSSO != nil {
		redacted := settings.ExternalSSO.Redacted()
		out.ExternalSSO = &redacted
	}
	return out
}

// CoreProxySettings records ownership, generic target metadata, provider modes, and drift state.
type CoreProxySettings struct {
	Enabled            bool               `json:"enabled"`
	SSOEnabled         bool               `json:"sso_enabled,omitempty"`
	ProxyMode          string             `json:"proxy_mode,omitempty"`
	AuthProvider       string             `json:"auth_provider,omitempty"`
	AppID              string             `json:"app_id,omitempty"`
	Adapter            string             `json:"adapter,omitempty"`
	AdminURL           string             `json:"admin_url,omitempty"`
	SSOAppID           string             `json:"sso_app_id,omitempty"`
	TrustLoopbackProxy bool               `json:"trust_loopback_proxy,omitempty"`
	ExternalSSO        *ExternalSSOConfig `json:"external_sso,omitempty"`
	Decoupled          bool               `json:"decoupled"`
	DecoupledReason    string             `json:"decoupled_reason,omitempty"`
	ManagedHash        string             `json:"managed_hash,omitempty"`
}

// NormalizeCoreProxy reconciles explicit provider modes with legacy boolean flags.
func NormalizeCoreProxy(core CoreProxySettings) CoreProxySettings {
	switch core.ProxyMode {
	case ProxyModeCaddy, ProxyModeBuiltin, ProxyModeExternal:
	default:
		if core.Enabled {
			core.ProxyMode = ProxyModeCaddy
		} else {
			core.ProxyMode = ProxyModeBuiltin
		}
	}
	switch core.AuthProvider {
	case AuthProviderRauthy, AuthProviderExternal, AuthProviderNone:
	default:
		if core.SSOEnabled {
			core.AuthProvider = AuthProviderRauthy
		} else {
			core.AuthProvider = AuthProviderNone
		}
	}
	core.Enabled = core.ProxyMode == ProxyModeCaddy
	core.SSOEnabled = core.AuthProvider == AuthProviderRauthy
	return core
}

// TrustsLoopbackProxy reports whether loopback X-Real-IP / X-Forwarded-Proto / SSO headers are trusted.
func (core CoreProxySettings) TrustsLoopbackProxy() bool {
	return core.ProxyMode == ProxyModeCaddy || (core.ProxyMode == ProxyModeExternal && core.TrustLoopbackProxy) || core.Enabled
}

// AuthSettings tracks local admin authentication bootstrap state (password hashes live in auth.json).
type AuthSettings struct {
	Initialized bool `json:"initialized"`
	RequireAuth bool `json:"require_auth"`
}

// Settings holds user-configurable manager preferences persisted in state.json.
type Settings struct {
	ManagerUpdateCheckInterval   string            `json:"manager_update_check_interval"`
	ContainerUpdateCheckInterval string            `json:"container_update_check_interval"`
	ShowUpdateBanners            bool              `json:"show_update_banners"`
	DefaultTheme                 string            `json:"default_theme"`
	SafeMode                     bool              `json:"safe_mode"`
	CoreProxy                    CoreProxySettings `json:"core_proxy"`
	Auth                         AuthSettings      `json:"auth"`
}

// SettingsPatch describes a partial update to persisted server identity and preferences.
type SettingsPatch struct {
	ServerName                   *string
	UpdateChannel                *string
	ManagerUpdateCheckInterval   *string
	ContainerUpdateCheckInterval *string
	ShowUpdateBanners            *bool
	DefaultTheme                 *string
	SafeMode                     *bool
}

// CoreProxyPatch describes an update to managed core proxy ownership and mode fields.
type CoreProxyPatch struct {
	Enabled            *bool
	SSOEnabled         *bool
	ProxyMode          *string
	AuthProvider       *string
	AppID              *string
	Adapter            *string
	AdminURL           *string
	SSOAppID           *string
	TrustLoopbackProxy *bool
	ExternalSSO        *ExternalSSOConfig
	ClearExternalSSO   bool
	Decoupled          *bool
	DecoupledReason    *string
	ManagedHash        *string
}

// HashManagedConfig returns the lowercase SHA-256 hex digest of a managed config file.
func HashManagedConfig(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// HasCoreDrift reports whether live managed config bytes differ from the stored hash.
func (core CoreProxySettings) HasCoreDrift(liveContent []byte) bool {
	if core.ManagedHash == "" {
		return false
	}
	return HashManagedConfig(liveContent) != core.ManagedHash
}

// DefaultSettings returns baseline persisted preferences for newly initialized stores.
// Fresh installs start with Safe Mode and managed core proxy enabled.
func DefaultSettings() Settings {
	return Settings{
		ManagerUpdateCheckInterval:   DefaultManagerUpdateCheckInterval,
		ContainerUpdateCheckInterval: DefaultContainerUpdateCheckInterval,
		ShowUpdateBanners:            true,
		DefaultTheme:                 DefaultThemeDark,
		SafeMode:                     true,
		CoreProxy: CoreProxySettings{
			Enabled:      true,
			SSOEnabled:   true,
			ProxyMode:    ProxyModeCaddy,
			AuthProvider: AuthProviderRauthy,
		},
		Auth: AuthSettings{
			Initialized: false,
			RequireAuth: true,
		},
	}
}

// NormalizeSettings fills any omitted or empty preference fields with defaults.
func NormalizeSettings(settings Settings) Settings {
	if settings.ManagerUpdateCheckInterval == "" {
		settings.ManagerUpdateCheckInterval = DefaultManagerUpdateCheckInterval
	}
	if settings.ContainerUpdateCheckInterval == "" {
		settings.ContainerUpdateCheckInterval = DefaultContainerUpdateCheckInterval
	}
	if settings.DefaultTheme == "" {
		settings.DefaultTheme = DefaultThemeDark
	}
	settings.CoreProxy = NormalizeCoreProxy(settings.CoreProxy)
	return settings
}

// ParseCheckInterval parses a preset or custom update-check interval ("15m"-"30d", plus "Xd" days shorthand).
func ParseCheckInterval(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if match := dayDurationPattern.FindStringSubmatch(trimmed); len(match) == 2 {
		days, err := strconv.Atoi(match[1])
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day duration %q", raw)
		}
		duration := time.Duration(days) * 24 * time.Hour
		if duration < MinUpdateCheckInterval || duration > MaxUpdateCheckInterval {
			return 0, fmt.Errorf("interval must be between 15m and 30d")
		}
		return duration, nil
	}
	duration, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use formats like 30m, 6h, 12h, or 7d)", raw)
	}
	if duration < MinUpdateCheckInterval || duration > MaxUpdateCheckInterval {
		return 0, fmt.Errorf("interval must be between 15m and 30d")
	}
	return duration, nil
}

// IsValidManagerCheckInterval reports whether value is an allowed manager update check interval.
func IsValidManagerCheckInterval(value string) bool {
	_, err := ParseCheckInterval(value)
	return err == nil
}

// IsValidContainerCheckInterval reports whether value is "off" or an allowed container update check interval.
func IsValidContainerCheckInterval(value string) bool {
	if strings.TrimSpace(value) == "off" {
		return true
	}
	_, err := ParseCheckInterval(value)
	return err == nil
}

// IsValidTheme reports whether value is a supported UI color theme.
func IsValidTheme(value string) bool {
	return value == DefaultThemeDark || value == DefaultThemeLight
}

// ValidateSettingsPatch checks that every populated field in patch holds a valid value.
func ValidateSettingsPatch(patch SettingsPatch) error {
	if patch.ServerName != nil && !IsValidDNSLabel(*patch.ServerName) {
		return fmt.Errorf("%w: server_name must be a lowercase DNS label", ErrInvalidInput)
	}
	if patch.UpdateChannel != nil && *patch.UpdateChannel != "stable" && *patch.UpdateChannel != "beta" {
		return fmt.Errorf("%w: update_channel must be stable or beta", ErrInvalidInput)
	}
	if patch.ManagerUpdateCheckInterval != nil && !IsValidManagerCheckInterval(*patch.ManagerUpdateCheckInterval) {
		return fmt.Errorf("%w: manager_update_check_interval must be a duration between 15m and 30d", ErrInvalidInput)
	}
	if patch.ContainerUpdateCheckInterval != nil && !IsValidContainerCheckInterval(*patch.ContainerUpdateCheckInterval) {
		return fmt.Errorf("%w: container_update_check_interval must be off or a duration between 15m and 30d", ErrInvalidInput)
	}
	if patch.DefaultTheme != nil && !IsValidTheme(*patch.DefaultTheme) {
		return fmt.Errorf("%w: default_theme must be dark or light", ErrInvalidInput)
	}
	return nil
}

// AppRecord describes persisted application metadata.
type AppRecord struct {
	Domain              string  `json:"domain"`
	Port                int     `json:"port"`
	Routes              []Route `json:"routes,omitempty"`
	Status              string  `json:"status"`
	LastError           string  `json:"last_error"`
	UpdateError         string  `json:"update_error,omitempty"`
	Source              string  `json:"source,omitempty"`
	Origin              string  `json:"origin,omitempty"`
	ComposeProject      string  `json:"compose_project,omitempty"`
	OriginalComposeFile string  `json:"original_compose_file,omitempty"`
	MarketplaceID       string  `json:"marketplace_id,omitempty"`
	MarketplaceVersion  string  `json:"marketplace_version,omitempty"`
	RequireSSO          bool    `json:"require_sso,omitempty"`
}

// EffectiveComposeProject returns the Docker Compose project name owning an app's containers.
// Deployed apps default to "homestead-<appName>"; imported and promoted system apps preserve
// their original Compose project name so existing containers are never duplicated or recreated.
func EffectiveComposeProject(appName string, app AppRecord) string {
	if trimmed := strings.TrimSpace(app.ComposeProject); trimmed != "" {
		return trimmed
	}
	return "homestead-" + appName
}

// ImportedProject records a Compose project adopted from an existing container.
type ImportedProject struct {
	AppName string `json:"app_name"`
}

// CurrentSchemaVersion is the current state.json schema version.
const CurrentSchemaVersion = 3

// State is the persisted Homestead state.
type State struct {
	SchemaVersion    int                        `json:"schema_version"`
	ServerName       string                     `json:"server_name"`
	IsConfigured     bool                       `json:"is_configured"`
	UpdateChannel    string                     `json:"update_channel,omitempty"`
	Settings         Settings                   `json:"settings"`
	Apps             map[string]AppRecord       `json:"apps"`
	ImportedProjects map[string]ImportedProject `json:"imported_projects"`
}

// pendingChange stores the latest queued change notification awaiting delivery.
type pendingChange struct {
	seq      uint64
	snap     State
	callback func(State)
}

// StateStore provides synchronized, atomic state persistence.
type StateStore struct {
	path                string
	mutex               sync.RWMutex
	notifyMu            sync.Mutex
	notifying           bool
	pendingNotify       *pendingChange
	lastQueuedVersion   uint64
	lastNotifiedVersion uint64
	state               State
	version             uint64
	onChange            func(State)
}

// SetOnChange registers a callback invoked serially with the exact mutation
// snapshot after every successful state mutation (outside the store lock).
func (store *StateStore) SetOnChange(fn func(State)) {
	store.mutex.Lock()
	store.onChange = fn
	store.mutex.Unlock()
}

// snapshotLocked clones the current state; callers must hold store.mutex.
func (store *StateStore) snapshotLocked() State {
	settings := store.state.Settings
	if settings.CoreProxy.ExternalSSO != nil {
		extCopy := *settings.CoreProxy.ExternalSSO
		if len(extCopy.CopyHeaders) > 0 {
			extCopy.CopyHeaders = append([]string(nil), extCopy.CopyHeaders...)
		}
		settings.CoreProxy.ExternalSSO = &extCopy
	}
	result := State{
		SchemaVersion:    store.state.SchemaVersion,
		ServerName:       store.state.ServerName,
		IsConfigured:     store.state.IsConfigured,
		UpdateChannel:    store.state.UpdateChannel,
		Settings:         settings,
		Apps:             make(map[string]AppRecord, len(store.state.Apps)),
		ImportedProjects: make(map[string]ImportedProject, len(store.state.ImportedProjects)),
	}
	for name, app := range store.state.Apps {
		if len(app.Routes) > 0 {
			app.Routes = append([]Route(nil), app.Routes...)
		}
		result.Apps[name] = app
	}
	for projectName, project := range store.state.ImportedProjects {
		result.ImportedProjects[projectName] = project
	}
	return result
}

// notifyChange delivers captured snapshots serially in monotonic mutation order without
// holding store.mutex or notifyMu while running the callback, making reentrant mutations
// inside callbacks deadlock-free.
func (store *StateStore) notifyChange(seq uint64, snap State, callback func(State)) {
	if callback == nil {
		return
	}
	store.notifyMu.Lock()
	if seq <= store.lastQueuedVersion {
		store.notifyMu.Unlock()
		return
	}
	store.lastQueuedVersion = seq
	store.pendingNotify = &pendingChange{seq: seq, snap: snap, callback: callback}
	if store.notifying {
		store.notifyMu.Unlock()
		return
	}
	store.notifying = true
	for store.pendingNotify != nil {
		next := store.pendingNotify
		store.pendingNotify = nil
		store.lastNotifiedVersion = next.seq
		store.notifyMu.Unlock()
		next.callback(next.snap)
		store.notifyMu.Lock()
	}
	store.notifying = false
	store.notifyMu.Unlock()
}

// NewStateStore loads state or creates the default state.
func NewStateStore(path string) (*StateStore, error) {
	store := &StateStore{
		path: path,
		state: State{
			SchemaVersion:    CurrentSchemaVersion,
			ServerName:       DefaultServerName,
			IsConfigured:     true,
			Settings:         DefaultSettings(),
			Apps:             make(map[string]AppRecord),
			ImportedProjects: make(map[string]ImportedProject),
		},
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := store.Save(store.state); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store.state); err != nil {
		return nil, fmt.Errorf("decode state: %w", err)
	}
	// Migrate pre-v3 stores safely without unexpectedly swapping :80 or starting Rauthy.
	// Safe Mode starts off because it requires managed Caddy + Rauthy to be active.
	migrated := store.state.SchemaVersion < CurrentSchemaVersion
	if store.state.SchemaVersion < 3 {
		store.state.Settings.SafeMode = false
		store.state.Settings.CoreProxy.Enabled = false
		store.state.Settings.CoreProxy.SSOEnabled = false
		store.state.Settings.CoreProxy.ProxyMode = ProxyModeBuiltin
		store.state.Settings.CoreProxy.AuthProvider = AuthProviderNone
		store.state.Settings.Auth.RequireAuth = true
	}
	store.state.Settings.CoreProxy = NormalizeCoreProxy(store.state.Settings.CoreProxy)
	if migrated {
		store.state.SchemaVersion = CurrentSchemaVersion
	}
	if store.state.ServerName == "" {
		store.state.ServerName = DefaultServerName
		store.state.IsConfigured = true
	}
	store.state.Settings = NormalizeSettings(store.state.Settings)
	if store.state.Apps == nil {
		store.state.Apps = make(map[string]AppRecord)
	}
	if store.state.ImportedProjects == nil {
		store.state.ImportedProjects = make(map[string]ImportedProject)
	}
	if migrated {
		if err := store.Save(store.state); err != nil {
			return nil, fmt.Errorf("persist migrated state: %w", err)
		}
	}
	return store, nil
}

// Snapshot returns a copy of the current state.
func (store *StateStore) Snapshot() State {
	store.mutex.RLock()
	defer store.mutex.RUnlock()
	return store.snapshotLocked()
}

// UpdateSettings validates and atomically persists partial settings updates, reverting on failure.
func (store *StateStore) UpdateSettings(patch SettingsPatch) (State, error) {
	if err := ValidateSettingsPatch(patch); err != nil {
		return State{}, err
	}
	store.mutex.Lock()
	if patch.ServerName != nil {
		nextName := strings.ToLower(strings.TrimSpace(*patch.ServerName))
		if store.state.Settings.SafeMode && nextName != strings.ToLower(strings.TrimSpace(store.state.ServerName)) {
			store.mutex.Unlock()
			return State{}, fmt.Errorf("%w: turn off Safe Mode before changing the server hostname", ErrSafeModeLocked)
		}
	}
	prevName := store.state.ServerName
	prevConfigured := store.state.IsConfigured
	prevChannel := store.state.UpdateChannel
	prevSettings := store.state.Settings
	prevSchema := store.state.SchemaVersion

	if patch.ServerName != nil {
		store.state.ServerName = *patch.ServerName
		store.state.IsConfigured = true
	}
	if patch.UpdateChannel != nil {
		store.state.UpdateChannel = *patch.UpdateChannel
	}
	if patch.ManagerUpdateCheckInterval != nil {
		store.state.Settings.ManagerUpdateCheckInterval = *patch.ManagerUpdateCheckInterval
	}
	if patch.ContainerUpdateCheckInterval != nil {
		store.state.Settings.ContainerUpdateCheckInterval = *patch.ContainerUpdateCheckInterval
	}
	if patch.ShowUpdateBanners != nil {
		store.state.Settings.ShowUpdateBanners = *patch.ShowUpdateBanners
	}
	if patch.DefaultTheme != nil {
		store.state.Settings.DefaultTheme = *patch.DefaultTheme
	}
	if patch.SafeMode != nil {
		store.state.Settings.SafeMode = *patch.SafeMode
	}
	store.state.Settings = NormalizeSettings(store.state.Settings)
	store.state.SchemaVersion = CurrentSchemaVersion

	if err := store.saveLocked(store.state); err != nil {
		store.state.ServerName = prevName
		store.state.IsConfigured = prevConfigured
		store.state.UpdateChannel = prevChannel
		store.state.Settings = prevSettings
		store.state.SchemaVersion = prevSchema
		store.mutex.Unlock()
		return State{}, err
	}
	store.version++
	seq := store.version
	snap := store.snapshotLocked()
	cb := store.onChange
	store.mutex.Unlock()
	store.notifyChange(seq, snap, cb)
	return snap, nil
}

// UpdateCoreProxy atomically updates core proxy ownership state, reverting on save failure.
func (store *StateStore) UpdateCoreProxy(patch CoreProxyPatch) (CoreProxySettings, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	prev := store.state.Settings.CoreProxy
	prevSchema := store.state.SchemaVersion

	if patch.Enabled != nil {
		if *patch.Enabled {
			store.state.Settings.CoreProxy.ProxyMode = ProxyModeCaddy
		} else if store.state.Settings.CoreProxy.ProxyMode == ProxyModeCaddy || store.state.Settings.CoreProxy.ProxyMode == "" {
			store.state.Settings.CoreProxy.ProxyMode = ProxyModeBuiltin
		}
		store.state.Settings.CoreProxy.Enabled = *patch.Enabled
	}
	if patch.SSOEnabled != nil {
		if *patch.SSOEnabled {
			store.state.Settings.CoreProxy.AuthProvider = AuthProviderRauthy
		} else if store.state.Settings.CoreProxy.AuthProvider == AuthProviderRauthy || store.state.Settings.CoreProxy.AuthProvider == "" {
			store.state.Settings.CoreProxy.AuthProvider = AuthProviderNone
		}
		store.state.Settings.CoreProxy.SSOEnabled = *patch.SSOEnabled
	}
	if patch.ProxyMode != nil {
		switch *patch.ProxyMode {
		case ProxyModeCaddy, ProxyModeBuiltin, ProxyModeExternal:
			store.state.Settings.CoreProxy.ProxyMode = *patch.ProxyMode
		default:
			store.state.Settings.CoreProxy = prev
			store.state.SchemaVersion = prevSchema
			return CoreProxySettings{}, fmt.Errorf("%w: invalid proxy_mode %q", ErrInvalidInput, *patch.ProxyMode)
		}
	}
	if patch.AuthProvider != nil {
		switch *patch.AuthProvider {
		case AuthProviderRauthy, AuthProviderExternal, AuthProviderNone:
			store.state.Settings.CoreProxy.AuthProvider = *patch.AuthProvider
		default:
			store.state.Settings.CoreProxy = prev
			store.state.SchemaVersion = prevSchema
			return CoreProxySettings{}, fmt.Errorf("%w: invalid auth_provider %q", ErrInvalidInput, *patch.AuthProvider)
		}
	}
	if patch.AppID != nil {
		store.state.Settings.CoreProxy.AppID = *patch.AppID
	}
	if patch.Adapter != nil {
		store.state.Settings.CoreProxy.Adapter = *patch.Adapter
	}
	if patch.AdminURL != nil {
		store.state.Settings.CoreProxy.AdminURL = *patch.AdminURL
	}
	if patch.SSOAppID != nil {
		store.state.Settings.CoreProxy.SSOAppID = *patch.SSOAppID
	}
	if patch.TrustLoopbackProxy != nil {
		store.state.Settings.CoreProxy.TrustLoopbackProxy = *patch.TrustLoopbackProxy
	}
	if patch.ClearExternalSSO {
		store.state.Settings.CoreProxy.ExternalSSO = nil
	} else if patch.ExternalSSO != nil {
		if err := ValidateExternalSSOConfig(patch.ExternalSSO); err != nil {
			store.state.Settings.CoreProxy = prev
			store.state.SchemaVersion = prevSchema
			return CoreProxySettings{}, err
		}
		cfg := *patch.ExternalSSO
		if len(patch.ExternalSSO.CopyHeaders) > 0 {
			cfg.CopyHeaders = make([]string, 0, len(patch.ExternalSSO.CopyHeaders))
			for _, h := range patch.ExternalSSO.CopyHeaders {
				cfg.CopyHeaders = append(cfg.CopyHeaders, strings.TrimSpace(h))
			}
		}
		cfg.IssuerURL = strings.TrimSpace(cfg.IssuerURL)
		cfg.ClientID = strings.TrimSpace(cfg.ClientID)
		cfg.ClientSecret = strings.TrimSpace(cfg.ClientSecret)
		if cfg.ClientSecret == "" && prev.ExternalSSO != nil {
			cfg.ClientSecret = strings.TrimSpace(prev.ExternalSSO.ClientSecret)
		}
		cfg.HasClientSecret = false
		cfg.ForwardAuthAddr = strings.TrimSpace(cfg.ForwardAuthAddr)
		cfg.ForwardAuthURI = strings.TrimSpace(cfg.ForwardAuthURI)
		cfg.ManagerGroup = strings.TrimSpace(cfg.ManagerGroup)
		cfg.AdminPortalURL = strings.TrimSpace(cfg.AdminPortalURL)
		store.state.Settings.CoreProxy.ExternalSSO = &cfg
	}
	store.state.Settings.CoreProxy = NormalizeCoreProxy(store.state.Settings.CoreProxy)
	if patch.Decoupled != nil {
		store.state.Settings.CoreProxy.Decoupled = *patch.Decoupled
	}
	if patch.DecoupledReason != nil {
		store.state.Settings.CoreProxy.DecoupledReason = strings.TrimSpace(*patch.DecoupledReason)
	}
	if patch.ManagedHash != nil {
		store.state.Settings.CoreProxy.ManagedHash = *patch.ManagedHash
	}
	store.state.SchemaVersion = CurrentSchemaVersion

	if err := store.saveLocked(store.state); err != nil {
		store.state.Settings.CoreProxy = prev
		store.state.SchemaVersion = prevSchema
		return CoreProxySettings{}, err
	}
	return store.state.Settings.CoreProxy, nil
}

// SetAuthInitialized updates the persisted auth bootstrap indicator in state.json.
func (store *StateStore) SetAuthInitialized(initialized bool) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	prev := store.state.Settings.Auth.Initialized
	store.state.Settings.Auth.Initialized = initialized
	store.state.SchemaVersion = CurrentSchemaVersion
	if err := store.saveLocked(store.state); err != nil {
		store.state.Settings.Auth.Initialized = prev
		return err
	}
	return nil
}

// RenameServer updates the server name.
func (store *StateStore) RenameServer(name string) error {
	_, err := store.UpdateSettings(SettingsPatch{ServerName: &name})
	return err
}

// SetUpdateChannel persists the selected manager update channel.
func (store *StateStore) SetUpdateChannel(channel string) error {
	_, err := store.UpdateSettings(SettingsPatch{UpdateChannel: &channel})
	return err
}

// PutApp persists an application record.
func (store *StateStore) PutApp(name string, app AppRecord) error {
	store.mutex.Lock()
	previous, existed := store.state.Apps[name]
	store.state.Apps[name] = app
	if err := store.saveLocked(store.state); err != nil {
		if existed {
			store.state.Apps[name] = previous
		} else {
			delete(store.state.Apps, name)
		}
		store.mutex.Unlock()
		return err
	}
	store.version++
	seq := store.version
	snap := store.snapshotLocked()
	cb := store.onChange
	store.mutex.Unlock()
	store.notifyChange(seq, snap, cb)
	return nil
}

// DeleteApp removes an application record.
func (store *StateStore) DeleteApp(name string) error {
	store.mutex.Lock()
	previous, exists := store.state.Apps[name]
	if !exists {
		store.mutex.Unlock()
		return ErrNotFound
	}
	delete(store.state.Apps, name)
	if err := store.saveLocked(store.state); err != nil {
		store.state.Apps[name] = previous
		store.mutex.Unlock()
		return err
	}
	store.version++
	seq := store.version
	snap := store.snapshotLocked()
	cb := store.onChange
	store.mutex.Unlock()
	store.notifyChange(seq, snap, cb)
	return nil
}

// PutImportedProject stores the Homestead ownership record for a Compose project.
func (store *StateStore) PutImportedProject(projectName string, project ImportedProject) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.state.ImportedProjects == nil {
		store.state.ImportedProjects = make(map[string]ImportedProject)
	}
	if _, exists := store.state.ImportedProjects[projectName]; exists {
		return ErrConflict
	}
	store.state.ImportedProjects[projectName] = project
	if err := store.saveLocked(store.state); err != nil {
		delete(store.state.ImportedProjects, projectName)
		return err
	}
	return nil
}

// DeleteImportedProject removes an imported Compose project record.
func (store *StateStore) DeleteImportedProject(projectName string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	previous, exists := store.state.ImportedProjects[projectName]
	if !exists {
		return ErrNotFound
	}
	delete(store.state.ImportedProjects, projectName)
	if err := store.saveLocked(store.state); err != nil {
		store.state.ImportedProjects[projectName] = previous
		return err
	}
	return nil
}

// Save atomically replaces the state file.
func (store *StateStore) Save(state State) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if err := store.saveLocked(state); err != nil {
		return err
	}
	store.state = state
	return nil
}

// saveLocked atomically writes state; callers must hold the store mutex.
func (store *StateStore) saveLocked(state State) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(filepath.Dir(store.path), ".state-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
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
	if err := os.Rename(tempPath, store.path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(store.path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
