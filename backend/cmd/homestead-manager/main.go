// Package main wires and runs the Homestead Manager services.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"homestead/internal/api"
	"homestead/internal/auth"
	"homestead/internal/buildinfo"
	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/core"
	"homestead/internal/docker"
	"homestead/internal/mdns"
	"homestead/internal/system"
	"homestead/internal/updater"
)

// main loads configuration, starts the API and proxy, and shuts down on signals.
func main() {
	showVersion := flag.Bool("version", false, "print build version metadata as JSON and exit")
	resetAuth := flag.Bool("reset-auth", false, "reset local admin password and revoke all sessions, then exit")
	flag.Parse()
	if *showVersion {
		encoder := json.NewEncoder(os.Stdout)
		_ = encoder.Encode(buildinfo.Current())
		return
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	configureLogger(cfg.LogLevel)
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		slog.Error("could not create data directory", "error", err)
		os.Exit(1)
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
		slog.Error("could not secure data directory", "error", err)
		os.Exit(1)
	}

	stateStore, err := system.NewStateStore(filepath.Join(cfg.DataDir, "state.json"))
	if err != nil {
		slog.Error("could not load state", "error", err)
		os.Exit(1)
	}
	authStore, err := auth.NewStore(filepath.Join(cfg.DataDir, "auth.json"))
	if err != nil {
		slog.Error("could not load auth store", "error", err)
		os.Exit(1)
	}
	if *resetAuth {
		if err := authStore.Reset(); err != nil {
			slog.Error("could not reset auth store", "error", err)
			os.Exit(1)
		}
		if err := stateStore.SetAuthInitialized(false); err != nil {
			slog.Error("could not update auth initialized state", "error", err)
			os.Exit(1)
		}
		slog.Info("local admin authentication reset; visit the web UI to configure a new password")
		return
	}

	manager := compose.NewManager(cfg, stateStore)
	manager.RecoverStuckStates()
	coreManager := core.NewManager(cfg, stateStore)
	var mdnsServer *mdns.Server
	if cfg.MDNSEnabled {
		started, mdnsErr := mdns.Start(cfg.MDNSInterface, stateStore.Snapshot(), cfg.LocalSuffix)
		if mdnsErr != nil {
			slog.Warn("could not start mDNS responder; continuing without .local broadcasts", "error", mdnsErr)
		} else {
			mdnsServer = started
			slog.Info("mDNS responder started", "interface", mdnsServer.InterfaceName(), "hostnames", mdnsServer.Hostnames())
		}
	}
	stateStore.SetOnChange(func(snapshot system.State) {
		if mdnsServer != nil {
			mdnsServer.SyncState(snapshot)
		}
		coreManager.SyncConfig(snapshot)
	})
	lanAccess := api.NewLANAccess(cfg, nil)
	router, err := api.NewRouter(cfg, stateStore, manager, lanAccess)
	if err != nil {
		slog.Error("could not load marketplace catalog", "error", err)
		os.Exit(1)
	}
	router.ConfigureCore(coreManager)
	router.ConfigureAuth(authStore)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	updaterClient := updater.NewSocketClient(cfg.UpdaterSocket)
	snapshot := stateStore.Snapshot()
	managerInterval := cfg.UpdateCheckInterval
	if parsed, parseErr := system.ParseCheckInterval(snapshot.Settings.ManagerUpdateCheckInterval); parseErr == nil {
		managerInterval = parsed
	}
	containerInterval := docker.DefaultContainerUpdateCheckInterval
	if snapshot.Settings.ContainerUpdateCheckInterval == "off" {
		containerInterval = 0
	} else if parsed, parseErr := system.ParseCheckInterval(snapshot.Settings.ContainerUpdateCheckInterval); parseErr == nil {
		containerInterval = parsed
	}
	var checker *updater.Checker
	if cfg.UpdateEnabled {
		activeChannel := cfg.UpdateChannel
		manifestURL := cfg.UpdateManifestURL
		if saved := snapshot.UpdateChannel; saved == "stable" || saved == "beta" {
			activeChannel = saved
			if config.IsDefaultManifestURL(manifestURL) {
				manifestURL = config.DefaultManifestURLForChannel(saved)
			}
		}
		checker = updater.NewChecker(updater.CheckerOptions{
			CurrentVersion: buildinfo.Version,
			Channel:        activeChannel,
			ManifestURL:    manifestURL,
			Interval:       managerInterval,
		})
		go checker.Run(ctx)
	}
	router.ConfigureUpdates(updaterClient, checker)
	router.StartContainerUpdateScheduler(ctx, containerInterval)

	router.Static(api.StaticFS())

	server := &http.Server{
		Addr:              cfg.APIAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	serverErrs := make(chan error, 2)
	go func() {
		slog.Info("Homestead Manager listening", "address", cfg.APIAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("API server stopped", "error", err)
			serverErrs <- err
		}
	}()

	var proxyMu sync.Mutex
	var activeProxy *api.Proxy
	var activeListener net.Listener
	startGoProxy := func() error {
		proxyMu.Lock()
		defer proxyMu.Unlock()
		if activeProxy != nil {
			return nil
		}
		nextProxy, proxyErr := api.NewProxy(cfg.ProxyAddr, stateStore, lanAccess, cfg.APIAddr)
		if proxyErr != nil {
			return proxyErr
		}
		nextProxy.SetLocalSuffix(cfg.LocalSuffix)
		listener, listenErr := net.Listen("tcp", cfg.ProxyAddr)
		if listenErr != nil {
			return fmt.Errorf("bind proxy listener %s: %w", cfg.ProxyAddr, listenErr)
		}
		activeProxy = nextProxy
		activeListener = listener
		go func(p *api.Proxy, l net.Listener) {
			slog.Info("Homestead proxy listening", "address", cfg.ProxyAddr)
			if serveErr := p.Serve(l); serveErr != nil && serveErr != http.ErrServerClosed {
				proxyMu.Lock()
				stillActive := activeProxy == p
				if stillActive {
					activeProxy = nil
					activeListener = nil
				}
				proxyMu.Unlock()
				if stillActive {
					slog.Error("proxy server stopped", "error", serveErr)
					serverErrs <- serveErr
				}
			}
		}(nextProxy, listener)
		return nil
	}
	stopGoProxy := func(shutdownCtx context.Context) error {
		proxyMu.Lock()
		current := activeProxy
		listener := activeListener
		activeProxy = nil
		activeListener = nil
		proxyMu.Unlock()
		if current == nil {
			return nil
		}
		// Close the listening socket immediately so Caddy can bind :80 without deadlocking
		// when this handoff is triggered by an HTTP request served through the Go proxy itself.
		if listener != nil {
			_ = listener.Close()
		}
		go func() {
			drainCtx, cancel := context.WithTimeout(context.WithoutCancel(shutdownCtx), 5*time.Second)
			defer cancel()
			if err := current.Shutdown(drainCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
				slog.Warn("could not drain built-in proxy connections during handoff", "error", err)
			}
		}()
		return nil
	}
	coreManager.SetProxyHandoff(stopGoProxy, startGoProxy)
	isGoProxyActive := func() bool {
		proxyMu.Lock()
		defer proxyMu.Unlock()
		return activeProxy != nil
	}
	var caddyStartupFailed bool
	recovery := newRecoveryManager(cfg.APIAddr, router, stateStore, isGoProxyActive, startGoProxy)
	recovery.isCaddyActive = func() bool {
		snap := system.NormalizeCoreProxy(stateStore.Snapshot().Settings.CoreProxy)
		return snap.ProxyMode == system.ProxyModeCaddy && snap.Enabled && !snap.Decoupled && !caddyStartupFailed
	}

	// Reconcile persisted proxy ownership at startup: start Caddy when enabled and not decoupled,
	// or bind the built-in Go proxy synchronously otherwise. External mode skips :80 entirely and
	// exposes the LAN-only recovery listener on the API port instead.
	coreSnap := system.NormalizeCoreProxy(stateStore.Snapshot().Settings.CoreProxy)
	if coreSnap.ProxyMode == system.ProxyModeCaddy && coreSnap.Enabled && !coreSnap.Decoupled {
		enableCtx, enableCancel := context.WithTimeout(ctx, 60*time.Second)
		enableErr := coreManager.Enable(enableCtx)
		enableCancel()
		if enableErr != nil {
			caddyStartupFailed = true
			slog.Warn("could not start managed Caddy proxy at startup; falling back to built-in proxy", "error", enableErr)
			if proxyErr := startGoProxy(); proxyErr != nil {
				slog.Warn("could not bind built-in proxy after Caddy startup failure; enabling LAN recovery listener", "error", proxyErr)
			}
		} else {
			slog.Info("managed Caddy reverse proxy reconciled at startup")
		}
	} else if coreSnap.ProxyMode == system.ProxyModeBuiltin {
		if err := startGoProxy(); err != nil {
			slog.Warn("could not start built-in proxy; enabling LAN recovery listener", "error", err)
		}
	} else {
		slog.Info("external proxy mode active; skipping built-in :80 listener")
	}
	recovery.Reconcile()
	go recovery.Run(ctx)

	if authStore.Initialized() && coreSnap.SSOEnabled && !coreSnap.Decoupled && coreSnap.AuthProvider == system.AuthProviderRauthy {
		ssoCtx, ssoCancel := context.WithTimeout(ctx, 2*time.Minute)
		ssoErr := coreManager.EnableSSO(ssoCtx, "", "")
		ssoCancel()
		if ssoErr != nil {
			slog.Warn("could not start managed Rauthy SSO service at startup", "error", ssoErr)
		} else {
			slog.Info("managed Rauthy SSO service reconciled at startup")
		}
	} else if !authStore.Initialized() && coreSnap.AuthProvider == system.AuthProviderRauthy {
		slog.Info("deferring Rauthy bootstrap until first-run setup supplies admin email and password")
	}

	exitCode := 0
	select {
	case <-ctx.Done():
	case err := <-serverErrs:
		slog.Error("shutting down after listener failure", "error", err)
		stop()
		exitCode = 1
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	recovery.Shutdown(shutdownCtx)
	_ = server.Shutdown(shutdownCtx)
	_ = stopGoProxy(shutdownCtx)
	if mdnsServer != nil {
		_ = mdnsServer.Shutdown()
	}
	if err := manager.Wait(shutdownCtx); err != nil {
		slog.Warn("timed out waiting for background compose operations", "error", err)
	}
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

// configureLogger installs a structured JSON slog handler respecting the configured log level.
func configureLogger(levelText string) {
	level := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(levelText)) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))
}
