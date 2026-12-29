package mdns

import (
	"fmt"
	"io"
	"log"
	"net"

	hmdns "github.com/hashicorp/mdns"

	"homestead/internal/system"
)

// Server wraps a single long-lived hashicorp/mdns listener backed by a live Registry.
type Server struct {
	server   *hmdns.Server
	registry *Registry
	iface    *net.Interface
}

// Start selects multicast-capable LAN interfaces, initializes the zone, and starts UDP :5353.
func Start(interfaceAllowlist string, initial system.State) (*Server, error) {
	ips, iface, err := SelectLANAddresses(interfaceAllowlist)
	if err != nil {
		return nil, err
	}
	registry := NewRegistry(ips)
	registry.SetState(initial)

	server, err := hmdns.NewServer(&hmdns.Config{
		Zone:              registry,
		Iface:             iface,
		LogEmptyResponses: false,
		Logger:            log.New(io.Discard, "", 0),
	})
	if err != nil {
		return nil, fmt.Errorf("start mDNS server: %w", err)
	}
	return &Server{
		server:   server,
		registry: registry,
		iface:    iface,
	}, nil
}

// SyncState updates the announced .local hostnames atomically with no listener restart.
func (s *Server) SyncState(state system.State) {
	if s == nil || s.registry == nil {
		return
	}
	s.registry.SetState(state)
}

// InterfaceName returns the bound network interface name, or empty if unspecified.
func (s *Server) InterfaceName() string {
	if s == nil || s.iface == nil {
		return ""
	}
	return s.iface.Name
}

// Hostnames returns the currently announced .local hostnames.
func (s *Server) Hostnames() []string {
	if s == nil || s.registry == nil {
		return nil
	}
	return s.registry.Hostnames()
}

// Shutdown stops the mDNS listener cleanly.
func (s *Server) Shutdown() error {
	if s == nil || s.server == nil {
		return nil
	}
	return s.server.Shutdown()
}
