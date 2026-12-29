package mdns

import (
	"net"
	"reflect"
	"sync"
	"testing"

	"github.com/miekg/dns"

	"homestead/internal/system"
)

func TestIsExcludedInterface(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"eth0", false},
		{"enp3s0", false},
		{"wlan0", false},
		{"lo", true},
		{"docker0", true},
		{"br-1234567890ab", true},
		{"vethabc123", true},
		{"cni0", true},
		{"flannel.1", true},
		{"virbr0", true},
		{"tailscale0", true},
		{"lxcbr0", true},
		{"lxdbr0", true},
		{"incusbr0", true},
		{"podman0", true},
	}
	for _, tc := range cases {
		if got := isExcludedInterface(tc.name); got != tc.want {
			t.Fatalf("isExcludedInterface(%q) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestIsUsableLANIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"192.168.1.138", true},
		{"10.0.0.5", true},
		{"172.16.0.10", true},
		{"127.0.0.1", false},
		{"0.0.0.0", false},
		{"169.254.1.2", false},
		{"224.0.0.251", false},
		{"fe80::1", false},
		{"::1", false},
	}
	for _, tc := range cases {
		if got := isUsableLANIPv4(net.ParseIP(tc.ip)); got != tc.want {
			t.Fatalf("isUsableLANIPv4(%q) = %t, want %t", tc.ip, got, tc.want)
		}
	}
}

func TestRegistryRecordsAndLiveUpdates(t *testing.T) {
	registry := NewRegistry([]net.IP{net.ParseIP("192.168.1.138")})
	registry.SetState(system.State{
		ServerName: "cosmos",
		Apps: map[string]system.AppRecord{
			"jellyfin": {Domain: "media", Port: 8096},
			"bad":      {Domain: "Invalid_Name", Port: 8080},
		},
	})

	wantHosts := []string{"cosmos.local", "media.local"}
	if got := registry.Hostnames(); !reflect.DeepEqual(got, wantHosts) {
		t.Fatalf("Hostnames() = %v, want %v", got, wantHosts)
	}

	// Matching A query returns the configured LAN IPv4 address with short TTL.
	records := registry.Records(dns.Question{Name: "COSMOS.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET})
	if len(records) != 1 {
		t.Fatalf("len(records) = %d, want 1", len(records))
	}
	aRec, ok := records[0].(*dns.A)
	if !ok {
		t.Fatalf("expected *dns.A, got %T", records[0])
	}
	if aRec.A.String() != "192.168.1.138" || aRec.Hdr.Ttl != DefaultTTLSeconds || aRec.Hdr.Class != cacheFlushClass {
		t.Fatalf("unexpected A record: %+v", aRec)
	}

	// ANY query also resolves; AAAA and unknown hosts return empty.
	if anyRecs := registry.Records(dns.Question{Name: "media.local.", Qtype: dns.TypeANY, Qclass: dns.ClassINET}); len(anyRecs) != 1 {
		t.Fatalf("expected 1 ANY record, got %d", len(anyRecs))
	}
	if aaaaRecs := registry.Records(dns.Question{Name: "media.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET}); len(aaaaRecs) != 0 {
		t.Fatalf("expected 0 AAAA records, got %d", len(aaaaRecs))
	}
	if missing := registry.Records(dns.Question{Name: "unknown.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}); len(missing) != 0 {
		t.Fatalf("expected 0 records for unknown host, got %d", len(missing))
	}

	// Live rename removes old hostname immediately.
	registry.SetState(system.State{
		ServerName: "homelab",
		Apps:       map[string]system.AppRecord{},
	})
	if old := registry.Records(dns.Question{Name: "cosmos.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}); len(old) != 0 {
		t.Fatalf("expected old host removed after rename, got %d", len(old))
	}
	if renamed := registry.Records(dns.Question{Name: "homelab.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}); len(renamed) != 1 {
		t.Fatalf("expected new host present after rename, got %d", len(renamed))
	}
}

func TestRegistryConcurrentReadWrite(t *testing.T) {
	registry := NewRegistry([]net.IP{net.ParseIP("192.168.1.138")})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				registry.SetState(system.State{
					ServerName: "homestead",
					Apps:       map[string]system.AppRecord{"web": {Domain: "web", Port: 8080}},
				})
				registry.SetAddresses([]net.IP{net.ParseIP("192.168.1.138")})
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = registry.Records(dns.Question{Name: "web.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET})
				_ = registry.Hostnames()
			}
		}()
	}
	wg.Wait()
}
