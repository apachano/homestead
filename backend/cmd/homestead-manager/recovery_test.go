package main

import (
	"net/netip"
	"testing"

	"homestead/internal/system"
)

func TestSelectRecoveryBindAddrs(t *testing.T) {
	addrs := []netip.Addr{
		netip.MustParseAddr("127.0.0.1"),
		netip.MustParseAddr("192.168.1.138"),
		netip.MustParseAddr("10.0.0.5"),
		netip.MustParseAddr("8.8.8.8"),
		netip.MustParseAddr("fe80::1"),
	}
	got := selectRecoveryBindAddrs("127.0.0.1:8080", addrs)
	if len(got) != 2 || got[0] != "192.168.1.138:8080" || got[1] != "10.0.0.5:8080" {
		t.Fatalf("selectRecoveryBindAddrs = %v, want [192.168.1.138:8080 10.0.0.5:8080]", got)
	}
	if wild := selectRecoveryBindAddrs(":8080", addrs); wild != nil {
		t.Fatalf("expected nil for wildcard APIAddr, got %v", wild)
	}
}

func TestShouldServeRecovery(t *testing.T) {
	if !shouldServeRecovery(system.CoreProxySettings{ProxyMode: system.ProxyModeExternal}, false, false) {
		t.Fatal("external mode should serve LAN recovery listener")
	}
	if !shouldServeRecovery(system.CoreProxySettings{ProxyMode: system.ProxyModeBuiltin}, false, false) {
		t.Fatal("builtin mode without active proxy should serve LAN recovery listener")
	}
	if shouldServeRecovery(system.CoreProxySettings{ProxyMode: system.ProxyModeBuiltin}, true, false) {
		t.Fatal("builtin mode with active proxy should not need LAN recovery listener")
	}
	if shouldServeRecovery(system.CoreProxySettings{ProxyMode: system.ProxyModeCaddy, Enabled: true}, false, true) {
		t.Fatal("active caddy mode should not expose LAN recovery listener")
	}
	if !shouldServeRecovery(system.CoreProxySettings{ProxyMode: system.ProxyModeCaddy, Enabled: true}, false, false) {
		t.Fatal("caddy mode should serve LAN recovery listener when both Caddy and fallback proxy failed")
	}
}
