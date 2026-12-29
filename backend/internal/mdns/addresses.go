// Package mdns publishes .local DNS records for Homestead Manager and managed apps.
package mdns

import (
	"fmt"
	"net"
	"strings"
)

// isExcludedInterface reports whether an interface name belongs to virtual/container networking.
func isExcludedInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{
		"lo", "docker", "br-", "veth", "cni", "flannel", "virbr",
		"tun", "tap", "wg", "tailscale",
		"lxc", "lxd", "incus", "podman", "vmnet", "vboxnet", "kube", "zt",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// parseInterfaceAllowlist parses a comma-separated HOMESTEAD_MDNS_INTERFACE value.
func parseInterfaceAllowlist(raw string) map[string]bool {
	allowed := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name != "" {
			allowed[name] = true
		}
	}
	return allowed
}

// isUsableLANIPv4 reports whether ip is a unicast non-loopback, non-link-local IPv4 address.
func isUsableLANIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() || v4.IsLinkLocalUnicast() {
		return false
	}
	return true
}

// SelectLANAddresses returns multicast-capable LAN IPv4 addresses and the primary interface.
// Virtual/container interfaces are excluded unless explicitly named in interfaceAllowlist.
func SelectLANAddresses(interfaceAllowlist string) ([]net.IP, *net.Interface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil, fmt.Errorf("list network interfaces: %w", err)
	}
	return selectLANAddressesFrom(ifaces, interfaceAllowlist)
}

// selectLANAddressesFrom filters candidate interfaces deterministically for unit testing.
func selectLANAddressesFrom(ifaces []net.Interface, interfaceAllowlist string) ([]net.IP, *net.Interface, error) {
	allowed := parseInterfaceAllowlist(interfaceAllowlist)
	var (
		ips          []net.IP
		primaryIface *net.Interface
		seen         = make(map[string]bool)
	)
	for i := range ifaces {
		iface := ifaces[i]
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(allowed) > 0 {
			if !allowed[iface.Name] {
				continue
			}
		} else if isExcludedInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip := extractIP(addr)
			if ip == nil || !isUsableLANIPv4(ip) {
				continue
			}
			v4 := ip.To4()
			key := v4.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			ips = append(ips, v4)
			if primaryIface == nil {
				copied := iface
				primaryIface = &copied
			}
		}
	}
	if len(ips) == 0 {
		return nil, nil, fmt.Errorf("no multicast-capable LAN IPv4 interface found")
	}
	return ips, primaryIface, nil
}

// extractIP extracts a net.IP from common net.Addr implementations.
func extractIP(addr net.Addr) net.IP {
	switch value := addr.(type) {
	case *net.IPNet:
		return value.IP
	case *net.IPAddr:
		return value.IP
	default:
		return nil
	}
}
