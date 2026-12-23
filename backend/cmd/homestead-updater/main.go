// Package main implements the privileged, socket-activated homestead-updater helper.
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
	"strconv"
	"sync"
	"time"

	"homestead/internal/buildinfo"
	"homestead/internal/config"
	"homestead/internal/updater"
)

func main() {
	showVersion := flag.Bool("version", false, "print build version metadata as JSON and exit")
	showStatus := flag.Bool("status", false, "print updater status JSON and exit")
	doCheck := flag.Bool("check", false, "check signed release manifest and exit")
	applyVer := flag.String("apply", "", "apply the signed release matching version")
	doRollback := flag.Bool("rollback", false, "roll back to the previous release")
	installLocal := flag.String("install-local", "", "install a local binary or .tar.gz archive")
	localVersion := flag.String("local-version", "", "optional release version label for -install-local")
	manifestURL := flag.String("manifest-url", "", "HTTPS URL of signed release manifest (defaults by channel)")
	channel := flag.String("channel", "stable", "update channel (stable or beta)")
	serveSocket := flag.Bool("serve", false, "serve requests from systemd socket activation")
	flag.Parse()

	if *showVersion {
		writeStdoutJSON(buildinfo.Current())
		return
	}
	resolvedManifestURL := *manifestURL
	if resolvedManifestURL == "" {
		resolvedManifestURL = config.DefaultManifestURLForChannel(*channel)
	}

	engine := updater.NewEngine(updater.EngineConfig{
		ManifestURL: resolvedManifestURL,
		Channel:     *channel,
	}, updater.EngineDeps{})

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
		runCLIAction(engine.InstallLocal(ctx, *installLocal, *localVersion, printProgress))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// serveSystemdSocket accepts concurrent requests from systemd socket fd 3 until idle.
func serveSystemdSocket(engine *updater.Engine) error {
	fds, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	if err != nil || fds < 1 {
		return fmt.Errorf("expected systemd LISTEN_FDS>=1, got %q", os.Getenv("LISTEN_FDS"))
	}
	file := os.NewFile(3, "homestead-updater.sock")
	if file == nil {
		return fmt.Errorf("failed to open inherited socket fd 3")
	}
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return err
	}
	defer listener.Close()

	unixListener, ok := listener.(*net.UnixListener)
	var waitGroup sync.WaitGroup
	for {
		if ok {
			_ = unixListener.SetDeadline(time.Now().Add(2 * time.Minute))
		}
		conn, err := listener.Accept()
		if err != nil {
			if netErr, isNet := err.(net.Error); isNet && netErr.Timeout() {
				waitGroup.Wait()
				return nil
			}
			waitGroup.Wait()
			return err
		}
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

// handleConn reads one JSON request line and streams responses back to the caller.
func handleConn(conn net.Conn, engine *updater.Engine) error {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 16*1024), 64*1024)
	if !scanner.Scan() {
		return scanner.Err()
	}
	var req updater.Request
	if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
		return sendResponse(conn, updater.Response{Type: "error", Error: "invalid JSON request"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	emit := func(event updater.ProgressEvent) {
		_ = sendResponse(conn, updater.Response{Type: "event", Event: &event})
	}
	switch req.Action {
	case "status":
		status := engine.Status()
		return sendResponse(conn, updater.Response{Type: "status", Status: &status})
	case "check":
		status, err := engine.Check(ctx)
		if err != nil {
			return sendResponse(conn, updater.Response{Type: "error", Status: &status, Error: err.Error()})
		}
		return sendResponse(conn, updater.Response{Type: "status", Status: &status})
	case "apply":
		status, err := engine.Apply(ctx, req.Version, emit)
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

func sendResponse(conn net.Conn, resp updater.Response) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_, err = conn.Write(payload)
	return err
}

func printProgress(event updater.ProgressEvent) {
	slog.Info("updater progress", "stage", event.Stage, "version", event.Version, "message", event.Message)
}

func runCLIAction(status updater.StatusSnapshot, err error) {
	writeStdoutJSON(status)
	if err != nil {
		slog.Error("updater action failed", "error", err)
		os.Exit(1)
	}
}

func writeStdoutJSON(value interface{}) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
