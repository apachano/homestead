package marketplace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const validCatalog = `{
  "apps": [{
    "id": "nginx-demo",
    "name": "Nginx",
    "description": "A lightweight web server.",
    "category": "Web",
    "app_name": "nginx-demo",
    "domain": "nginx-demo",
    "port": 8082,
    "compose": "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
  }]
}`

func TestLoadValidatesCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte(validCatalog), 0o600); err != nil {
		t.Fatal(err)
	}

	catalog, err := Load(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app, found := catalog.Find("nginx-demo")
	if !found || app.Name != "Nginx" || !strings.Contains(app.Compose, "nginx:alpine") {
		t.Fatalf("loaded marketplace app = %#v, found = %t", app, found)
	}
}

func TestLoadRejectsPublishedPortsOutsideLoopback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	unsafe := strings.Replace(validCatalog, "127.0.0.1:8082:80", "8082:80", 1)
	if err := os.WriteFile(path, []byte(unsafe), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path, t.TempDir()); err == nil {
		t.Fatal("expected catalog with an unbound published port to be rejected")
	}
}

func TestRepositoryCatalogLoads(t *testing.T) {
	_, testFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not locate marketplace test file")
	}
	path := filepath.Join(filepath.Dir(testFile), "../../../marketplace/catalog.json")
	catalog, err := Load(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Apps) == 0 {
		t.Fatal("repository marketplace catalog should contain an approved app")
	}
}

func TestUATCatalogLoads(t *testing.T) {
	_, testFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not locate marketplace test file")
	}
	path := filepath.Join(filepath.Dir(testFile), "../../../dev/uat/catalog.json")
	catalog, err := Load(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Apps) < 2 {
		t.Fatalf("expected UAT marketplace catalog to include multiple entries, got %d", len(catalog.Apps))
	}
}

func TestIsNewerVersion(t *testing.T) {
	tests := []struct {
		name      string
		installed string
		available string
		want      bool
	}{
		{name: "minor bump", installed: "1.0.0", available: "1.1.0", want: true},
		{name: "major bump", installed: "1.9.9", available: "2.0.0", want: true},
		{name: "numeric not lexical", installed: "1.2.0", available: "1.10.0", want: true},
		{name: "leading v ignored", installed: "v1.0.0", available: "v1.0.1", want: true},
		{name: "equal versions", installed: "1.0.0", available: "1.0.0", want: false},
		{name: "downgrade rejected", installed: "1.2.0", available: "1.1.0", want: false},
		{name: "empty installed", installed: "", available: "1.0.0", want: false},
		{name: "empty available", installed: "1.0.0", available: "", want: false},
		{name: "non-numeric", installed: "latest", available: "1.0.0", want: false},
		{name: "short vs full", installed: "1.0", available: "1.0.1", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNewerVersion(tc.installed, tc.available); got != tc.want {
				t.Errorf("IsNewerVersion(%q, %q) = %t, want %t", tc.installed, tc.available, got, tc.want)
			}
		})
	}
}
