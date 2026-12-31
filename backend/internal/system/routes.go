package system

import (
	"fmt"
	"strings"
)

// Route declares an explicit, optional HTTP(S) route exposed by the reverse proxy.
// Apps may declare zero routes (internal/IP-only), one route, or multiple routes.
// Routes are never derived from container names.
type Route struct {
	Host       string `json:"host,omitempty"`        // Empty targets the server host (<server>.local); otherwise <host>.local.
	Path       string `json:"path,omitempty"`        // Optional subpath (e.g. "/auth"); empty or "/" handles the host root.
	Port       int    `json:"port"`                  // Loopback target port (127.0.0.1:<port>).
	RequireSSO bool   `json:"require_sso,omitempty"` // Enables forward_auth when an SSO provider is configured.
	Enabled    bool   `json:"enabled"`               // False suppresses both reverse proxy routing and mDNS announcements.
}

// SecretSpec declares a secret generated once with crypto/rand (0600) when a core or Marketplace app installs.
type SecretSpec struct {
	Name   string `json:"name"`             // Lowercase identifier (e.g. "enc_key" -> secrets/enc_key & HOMESTEAD_SECRET_ENC_KEY).
	Format string `json:"format"`           // "base64_32" or "hex_32".
	Prefix string `json:"prefix,omitempty"` // Optional key-ID prefix (e.g. "hs1/").
}

// ProvidesProxy declares generic reverse-proxy target metadata copied into Homestead Settings.
type ProvidesProxy struct {
	AdminURL string `json:"admin_url"` // Loopback admin API base URL (e.g. "http://127.0.0.1:2019").
	Adapter  string `json:"adapter"`   // Reload protocol identifier (e.g. "caddy-admin-api").
}

// ProvidesSSO declares generic OIDC and optional forward_auth SSO target metadata copied into Homestead Settings.
type ProvidesSSO struct {
	IssuerURL        string   `json:"issuer_url,omitempty"`         // Public OIDC issuer URL (e.g. "https://rauthy.local/auth/v1").
	InternalBaseURL  string   `json:"internal_base_url,omitempty"`  // Optional loopback HTTP base for token/userinfo calls.
	ClientID         string   `json:"client_id,omitempty"`          // OIDC client identifier (e.g. "homestead").
	ForwardAuthAddr  string   `json:"forward_auth_addr,omitempty"`  // Optional loopback host:port for legacy non-OIDC forward_auth.
	ForwardAuthURI   string   `json:"forward_auth_uri,omitempty"`   // Relative verification URI starting with "/".
	CopyHeaders      []string `json:"copy_headers,omitempty"`       // Verified identity headers copied to upstreams.
	ManagerGroups    []string `json:"manager_groups,omitempty"`     // SSO groups granting Homestead Manager access.
	ManagerRoles     []string `json:"manager_roles,omitempty"`      // SSO roles granting Homestead Manager access.
	AdminPortalURL   string   `json:"admin_portal_url,omitempty"`   // Optional HTTP(S) URL for managing users/groups.
	AccountPortalURL string   `json:"account_portal_url,omitempty"` // Optional HTTP(S) URL for user self-service.
}

// ApplyLocalSuffix appends an optional environment suffix (e.g. "-dev") to a single-label
// .local hostname without mutating persisted state.json values.
// It always appends suffix when non-empty so distinct labels like "foo" and "foo-dev" never collide.
func ApplyLocalSuffix(label, suffix string) string {
	cleanLabel := strings.ToLower(strings.TrimSpace(label))
	cleanSuffix := strings.ToLower(strings.TrimSpace(suffix))
	if cleanLabel == "" || cleanSuffix == "" {
		return cleanLabel
	}
	return cleanLabel + cleanSuffix
}

// ValidateRoute rejects malformed hosts, non-relative/unsafe paths, or invalid loopback ports.
func ValidateRoute(route Route) error {
	host := strings.ToLower(strings.TrimSpace(route.Host))
	if host != "" && !IsValidDNSLabel(host) {
		return fmt.Errorf("%w: route host must be empty or a valid lowercase DNS label", ErrInvalidInput)
	}
	path := strings.TrimSpace(route.Path)
	if path != "" && path != "/" {
		if containsControlOrCaddyToken(path) || strings.ContainsAny(path, " \t") || !strings.HasPrefix(path, "/") {
			return fmt.Errorf("%w: route path must be empty, /, or a safe relative path starting with /", ErrInvalidInput)
		}
	}
	if host == "" && NormalizeRoutePath(path) == "" {
		return fmt.Errorf("%w: route on the server host requires a subpath (e.g. /app) so it does not shadow Homestead Manager", ErrInvalidInput)
	}
	if route.Port < 1 || route.Port > 65535 {
		return fmt.Errorf("%w: route port must be between 1 and 65535", ErrInvalidInput)
	}
	return nil
}

// NormalizeRoutePath returns a clean leading-slash subpath without trailing slash, or "" for root.
func NormalizeRoutePath(raw string) string {
	path := strings.TrimSpace(raw)
	if path == "" || path == "/" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return strings.TrimRight(path, "/")
}

// EffectiveRoutes returns an app's explicit routes. When Routes is non-nil (including an empty
// slice for internal/IP-only apps), it is returned verbatim. When Routes is nil (legacy v0.3 records),
// a single enabled route is derived from Domain and Port if both are valid.
func EffectiveRoutes(app AppRecord) []Route {
	if app.Routes != nil {
		return app.Routes
	}
	domain := strings.ToLower(strings.TrimSpace(app.Domain))
	if !IsValidDNSLabel(domain) || app.Port < 1 || app.Port > 65535 {
		return nil
	}
	return []Route{
		{
			Host:       domain,
			Path:       "",
			Port:       app.Port,
			RequireSSO: app.RequireSSO,
			Enabled:    true,
		},
	}
}
