package mdns

import (
	"net"
	"sort"
	"strings"
	"sync"

	"github.com/miekg/dns"

	"homestead/internal/system"
)

// DefaultTTLSeconds keeps cached LAN mDNS records short so renames propagate quickly.
const DefaultTTLSeconds uint32 = 120

// cacheFlushClass sets the RFC 6762 §10.2 cache-flush bit on unique IN A records.
const cacheFlushClass uint16 = dns.ClassINET | (1 << 15)

// Registry holds active .local A records guarded by sync.RWMutex.
// Records update live without rebinding UDP port 5353.
type Registry struct {
	mu       sync.RWMutex
	hosts    map[string]bool
	ips      []net.IP
	ttl      uint32
	baseHost string
}

// NewRegistry creates an empty mDNS zone with DefaultTTLSeconds.
func NewRegistry(ips []net.IP) *Registry {
	return &Registry{
		hosts: make(map[string]bool),
		ips:   cloneIPs(ips),
		ttl:   DefaultTTLSeconds,
	}
}

// SetState atomically updates active .local hostnames from a Homestead state snapshot.
func (registry *Registry) SetState(state system.State) {
	next := make(map[string]bool, len(state.Apps)+1)
	serverName := strings.TrimSpace(state.ServerName)
	if serverName == "" {
		serverName = system.DefaultServerName
	}
	baseFQDN := formatLocalFQDN(serverName)
	if baseFQDN != "" {
		next[baseFQDN] = true
	}
	if state.Settings.CoreProxy.SSOEnabled || state.Settings.CoreProxy.AuthProvider == system.AuthProviderRauthy {
		ssoHost := strings.TrimSpace(state.Settings.CoreProxy.SSOAppID)
		if ssoHost == "" {
			ssoHost = system.AuthProviderRauthy
		}
		if fqdn := formatLocalFQDN(ssoHost); fqdn != "" {
			next[fqdn] = true
		}
	}
	for _, app := range state.Apps {
		for _, route := range system.EffectiveRoutes(app) {
			if !route.Enabled || route.Host == "" {
				continue
			}
			if fqdn := formatLocalFQDN(route.Host); fqdn != "" {
				next[fqdn] = true
			}
		}
	}
	registry.mu.Lock()
	registry.hosts = next
	registry.baseHost = baseFQDN
	registry.mu.Unlock()
}

// SetAddresses replaces the advertised LAN IPv4 addresses live.
func (registry *Registry) SetAddresses(ips []net.IP) {
	registry.mu.Lock()
	registry.ips = cloneIPs(ips)
	registry.mu.Unlock()
}

// Hostnames returns the sorted list of currently announced .local hostnames (without trailing dot).
func (registry *Registry) Hostnames() []string {
	registry.mu.RLock()
	result := make([]string, 0, len(registry.hosts))
	for fqdn := range registry.hosts {
		result = append(result, strings.TrimSuffix(fqdn, "."))
	}
	registry.mu.RUnlock()
	sort.Strings(result)
	return result
}

// Records implements github.com/hashicorp/mdns.Zone for incoming A and ANY queries.
func (registry *Registry) Records(q dns.Question) []dns.RR {
	if q.Qtype != dns.TypeA && q.Qtype != dns.TypeANY {
		return nil
	}
	name := strings.ToLower(q.Name)
	if !strings.HasSuffix(name, ".") {
		name += "."
	}
	registry.mu.RLock()
	matched := registry.hosts[name]
	ips := registry.ips
	ttl := registry.ttl
	registry.mu.RUnlock()
	if !matched || len(ips) == 0 {
		return nil
	}
	records := make([]dns.RR, 0, len(ips))
	for _, ip := range ips {
		v4 := ip.To4()
		if v4 == nil {
			continue
		}
		records = append(records, &dns.A{
			Hdr: dns.RR_Header{
				Name:   q.Name,
				Rrtype: dns.TypeA,
				Class:  cacheFlushClass,
				Ttl:    ttl,
			},
			A: v4,
		})
	}
	return records
}

// formatLocalFQDN normalizes a DNS label into a lowercase "<label>.local." FQDN.
func formatLocalFQDN(label string) string {
	normalized := strings.ToLower(strings.TrimSpace(label))
	if !system.IsValidDNSLabel(normalized) {
		return ""
	}
	return normalized + ".local."
}

// cloneIPs returns a defensive copy of IPv4 addresses.
func cloneIPs(ips []net.IP) []net.IP {
	out := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			copied := make(net.IP, len(v4))
			copy(copied, v4)
			out = append(out, copied)
		}
	}
	return out
}
