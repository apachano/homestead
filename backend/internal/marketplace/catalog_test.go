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
