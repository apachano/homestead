package mdns

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"syscall"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"

	"homestead/internal/system"
)

const (
	mdnsMulticastIPv4 = "224.0.0.251"
	mdnsPort          = 5353
	mdnsTTL           = 255
	unicastBit        = uint16(1 << 15)
)

var mdnsGroupAddr = &net.UDPAddr{
	IP:   net.ParseIP(mdnsMulticastIPv4),
	Port: mdnsPort,
}

// Server is a long-lived RFC 6762 mDNS responder for IPv4 LAN hosts backed by a live Registry.
// Unlike hashicorp/mdns (which omits multicast responses and TTL=255), this responder sends
// multicast replies to 224.0.0.251:5353 with TTL=255 and cache-flush bits so avahi-daemon,
// macOS Bonjour, Windows, and Android clients all accept records reliably.
type Server struct {
	pc       *ipv4.PacketConn
	udpConn  *net.UDPConn
	registry *Registry
	iface    *net.Interface
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// Start selects multicast-capable LAN interfaces, initializes the zone, and listens on UDP :5353.
func Start(interfaceAllowlist string, initial system.State) (*Server, error) {
	ips, iface, err := SelectLANAddresses(interfaceAllowlist)
	if err != nil {
		return nil, err
	}
	registry := NewRegistry(ips)
	registry.SetState(initial)

	lc := net.ListenConfig{
		Control: setReuseAddrPort,
	}
	rawConn, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", mdnsPort))
	if err != nil {
		return nil, fmt.Errorf("listen on mDNS UDP port %d: %w", mdnsPort, err)
	}
	udpConn, ok := rawConn.(*net.UDPConn)
	if !ok {
		_ = rawConn.Close()
		return nil, fmt.Errorf("unexpected mDNS packet connection type %T", rawConn)
	}
	pc := ipv4.NewPacketConn(udpConn)
	if err := pc.JoinGroup(iface, mdnsGroupAddr); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("join mDNS multicast group on %s: %w", iface.Name, err)
	}
	if err := pc.SetMulticastInterface(iface); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("set mDNS multicast interface %s: %w", iface.Name, err)
	}
	if err := pc.SetMulticastTTL(mdnsTTL); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("set mDNS multicast TTL: %w", err)
	}
	if err := pc.SetMulticastLoopback(true); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("enable mDNS multicast loopback: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		pc:       pc,
		udpConn:  udpConn,
		registry: registry,
		iface:    iface,
		cancel:   cancel,
	}
	s.wg.Add(1)
	go s.serve(ctx)
	return s, nil
}

// setReuseAddrPort allows coexisting with avahi-daemon and other mDNS listeners on UDP :5353.
func setReuseAddrPort(_, _ string, c syscall.RawConn) error {
	var sockErr error
	if err := c.Control(func(fd uintptr) {
		if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
			sockErr = err
			return
		}
		// SO_REUSEPORT = 15 on Linux; allows multiple processes to share :5353.
		const soReusePort = 15
		if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReusePort, 1); err != nil {
			sockErr = err
		}
	}); err != nil {
		return err
	}
	return sockErr
}

// serve reads incoming mDNS queries and dispatches RFC 6762 multicast or unicast responses.
func (s *Server) serve(ctx context.Context) {
	defer s.wg.Done()
	buf := make([]byte, 65536)
	for {
		n, _, from, err := s.pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			slog.Debug("mDNS read error", "error", err)
			continue
		}
		var query dns.Msg
		if err := query.Unpack(buf[:n]); err != nil {
			continue
		}
		s.handleQuery(&query, from)
	}
}

// handleQuery answers matching A/ANY questions per RFC 6762 §5.4 and §18.
func (s *Server) handleQuery(query *dns.Msg, from net.Addr) {
	if query.Response || query.Opcode != dns.OpcodeQuery || query.Rcode != 0 || query.Truncated {
		return
	}
	var multicastAns, unicastAns []dns.RR
	for _, q := range query.Question {
		recs := s.registry.Records(q)
		if len(recs) == 0 {
			continue
		}
		if q.Qclass&unicastBit != 0 {
			unicastAns = append(unicastAns, recs...)
		} else {
			multicastAns = append(multicastAns, recs...)
		}
	}
	if len(multicastAns) > 0 {
		s.sendResponse(0, multicastAns, mdnsGroupAddr)
	}
	if len(unicastAns) > 0 {
		s.sendResponse(query.Id, unicastAns, from)
	}
}

// sendResponse packs and writes an authoritative DNS response message.
func (s *Server) sendResponse(id uint16, answers []dns.RR, dst net.Addr) {
	resp := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:            id,
			Response:      true,
			Opcode:        dns.OpcodeQuery,
			Authoritative: true,
		},
		Compress: true,
		Answer:   answers,
	}
	raw, err := resp.Pack()
	if err != nil {
		return
	}
	if _, err := s.pc.WriteTo(raw, nil, dst); err != nil {
		slog.Debug("mDNS write error", "destination", dst.String(), "error", err)
	}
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

// Shutdown stops the mDNS listener cleanly and waits for its goroutine to exit.
func (s *Server) Shutdown() error {
	if s == nil {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	var err error
	if s.udpConn != nil {
		err = s.udpConn.Close()
	}
	s.wg.Wait()
	return err
}
