package compose

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidatePolicyRejectsUnsafeCompose(t *testing.T) {
	tests := []struct {
		name    string
		compose string
	}{
		{"privileged", "services:\n  app:\n    image: nginx\n    privileged: true\n"},
		{"privileged string", "services:\n  app:\n    image: nginx\n    privileged: \"true\"\n"},
		{"host pid", "services:\n  app:\n    image: nginx\n    pid: host\n"},
		{"host ipc", "services:\n  app:\n    image: nginx\n    ipc: host\n"},
		{"host uts", "services:\n  app:\n    image: nginx\n    uts: host\n"},
		{"host cgroup", "services:\n  app:\n    image: nginx\n    cgroup: host\n"},
		{"host userns", "services:\n  app:\n    image: nginx\n    userns_mode: host\n"},
		{"host network", "services:\n  app:\n    image: nginx\n    network_mode: host\n"},
		{"container network share", "services:\n  app:\n    image: nginx\n    network_mode: container:homestead-docker-socket-proxy-1\n"},
		{"service pid share", "services:\n  app:\n    image: nginx\n    pid: service:other\n"},
		{"devices", "services:\n  app:\n    image: nginx\n    devices:\n      - /dev/sda:/dev/sda\n"},
		{"security_opt", "services:\n  app:\n    image: nginx\n    security_opt:\n      - seccomp=unconfined\n"},
		{"volumes_from", "services:\n  app:\n    image: nginx\n    volumes_from:\n      - other\n"},
		{"build", "services:\n  app:\n    build: .\n"},
		{"extends", "services:\n  app:\n    extends:\n      service: base\n"},
		{"top-level include", "include:\n  - /etc/other.yml\nservices:\n  app:\n    image: nginx\n"},
		{"top-level secrets", "secrets:\n  s:\n    file: /etc/passwd\nservices:\n  app:\n    image: nginx\n"},
		{"top-level configs", "configs:\n  c:\n    file: /etc/passwd\nservices:\n  app:\n    image: nginx\n"},
		{"top-level volume driver_opts", "volumes:\n  v:\n    driver_opts:\n      type: none\n      o: bind\n      device: /etc\nservices:\n  app:\n    image: nginx\n"},
		{"top-level external volume", "volumes:\n  v:\n    external: true\nservices:\n  app:\n    image: nginx\n"},
		{"top-level external network", "networks:\n  n:\n    external: true\nservices:\n  app:\n    image: nginx\n"},
		{"docker socket", "services:\n  app:\n    image: nginx\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n"},
		{"run docker socket", "services:\n  app:\n    image: nginx\n    volumes:\n      - /run/docker.sock:/run/docker.sock\n"},
		{"long-form bind escape", "services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: /etc\n        target: /etc\n"},
		{"long-form docker socket", "services:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: /var/run/docker.sock\n        target: /var/run/docker.sock\n"},
		{"env-interpolated bind", "services:\n  app:\n    image: nginx\n    volumes:\n      - ${HOME}:/data\n"},
		{"tilde bind", "services:\n  app:\n    image: nginx\n    volumes:\n      - ~/.ssh:/ssh\n"},
		{"non-list volumes", "services:\n  app:\n    image: nginx\n    volumes: /etc:/etc\n"},
		{"reserved container_name", "services:\n  app:\n    image: nginx\n    container_name: homestead-evil\n"},
		{"reserved compose label", "services:\n  app:\n    image: nginx\n    labels:\n      com.docker.compose.project: homestead\n"},
		{"reserved homestead label list", "services:\n  app:\n    image: nginx\n    labels:\n      - homestead.role=admin\n"},
		{"reserved appliance label map", "services:\n  app:\n    image: nginx\n    labels:\n      io.appliance.managed: \"true\"\n"},
		{"reserved appliance label list", "services:\n  app:\n    image: nginx\n    labels:\n      - io.appliance.managed=true\n"},
		{"published port", "services:\n  app:\n    image: nginx\n    ports:\n      - \"8080:80\"\n"},
		{"unknown key", "services:\n  app:\n    image: nginx\n    secrets:\n      - app_secret\n"},
		{"denied cap_add", "services:\n  app:\n    image: nginx\n    cap_add:\n      - SYS_ADMIN\n"},
		{"invalid cap_add type", "services:\n  app:\n    image: nginx\n    cap_add: SYS_ADMIN\n"},
		{"env_file absolute escape", "services:\n  app:\n    image: nginx\n    env_file: /etc/passwd\n"},
		{"env_file parent escape", "services:\n  app:\n    image: nginx\n    env_file:\n      - ../../.env\n"},
		{"env_file mapping escape", "services:\n  app:\n    image: nginx\n    env_file:\n      - path: /etc/environment\n        required: false\n"},
		{"env_file interpolation", "services:\n  app:\n    image: nginx\n    env_file: ${HOME}/.env\n"},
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

func TestValidatePolicyRejectsSymlinkAncestorEscape(t *testing.T) {
	dataDir := t.TempDir()
	appDir := filepath.Join(dataDir, "apps", "nginx")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(appDir, "escape")); err != nil {
		t.Fatal(err)
	}
	// Non-existent file under a symlink pointing outside appDir must be rejected.
	composeYAML := "services:\n  web:\n    image: nginx:alpine\n    volumes:\n      - ./escape/newdir:/data\n"
	if err := ValidatePolicy("nginx", composeYAML, dataDir, 8080); err == nil {
		t.Fatal("expected symlink ancestor escape to be rejected")
	}
	// Dangling symlink inside appDir must also be rejected.
	if err := os.Symlink("/nonexistent/target/file", filepath.Join(appDir, "dangling")); err != nil {
		t.Fatal(err)
	}
	danglingYAML := "services:\n  web:\n    image: nginx:alpine\n    env_file: ./dangling\n"
	if err := ValidatePolicy("nginx", danglingYAML, dataDir, 8080); err == nil {
		t.Fatal("expected dangling symlink to be rejected")
	}
}

func TestValidatePolicyRejectsInvalidPort(t *testing.T) {
	composeYAML := "services:\n  web:\n    image: nginx:alpine\n"
	if err := ValidatePolicy("nginx", composeYAML, t.TempDir(), 0); err == nil {
		t.Fatal("expected invalid port 0 to be rejected")
	}
	if err := ValidatePolicy("nginx", composeYAML, t.TempDir(), 70000); err == nil {
		t.Fatal("expected invalid port 70000 to be rejected")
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

func TestValidatePolicyAllowsSafeCapAddAndInAppEnvFile(t *testing.T) {
	composeYAML := "services:\n  web:\n    image: nginx:alpine\n    cap_add:\n      - NET_BIND_SERVICE\n    env_file:\n      - ./app.env\n"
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

func TestValidatePolicyRejectsUnsafeTopLevelVolumesAndNetworks(t *testing.T) {
	tests := []struct {
		name    string
		compose string
	}{
		{"volume custom name", "services:\n  app:\n    image: nginx\nvolumes:\n  data:\n    name: other-app-data\n"},
		{"volume custom driver", "services:\n  app:\n    image: nginx\nvolumes:\n  data:\n    driver: nfs\n"},
		{"volume unknown key", "services:\n  app:\n    image: nginx\nvolumes:\n  data:\n    mystery: true\n"},
		{"network custom name", "services:\n  app:\n    image: nginx\nnetworks:\n  net:\n    name: homestead-core\n"},
		{"network custom driver", "services:\n  app:\n    image: nginx\nnetworks:\n  net:\n    driver: macvlan\n"},
		{"undeclared long volume source", "services:\n  app:\n    image: nginx\n    volumes:\n      - type: volume\n        source: ghost\n        target: /data\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidatePolicy("nginx", test.compose, t.TempDir(), 8082); err == nil {
				t.Fatalf("expected policy rejection for %s", test.name)
			}
		})
	}
}
