package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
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

// Shutdown gracefully stops the proxy.
func (proxy *Proxy) Shutdown(ctx context.Context) error {
	return proxy.server.Shutdown(ctx)
}

// serve selects the local admin UI, placeholder portal, or registered app route.
func (proxy *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	host := requestHostname(r.Host)
	state := proxy.state.Snapshot()
	serverName := state.ServerName
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	hostIP, hostIsIP := parseRequestIP(host)
	adminHost := host == "settings."+serverName+".local"
	if adminHost || hostIsIP {
		networks, err := proxy.lanAccess.networks()
		if err != nil {
			writeInternalError(w, err)
			return
		}
		if hostIsIP && !isLocalLANIP(hostIP, networks) {
			writeServiceError(w, http.StatusNotFound, "unknown host")
			return
		}
		allowed := allowLANAdminRequest(host, r.RemoteAddr, adminHost, networks)
		if !allowed {
			writeServiceError(w, http.StatusForbidden, "admin access is restricted to the server's private LAN")
			return
		}
		proxy.adminProxy.ServeHTTP(w, r)
		return
	}
	if host == serverName+".local" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><title>Homestead</title><h1>Homestead Manager</h1><p>Use <b>settings." + serverName + ".local</b> for administration.</p>"))
		return
	}
	for name, app := range state.Apps {
		if host == app.Domain+".local" {
			target, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(app.Port))
			if err != nil {
				writeServiceError(w, http.StatusBadGateway, "invalid app route")
				return
			}
			proxyHandler := httputil.NewSingleHostReverseProxy(target)
			proxyHandler.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
				writeServiceError(w, http.StatusBadGateway, "app "+name+" is unavailable")
			}
			proxyHandler.ServeHTTP(w, r)
			return
		}
	}
	writeServiceError(w, http.StatusNotFound, "unknown host")
}
