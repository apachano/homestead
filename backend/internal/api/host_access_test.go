package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"homestead/internal/config"
	"homestead/internal/system"
)

// fakeLANNetworks returns a deterministic LAN network snapshot for tests.
func fakeLANNetworks() []lanNetwork {
	return []lanNetwork{{
		ip:      netip.MustParseAddr("192.168.1.138"),
		network: netip.MustParsePrefix("192.168.1.0/24"),
	}}
}

// newFakeLANAccess creates a LAN access checker backed by deterministic networks.
func newFakeLANAccess(t *testing.T) *LANAccess {
	t.Helper()
	return newFakeLANAccessWithNetworks(t, fakeLANNetworks())
}

// newFakeLANAccessWithNetworks creates a checker backed by the supplied network snapshot.
func newFakeLANAccessWithNetworks(t *testing.T, networks []lanNetwork) *LANAccess {
	t.Helper()
	return NewLANAccess(config.Config{}, func() ([]lanNetwork, error) {
		return networks, nil
	})
}

// TestProxyServeLANAdminHosts covers admin proxy access from allowed and denied peers.
func TestProxyServeLANAdminHosts(t *testing.T) {
	tests := []struct {
		name         string
		configured   bool
		host         string
		path         string
		remote       string
		wantStatus   int
		wantLocation string
	}{
		{name: "loopback default host", host: "homestead.local", remote: "127.0.0.1:1234", wantStatus: http.StatusOK},
		{name: "loopback renamed hides old default", configured: true, host: "homestead.local", remote: "127.0.0.1:1234", wantStatus: http.StatusNotFound},
		{name: "loopback renamed host", configured: true, host: "cosmos.local", remote: "127.0.0.1:1234", wantStatus: http.StatusOK},
		{name: "LAN peer default host", host: "homestead.local", remote: "192.168.1.20:1234", wantStatus: http.StatusOK},
		{name: "LAN peer renamed host", configured: true, host: "cosmos.local", remote: "192.168.1.20:1234", wantStatus: http.StatusOK},
		{name: "LAN peer legacy settings redirect", host: "settings.homestead.local", path: "/settings/updates", remote: "192.168.1.20:1234", wantStatus: http.StatusFound, wantLocation: "http://homestead.local/settings/updates"},
		{name: "LAN peer renamed legacy settings redirect", configured: true, host: "settings.cosmos.local", path: "/", remote: "192.168.1.20:1234", wantStatus: http.StatusFound, wantLocation: "http://cosmos.local/"},
		{name: "LAN peer server IP", host: "192.168.1.138", remote: "192.168.1.20:1234", wantStatus: http.StatusOK},
		{name: "off subnet default host", host: "homestead.local", remote: "192.168.2.20:1234", wantStatus: http.StatusForbidden},
		{name: "off subnet renamed host", configured: true, host: "cosmos.local", remote: "192.168.2.20:1234", wantStatus: http.StatusForbidden},
		{name: "off subnet legacy settings host", host: "settings.homestead.local", remote: "192.168.2.20:1234", wantStatus: http.StatusForbidden},
		{name: "off subnet server IP", host: "192.168.1.138", remote: "192.168.2.20:1234", wantStatus: http.StatusForbidden},
		{name: "unassigned private IP", host: "192.168.1.139", remote: "192.168.1.20:1234", wantStatus: http.StatusNotFound},
		{name: "public IP", host: "203.0.113.5", remote: "192.168.1.20:1234", wantStatus: http.StatusNotFound},
		{name: "spoofed forwarded IP", host: "homestead.local", remote: "192.168.2.20:1234", wantStatus: http.StatusForbidden},
	}
	adminServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer adminServer.Close()
	adminTarget, err := url.Parse(adminServer.URL)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, state := newMarketplaceTestRouter(t)
			if test.configured {
				safeOff := false
				if _, err := state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
					t.Fatal(err)
				}
				if err := state.RenameServer("cosmos"); err != nil {
					t.Fatal(err)
				}
			}
			access := newFakeLANAccess(t)
			proxy, err := NewProxy(":80", state, access)
			if err != nil {
				t.Fatal(err)
			}
			proxy.adminProxy = httputil.NewSingleHostReverseProxy(adminTarget)
			reqPath := test.path
			if reqPath == "" {
				reqPath = "/"
			}
			request := httptest.NewRequest(http.MethodGet, "http://"+test.host+reqPath, nil)
			request.Host = test.host
			request.RemoteAddr = test.remote
			if test.name == "spoofed forwarded IP" {
				request.Header.Set("X-Forwarded-For", "127.0.0.1")
			}
			response := httptest.NewRecorder()
			proxy.serve(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantLocation != "" && response.Header().Get("Location") != test.wantLocation {
				t.Fatalf("Location = %q, want %q", response.Header().Get("Location"), test.wantLocation)
			}
			if test.name == "unassigned private IP" && !strings.Contains(response.Body.String(), "unknown host") {
				t.Fatalf("response = %q, want unknown host", response.Body.String())
			}
		})
	}
}

// TestProxyServeLookupFailure returns a fixed internal error when LAN discovery fails.
func TestProxyServeLookupFailure(t *testing.T) {
	_, state := newMarketplaceTestRouter(t)
	access := NewLANAccess(config.Config{}, func() ([]lanNetwork, error) {
		return nil, errors.New("lookup failed")
	})
	proxy, err := NewProxy(":80", state, access)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://homestead.local/", nil)
	request.Host = "homestead.local"
	request.RemoteAddr = "192.168.1.20:1234"
	response := httptest.NewRecorder()
	proxy.serve(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", response.Code)
	}
	if !strings.Contains(response.Body.String(), `"message":"internal error"`) {
		t.Fatalf("response = %q, want fixed internal error", response.Body.String())
	}
}

// TestRouterCheckRequest covers allowed hosts, listener ports, and origin checks.
func TestRouterCheckRequest(t *testing.T) {
	tests := []struct {
		name       string
		configured bool
		host       string
		origin     string
		want       bool
	}{
		{name: "localhost", host: "localhost", want: true},
		{name: "localhost default port", host: "localhost:80", want: true},
		{name: "localhost configured port", host: "localhost:8080", want: true},
		{name: "unexpected port", host: "localhost:9999", want: false},
		{name: "default host", host: "homestead.local", want: true},
		{name: "default host rejected after rename", configured: true, host: "homestead.local", want: false},
		{name: "renamed host", configured: true, host: "cosmos.local", want: true},
		{name: "legacy settings subdomain rejected on router", host: "settings.homestead.local", want: false},
		{name: "legacy appliance rejected", host: "appliance.local", want: false},
		{name: "assigned LAN IP", host: "192.168.1.138", want: true},
		{name: "unassigned private IP", host: "192.168.1.139", want: false},
		{name: "public IP", host: "203.0.113.5", want: false},
		{name: "bracketed DNS", host: "[appliance.local]", want: false},
		{name: "origin matching LAN IP", host: "192.168.1.138", origin: "http://192.168.1.138", want: true},
		{name: "origin mismatch LAN IP", host: "192.168.1.138", origin: "http://192.168.1.139", want: false},
		{name: "origin default port", host: "192.168.1.138:80", origin: "http://192.168.1.138", want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router, state := newMarketplaceTestRouter(t)
			if test.configured {
				safeOff := false
				if _, err := state.UpdateSettings(system.SettingsPatch{SafeMode: &safeOff}); err != nil {
					t.Fatal(err)
				}
				if err := state.RenameServer("cosmos"); err != nil {
					t.Fatal(err)
				}
			}
			router.lanAccess = newFakeLANAccess(t)
			request := httptest.NewRequest(http.MethodGet, "/api/system", nil)
			request.Host = test.host
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			response := httptest.NewRecorder()
			if got := router.checkRequest(response, request); got != test.want {
				t.Fatalf("checkRequest = %t, want %t: %s", got, test.want, response.Body.String())
			}
		})
	}
}

// TestRouterSPAFallback serves index.html for client-side routes and 404 for unknown API paths.
func TestRouterSPAFallback(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	router.lanAccess = newFakeLANAccess(t)
	router.Static(fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>Homestead</title>")},
	})
	for _, path := range []string{"/marketplace", "/marketplace/nginx-demo", "/settings", "/settings/updates", "/apps/media/compose", "/containers/abc123/logs", "/updates", "/ca"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Host = "homestead.local"
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, response.Code)
		}
		if !strings.Contains(response.Body.String(), "<title>Homestead</title>") {
			t.Fatalf("GET %s body = %q, want SPA index.html", path, response.Body.String())
		}
	}
	apiReq := httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
	apiReq.Host = "homestead.local"
	apiRes := httptest.NewRecorder()
	router.ServeHTTP(apiRes, apiReq)
	if apiRes.Code != http.StatusNotFound {
		t.Fatalf("GET /api/does-not-exist status = %d, want 404", apiRes.Code)
	}
}

// TestRouterLookupFailure returns a fixed internal error when LAN discovery fails.
func TestRouterLookupFailure(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	router.lanAccess = NewLANAccess(config.Config{}, func() ([]lanNetwork, error) {
		return nil, errors.New("lookup failed")
	})
	request := httptest.NewRequest(http.MethodGet, "http://192.168.1.138/api/system", nil)
	request.Host = "192.168.1.138"
	response := httptest.NewRecorder()
	if router.checkRequest(response, request) {
		t.Fatal("checkRequest returned true")
	}
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", response.Code)
	}
	if !strings.Contains(response.Body.String(), `"message":"internal error"`) {
		t.Fatalf("response = %q, want fixed internal error", response.Body.String())
	}
}

// TestRequestHostname covers port stripping and valid IPv6 bracket handling.
func TestRequestHostname(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{host: "appliance.local", want: "appliance.local"},
		{host: "appliance.local:80", want: "appliance.local"},
		{host: "[fd00::1]:80", want: "fd00::1"},
		{host: "[fd00::1]", want: "fd00::1"},
		{host: "[appliance.local]", want: "[appliance.local]"},
		{host: "[[::1]]", want: "[[::1]]"},
		{host: ":80", want: ""},
		{host: "", want: ""},
		{host: "[fe80::1%eth0]", want: "fe80::1"},
	}
	for _, test := range tests {
		t.Run(test.host, func(t *testing.T) {
			if got := requestHostname(test.host); got != test.want {
				t.Fatalf("requestHostname(%q) = %q, want %q", test.host, got, test.want)
			}
		})
	}
}

// TestRequestIP covers socket addresses, zones, and malformed IP input.
func TestRequestIP(t *testing.T) {
	tests := []struct {
		address string
		want    string
	}{
		{address: "192.168.1.20:1234", want: "192.168.1.20"},
		{address: "[fd00::1]:1234", want: "fd00::1"},
		{address: "192.168.1.20", want: "192.168.1.20"},
		{address: "fe80::1%eth0", want: "fe80::1"},
		{address: "not-an-ip", want: ""},
	}
	for _, test := range tests {
		t.Run(test.address, func(t *testing.T) {
			got := requestIP(test.address)
			if test.want == "" {
				if got.IsValid() {
					t.Fatalf("requestIP(%q) = %v, want invalid", test.address, got)
				}
				return
			}
			if got.String() != test.want {
				t.Fatalf("requestIP(%q) = %q, want %q", test.address, got, test.want)
			}
		})
	}
}

// TestLANAddressHelpers covers assigned-address and same-subnet peer checks.
func TestLANAddressHelpers(t *testing.T) {
	networks := fakeLANNetworks()
	tests := []struct {
		name string
		ip   netip.Addr
		want bool
	}{
		{name: "assigned", ip: netip.MustParseAddr("192.168.1.138"), want: true},
		{name: "invalid", ip: netip.Addr{}, want: false},
		{name: "zero", ip: netip.IPv4Unspecified(), want: false},
		{name: "public", ip: netip.MustParseAddr("203.0.113.5"), want: false},
		{name: "mapped IPv4", ip: netip.MustParseAddr("::ffff:192.168.1.138"), want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isLocalLANIP(test.ip, networks); got != test.want {
				t.Fatalf("isLocalLANIP(%v) = %t, want %t", test.ip, got, test.want)
			}
		})
	}

	ula := netip.MustParsePrefix("fd00::/64")
	ulaNetwork := []lanNetwork{{ip: netip.MustParseAddr("fd00::1234"), network: ula}}
	if isLocalLANIP(netip.MustParseAddr("fd00::1234"), fakeLANNetworks()) {
		t.Fatal("ULA was allowed by default networks")
	}
	if !isLocalLANIP(netip.MustParseAddr("fd00::1234"), ulaNetwork) {
		t.Fatal("ULA was rejected by explicit subnet networks")
	}

	multi := []lanNetwork{
		{ip: netip.MustParseAddr("192.168.1.138"), network: netip.MustParsePrefix("192.168.1.0/24")},
		{ip: netip.MustParseAddr("10.0.0.138"), network: netip.MustParsePrefix("10.0.0.0/24")},
	}
	if isLANPeer(netip.MustParseAddr("192.168.1.138"), netip.MustParseAddr("10.0.0.20"), multi) {
		t.Fatal("cross-subnet peer was allowed")
	}
}

// TestContainerInterfaces covers excluded virtual interfaces and allowed bridges.
func TestContainerInterfaces(t *testing.T) {
	excluded := []string{
		"lxdbr0", "incusbr0", "nerdctl0", "calico1", "cali123", "cilium_net",
		"wg0", "tun0", "tap0", "macvtap0", "tailscale0", "zt0",
		"vboxnet0", "vmnet1", "docker0", "veth123", "cni0", "flannel.1",
		"virbr0", "podman0", "lxcbr0", "br-0123456789ab",
	}
	for _, name := range excluded {
		if !isContainerInterface(name) {
			t.Errorf("isContainerInterface(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"enp3s0", "wlan0", "br0", "br-lan", "br-mgmt"} {
		if isContainerInterface(name) {
			t.Errorf("isContainerInterface(%q) = true, want false", name)
		}
	}
}

// TestLANAccessTTLCache covers cache reuse, expiry, and concurrent reads.
func TestLANAccessTTLCache(t *testing.T) {
	var lookupCalls int
	var mutex sync.Mutex
	access := NewLANAccess(config.Config{}, func() ([]lanNetwork, error) {
		mutex.Lock()
		lookupCalls++
		sequence := lookupCalls
		mutex.Unlock()
		return []lanNetwork{{ip: netip.AddrFrom4([4]byte{192, 168, 1, byte(sequence)}), network: netip.MustParsePrefix("192.168.1.0/24")}}, nil
	})
	access.ttl = 20 * time.Millisecond

	first, err := access.networks()
	if err != nil {
		t.Fatal(err)
	}
	second, err := access.networks()
	if err != nil {
		t.Fatal(err)
	}
	if first[0].ip != second[0].ip {
		t.Fatalf("cached snapshot changed: %v then %v", first, second)
	}
	time.Sleep(30 * time.Millisecond)
	third, err := access.networks()
	if err != nil {
		t.Fatal(err)
	}
	if third[0].ip == first[0].ip {
		t.Fatalf("cache did not refresh: %v", third)
	}

	var wait sync.WaitGroup
	for range 20 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := access.networks(); err != nil {
				t.Errorf("concurrent lookup failed: %v", err)
			}
		}()
	}
	wait.Wait()
}

// TestAllowedNetworksForAddress covers explicit prefix enforcement and default filtering.
func TestAllowedNetworksForAddress(t *testing.T) {
	tests := []struct {
		name       string
		address    netip.Addr
		iface      netip.Prefix
		subnets    []netip.Prefix
		wantPrefix []netip.Prefix
	}{
		{
			name:       "narrower configured subnet",
			address:    netip.MustParseAddr("192.168.1.138"),
			iface:      netip.MustParsePrefix("192.168.1.138/24"),
			subnets:    []netip.Prefix{netip.MustParsePrefix("192.168.1.128/26")},
			wantPrefix: []netip.Prefix{netip.MustParsePrefix("192.168.1.128/26")},
		},
		{
			name:       "non RFC1918 configured subnet on host route",
			address:    netip.MustParseAddr("100.64.0.10"),
			iface:      netip.MustParsePrefix("100.64.0.10/32"),
			subnets:    []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")},
			wantPrefix: []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")},
		},
		{
			name:    "multiple matching configured subnets",
			address: netip.MustParseAddr("192.168.1.138"),
			iface:   netip.MustParsePrefix("192.168.1.138/24"),
			subnets: []netip.Prefix{
				netip.MustParsePrefix("192.168.1.0/24"),
				netip.MustParsePrefix("192.168.1.128/26"),
			},
			wantPrefix: []netip.Prefix{
				netip.MustParsePrefix("192.168.1.0/24"),
				netip.MustParsePrefix("192.168.1.128/26"),
			},
		},
		{
			name:    "default rejects IPv6 ULA",
			address: netip.MustParseAddr("fd00::1"),
			iface:   netip.MustParsePrefix("fd00::1/64"),
		},
		{
			name:    "default rejects non-private IPv4",
			address: netip.MustParseAddr("100.64.0.10"),
			iface:   netip.MustParsePrefix("100.64.0.10/32"),
		},
		{
			name:       "default permits private IPv4",
			address:    netip.MustParseAddr("192.168.1.138"),
			iface:      netip.MustParsePrefix("192.168.1.138/24"),
			wantPrefix: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := config.Config{AdminSubnets: test.subnets}
			networks := allowedNetworksForAddress(test.address, test.iface, cfg)
			if len(networks) != len(test.wantPrefix) {
				t.Fatalf("got %d networks, want %d: %v", len(networks), len(test.wantPrefix), networks)
			}
			for i, wantPrefix := range test.wantPrefix {
				if networks[i].ip != test.address || networks[i].network != wantPrefix {
					t.Errorf("network[%d] = %+v, want address %v and prefix %v", i, networks[i], test.address, wantPrefix)
				}
			}
			if test.name == "narrower configured subnet" {
				if isLANPeer(netip.Addr{}, netip.MustParseAddr("192.168.1.10"), networks) {
					t.Fatal("peer outside configured /26 was allowed")
				}
				if !isLANPeer(netip.Addr{}, netip.MustParseAddr("192.168.1.150"), networks) {
					t.Fatal("peer inside configured /26 was rejected")
				}
			}
			if test.name == "non RFC1918 configured subnet on host route" &&
				!isLANPeer(netip.Addr{}, netip.MustParseAddr("100.64.0.20"), networks) {
				t.Fatal("peer inside configured CGNAT subnet was rejected")
			}
		})
	}
}

// TestExplicitNonPrivateSubnetProxyAndRouter covers configured CGNAT access end to end.
func TestExplicitNonPrivateSubnetProxyAndRouter(t *testing.T) {
	networks := []lanNetwork{{
		ip:      netip.MustParseAddr("100.64.0.10"),
		network: netip.MustParsePrefix("100.64.0.0/10"),
	}}
	access := newFakeLANAccessWithNetworks(t, networks)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, state := newMarketplaceTestRouter(t)
	proxy, err := NewProxy(":80", state, access)
	if err != nil {
		t.Fatal(err)
	}
	proxy.adminProxy = httputil.NewSingleHostReverseProxy(target)

	for _, test := range []struct {
		host string
		want int
	}{
		{host: "100.64.0.10", want: http.StatusOK},
		{host: "100.64.0.11", want: http.StatusNotFound},
	} {
		request := httptest.NewRequest(http.MethodGet, "http://"+test.host+"/", nil)
		request.Host = test.host
		request.RemoteAddr = "100.64.0.20:1234"
		response := httptest.NewRecorder()
		proxy.serve(response, request)
		if response.Code != test.want {
			t.Errorf("Proxy.serve host %q status = %d, want %d", test.host, response.Code, test.want)
		}
	}

	router, _ := newMarketplaceTestRouter(t)
	router.lanAccess = access
	for _, test := range []struct {
		host string
		want bool
	}{
		{host: "100.64.0.10", want: true},
		{host: "100.64.0.11", want: false},
	} {
		request := httptest.NewRequest(http.MethodGet, "http://"+test.host+"/api/system", nil)
		request.Host = test.host
		response := httptest.NewRecorder()
		if got := router.checkRequest(response, request); got != test.want {
			t.Errorf("Router.checkRequest host %q = %t, want %t", test.host, got, test.want)
		}
	}
}

// TestLANAdminRequestRequiresExplicitAdminHostFlag rejects arbitrary loopback hostnames.
func TestLANAdminRequestRequiresExplicitAdminHostFlag(t *testing.T) {
	access := newFakeLANAccess(t)
	allowed, err := access.isLANAdminRequest("appliance.local", "127.0.0.1:1234", false)
	if err != nil {
		t.Fatal(err)
	}
	if allowed {
		t.Fatal("non-admin hostname from loopback was allowed")
	}
}

// TestIsAllowedRequestPortRejectsEmptyPort rejects an empty trailing port.
func TestIsAllowedRequestPortRejectsEmptyPort(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	router.cfg.APIAddr = ""
	router.cfg.ProxyAddr = ""
	request := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	request.Host = "localhost:"
	if router.isAllowedRequestPort(request) {
		t.Fatal("empty trailing port was allowed")
	}
}

// TestIsAllowedOriginRejectsNonOriginComponents rejects URL parts not allowed in Origin.
func TestIsAllowedOriginRejectsNonOriginComponents(t *testing.T) {
	router, _ := newMarketplaceTestRouter(t)
	request := httptest.NewRequest(http.MethodGet, "http://192.168.1.138/", nil)
	request.Host = "192.168.1.138"
	for _, origin := range []string{
		"http://evil@192.168.1.138",
		"http://192.168.1.138/path",
		"http://192.168.1.138?a=1",
		"http://192.168.1.138#frag",
	} {
		t.Run(origin, func(t *testing.T) {
			if router.isAllowedOrigin(origin, request) {
				t.Fatalf("origin %q was allowed", origin)
			}
		})
	}
}

// TestNewProxyRejectsNilLANAccess prevents constructing an unusable proxy.
func TestNewProxyRejectsNilLANAccess(t *testing.T) {
	if _, err := NewProxy(":80", nil, nil); err == nil {
		t.Fatal("NewProxy accepted a nil LAN access checker")
	}
}

// TestEffectiveRemoteAddrAndCaddyProxyTrust verifies loopback-only proxy header trust.
func TestEffectiveRemoteAddrAndCaddyProxyTrust(t *testing.T) {
	headersWith := func(values ...string) http.Header {
		h := make(http.Header)
		for _, v := range values {
			h.Add("X-Real-IP", v)
		}
		return h
	}
	if got := effectiveRemoteAddr("127.0.0.1:4000", headersWith("192.168.1.25"), true); got != "192.168.1.25" {
		t.Fatalf("loopback valid X-Real-IP = %q, want 192.168.1.25", got)
	}
	if got := effectiveRemoteAddr("127.0.0.1:4000", headersWith("192.168.1.25"), false); got != "127.0.0.1:4000" {
		t.Fatalf("untrusted proxy mode should ignore X-Real-IP, got %q", got)
	}
	if got := effectiveRemoteAddr("192.168.2.20:4000", headersWith("127.0.0.1"), true); got != "192.168.2.20:4000" {
		t.Fatalf("non-loopback spoofed X-Real-IP should be ignored, got %q", got)
	}
	if got := effectiveRemoteAddr("127.0.0.1:4000", headersWith("not-an-ip"), true); got != "" {
		t.Fatalf("invalid X-Real-IP should fail closed, got %q", got)
	}
	if got := effectiveRemoteAddr("127.0.0.1:4000", headersWith("192.168.1.25", "192.168.1.26"), true); got != "" {
		t.Fatalf("duplicate X-Real-IP should fail closed, got %q", got)
	}

	router, state := newMarketplaceTestRouter(t)
	router.lanAccess = newFakeLANAccess(t)
	enabled := true
	if _, err := state.UpdateCoreProxy(system.CoreProxyPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	// Port 443 and X-Forwarded-Proto: https allowed from loopback when core proxy is enabled.
	req := httptest.NewRequest(http.MethodGet, "/api/system", nil)
	req.Host = "homestead.local:443"
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-Real-IP", "192.168.1.25")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://homestead.local")
	res := httptest.NewRecorder()
	if !router.checkRequest(res, req) {
		t.Fatalf("expected proxied LAN HTTPS request allowed, got %d: %s", res.Code, res.Body.String())
	}

	// Off-subnet client forwarded via Caddy is rejected with 403.
	req.Header.Set("X-Real-IP", "192.168.2.20")
	res = httptest.NewRecorder()
	if router.checkRequest(res, req) || res.Code != http.StatusForbidden {
		t.Fatalf("expected off-subnet X-Real-IP rejected with 403, got %d", res.Code)
	}

	// Non-loopback peer spoofing X-Real-IP and X-Forwarded-Proto is rejected.
	spoof := httptest.NewRequest(http.MethodGet, "/api/system", nil)
	spoof.Host = "homestead.local"
	spoof.RemoteAddr = "192.168.2.20:50000"
	spoof.Header.Set("X-Real-IP", "127.0.0.1")
	spoof.Header.Set("X-Forwarded-Proto", "https")
	spoof.Header.Set("Origin", "https://homestead.local")
	res = httptest.NewRecorder()
	if router.checkRequest(res, spoof) || res.Code != http.StatusForbidden {
		t.Fatalf("expected non-loopback spoof rejected with 403, got %d", res.Code)
	}

	// When core proxy is disabled, port 443 and X-Forwarded-Proto: https are rejected.
	disabled := false
	if _, err := state.UpdateCoreProxy(system.CoreProxyPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	res = httptest.NewRecorder()
	if router.checkRequest(res, req) || res.Code != http.StatusForbidden {
		t.Fatalf("expected port 443 rejected when core proxy disabled, got %d", res.Code)
	}
}
