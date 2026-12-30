// Package core manages Homestead's core infrastructure containers (Caddy reverse proxy).
package core

import (
	"fmt"
	"log/slog"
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

// RenderCaddyfile produces a deterministic Caddyfile from explicit enabled routes only.
// Routes are never derived from container names; apps with no routes or disabled routes
// receive no Caddy configuration. Manager lives on https://<server>.local.
func RenderCaddyfile(state system.State, apiAddr string) string {
	serverName := strings.ToLower(strings.TrimSpace(state.ServerName))
	if !system.IsValidDNSLabel(serverName) {
		serverName = system.DefaultServerName
	}
	apiTarget := normalizeLoopbackTarget(apiAddr)
	if apiTarget == "" {
		apiTarget = "127.0.0.1:8080"
	}

	ssoAddr, ssoURI, ssoHeaders := resolveSSOConfig(state.Settings.CoreProxy)
	ssoEnabled := ssoAddr != ""

	// Collect explicit enabled routes grouped by target host ("" = serverName).
	routesByHost := make(map[string][]system.Route)
	if state.Settings.CoreProxy.SSOEnabled || state.Settings.CoreProxy.AuthProvider == system.AuthProviderRauthy {
		if manifest, err := LoadCoreManifest(system.AuthProviderRauthy); err == nil {
			for _, route := range manifest.Routes {
				if route.Enabled && system.ValidateRoute(route) == nil {
					routesByHost[strings.ToLower(strings.TrimSpace(route.Host))] = append(
						routesByHost[strings.ToLower(strings.TrimSpace(route.Host))],
						route,
					)
				}
			}
		}
	}
	appNames := make([]string, 0, len(state.Apps))
	for name := range state.Apps {
		appNames = append(appNames, name)
	}
	sort.Strings(appNames)
	for _, name := range appNames {
		for _, route := range system.EffectiveRoutes(state.Apps[name]) {
			if !route.Enabled {
				continue
			}
			if err := system.ValidateRoute(route); err != nil {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(route.Host))
			if host == serverName {
				host = ""
			}
			path := system.NormalizeRoutePath(route.Path)
			if host == "" && path == "" {
				slog.Warn("skipping app route targeting server host root", "app", name, "port", route.Port)
				continue
			}
			routesByHost[host] = append(routesByHost[host], system.Route{
				Host:       host,
				Path:       path,
				Port:       route.Port,
				RequireSSO: route.RequireSSO,
				Enabled:    true,
			})
		}
	}

	var b strings.Builder
	b.WriteString("# Managed by Homestead Manager — manual edits trigger Safe Mode decoupling.\n")
	b.WriteString("{\n")
	b.WriteString("\tadmin " + CaddyAdminAddr + "\n")
	b.WriteString("\tlocal_certs\n")
	b.WriteString("\tauto_https disable_redirects\n")
	b.WriteString("}\n\n")

	// Primary Homestead Manager host + any explicit subpath routes bound to it.
	fmt.Fprintf(&b, "https://%s.local {\n", serverName)
	b.WriteString("\ttls internal\n")
	serverRoutes := routesByHost[""]
	sort.SliceStable(serverRoutes, func(i, j int) bool {
		return serverRoutes[i].Path < serverRoutes[j].Path
	})
	for _, route := range serverRoutes {
		if route.Path == "" {
			continue
		}
		target := net.JoinHostPort("127.0.0.1", strconv.Itoa(route.Port))
		writeSubpathHandle(&b, route.Path, target, ssoEnabled && route.RequireSSO, ssoAddr, ssoURI, ssoHeaders)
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

	// Isolated app host routes sorted deterministically.
	hosts := make([]string, 0, len(routesByHost))
	for host := range routesByHost {
		if host != "" {
			hosts = append(hosts, host)
		}
	}
	sort.Strings(hosts)

	for _, host := range hosts {
		hostRoutes := routesByHost[host]
		sort.SliceStable(hostRoutes, func(i, j int) bool {
			return hostRoutes[i].Path < hostRoutes[j].Path
		})
		b.WriteString("\n")
		fmt.Fprintf(&b, "https://%s.local {\n", host)
		b.WriteString("\ttls internal\n")
		var rootRoute *system.Route
		for i := range hostRoutes {
			route := hostRoutes[i]
			if route.Path == "" {
				rootRoute = &hostRoutes[i]
				continue
			}
			target := net.JoinHostPort("127.0.0.1", strconv.Itoa(route.Port))
			writeSubpathHandle(&b, route.Path, target, ssoEnabled && route.RequireSSO, ssoAddr, ssoURI, ssoHeaders)
		}
		if rootRoute != nil {
			target := net.JoinHostPort("127.0.0.1", strconv.Itoa(rootRoute.Port))
			if ssoEnabled && rootRoute.RequireSSO {
				writeForwardAuth(&b, ssoAddr, ssoURI, ssoHeaders, "\t")
			}
			fmt.Fprintf(&b, "\treverse_proxy %s {\n", target)
			b.WriteString("\t\theader_up X-Real-IP {remote_host}\n")
			b.WriteString("\t\theader_up X-Forwarded-Proto {scheme}\n")
			b.WriteString("\t}\n")
		}
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "http://%s.local {\n", host)
		b.WriteString("\tredir https://{host}{uri} 302\n")
		b.WriteString("}\n")
	}

	return b.String()
}

func writeSubpathHandle(b *strings.Builder, path, target string, useSSO bool, ssoAddr, ssoURI string, ssoHeaders []string) {
	for _, matcher := range []string{path, path + "/*"} {
		fmt.Fprintf(b, "\thandle %s {\n", matcher)
		if useSSO {
			writeForwardAuth(b, ssoAddr, ssoURI, ssoHeaders, "\t\t")
		}
		fmt.Fprintf(b, "\t\treverse_proxy %s {\n", target)
		b.WriteString("\t\t\theader_up X-Real-IP {remote_host}\n")
		b.WriteString("\t\t\theader_up X-Forwarded-Proto {scheme}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
	}
}

func resolveSSOConfig(core system.CoreProxySettings) (addr, uri string, headers []string) {
	defaultHeaders := []string{"Remote-User", "Remote-Groups", "Remote-Roles", "Remote-Email"}
	if core.SSOEnabled || core.AuthProvider == system.AuthProviderRauthy {
		if manifest, err := LoadCoreManifest(system.AuthProviderRauthy); err == nil && manifest.Provides.SSO != nil {
			sso := manifest.Provides.SSO
			hdrs := defaultHeaders
			if len(sso.CopyHeaders) > 0 {
				hdrs = sso.CopyHeaders
			}
			return sso.ForwardAuthAddr, sso.ForwardAuthURI, hdrs
		}
		return "127.0.0.1:9091", "/auth/v1/oidc/forward_auth", defaultHeaders
	}
	if core.AuthProvider == system.AuthProviderExternal && core.ExternalSSO != nil && strings.TrimSpace(core.ExternalSSO.ForwardAuthAddr) != "" {
		// Re-validate defensively so a manually edited state.json can never inject Caddy directives.
		if err := system.ValidateExternalSSOConfig(core.ExternalSSO); err != nil {
			return "", "", nil
		}
		addr = strings.TrimSpace(core.ExternalSSO.ForwardAuthAddr)
		uri = strings.TrimSpace(core.ExternalSSO.ForwardAuthURI)
		if uri == "" {
			uri = "/api/authz/forward-auth"
		}
		headers = make([]string, 0, len(core.ExternalSSO.CopyHeaders))
		for _, h := range core.ExternalSSO.CopyHeaders {
			if trimmed := strings.TrimSpace(h); trimmed != "" {
				headers = append(headers, trimmed)
			}
		}
		if len(headers) == 0 {
			headers = defaultHeaders
		}
		return addr, uri, headers
	}
	return "", "", nil
}

func writeForwardAuth(b *strings.Builder, addr, uri string, headers []string, indent string) {
	fmt.Fprintf(b, "%sforward_auth %s {\n", indent, addr)
	fmt.Fprintf(b, "%s\turi %s\n", indent, uri)
	if len(headers) > 0 {
		fmt.Fprintf(b, "%s\tcopy_headers %s\n", indent, strings.Join(headers, " "))
	}
	fmt.Fprintf(b, "%s}\n", indent)
}

// RenderComposeYAML renders the bundled Caddy Compose template with resolved host paths.
// Host networking lets Caddy bind :80/:443 and proxy loopback ports without NAT hairpins
// while preserving real client source IPs and requiring zero Docker socket mount.
func RenderComposeYAML(dataDir string) string {
	raw, err := coreCatalog.ReadFile("catalog/caddy/docker-compose.yml")
	if err != nil {
		panic("missing embedded caddy compose template: " + err.Error())
	}
	return substituteEnv(string(raw), map[string]string{
		"HOMESTEAD_DATA_DIR": CaddyDir(dataDir),
	})
}
