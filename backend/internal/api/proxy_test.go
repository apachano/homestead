package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"

	"homestead/internal/system"
)

func TestFallbackProxyBlocksRequireSSORoutes(t *testing.T) {
	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	parsed, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}

	store, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("protected", system.AppRecord{
		Routes: []system.Route{
			{Host: "secret", Port: port, RequireSSO: true, Enabled: true},
			{Host: "", Path: "/secret", Port: port, RequireSSO: true, Enabled: true},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("public", system.AppRecord{
		Routes: []system.Route{
			{Host: "public", Port: port, RequireSSO: false, Enabled: true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	proxy, err := NewProxy("127.0.0.1:0", store, newFakeLANAccess(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		host string
		path string
		want int
	}{
		{host: "secret.local", path: "/", want: http.StatusServiceUnavailable},
		{host: "homestead.local", path: "/secret", want: http.StatusServiceUnavailable},
		{host: "public.local", path: "/", want: http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
		req.Host = tc.host
		req.RemoteAddr = "192.168.1.25:50000"
		rec := httptest.NewRecorder()
		proxy.serve(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s%s = %d, want %d: %s", tc.host, tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
	if upstreamHits != 1 {
		t.Fatalf("upstreamHits = %d, want 1 (only public route forwarded)", upstreamHits)
	}
}

func TestLocalSuffixDoesNotCollideDistinctHosts(t *testing.T) {
	if got := system.ApplyLocalSuffix("foo", "-dev"); got != "foo-dev" {
		t.Fatalf("ApplyLocalSuffix(foo, -dev) = %q, want foo-dev", got)
	}
	if got := system.ApplyLocalSuffix("foo-dev", "-dev"); got != "foo-dev-dev" {
		t.Fatalf("ApplyLocalSuffix(foo-dev, -dev) = %q, want foo-dev-dev", got)
	}

	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	parsed, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}

	store, err := system.NewStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("protected", system.AppRecord{
		Routes: []system.Route{{Host: "foo", Port: port, RequireSSO: true, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutApp("public", system.AppRecord{
		Routes: []system.Route{{Host: "foo-dev", Port: port, RequireSSO: false, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}

	proxy, err := NewProxy("127.0.0.1:0", store, newFakeLANAccess(t))
	if err != nil {
		t.Fatal(err)
	}
	proxy.SetLocalSuffix("-dev")

	for _, tc := range []struct {
		host string
		want int
	}{
		{host: "foo-dev.local", want: http.StatusServiceUnavailable},
		{host: "foo-dev-dev.local", want: http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/", nil)
		req.Host = tc.host
		req.RemoteAddr = "192.168.1.25:50000"
		rec := httptest.NewRecorder()
		proxy.serve(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s = %d, want %d: %s", tc.host, rec.Code, tc.want, rec.Body.String())
		}
	}
	if upstreamHits != 1 {
		t.Fatalf("upstreamHits = %d, want 1", upstreamHits)
	}
}
