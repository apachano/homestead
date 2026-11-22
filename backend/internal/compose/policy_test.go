package compose

import (
	"path/filepath"
	"testing"
)

func TestValidatePolicyRejectsUnsafeCompose(t *testing.T) {
	tests := []struct {
		name    string
		compose string
	}{
		{"privileged", "services:\n  app:\n    image: nginx\n    privileged: true\n"},
		{"host pid", "services:\n  app:\n    image: nginx\n    pid: host\n"},
		{"host network", "services:\n  app:\n    image: nginx\n    network_mode: host\n"},
		{"devices", "services:\n  app:\n    image: nginx\n    devices:\n      - /dev/sda:/dev/sda\n"},
		{"docker socket", "services:\n  app:\n    image: nginx\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n"},
		{"published port", "services:\n  app:\n    image: nginx\n    ports:\n      - \"8080:80\"\n"},
		{"unknown key", "services:\n  app:\n    image: nginx\n    secrets:\n      - app_secret\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir())
			if err := ValidatePolicy("nginx", test.compose, dataDir); err == nil {
				t.Fatal("expected policy rejection")
			}
		})
	}
}

func TestValidatePolicyAllowsNamedVolumes(t *testing.T) {
	composeYAML := "services:\n  nginx:\n    image: nginx:alpine\n    volumes:\n      - nginx_data:/data\nvolumes:\n  nginx_data:\n"
	if err := ValidatePolicy("nginx", composeYAML, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}
