package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"homestead/internal/system"
)

func TestResolveComposeForImportRewritesPathsAndFlagsHostFeatures(t *testing.T) {
	projectDir := t.TempDir()
	envPath := filepath.Join(projectDir, ".env")
	if err := os.WriteFile(envPath, []byte("SECRET_KEY=abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`
services:
  frigate:
    image: ghcr.io/blakeblackshear/frigate:stable
    restart: unless-stopped
    shm_size: "256mb"
    privileged: true
    network_mode: host
    devices:
      - /dev/dri/renderD128:/dev/dri/renderD128
    tmpfs:
      - /tmp/cache
    env_file:
      - .env
    volumes:
      - ./config:/config
      - type: bind
        source: ./media
        target: /media/frigate
      - named_vol:/var/lib/data
volumes:
  named_vol:
  ext_vol:
    external: true
`)
	resolved, err := resolveComposeForImport(raw, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.hasBuild {
		t.Fatal("did not expect hasBuild=true")
	}
	if resolved.restartPolicy != "unless-stopped" {
		t.Fatalf("restartPolicy = %q, want unless-stopped", resolved.restartPolicy)
	}
	wantConfig := filepath.Join(projectDir, "config")
	wantMedia := filepath.Join(projectDir, "media")
	yamlText := string(resolved.yamlBytes)
	if !strings.Contains(yamlText, wantConfig+":/config") {
		t.Fatalf("relative short bind mount was not resolved to absolute path:\n%s", yamlText)
	}
	if !strings.Contains(yamlText, "source: "+wantMedia) {
		t.Fatalf("relative long bind mount was not resolved to absolute path:\n%s", yamlText)
	}
	if !strings.Contains(yamlText, "named_vol:/var/lib/data") {
		t.Fatalf("named volume should remain unchanged:\n%s", yamlText)
	}
	if len(resolved.envFiles) != 1 || resolved.envFiles[0].sourcePath != envPath || !strings.HasPrefix(resolved.envFiles[0].targetRel, "env/") {
		t.Fatalf("unexpected envFiles mapping: %+v", resolved.envFiles)
	}
	for _, wantFeat := range []string{"devices", "external volumes", "network_mode: host", "privileged", "shm_size", "tmpfs"} {
		if !slices.Contains(resolved.hostFeatures, wantFeat) {
			t.Fatalf("missing host feature %q in %v", wantFeat, resolved.hostFeatures)
		}
	}
}

func TestResolveComposeForImportDetectsBuildContext(t *testing.T) {
	raw := []byte("services:\n  web:\n    build: ./src\n")
	resolved, err := resolveComposeForImport(raw, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.hasBuild {
		t.Fatal("expected hasBuild=true for service with build:")
	}
}

func TestDeriveImportedAppNameAvoidsCollisions(t *testing.T) {
	existing := map[string]system.AppRecord{
		"frigate": {Domain: "frigate"},
	}
	if got := deriveImportedAppName("Frigate_NVR!", existing); got != "frigate-nvr" {
		t.Fatalf("got %q, want frigate-nvr", got)
	}
	if got := deriveImportedAppName("frigate", existing); got != "frigate-2" {
		t.Fatalf("got %q, want frigate-2", got)
	}
}
