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
	server      *http.Server
	state       *system.StateStore
	lanAccess   *LANAccess
	adminProxy  *httputil.ReverseProxy
	localSuffix string
}

// SetLocalSuffix configures an optional suffix (e.g. "-dev") appended to routed .local labels.
func (proxy *Proxy) SetLocalSuffix(suffix string) {
	proxy.localSuffix = strings.ToLower(strings.TrimSpace(suffix))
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
	adminProxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			stripUntrustedProxyHeaders(pr.In, pr.Out)
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeServiceError(w, http.StatusBadGateway, "Homestead Manager API is unavailable")
		},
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
	serverHost := system.ApplyLocalSuffix(serverName, proxy.localSuffix)
	hostIP, hostIsIP := parseRequestIP(host)
	adminHost := host == serverHost+".local"
	legacyAdminHost := host == "settings."+serverHost+".local"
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
			target := url.URL{Scheme: "http", Host: serverHost + ".local", Path: path, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, target.String(), http.StatusFound)
			return
		}
		if adminHost {
			if name, route, ok := matchRoute(state, "", r.URL.Path, proxy.localSuffix); ok && route.Path != "" {
				proxy.forwardToRoute(w, r, name, route)
				return
			}
		}
		proxy.adminProxy.ServeHTTP(w, r)
		return
	}
	if strings.HasSuffix(host, ".local") {
		hostLabel := strings.TrimSuffix(host, ".local")
		if name, route, ok := matchRoute(state, hostLabel, r.URL.Path, proxy.localSuffix); ok {
			proxy.forwardToRoute(w, r, name, route)
			return
		}
	}
	writeServiceError(w, http.StatusNotFound, "unknown host")
}

// matchRoute finds the most specific enabled explicit route matching hostLabel and requestPath.
// Subpath routes match exact path or path+"/*"; root routes match any path on that host.
func matchRoute(state system.State, hostLabel, requestPath string, localSuffix ...string) (string, system.Route, bool) {
	suffix := ""
	if len(localSuffix) > 0 {
		suffix = localSuffix[0]
	}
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
			} else if rHost != "" {
				rHost = system.ApplyLocalSuffix(rHost, suffix)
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
			if len(rPath) > bestLen || (len(rPath) == bestLen && route.RequireSSO && !bestRoute.RequireSSO) {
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
	proxyHandler := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			stripUntrustedProxyHeaders(pr.In, pr.Out)
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeServiceError(w, http.StatusBadGateway, "app "+appName+" is unavailable")
		},
	}
	proxyHandler.ServeHTTP(w, r)
}

// stripUntrustedProxyHeaders removes spoofable upstream identity/proxy headers on the plain-HTTP
// fallback proxy and pins X-Real-IP and X-Forwarded-Proto to the actual socket peer.
func stripUntrustedProxyHeaders(in, out *http.Request) {
	for key := range out.Header {
		if strings.HasPrefix(strings.ToLower(key), "remote-") {
			out.Header.Del(key)
		}
	}
	out.Header.Del("X-Forwarded-Proto")
	out.Header.Del("X-Forwarded-Host")
	out.Header.Del("X-Forwarded-For")
	out.Header.Del("X-Real-IP")
	if host, _, err := net.SplitHostPort(in.RemoteAddr); err == nil && host != "" {
		out.Header.Set("X-Real-IP", host)
	}
	out.Header.Set("X-Forwarded-Proto", "http")
}
