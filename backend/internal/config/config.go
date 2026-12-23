// Package config loads and validates the manager's startup configuration.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Config contains validated startup configuration.
type Config struct {
	DockerHost      string
	DataDir         string
	MarketplaceFile string
	APIAddr         string
	ProxyAddr       string
	LogLevel        string
	AdminInterfaces []string
	AdminSubnets    []netip.Prefix
}

// Load reads environment configuration once at startup.
func Load() (Config, error) {
	cfg := Config{
		DockerHost: envOrDefault("HOMESTEAD_DOCKER_HOST", "tcp://127.0.0.1:2375"),
		DataDir:    envOrDefault("HOMESTEAD_DATA_DIR", defaultDataDir()),
		MarketplaceFile: envOrDefault(
			"HOMESTEAD_MARKETPLACE_FILE",
			"/etc/homestead/marketplace.json",
		),
		APIAddr:   envOrDefault("HOMESTEAD_API_ADDR", "127.0.0.1:8080"),
		ProxyAddr: envOrDefault("HOMESTEAD_PROXY_ADDR", ":80"),
		LogLevel:  envOrDefault("HOMESTEAD_LOG_LEVEL", "info"),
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
