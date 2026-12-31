package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"homestead/internal/system"
)

const proxyWatchdogInterval = 10 * time.Second

// selectRecoveryBindAddrs returns non-loopback private IPv4 bind addresses for the LAN recovery
// listener on the API port. Wildcard API binds return nil because the primary listener already
// serves LAN peers.
func selectRecoveryBindAddrs(apiAddr string, ifaceAddrs []netip.Addr) []string {
	host, port, err := net.SplitHostPort(apiAddr)
	if err != nil || port == "" {
		return nil
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return nil
	}
	if parsed, err := netip.ParseAddr(host); err == nil && !parsed.IsLoopback() {
		return nil
	}
	seen := make(map[string]struct{}, len(ifaceAddrs))
	out := make([]string, 0, len(ifaceAddrs))
	for _, addr := range ifaceAddrs {
		addr = addr.Unmap()
		if !addr.Is4() || addr.IsLoopback() || !addr.IsPrivate() {
			continue
		}
		target := net.JoinHostPort(addr.String(), port)
		if _, exists := seen[target]; exists {
			continue
		}
		seen[target] = struct{}{}
		out = append(out, target)
	}
	return out
}

// localLANIPv4Addrs enumerates up, non-loopback private IPv4 addresses on local interfaces.
func localLANIPv4Addrs() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			if ipNet, ok := raw.(*net.IPNet); ok {
				if parsed, ok := netip.AddrFromSlice(ipNet.IP); ok {
					out = append(out, parsed)
				}
			}
		}
	}
	return out
}

// lanOnlyRecoveryHandler restricts recovery-port requests to private LAN/loopback peers.
func lanOnlyRecoveryHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ip = ip.Unmap()
		if !ip.IsLoopback() && !ip.IsPrivate() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// recoveryManager manages opportunistic :80 proxy reclaim and LAN-only :8080 recovery listeners.
type recoveryManager struct {
	apiAddr       string
	handler       http.Handler
	stateStore    *system.StateStore
	isProxyActive func() bool
	isCaddyActive func() bool
	startGoProxy  func() error

	mu      sync.Mutex
	servers map[string]*http.Server
}

func newRecoveryManager(
	apiAddr string,
	handler http.Handler,
	stateStore *system.StateStore,
	isProxyActive func() bool,
	startGoProxy func() error,
) *recoveryManager {
	return &recoveryManager{
		apiAddr:       apiAddr,
		handler:       handler,
		stateStore:    stateStore,
		isProxyActive: isProxyActive,
		startGoProxy:  startGoProxy,
		servers:       make(map[string]*http.Server),
	}
}

// shouldServeRecovery reports whether the LAN recovery listener should be active.
func shouldServeRecovery(core system.CoreProxySettings, proxyActive bool, caddyActive bool) bool {
	core = system.NormalizeCoreProxy(core)
	if core.ProxyMode == system.ProxyModeExternal {
		return true
	}
	if core.ProxyMode == system.ProxyModeCaddy {
		return !proxyActive && !caddyActive
	}
	return core.ProxyMode == system.ProxyModeBuiltin && !proxyActive
}

// Reconcile opportunistically reclaims Go's fallback proxy when appropriate (never fighting
// external mode or an enabled Caddy) and starts/stops the LAN-only recovery listener.
func (rm *recoveryManager) Reconcile() {
	core := system.NormalizeCoreProxy(rm.stateStore.Snapshot().Settings.CoreProxy)
	if core.ProxyMode == system.ProxyModeBuiltin && !rm.isProxyActive() {
		if err := rm.startGoProxy(); err != nil {
			slog.Debug("fallback proxy reclaim skipped; listener still busy", "error", err)
		} else {
			slog.Info("reclaimed built-in HTTP fallback proxy")
		}
	}

	caddyActive := rm.isCaddyActive != nil && rm.isCaddyActive()
	wantRecovery := shouldServeRecovery(core, rm.isProxyActive(), caddyActive)
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if !wantRecovery {
		rm.stopAllLocked()
		return
	}
	addrs := selectRecoveryBindAddrs(rm.apiAddr, localLANIPv4Addrs())
	wantSet := make(map[string]struct{}, len(addrs))
	for _, addr := range addrs {
		wantSet[addr] = struct{}{}
		if _, running := rm.servers[addr]; running {
			continue
		}
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			slog.Warn("could not start LAN recovery listener", "address", addr, "error", err)
			continue
		}
		srv := &http.Server{
			Addr:              addr,
			Handler:           lanOnlyRecoveryHandler(rm.handler),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}
		rm.servers[addr] = srv
		go func(target string, s *http.Server, l net.Listener) {
			slog.Info("LAN recovery listener started", "address", target)
			if err := s.Serve(l); err != nil && err != http.ErrServerClosed {
				slog.Warn("LAN recovery listener stopped", "address", target, "error", err)
				rm.mu.Lock()
				if rm.servers[target] == s {
					delete(rm.servers, target)
				}
				rm.mu.Unlock()
			}
		}(addr, srv, listener)
	}
	for addr, srv := range rm.servers {
		if _, keep := wantSet[addr]; !keep {
			go func(s *http.Server) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = s.Shutdown(ctx)
			}(srv)
			delete(rm.servers, addr)
			slog.Info("LAN recovery listener stopped", "address", addr)
		}
	}
}

// Run loops until ctx is canceled, reconciling fallback ownership and recovery listeners periodically.
func (rm *recoveryManager) Run(ctx context.Context) {
	ticker := time.NewTicker(proxyWatchdogInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rm.Reconcile()
		}
	}
}

// Shutdown gracefully stops all active LAN recovery listeners.
func (rm *recoveryManager) Shutdown(ctx context.Context) {
	rm.mu.Lock()
	servers := make([]*http.Server, 0, len(rm.servers))
	for addr, srv := range rm.servers {
		servers = append(servers, srv)
		delete(rm.servers, addr)
	}
	rm.mu.Unlock()
	for _, srv := range servers {
		_ = srv.Shutdown(ctx)
	}
}

func (rm *recoveryManager) stopAllLocked() {
	for addr, srv := range rm.servers {
		go func(s *http.Server) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.Shutdown(ctx)
		}(srv)
		delete(rm.servers, addr)
	}
}
