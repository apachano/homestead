// Package main wires and runs the Homestead Manager services.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"homestead/internal/api"
	"homestead/internal/buildinfo"
	"homestead/internal/compose"
	"homestead/internal/config"
	"homestead/internal/docker"
	"homestead/internal/mdns"
	"homestead/internal/system"
	"homestead/internal/updater"
)

// main loads configuration, starts the API and proxy, and shuts down on signals.
func main() {
	showVersion := flag.Bool("version", false, "print build version metadata as JSON and exit")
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

	manager := compose.NewManager(cfg, stateStore)
	manager.RecoverStuckStates()
	var mdnsServer *mdns.Server
	if cfg.MDNSEnabled {
		started, mdnsErr := mdns.Start(cfg.MDNSInterface, stateStore.Snapshot())
		if mdnsErr != nil {
			slog.Warn("could not start mDNS responder; continuing without .local broadcasts", "error", mdnsErr)
		} else {
			mdnsServer = started
			stateStore.SetOnChange(mdnsServer.SyncState)
			slog.Info("mDNS responder started", "interface", mdnsServer.InterfaceName(), "hostnames", mdnsServer.Hostnames())
		}
	}
	lanAccess := api.NewLANAccess(cfg, nil)
	router, err := api.NewRouter(cfg, stateStore, manager, lanAccess)
	if err != nil {
		slog.Error("could not load marketplace catalog", "error", err)
		os.Exit(1)
	}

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

	proxy, err := api.NewProxy(cfg.ProxyAddr, stateStore, lanAccess, cfg.APIAddr)
	if err != nil {
		slog.Error("could not configure proxy", "error", err)
		os.Exit(1)
	}
	go func() {
		slog.Info("Homestead proxy listening", "address", cfg.ProxyAddr)
		if err := proxy.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("proxy server stopped", "error", err)
			serverErrs <- err
		}
	}()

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
	_ = server.Shutdown(shutdownCtx)
	_ = proxy.Shutdown(shutdownCtx)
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
