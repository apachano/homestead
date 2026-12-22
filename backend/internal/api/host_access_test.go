package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouterAllowsServerLANIP(t *testing.T) {
	networks, err := localLANNetworks()
	if err != nil {
		t.Fatal(err)
	}
	if len(networks) == 0 {
		t.Skip("no private non-container interface is available")
	}

	router, _ := newMarketplaceTestRouter(t)
	request := httptest.NewRequest(http.MethodGet, "http://localhost/api/system", nil)
	request.Host = networks[0].ip.String()
	response := httptest.NewRecorder()
	if !router.checkRequest(response, request) {
		t.Fatalf("server LAN IP was rejected: %s", response.Body.String())
	}

	request.Host = "203.0.113.5"
	response = httptest.NewRecorder()
	if router.checkRequest(response, request) {
		t.Fatal("non-local IP host was accepted")
	}
}

func TestLANAdminRequestRequiresLocalIPAndSameSubnet(t *testing.T) {
	_, subnet, err := net.ParseCIDR("192.168.1.138/24")
	if err != nil {
		t.Fatal(err)
	}
	networks := []lanNetwork{{
		ip:      net.ParseIP("192.168.1.138"),
		network: subnet,
	}}

	tests := []struct {
		name     string
		hostIP   string
		remoteIP string
		want     bool
	}{
		{name: "LAN hostname", remoteIP: "192.168.1.20", want: true},
		{name: "LAN address", hostIP: "192.168.1.138", remoteIP: "192.168.1.20", want: true},
		{name: "loopback hostname", remoteIP: "127.0.0.1", want: true},
		{name: "peer outside subnet", hostIP: "192.168.1.138", remoteIP: "192.168.2.20", want: false},
		{name: "address not assigned to server", hostIP: "192.168.1.139", remoteIP: "192.168.1.20", want: false},
		{name: "non-private address", hostIP: "203.0.113.5", remoteIP: "192.168.1.20", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var hostIP net.IP
			if test.hostIP != "" {
				hostIP = net.ParseIP(test.hostIP)
			}
			if got := isLANPeer(hostIP, net.ParseIP(test.remoteIP), networks); got != test.want {
				t.Fatalf("isLANPeer(%v, %v) = %t, want %t", hostIP, test.remoteIP, got, test.want)
			}
		})
	}
}

func TestRequestHostnameRemovesPortAndIPv6Brackets(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{host: "appliance.local:80", want: "appliance.local"},
		{host: "192.168.1.138:80", want: "192.168.1.138"},
		{host: "[fd00::1]:80", want: "fd00::1"},
		{host: "[fd00::1]", want: "fd00::1"},
	}

	for _, test := range tests {
		if got := requestHostname(test.host); got != test.want {
			t.Errorf("requestHostname(%q) = %q, want %q", test.host, got, test.want)
		}
	}
}

func TestContainerInterfacesAreNotLANInterfaces(t *testing.T) {
	for _, name := range []string{"docker0", "docker_gwbridge", "br-0123456789ab", "veth123abc", "cni0", "podman0"} {
		if !isContainerInterface(name) {
			t.Errorf("isContainerInterface(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"enp3s0", "wlan0", "br0"} {
		if isContainerInterface(name) {
			t.Errorf("isContainerInterface(%q) = true, want false", name)
		}
	}
}
