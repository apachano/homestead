package api

import (
	"context"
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
	server *http.Server
	state  *system.StateStore
}

// NewProxy creates the reverse proxy server.
func NewProxy(address string, state *system.StateStore) *Proxy {
	proxy := &Proxy{state: state}
	proxy.server = &http.Server{
		Addr:              address,
		Handler:           http.HandlerFunc(proxy.serve),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return proxy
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
	hostIP := net.ParseIP(host)
	adminHost := host == "settings."+state.ServerName+".local" || (host == "appliance.local" && !state.IsConfigured)
	if adminHost || (hostIP != nil && hostIP.IsPrivate()) {
		allowed, err := isLANAdminRequest(host, r.RemoteAddr)
		if err != nil {
			writeServiceError(w, http.StatusInternalServerError, "could not verify LAN access")
			return
		}
		if !allowed {
			writeServiceError(w, http.StatusForbidden, "admin access is restricted to the server's private LAN")
			return
		}
		target, _ := url.Parse("http://127.0.0.1:8080")
		httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
		return
	}
	if state.IsConfigured && host == state.ServerName+".local" {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Homestead</title><h1>Homestead Manager</h1><p>Use <b>settings." + state.ServerName + ".local</b> for administration.</p>"))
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
