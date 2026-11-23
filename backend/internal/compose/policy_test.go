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
			if err := ValidatePolicy("nginx", test.compose, dataDir, 8080); err == nil {
				t.Fatal("expected policy rejection")
			}
		})
	}
}

func TestValidatePolicyAllowsNamedVolumes(t *testing.T) {
	composeYAML := "services:\n  nginx:\n    image: nginx:alpine\n    volumes:\n      - nginx_data:/data\nvolumes:\n  nginx_data:\n"
	if err := ValidatePolicy("nginx", composeYAML, t.TempDir(), 8080); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePolicyAllowsConfiguredLoopbackPort(t *testing.T) {
	composeYAML := "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"127.0.0.1:8082:80\"\n"
	if err := ValidatePolicy("nginx", composeYAML, t.TempDir(), 8082); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePolicyRejectsUnsafePublishedPorts(t *testing.T) {
	tests := []struct {
		name    string
		compose string
	}{
		{"unbound", "services:\n  app:\n    image: nginx\n    ports:\n      - \"8082:80\"\n"},
		{"all interfaces", "services:\n  app:\n    image: nginx\n    ports:\n      - \"0.0.0.0:8082:80\"\n"},
		{"wrong host port", "services:\n  app:\n    image: nginx\n    ports:\n      - \"127.0.0.1:8083:80\"\n"},
		{"udp", "services:\n  app:\n    image: nginx\n    ports:\n      - \"127.0.0.1:8082:80/udp\"\n"},
		{"long syntax", "services:\n  app:\n    image: nginx\n    ports:\n      - target: 80\n        published: \"8082\"\n        host_ip: 127.0.0.1\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidatePolicy("nginx", test.compose, t.TempDir(), 8082); err == nil {
				t.Fatal("expected port policy rejection")
			}
		})
	}
}
