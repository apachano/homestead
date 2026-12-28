package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenInheritedListenerDoesNotUnlinkOnClose verifies that closing a
// Unix socket listener inherited from systemd leaves the socket path on disk.
func TestOpenInheritedListenerDoesNotUnlinkOnClose(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "updater.sock")
	original, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer func() {
		// Ensure the test socket is cleaned up once the inherited listener check finishes.
		_ = original.Close()
		_ = os.Remove(sockPath)
	}()

	unixOrig, ok := original.(*net.UnixListener)
	if !ok {
		t.Fatalf("expected *net.UnixListener, got %T", original)
	}
	// Prevent the original listener from unlinking so we test only the inherited copy.
	unixOrig.SetUnlinkOnClose(false)

	dup, err := unixOrig.File()
	if err != nil {
		t.Fatalf("dup socket fd: %v", err)
	}
	defer dup.Close()

	inherited, err := openInheritedListener(dup)
	if err != nil {
		t.Fatalf("openInheritedListener: %v", err)
	}
	if err := inherited.Close(); err != nil {
		t.Fatalf("close inherited listener: %v", err)
	}

	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("expected inherited socket %q to remain on disk after Close(), got error: %v", sockPath, err)
	}
}
