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
	if ssoEnabled {
		b.WriteString("\thandle /api/auth/sso/login {\n")
		writeForwardAuth(&b, ssoAddr, ssoURI, ssoHeaders)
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

	// Managed Authelia SSO portal (when using built-in Authelia).
	if state.Settings.CoreProxy.AutheliaEnabled && ssoPortalDomain != "" {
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
			writeForwardAuth(&b, ssoAddr, ssoURI, ssoHeaders)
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
		return AutheliaAddr, "/api/authz/forward-auth", defaultHeaders, "auth"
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

func writeForwardAuth(b *strings.Builder, addr, uri string, headers []string) {
	fmt.Fprintf(b, "\tforward_auth %s {\n", addr)
	fmt.Fprintf(b, "\t\turi %s\n", uri)
	if len(headers) > 0 {
		fmt.Fprintf(b, "\t\tcopy_headers %s\n", strings.Join(headers, " "))
	}
	b.WriteString("\t}\n")
}

// RenderComposeYAML generates the Manager-owned Compose definition for Caddy.
// Host networking lets Caddy bind :80/:443 and proxy loopback ports without NAT hairpins
// while preserving real client source IPs and requiring zero Docker socket mount.
func RenderComposeYAML(dataDir string) string {
	caddyfile := CaddyfilePath(dataDir)
	dataVolume := filepath.Join(CaddyDir(dataDir), "caddy-data")
	configVolume := filepath.Join(CaddyDir(dataDir), "caddy-config")
	var b strings.Builder
	b.WriteString("services:\n")
	b.WriteString("  caddy:\n")
	b.WriteString("    image: " + CaddyImage + "\n")
	b.WriteString("    container_name: " + CaddyContainerName + "\n")
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    network_mode: host\n")
	b.WriteString("    security_opt:\n")
	b.WriteString("      - no-new-privileges:true\n")
	b.WriteString("    labels:\n")
	b.WriteString("      io.appliance.managed: \"true\"\n")
	b.WriteString("      io.appliance.role: \"core-proxy\"\n")
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %q\n", caddyfile+":/etc/caddy/Caddyfile:ro")
	fmt.Fprintf(&b, "      - %q\n", dataVolume+":/data")
	fmt.Fprintf(&b, "      - %q\n", configVolume+":/config")
	return b.String()
}
