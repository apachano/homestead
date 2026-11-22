package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// allowedServiceKeys lists Compose service keys considered by the Phase 1 policy.
var allowedServiceKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true,
	"env_file": true, "depends_on": true, "restart": true, "ports": false,
	"expose": true, "volumes": true, "networks": true, "healthcheck": true,
	"labels": true, "container_name": true, "working_dir": true, "user": true,
	"stop_grace_period": true, "cap_drop": true, "cap_add": true,
	"privileged": true, "devices": true, "security_opt": true, "pid": true,
	"ipc": true, "uts": true, "cgroup": true, "userns_mode": true,
	"network_mode": true, "volumes_from": true,
}

// ValidatePolicy rejects unsafe Compose configuration before files are written.
func ValidatePolicy(appName, composeYAML, dataDir string) error {
	if !appNamePattern.MatchString(appName) {
		return fmt.Errorf("invalid app_name")
	}
	var document map[string]interface{}
	if err := yaml.Unmarshal([]byte(composeYAML), &document); err != nil {
		return fmt.Errorf("invalid Compose YAML: %w", err)
	}
	services, ok := document["services"].(map[string]interface{})
	if !ok || len(services) == 0 {
		return fmt.Errorf("Compose file must define at least one service")
	}
	appDir := filepath.Join(dataDir, "apps", appName)
	for serviceName, rawService := range services {
		service, ok := rawService.(map[string]interface{})
		if !ok {
			return fmt.Errorf("service %q must be a mapping", serviceName)
		}
		for key, value := range service {
			if key == "devices" || key == "security_opt" || key == "volumes_from" ||
				key == "build" || key == "include" || key == "extends" {
				return fmt.Errorf("service %q key %q is denied", serviceName, key)
			}
			allowed, exists := allowedServiceKeys[key]
			if !exists {
				return fmt.Errorf("service %q uses denied key %q", serviceName, key)
			}
			if key == "ports" {
				return fmt.Errorf("service %q key \"ports\" is denied: use the in-process proxy", serviceName)
			}
			if allowed && key == "privileged" && value == true {
				return fmt.Errorf("service %q key \"privileged\" is denied", serviceName)
			}
		}
		if err := validateHostNamespaces(serviceName, service); err != nil {
			return err
		}
		if err := validateVolumes(serviceName, service, appDir); err != nil {
			return err
		}
	}
	return nil
}

// validateHostNamespaces prevents services from sharing host namespaces.
func validateHostNamespaces(serviceName string, service map[string]interface{}) error {
	for _, key := range []string{"pid", "ipc", "uts", "cgroup", "userns_mode", "network_mode"} {
		if value, exists := service[key]; exists && strings.EqualFold(fmt.Sprint(value), "host") {
			return fmt.Errorf("service %q key %q cannot use host", serviceName, key)
		}
	}
	return nil
}

// validateVolumes rejects bind mounts that escape the application's workspace.
func validateVolumes(serviceName string, service map[string]interface{}, appDir string) error {
	volumes, _ := service["volumes"].([]interface{})
	for _, raw := range volumes {
		entry := strings.TrimSpace(fmt.Sprint(raw))
		source := entry
		if colon := strings.Index(entry, ":"); colon >= 0 {
			source = entry[:colon]
		}
		if source == "" || !strings.Contains(entry, ":") {
			continue
		}
		if !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, ".") {
			continue
		}
		if strings.TrimSpace(source) == "/var/run/docker.sock" {
			return fmt.Errorf("service %q cannot mount the Docker socket", serviceName)
		}
		if !filepath.IsAbs(source) {
			source = filepath.Join(appDir, source)
		}
		if _, err := os.Stat(source); err != nil {
			absolute, absoluteErr := filepath.Abs(source)
			if absoluteErr == nil {
				source = absolute
			}
		} else {
			resolved, err := filepath.EvalSymlinks(source)
			if err != nil {
				return fmt.Errorf("service %q volume source %q cannot be resolved", serviceName, source)
			}
			source = resolved
		}
		absoluteAppDir, err := filepath.Abs(appDir)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(absoluteAppDir, filepath.Clean(source))
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("service %q bind mount %q is outside the app directory", serviceName, source)
		}
	}
	return nil
}
