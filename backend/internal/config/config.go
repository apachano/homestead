// Package config loads and validates the manager's startup configuration.
package config

import (
	"fmt"
	"net"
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
