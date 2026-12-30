package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"homestead/internal/config"
)

// lanNetwork describes an assigned address and the subnet that contains it.
type lanNetwork struct {
	ip      netip.Addr
	network netip.Prefix
}

// LANAccess caches LAN interface discovery for a short TTL.
type LANAccess struct {
	mutex     sync.RWMutex
	snapshot  []lanNetwork
	expiresAt time.Time
	ttl       time.Duration
	lookup    func() ([]lanNetwork, error)
}

// NewLANAccess creates a shared LAN access checker with a five-second cache.
func NewLANAccess(cfg config.Config, lookup func() ([]lanNetwork, error)) *LANAccess {
	if lookup == nil {
		lookup = func() ([]lanNetwork, error) {
			return discoverLANNetworks(cfg)
		}
	}
	return &LANAccess{
		ttl:    5 * time.Second,
		lookup: lookup,
	}
}

// networks returns a cached LAN network snapshot or refreshes the cache.
func (access *LANAccess) networks() ([]lanNetwork, error) {
	now := time.Now()
	access.mutex.RLock()
	if now.Before(access.expiresAt) {
		snapshot := append([]lanNetwork(nil), access.snapshot...)
		access.mutex.RUnlock()
		return snapshot, nil
	}
	access.mutex.RUnlock()

	access.mutex.Lock()
	defer access.mutex.Unlock()
	if now.Before(access.expiresAt) {
		return append([]lanNetwork(nil), access.snapshot...), nil
	}
	networks, err := access.lookup()
	if err != nil {
		return nil, err
	}
	access.snapshot = append([]lanNetwork(nil), networks...)
	access.expiresAt = time.Now().Add(access.ttl)
	return append([]lanNetwork(nil), access.snapshot...), nil
}

// isLANAdminRequest determines whether a host is explicitly allowed for administration.
func (access *LANAccess) isLANAdminRequest(host string, remoteAddr string, adminHost bool) (bool, error) {
	networks, err := access.networks()
	if err != nil {
		return false, err
	}
	return allowLANAdminRequest(host, remoteAddr, adminHost, networks), nil
}

// allowLANAdminRequest checks an admin request against a discovered network snapshot.
func allowLANAdminRequest(host string, remoteAddr string, adminHost bool, networks []lanNetwork) bool {
	remoteIP := requestIP(remoteAddr)
	hostIP, hostIsIP := parseRequestIP(host)
	if hostIsIP && !hostIP.IsValid() {
		return false
	}

	if adminHost {
		if hostIsIP {
			return isLANPeer(hostIP, remoteIP, networks)
		}
		if remoteIP.IsValid() && remoteIP.IsLoopback() {
			return true
		}
		return isLANPeer(netip.Addr{}, remoteIP, networks)
	}
	if hostIsIP {
		return isLANPeer(hostIP, remoteIP, networks)
	}
	return false
}

// requestHostname returns a normalized request hostname without accepting malformed brackets.
func requestHostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		if name == "" {
			return ""
		}
		if addr, parseErr := netip.ParseAddr(name); parseErr == nil {
			return addr.WithZone("").Unmap().String()
		}
		return strings.ToLower(name)
	}
	if len(host) >= 2 && host[0] == '[' && host[len(host)-1] == ']' {
		inner := host[1 : len(host)-1]
		if addr, err := netip.ParseAddr(inner); err == nil && addr.Is6() {
			return addr.WithZone("").Unmap().String()
		}
		return strings.ToLower(host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.WithZone("").Unmap().String()
	}
	return strings.ToLower(host)
}

// effectiveRemoteAddr returns the client address used for LAN enforcement.
// It honors a single valid X-Real-IP header only when trustLoopbackProxy is enabled
// and the direct connection originates from loopback (e.g., managed Caddy).
func effectiveRemoteAddr(remoteAddr string, headers http.Header, trustLoopbackProxy bool) string {
	if !trustLoopbackProxy {
		return remoteAddr
	}
	peer := requestIP(remoteAddr)
	if !peer.IsValid() || !peer.IsLoopback() {
		return remoteAddr
	}
	values := headers.Values("X-Real-IP")
	if len(values) == 0 {
		return remoteAddr
	}
	if len(values) > 1 {
		return ""
	}
	candidate := strings.TrimSpace(values[0])
	if candidate == "" {
		return ""
	}
	addr, err := netip.ParseAddr(candidate)
	if err != nil || !addr.IsValid() {
		return ""
	}
	return addr.WithZone("").Unmap().String()
}

// requestIP parses an IP from a remote address or bare IP string.
func requestIP(address string) netip.Addr {
	host, _, err := net.SplitHostPort(address)
	if err == nil {
		address = host
	}
	if len(address) >= 2 && address[0] == '[' && address[len(address)-1] == ']' {
		address = address[1 : len(address)-1]
	}
	if zone := strings.LastIndexByte(address, '%'); zone >= 0 {
		address = address[:zone]
	}
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return netip.Addr{}
	}
	return addr.WithZone("").Unmap()
}

// parseRequestIP parses a hostname as an IP address.
func parseRequestIP(host string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

// discoverLANNetworks discovers addresses permitted by startup configuration.
func discoverLANNetworks(cfg config.Config) ([]lanNetwork, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	var networks []lanNetwork
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(cfg.AdminInterfaces) > 0 && !interfaceAllowed(iface.Name, cfg.AdminInterfaces) {
			continue
		}
		if len(cfg.AdminInterfaces) == 0 && len(cfg.AdminSubnets) == 0 && isContainerInterface(iface.Name) {
			continue
		}

		addresses, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("list addresses for interface %s: %w", iface.Name, err)
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil {
				continue
			}
			addr := prefix.Addr().WithZone("").Unmap()
			networks = append(networks, allowedNetworksForAddress(addr, prefix, cfg)...)
		}
	}
	return networks, nil
}

// allowedNetworksForAddress returns the configured networks that permit an interface address.
func allowedNetworksForAddress(addr netip.Addr, ifacePrefix netip.Prefix, cfg config.Config) []lanNetwork {
	addr = addr.WithZone("").Unmap()
	if !addr.IsValid() || addr.IsUnspecified() {
		return nil
	}
	if len(cfg.AdminSubnets) > 0 {
		var networks []lanNetwork
		for _, allowed := range cfg.AdminSubnets {
			if allowed.Contains(addr) {
				networks = append(networks, lanNetwork{ip: addr, network: allowed.Masked()})
			}
		}
		return networks
	}
	if !addr.Is4() || !addr.IsPrivate() {
		return nil
	}
	return []lanNetwork{{ip: addr, network: ifacePrefix.Masked()}}
}

// interfaceAllowed reports whether an interface name is in the allowlist.
func interfaceAllowed(name string, allowlist []string) bool {
	for _, allowed := range allowlist {
		if name == allowed {
			return true
		}
	}
	return false
}

// isContainerInterface reports whether a network interface belongs to a virtualized network.
func isContainerInterface(name string) bool {
	excludedPrefixes := []string{
		"lxdbr", "incusbr", "nerdctl", "calico", "cali", "cilium",
		"wg", "tun", "tap", "macvtap", "tailscale", "zt", "vboxnet",
		"vmnet", "docker", "veth", "cni", "flannel", "virbr", "podman", "lxcbr",
	}
	for _, prefix := range excludedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	if len(name) == len("br-")+12 && strings.HasPrefix(name, "br-") {
		suffix := name[len("br-"):]
		for _, char := range suffix {
			if char < '0' || char > '9' {
				if char < 'a' || char > 'f' {
					return false
				}
			}
		}
		return true
	}
	return false
}

// isLocalLANIP reports whether an address is assigned to this host.
func isLocalLANIP(ip netip.Addr, networks []lanNetwork) bool {
	ip = ip.WithZone("").Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return false
	}
	for _, network := range networks {
		if network.ip == ip {
			return true
		}
	}
	return false
}

// isLANPeer reports whether a remote peer may access a host address or LAN hostname.
func isLANPeer(hostIP, remoteIP netip.Addr, networks []lanNetwork) bool {
	hostIP = hostIP.WithZone("").Unmap()
	remoteIP = remoteIP.WithZone("").Unmap()
	if !remoteIP.IsValid() || remoteIP.IsUnspecified() {
		return false
	}
	if hostIP.IsUnspecified() || (hostIP.IsValid() && !isLocalLANIP(hostIP, networks)) {
		return false
	}
	if remoteIP.IsLoopback() {
		return true
	}
	for _, network := range networks {
		if hostIP.IsValid() && network.ip != hostIP {
			continue
		}
		if network.network.Contains(remoteIP) {
			return true
		}
	}
	return false
}
