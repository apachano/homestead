// Package config loads and validates the manager's startup configuration.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultUpdateManifestURL points to the public GitHub Releases manifest for stable updates.
	DefaultUpdateManifestURL = "https://github.com/apachano/homestead/releases/latest/download/manager-release.json"
	// DefaultBetaUpdateManifestURL points to the rolling GitHub prerelease manifest for beta updates.
	DefaultBetaUpdateManifestURL = "https://github.com/apachano/homestead/releases/download/channel-beta/manager-release-beta.json"
	// DefaultUpdateCheckInterval is how often the manager polls for new releases.
	DefaultUpdateCheckInterval = 6 * time.Hour
	// DefaultUpdaterSocket is the socket-activated Unix path for homestead-updater.
	DefaultUpdaterSocket = "/run/homestead-updater/updater.sock"
)

// DefaultManifestURLForChannel returns the default signed manifest URL for the given update channel.
func DefaultManifestURLForChannel(channel string) string {
	if channel == "beta" {
		return DefaultBetaUpdateManifestURL
	}
	return DefaultUpdateManifestURL
}

// IsDefaultManifestURL reports whether manifestURL is empty or matches a built-in release channel URL.
func IsDefaultManifestURL(manifestURL string) bool {
	return manifestURL == "" ||
		manifestURL == DefaultUpdateManifestURL ||
		manifestURL == DefaultBetaUpdateManifestURL
}

// DockerEnv returns the minimal subprocess environment needed to invoke the Docker CLI against dockerHost.
func DockerEnv(dockerHost string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"DOCKER_HOST=" + dockerHost,
	}
}

// Config contains validated startup configuration.
type Config struct {
	DockerHost          string
	DataDir             string
	MarketplaceFile     string
	APIAddr             string
	ProxyAddr           string
	LogLevel            string
	AdminInterfaces     []string
	AdminSubnets        []netip.Prefix
	MDNSEnabled         bool
	MDNSInterface       string
	UpdateEnabled       bool
	UpdateChannel       string
	UpdateManifestURL   string
	UpdateCheckInterval time.Duration
	UpdaterSocket       string
	LocalSuffix         string
}

var localSuffixPattern = regexp.MustCompile(`^-[a-z0-9](?:[a-z0-9-]{0,14}[a-z0-9])?$`)

// Load reads environment configuration once at startup.
func Load() (Config, error) {
	cfg := Config{
		DockerHost: envOrDefault("HOMESTEAD_DOCKER_HOST", "tcp://127.0.0.1:2375"),
		DataDir:    envOrDefault("HOMESTEAD_DATA_DIR", defaultDataDir()),
		MarketplaceFile: envOrDefault(
			"HOMESTEAD_MARKETPLACE_FILE",
			"/etc/homestead/marketplace.json",
		),
		APIAddr:           envOrDefault("HOMESTEAD_API_ADDR", "127.0.0.1:8080"),
		ProxyAddr:         envOrDefault("HOMESTEAD_PROXY_ADDR", ":80"),
		LogLevel:          envOrDefault("HOMESTEAD_LOG_LEVEL", "info"),
		MDNSInterface:     strings.TrimSpace(os.Getenv("HOMESTEAD_MDNS_INTERFACE")),
		UpdateChannel:     envOrDefault("HOMESTEAD_UPDATE_CHANNEL", "stable"),
		UpdateManifestURL: os.Getenv("HOMESTEAD_UPDATE_MANIFEST_URL"),
		UpdaterSocket:     envOrDefault("HOMESTEAD_UPDATER_SOCKET", DefaultUpdaterSocket),
		LocalSuffix:       strings.ToLower(strings.TrimSpace(os.Getenv("HOMESTEAD_LOCAL_SUFFIX"))),
	}
	if cfg.LocalSuffix != "" && !localSuffixPattern.MatchString(cfg.LocalSuffix) {
		return Config{}, fmt.Errorf("invalid HOMESTEAD_LOCAL_SUFFIX %q: must start with '-' and use lowercase alphanumeric/hyphen characters (max 16 chars)", cfg.LocalSuffix)
	}
	mdnsEnabled, err := parseBoolDefault(os.Getenv("HOMESTEAD_MDNS_ENABLED"), true)
	if err != nil {
		return Config{}, fmt.Errorf("invalid HOMESTEAD_MDNS_ENABLED: %w", err)
	}
	cfg.MDNSEnabled = mdnsEnabled
	if err := loadUpdateConfig(&cfg); err != nil {
		return Config{}, err
	}
	cfg.AdminInterfaces = parseAdminInterfaces(os.Getenv("HOMESTEAD_ADMIN_INTERFACE"))
	adminSubnets, err := parseAdminSubnets(os.Getenv("HOMESTEAD_ADMIN_SUBNETS"))
	if err != nil {
		return Config{}, err
	}
	cfg.AdminSubnets = adminSubnets
	if err := validateDockerHost(cfg.DockerHost); err != nil {
		return Config{}, err
	}
	host, _, err := net.SplitHostPort(cfg.APIAddr)
	if err != nil {
		return Config{}, fmt.Errorf("invalid API address: %w", err)
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return Config{}, fmt.Errorf("HOMESTEAD_API_ADDR must be a loopback address")
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return Config{}, fmt.Errorf("HOMESTEAD_DATA_DIR cannot be empty")
	}
	absolute, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return Config{}, fmt.Errorf("resolve data directory: %w", err)
	}
	cfg.DataDir = absolute
	return cfg, nil
}

// validateDockerHost rejects Docker endpoints that bypass the loopback proxy.
func validateDockerHost(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid Docker host: %w", err)
	}
	if parsed.Scheme == "unix" {
		return fmt.Errorf("unix Docker sockets are not allowed")
	}
	if parsed.Scheme != "tcp" {
		return fmt.Errorf("Docker host must use tcp")
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	if ip == nil && host != "localhost" {
		return fmt.Errorf("Docker host must be loopback")
	}
	if ip != nil && !ip.IsLoopback() {
		return fmt.Errorf("Docker host must be loopback")
	}
	return nil
}

// defaultDataDir selects the XDG state location or the conventional home fallback.
func defaultDataDir() string {
	if stateHome := os.Getenv("XDG_STATE_HOME"); stateHome != "" {
		return filepath.Join(stateHome, "homestead")
	}
	if home := os.Getenv("HOME"); home != "" {
		return filepath.Join(home, ".local", "state", "homestead")
	}
	return ".homestead"
}

// envOrDefault returns a configured environment value or its startup default.
func envOrDefault(name string, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// parseAdminInterfaces parses the comma-separated interface allowlist.
func parseAdminInterfaces(raw string) []string {
	var interfaces []string
	for _, name := range strings.Split(raw, ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			interfaces = append(interfaces, name)
		}
	}
	return interfaces
}

// parseAdminSubnets parses and validates the comma-separated subnet allowlist.
func parseAdminSubnets(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var prefixes []netip.Prefix
	for _, value := range strings.Split(raw, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, fmt.Errorf("invalid HOMESTEAD_ADMIN_SUBNETS prefix %q: %w", value, err)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	if len(prefixes) == 0 {
		return nil, nil
	}
	return prefixes, nil
}

// loadUpdateConfig parses and validates self-update settings.
func loadUpdateConfig(cfg *Config) error {
	enabled, err := parseBoolDefault(os.Getenv("HOMESTEAD_UPDATE_ENABLED"), true)
	if err != nil {
		return fmt.Errorf("invalid HOMESTEAD_UPDATE_ENABLED: %w", err)
	}
	cfg.UpdateEnabled = enabled
	if cfg.UpdateChannel != "stable" && cfg.UpdateChannel != "beta" {
		return fmt.Errorf("invalid HOMESTEAD_UPDATE_CHANNEL %q: must be stable or beta", cfg.UpdateChannel)
	}
	if strings.TrimSpace(cfg.UpdateManifestURL) == "" {
		cfg.UpdateManifestURL = DefaultManifestURLForChannel(cfg.UpdateChannel)
	}
	interval, err := parseDurationDefault(os.Getenv("HOMESTEAD_UPDATE_CHECK_INTERVAL"), DefaultUpdateCheckInterval)
	if err != nil {
		return fmt.Errorf("invalid HOMESTEAD_UPDATE_CHECK_INTERVAL: %w", err)
	}
	if interval < time.Minute {
		return fmt.Errorf("HOMESTEAD_UPDATE_CHECK_INTERVAL must be at least 1m")
	}
	cfg.UpdateCheckInterval = interval
	if strings.TrimSpace(cfg.UpdateManifestURL) != "" {
		parsed, err := url.Parse(cfg.UpdateManifestURL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return fmt.Errorf("HOMESTEAD_UPDATE_MANIFEST_URL must be a valid https URL")
		}
	}
	if strings.TrimSpace(cfg.UpdaterSocket) == "" {
		return fmt.Errorf("HOMESTEAD_UPDATER_SOCKET cannot be empty")
	}
	return nil
}

// parseBoolDefault parses a boolean environment value or returns the default when empty.
func parseBoolDefault(raw string, fallback bool) (bool, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	return strconv.ParseBool(strings.TrimSpace(raw))
}

// parseDurationDefault parses a duration environment value or returns the default when empty.
func parseDurationDefault(raw string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	return time.ParseDuration(strings.TrimSpace(raw))
}
