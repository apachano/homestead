package api

import (
	"fmt"
	"net"
	"strings"
)

type lanNetwork struct {
	ip      net.IP
	network *net.IPNet
}

func requestHostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(name, "[]")
	}
	return strings.Trim(host, "[]")
}

func requestIP(address string) net.IP {
	host, _, err := net.SplitHostPort(address)
	if err == nil {
		address = host
	}
	address = strings.Trim(address, "[]")
	if zone := strings.LastIndexByte(address, '%'); zone >= 0 {
		address = address[:zone]
	}
	return net.ParseIP(address)
}

func localLANNetworks() ([]lanNetwork, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	var networks []lanNetwork
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isContainerInterface(iface.Name) {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("list addresses for interface %s: %w", iface.Name, err)
		}
		for _, address := range addresses {
			ip, network, err := net.ParseCIDR(address.String())
			if err != nil || !ip.IsPrivate() {
				continue
			}
			networks = append(networks, lanNetwork{ip: ip, network: network})
		}
	}
	return networks, nil
}

func isContainerInterface(name string) bool {
	return name == "docker0" ||
		strings.HasPrefix(name, "docker") ||
		strings.HasPrefix(name, "br-") ||
		strings.HasPrefix(name, "veth") ||
		strings.HasPrefix(name, "cni") ||
		strings.HasPrefix(name, "flannel") ||
		strings.HasPrefix(name, "virbr") ||
		strings.HasPrefix(name, "podman") ||
		strings.HasPrefix(name, "lxcbr")
}

func isLocalLANIP(ip net.IP, networks []lanNetwork) bool {
	if ip == nil || !ip.IsPrivate() {
		return false
	}
	for _, network := range networks {
		if network.ip.Equal(ip) {
			return true
		}
	}
	return false
}

func isLANPeer(hostIP, remoteIP net.IP, networks []lanNetwork) bool {
	if remoteIP == nil {
		return false
	}
	if hostIP != nil && !isLocalLANIP(hostIP, networks) {
		return false
	}
	if remoteIP.IsLoopback() {
		return true
	}
	for _, network := range networks {
		if hostIP != nil && !network.ip.Equal(hostIP) {
			continue
		}
		if network.network.Contains(remoteIP) {
			return true
		}
	}
	return false
}

func isLANAdminRequest(host string, remoteAddr string) (bool, error) {
	remoteIP := requestIP(remoteAddr)
	hostIP := net.ParseIP(requestHostname(host))
	if hostIP == nil && remoteIP != nil && remoteIP.IsLoopback() {
		return true, nil
	}
	if hostIP != nil && !hostIP.IsPrivate() {
		return false, nil
	}

	networks, err := localLANNetworks()
	if err != nil {
		return false, err
	}
	return isLANPeer(hostIP, remoteIP, networks), nil
}
