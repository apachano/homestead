// Package core manages Homestead's core infrastructure containers (Caddy reverse proxy).
package core

import (
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"homestead/internal/system"
)

const (
	// CaddyImage is the pinned upstream Caddy image used for local HTTPS and reverse proxying.
	CaddyImage = "caddy:2.10-alpine"
	// CaddyContainerName is the reserved container name for the core reverse proxy.
	CaddyContainerName = "homestead-caddy"
	// CaddyAdminAddr is Caddy's loopback-only admin API address used for readiness and reloads.
	CaddyAdminAddr = "127.0.0.1:2019"
)

// CaddyDir returns the persistent core proxy directory under DataDir.
func CaddyDir(dataDir string) string {
	return filepath.Join(dataDir, "core")
}

// CaddyfilePath returns the absolute path to the generated Caddyfile.
func CaddyfilePath(dataDir string) string {
	return filepath.Join(CaddyDir(dataDir), "Caddyfile")
}

// ComposePath returns the absolute path to the generated Caddy Compose file.
func ComposePath(dataDir string) string {
	return filepath.Join(CaddyDir(dataDir), "docker-compose.yml")
}

// RootCAPath returns the absolute path to Caddy's public local root CA certificate.
func RootCAPath(dataDir string) string {
	return filepath.Join(CaddyDir(dataDir), "caddy-data", "caddy", "pki", "authorities", "local", "root.crt")
}

// normalizeLoopbackTarget rewrites wildcard bind addresses (:8080, 0.0.0.0:8080, [::]:8080) to 127.0.0.1.
func normalizeLoopbackTarget(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return net.JoinHostPort(host, port)
}

// RenderCaddyfile produces a deterministic Caddyfile for Homestead Manager and isolated apps.
// Apps stay isolated on https://<app>.local; Manager lives on https://<server>.local;
// legacy settings.<server>.local redirects cleanly to https://<server>.local.
func RenderCaddyfile(state system.State, apiAddr string) string {
	serverName := strings.ToLower(strings.TrimSpace(state.ServerName))
	if !system.IsValidDNSLabel(serverName) {
		serverName = system.DefaultServerName
	}
	apiTarget := normalizeLoopbackTarget(apiAddr)
	if apiTarget == "" {
		apiTarget = "127.0.0.1:8080"
	}

	var b strings.Builder
	b.WriteString("# Managed by Homestead Manager — manual edits trigger Safe Mode decoupling.\n")
	b.WriteString("{\n")
	b.WriteString("\tadmin " + CaddyAdminAddr + "\n")
	b.WriteString("\tlocal_certs\n")
	b.WriteString("\tauto_https disable_redirects\n")
	b.WriteString("}\n\n")

	// Resolve SSO provider settings (managed Authelia or user-provided external forward_auth).
	ssoAddr, ssoURI, ssoHeaders, ssoPortalDomain := resolveSSOConfig(state.Settings.CoreProxy)
	ssoEnabled := ssoAddr != ""

	// Primary Homestead Manager UI + API.
	fmt.Fprintf(&b, "https://%s.local {\n", serverName)
	b.WriteString("\ttls internal\n")
	if (state.Settings.CoreProxy.AutheliaEnabled || state.Settings.CoreProxy.AuthProvider == system.AuthProviderAuthelia) && ssoPortalDomain == "" {
		// Serve Authelia on the same single-label .local hostname so browsers and
		// Linux nss-mdns (mdns4_minimal) resolve it reliably without multi-label .local issues.
		b.WriteString("\thandle /auth {\n")
		fmt.Fprintf(&b, "\t\treverse_proxy %s {\n", AutheliaAddr)
		b.WriteString("\t\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
		b.WriteString("\thandle /auth/* {\n")
		fmt.Fprintf(&b, "\t\treverse_proxy %s {\n", AutheliaAddr)
		b.WriteString("\t\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
	}
	if ssoEnabled {
		b.WriteString("\thandle /api/auth/sso/login {\n")
		writeForwardAuth(&b, ssoAddr, ssoURI, ssoHeaders, "\t\t")
		fmt.Fprintf(&b, "\t\treverse_proxy %s {\n", apiTarget)
		b.WriteString("\t\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
	}
	fmt.Fprintf(&b, "\treverse_proxy %s {\n", apiTarget)
	b.WriteString("\t\theader_up X-Real-IP {remote_host}\n")
	b.WriteString("\t\theader_up X-Forwarded-Proto {scheme}\n")
	b.WriteString("\t}\n")
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "http://%s.local {\n", serverName)
	b.WriteString("\tredir https://{host}{uri} 302\n")
	b.WriteString("}\n\n")

	// Legacy settings.<server>.local bookmark redirect.
	fmt.Fprintf(&b, "https://settings.%s.local {\n", serverName)
	b.WriteString("\ttls internal\n")
	fmt.Fprintf(&b, "\tredir https://%s.local{uri} 302\n", serverName)
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "http://settings.%s.local {\n", serverName)
	fmt.Fprintf(&b, "\tredir https://%s.local{uri} 302\n", serverName)
	b.WriteString("}\n")

	// External SSO portal subdomain redirect/route (built-in Authelia runs under /auth).
	if state.Settings.CoreProxy.AuthProvider == system.AuthProviderExternal && ssoPortalDomain != "" {
		b.WriteString("\n")
		fmt.Fprintf(&b, "https://%s.%s.local {\n", ssoPortalDomain, serverName)
		b.WriteString("\ttls internal\n")
		fmt.Fprintf(&b, "\treverse_proxy %s {\n", AutheliaAddr)
		b.WriteString("\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t}\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "http://%s.%s.local {\n", ssoPortalDomain, serverName)
		b.WriteString("\tredir https://{host}{uri} 302\n")
		b.WriteString("}\n")
	}

	// Isolated app routes sorted deterministically by app name.
	appNames := make([]string, 0, len(state.Apps))
	for name := range state.Apps {
		appNames = append(appNames, name)
	}
	sort.Strings(appNames)

	for _, name := range appNames {
		app := state.Apps[name]
		domain := strings.ToLower(strings.TrimSpace(app.Domain))
		if !system.IsValidDNSLabel(domain) || domain == serverName || app.Port < 1 || app.Port > 65535 {
			continue
		}
		target := net.JoinHostPort("127.0.0.1", strconv.Itoa(app.Port))
		b.WriteString("\n")
		fmt.Fprintf(&b, "https://%s.local {\n", domain)
		b.WriteString("\ttls internal\n")
		if ssoEnabled && app.RequireSSO {
			writeForwardAuth(&b, ssoAddr, ssoURI, ssoHeaders, "\t")
		}
		fmt.Fprintf(&b, "\treverse_proxy %s {\n", target)
		b.WriteString("\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t}\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "http://%s.local {\n", domain)
		b.WriteString("\tredir https://{host}{uri} 302\n")
		b.WriteString("}\n")
	}

	return b.String()
}

func resolveSSOConfig(core system.CoreProxySettings) (addr, uri string, headers []string, portal string) {
	defaultHeaders := []string{"Remote-User", "Remote-Groups", "Remote-Name", "Remote-Email"}
	if core.AutheliaEnabled || core.AuthProvider == system.AuthProviderAuthelia {
		return AutheliaAddr, "/auth/api/authz/forward-auth", defaultHeaders, ""
	}
	if core.AuthProvider == system.AuthProviderExternal && core.ExternalSSO != nil && strings.TrimSpace(core.ExternalSSO.ForwardAuthAddr) != "" {
		addr = strings.TrimSpace(core.ExternalSSO.ForwardAuthAddr)
		uri = strings.TrimSpace(core.ExternalSSO.ForwardAuthURI)
		if uri == "" {
			uri = "/api/authz/forward-auth"
		}
		headers = core.ExternalSSO.CopyHeaders
		if len(headers) == 0 {
			headers = defaultHeaders
		}
		portal = strings.TrimSpace(core.ExternalSSO.PortalDomain)
		return addr, uri, headers, portal
	}
	return "", "", nil, ""
}

func writeForwardAuth(b *strings.Builder, addr, uri string, headers []string, indent string) {
	fmt.Fprintf(b, "%sforward_auth %s {\n", indent, addr)
	fmt.Fprintf(b, "%s\turi %s\n", indent, uri)
	if len(headers) > 0 {
		fmt.Fprintf(b, "%s\tcopy_headers %s\n", indent, strings.Join(headers, " "))
	}
	fmt.Fprintf(b, "%s}\n", indent)
}

// RenderComposeYAML renders the embedded Compose template for Caddy with resolved host paths.
// Host networking lets Caddy bind :80/:443 and proxy loopback ports without NAT hairpins
// while preserving real client source IPs and requiring zero Docker socket mount.
func RenderComposeYAML(dataDir string) string {
	return renderTemplate("templates/caddy/docker-compose.yml", map[string]string{
		"HOMESTEAD_CADDY_DIR": CaddyDir(dataDir),
	})
}
