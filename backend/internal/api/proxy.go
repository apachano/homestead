package api

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"homestead/internal/system"
)

// Proxy routes .local domains to loopback application ports.
type Proxy struct {
	server     *http.Server
	state      *system.StateStore
	lanAccess  *LANAccess
	adminProxy *httputil.ReverseProxy
}

// NewProxy creates the reverse proxy server forwarding admin requests to apiAddr (default 127.0.0.1:8080).
func NewProxy(address string, state *system.StateStore, access *LANAccess, apiAddr ...string) (*Proxy, error) {
	if state == nil {
		return nil, fmt.Errorf("state store cannot be nil")
	}
	if access == nil {
		return nil, fmt.Errorf("LAN access checker cannot be nil")
	}
	targetAddr := "127.0.0.1:8080"
	if len(apiAddr) > 0 && apiAddr[0] != "" {
		targetAddr = normalizeLoopbackTarget(apiAddr[0])
	}
	target, err := url.Parse("http://" + targetAddr)
	if err != nil {
		return nil, fmt.Errorf("parse admin proxy target: %w", err)
	}
	adminProxy := httputil.NewSingleHostReverseProxy(target)
	origAdminDirector := adminProxy.Director
	adminProxy.Director = func(out *http.Request) {
		origAdminDirector(out)
		stripUntrustedProxyHeaders(out)
	}
	adminProxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		writeServiceError(w, http.StatusBadGateway, "Homestead Manager API is unavailable")
	}
	proxy := &Proxy{
		state:      state,
		lanAccess:  access,
		adminProxy: adminProxy,
	}
	proxy.server = &http.Server{
		Addr:              address,
		Handler:           http.HandlerFunc(proxy.serve),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	return proxy, nil
}

// normalizeLoopbackTarget maps wildcard bind addresses (:8080, 0.0.0.0:8080, [::]:8080) to 127.0.0.1.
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

// ListenAndServe starts the proxy listener.
func (proxy *Proxy) ListenAndServe() error {
	return proxy.server.ListenAndServe()
}

// Serve accepts incoming connections on an already-bound listener.
func (proxy *Proxy) Serve(listener net.Listener) error {
	return proxy.server.Serve(listener)
}

// Shutdown gracefully stops the proxy.
func (proxy *Proxy) Shutdown(ctx context.Context) error {
	return proxy.server.Shutdown(ctx)
}

// serve selects the local admin UI, legacy settings redirect, or isolated app route.
func (proxy *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	host := requestHostname(r.Host)
	state := proxy.state.Snapshot()
	serverName := state.ServerName
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	hostIP, hostIsIP := parseRequestIP(host)
	adminHost := host == serverName+".local"
	legacyAdminHost := host == "settings."+serverName+".local"
	if adminHost || legacyAdminHost || hostIsIP {
		networks, err := proxy.lanAccess.networks()
		if err != nil {
			writeInternalError(w, err)
			return
		}
		if hostIsIP && !isLocalLANIP(hostIP, networks) {
			writeServiceError(w, http.StatusNotFound, "unknown host")
			return
		}
		allowed := allowLANAdminRequest(host, r.RemoteAddr, adminHost || legacyAdminHost, networks)
		if !allowed {
			writeServiceError(w, http.StatusForbidden, "admin access is restricted to the server's private LAN")
			return
		}
		if legacyAdminHost {
			path := r.URL.Path
			if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
				path = "/"
			}
			target := url.URL{Scheme: "http", Host: serverName + ".local", Path: path, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, target.String(), http.StatusFound)
			return
		}
		if adminHost {
			if name, route, ok := matchRoute(state, "", r.URL.Path); ok && route.Path != "" {
				proxy.forwardToRoute(w, r, name, route)
				return
			}
		}
		proxy.adminProxy.ServeHTTP(w, r)
		return
	}
	if strings.HasSuffix(host, ".local") {
		hostLabel := strings.TrimSuffix(host, ".local")
		if name, route, ok := matchRoute(state, hostLabel, r.URL.Path); ok {
			proxy.forwardToRoute(w, r, name, route)
			return
		}
	}
	writeServiceError(w, http.StatusNotFound, "unknown host")
}

// matchRoute finds the most specific enabled explicit route matching hostLabel and requestPath.
// Subpath routes match exact path or path+"/*"; root routes match any path on that host.
func matchRoute(state system.State, hostLabel, requestPath string) (string, system.Route, bool) {
	serverName := strings.ToLower(strings.TrimSpace(state.ServerName))
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	var bestName string
	var bestRoute system.Route
	bestLen := -1
	for name, app := range state.Apps {
		for _, route := range system.EffectiveRoutes(app) {
			if !route.Enabled || system.ValidateRoute(route) != nil {
				continue
			}
			rHost := strings.ToLower(strings.TrimSpace(route.Host))
			if rHost == serverName {
				rHost = ""
			}
			if rHost != hostLabel {
				continue
			}
			rPath := system.NormalizeRoutePath(route.Path)
			if rHost == "" && rPath == "" {
				slog.Warn("skipping app route targeting server host root", "app", name, "port", route.Port)
				continue
			}
			if rPath != "" && requestPath != rPath && !strings.HasPrefix(requestPath, rPath+"/") {
				continue
			}
			if len(rPath) > bestLen {
				bestName = name
				bestRoute = system.Route{Host: rHost, Path: rPath, Port: route.Port, RequireSSO: route.RequireSSO, Enabled: true}
				bestLen = len(rPath)
			}
		}
	}
	return bestName, bestRoute, bestLen >= 0
}

func (proxy *Proxy) forwardToRoute(w http.ResponseWriter, r *http.Request, appName string, route system.Route) {
	// Fail closed in plain-HTTP fallback mode because Caddy forward-auth is not running.
	if route.RequireSSO {
		writeServiceError(w, http.StatusServiceUnavailable, "app "+appName+" requires SSO; re-enable the Caddy reverse proxy to access it")
		return
	}
	target, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(route.Port))
	if err != nil {
		writeServiceError(w, http.StatusBadGateway, "invalid app route")
		return
	}
	proxyHandler := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxyHandler.Director
	proxyHandler.Director = func(out *http.Request) {
		origDirector(out)
		stripUntrustedProxyHeaders(out)
	}
	proxyHandler.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		writeServiceError(w, http.StatusBadGateway, "app "+appName+" is unavailable")
	}
	proxyHandler.ServeHTTP(w, r)
}

// stripUntrustedProxyHeaders removes spoofable upstream identity/proxy headers on the plain-HTTP
// fallback proxy and pins X-Real-IP and X-Forwarded-Proto to the actual socket peer.
func stripUntrustedProxyHeaders(r *http.Request) {
	for key := range r.Header {
		if strings.HasPrefix(strings.ToLower(key), "remote-") {
			r.Header.Del(key)
		}
	}
	r.Header.Del("X-Forwarded-Proto")
	r.Header.Del("X-Forwarded-Host")
	r.Header.Del("X-Forwarded-For")
	r.Header.Del("X-Real-IP")
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		r.Header.Set("X-Real-IP", host)
	}
	r.Header.Set("X-Forwarded-Proto", "http")
}
