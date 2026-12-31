// Package main implements homestead-updater, the small root-owned helper that
// installs, verifies, activates, and rolls back Homestead Manager releases.
//
// Why this is a separate binary from homestead-manager:
//   - homestead-manager is web-facing and runs unprivileged as User=homestead.
//     Keeping root-only actions (writing under /opt/homestead/releases/,
//     swapping symlinks, restarting systemd services, restoring state.json) in
//     a tiny, rarely changing helper minimizes the privileged attack surface.
//   - Normal Manager releases never replace homestead-updater itself. That
//     avoids a chicken-and-egg failure where a broken updater breaks its own
//     rollback path, and it keeps Debian installs aligned with Homestead OS
//     (where this helper ships inside the immutable A/B OS rootfs while
//     homestead-manager updates independently on persistent storage).
//   - Updating homestead-manager only restarts homestead-manager.service;
//     Docker containers and docker-socket-proxy are never touched.
//
// Trust model:
//   - When called over the Unix socket (/run/homestead-updater/updater.sock,
//     restricted to root:homestead 0660), the caller cannot pass arbitrary
//     download URLs, file paths, or shell commands. homestead-updater
//     independently fetches the channel manifest and detached Ed25519 signature
//     as root, verifies them against the embedded public key, validates SHA-256
//     and file size, smoke-tests the binary with "-version" as User=homestead,
//     backs up state/config, swaps symlinks atomically, and rolls back if the
//     new version fails /api/health checks.
//
// Execution modes:
//   - Socket-activated daemon ("-serve"): started on demand by systemd when
//     homestead-manager connects to the socket, using zero RAM while idle and
//     exiting cleanly after 2 minutes without traffic.
//   - Direct CLI flags ("-status", "-check", "-apply", "-rollback",
//     "-install-local"): used by administrators over SSH for inspection,
//     manual upgrades, emergency recovery, or testing local builds.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/config"
	"homestead/internal/updater"
)

// main parses either socket-activation mode or one-shot CLI flags and delegates
// all update, backup, health-gate, and rollback logic to internal/updater.
func main() {
	showVersion := flag.Bool("version", false, "print build version metadata as JSON and exit")
	showStatus := flag.Bool("status", false, "print updater status JSON and exit")
	doCheck := flag.Bool("check", false, "check signed release manifest and exit")
	applyVer := flag.String("apply", "", "apply the signed release matching version")
	doRollback := flag.Bool("rollback", false, "roll back to the previous release")
	installLocal := flag.String("install-local", "", "install a local binary or .tar.gz archive")
	localVersion := flag.String("local-version", "", "optional release version label for -install-local")
	defaultChannel := strings.TrimSpace(os.Getenv("HOMESTEAD_UPDATE_CHANNEL"))
	if defaultChannel != "stable" && defaultChannel != "beta" {
		defaultChannel = "stable"
	}
	defaultManifestURL := strings.TrimSpace(os.Getenv("HOMESTEAD_UPDATE_MANIFEST_URL"))
	manifestURL := flag.String("manifest-url", defaultManifestURL, "HTTPS URL of signed release manifest (defaults by channel)")
	channel := flag.String("channel", defaultChannel, "update channel (stable or beta)")
	serveSocket := flag.Bool("serve", false, "serve requests from systemd socket activation")
	flag.Parse()

	// Exit early so packaging checks and smoke tests can inspect build metadata
	// without constructing an updater Engine or touching filesystem paths.
	if *showVersion {
		writeStdoutJSON(buildinfo.Current())
		return
	}

	// Derive the manifest URL from the selected channel when no explicit override
	// is supplied. GitHub's /releases/latest skips prereleases, so "beta" uses a
	// dedicated rolling prerelease tag.
	resolvedManifestURL := strings.TrimSpace(*manifestURL)
	if resolvedManifestURL == "" {
		resolvedManifestURL = config.DefaultManifestURLForChannel(*channel)
	}
	if err := updater.ValidateDownloadURL(resolvedManifestURL); err != nil {
		slog.Error("invalid update manifest URL", "url", resolvedManifestURL, "error", err)
		os.Exit(1)
	}

	// Use production filesystem defaults (/opt/homestead, /var/lib/homestead,
	// /var/lib/homestead-updater) and real systemd/HTTP/smoke-test adapters.
	engine := updater.NewEngine(updater.EngineConfig{
		ManifestURL: resolvedManifestURL,
		Channel:     *channel,
	}, updater.EngineDeps{})

	// Bound one-shot CLI operations generously enough to cover downloading a
	// release tarball, restarting the manager, polling /api/health, and rolling
	// back automatically if the health gate fails.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	switch {
	case *serveSocket:
		if err := serveSystemdSocket(engine); err != nil {
			slog.Error("updater socket server failed", "error", err)
			os.Exit(1)
		}
	case *showStatus:
		writeStdoutJSON(engine.Status())
	case *doCheck:
		status, err := engine.Check(ctx)
		writeStdoutJSON(status)
		if err != nil {
			os.Exit(1)
		}
	case *applyVer != "":
		runCLIAction(engine.Apply(ctx, *applyVer, printProgress))
	case *doRollback:
		runCLIAction(engine.Rollback(ctx, printProgress))
	case *installLocal != "":
		// CLI-only escape hatch for local testing and emergency recovery; this
		// action is intentionally not exposed over the Unix socket IPC.
		runCLIAction(engine.InstallLocal(ctx, *installLocal, *localVersion, printProgress))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// serveSystemdSocket accepts concurrent requests on the Unix socket inherited
// from systemd (fd 3 per the sd_listen_fds protocol) and exits after 2 minutes
// of inactivity so the helper consumes no RAM when idle.
//
// Because systemd owns the listening socket (homestead-updater.socket), exiting
// here does not drop the endpoint: the next connection from homestead-manager
// transparently starts a fresh process.
func serveSystemdSocket(engine *updater.Engine) error {
	// systemd sets LISTEN_FDS to the count of inherited sockets starting at fd 3
	// (0=stdin, 1=stdout, 2=stderr).
	fds, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	if err != nil || fds < 1 {
		return fmt.Errorf("expected systemd LISTEN_FDS>=1, got %q", os.Getenv("LISTEN_FDS"))
	}
	file := os.NewFile(3, "homestead-updater.sock")
	if file == nil {
		return fmt.Errorf("failed to open inherited socket fd 3")
	}
	defer file.Close()
	listener, err := openInheritedListener(file)
	if err != nil {
		return err
	}
	defer listener.Close()

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	stopAccept := context.AfterFunc(signalCtx, func() { _ = listener.Close() })
	defer stopAccept()

	unixListener, ok := listener.(*net.UnixListener)
	var waitGroup sync.WaitGroup
	for {
		// Refresh the idle deadline before each Accept call so the helper shuts
		// down only after no new connection arrives for 2 full minutes.
		if ok {
			_ = unixListener.SetDeadline(time.Now().Add(2 * time.Minute))
		}
		conn, err := listener.Accept()
		if err != nil {
			// Wait for any in-flight update/rollback goroutine to finish cleanly
			// before exiting so we never cut a transaction short.
			if signalCtx.Err() != nil {
				waitGroup.Wait()
				return nil
			}
			if netErr, isNet := err.(net.Error); isNet && netErr.Timeout() {
				waitGroup.Wait()
				return nil
			}
			waitGroup.Wait()
			return err
		}
		// Handle each connection concurrently so read-only "status" polls from
		// the UI stay responsive while an "apply" or "rollback" runs. Mutating
		// actions serialize themselves via an exclusive flock inside Engine.
		waitGroup.Add(1)
		go func(c net.Conn) {
			defer waitGroup.Done()
			defer c.Close()
			if handleErr := handleConn(c, engine); handleErr != nil {
				slog.Error("updater connection failed", "error", handleErr)
			}
		}(conn)
	}
}

// openInheritedListener wraps a systemd-provided socket fd and explicitly
// disables unlink-on-close so exiting after idle timeout never removes systemd's socket.
func openInheritedListener(file *os.File) (net.Listener, error) {
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, err
	}
	if unixListener, ok := listener.(*net.UnixListener); ok {
		unixListener.SetUnlinkOnClose(false)
	}
	return listener, nil
}

// handleConn processes a single newline-delimited JSON request over the Unix
// socket and writes one or more newline-delimited JSON Response messages back.
//
// Only four fixed actions are allowed over IPC ("status", "check", "apply",
// "rollback"). Unprivileged callers cannot supply URLs, file paths, or shell
// commands; "apply" takes only a version string, which Engine verifies against
// the independently fetched and Ed25519-signed channel manifest.
const (
	connReadDeadline  = 10 * time.Second
	connWriteDeadline = 10 * time.Second
)

func handleConn(conn net.Conn, engine *updater.Engine) error {
	_ = conn.SetReadDeadline(time.Now().Add(connReadDeadline))
	scanner := bufio.NewScanner(conn)
	// Cap incoming request lines at 64 KiB; valid requests are tiny JSON objects.
	scanner.Buffer(make([]byte, 0, 16*1024), 64*1024)
	if !scanner.Scan() {
		return scanner.Err()
	}
	_ = conn.SetReadDeadline(time.Time{})
	var req updater.Request
	if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
		return sendResponse(conn, updater.Response{Type: "error", Error: "invalid JSON request"})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Forward lifecycle progress events (backing up, downloading, restarting,
	// verifying, rolling back) immediately so the UI can stream them over SSE.
	// Write errors are ignored because a disconnected browser/manager must not
	// abort an in-progress update or rollback mid-flight.
	emit := func(event updater.ProgressEvent) {
		_ = sendResponse(conn, updater.Response{Type: "event", Event: &event})
	}

	switch req.Action {
	case "status":
		status := engine.Status()
		return sendResponse(conn, updater.Response{Type: "status", Status: &status})
	case "check":
		status, err := engine.CheckForChannel(ctx, req.Channel)
		if err != nil {
			return sendResponse(conn, updater.Response{Type: "error", Status: &status, Error: err.Error()})
		}
		return sendResponse(conn, updater.Response{Type: "status", Status: &status})
	case "apply":
		status, err := engine.ApplyForChannel(ctx, req.Version, req.Channel, emit)
		if err != nil {
			return sendResponse(conn, updater.Response{Type: "error", Status: &status, Error: err.Error()})
		}
		return sendResponse(conn, updater.Response{Type: "status", Status: &status, Accepted: true})
	case "rollback":
		status, err := engine.Rollback(ctx, emit)
		if err != nil {
			return sendResponse(conn, updater.Response{Type: "error", Status: &status, Error: err.Error()})
		}
		return sendResponse(conn, updater.Response{Type: "status", Status: &status, Accepted: true})
	default:
		return sendResponse(conn, updater.Response{Type: "error", Error: "unknown action"})
	}
}

// sendResponse serializes one IPC response object as a single JSON line.
func sendResponse(conn net.Conn, resp updater.Response) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_ = conn.SetWriteDeadline(time.Now().Add(connWriteDeadline))
	_, err = conn.Write(payload)
	return err
}

// printProgress logs each updater stage to stderr/journald during CLI runs.
func printProgress(event updater.ProgressEvent) {
	slog.Info("updater progress", "stage", event.Stage, "version", event.Version, "message", event.Message)
}

// runCLIAction prints the final status snapshot as JSON and exits non-zero if
// the requested update, rollback, or local install failed (including rollbacks).
func runCLIAction(status updater.StatusSnapshot, err error) {
	writeStdoutJSON(status)
	if err != nil {
		slog.Error("updater action failed", "error", err)
		os.Exit(1)
	}
}

// writeStdoutJSON prints indented JSON to stdout for human or scripted CLI use.
func writeStdoutJSON(value interface{}) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
