package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"homestead/internal/system"
)

// allowedServiceKeys lists Compose service keys considered by the Phase 1 policy.
var allowedServiceKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true,
	"env_file": true, "depends_on": true, "restart": true, "ports": true,
	"expose": true, "volumes": true, "networks": true, "healthcheck": true,
	"labels": true, "container_name": true, "working_dir": true, "user": true,
	"stop_grace_period": true, "cap_drop": true, "cap_add": true,
	"privileged": true, "devices": true, "security_opt": true, "pid": true,
	"ipc": true, "uts": true, "cgroup": true, "userns_mode": true,
	"network_mode": true, "volumes_from": true,
}

var allowedCapabilities = map[string]bool{
	"NET_BIND_SERVICE": true,
}

// ValidatePolicy rejects unsafe Compose configuration before files are written.
func ValidatePolicy(appName, composeYAML, dataDir string, hostPort int) error {
	if !system.IsValidDNSLabel(appName) {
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
				if err := validatePublishedPorts(serviceName, value, hostPort); err != nil {
					return err
				}
				continue
			}
			if allowed && key == "privileged" && value == true {
				return fmt.Errorf("service %q key \"privileged\" is denied", serviceName)
			}
			if key == "cap_add" {
				if err := validateCapAdd(serviceName, value); err != nil {
					return err
				}
			}
			if key == "env_file" {
				if err := validateEnvFiles(serviceName, value, appDir); err != nil {
					return err
				}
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

// validatePublishedPorts permits only TCP bindings on loopback at the app's configured port.
func validatePublishedPorts(serviceName string, value interface{}, hostPort int) error {
	ports, ok := value.([]interface{})
	if !ok {
		return fmt.Errorf("service %q ports must be a list of loopback-bound mappings", serviceName)
	}
	for _, rawPort := range ports {
		mapping, ok := rawPort.(string)
		if !ok {
			return fmt.Errorf("service %q ports must use short-form string mappings", serviceName)
		}
		parts := strings.Split(mapping, "/")
		if len(parts) > 2 || (len(parts) == 2 && parts[1] != "tcp") {
			return fmt.Errorf("service %q port mapping %q must use TCP", serviceName, mapping)
		}
		address := strings.Split(parts[0], ":")
		if len(address) != 3 || address[0] != "127.0.0.1" {
			return fmt.Errorf("service %q port mapping %q must bind to 127.0.0.1", serviceName, mapping)
		}
		published, publishedErr := strconv.Atoi(address[1])
		target, targetErr := strconv.Atoi(address[2])
		if publishedErr != nil || targetErr != nil ||
			published < 1 || published > 65535 ||
			target < 1 || target > 65535 || published != hostPort {
			return fmt.Errorf("service %q port mapping %q must publish the configured host port %d", serviceName, mapping, hostPort)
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
		if err := ensureWithinAppDir(serviceName, "bind mount", source, appDir); err != nil {
			return err
		}
	}
	return nil
}

// validateCapAdd permits only explicitly allowlisted Linux capabilities.
func validateCapAdd(serviceName string, value interface{}) error {
	entries, ok := value.([]interface{})
	if !ok {
		return fmt.Errorf("service %q cap_add must be a list of capability names", serviceName)
	}
	for _, raw := range entries {
		capability, ok := raw.(string)
		if !ok {
			return fmt.Errorf("service %q cap_add entries must be strings", serviceName)
		}
		normalized := strings.ToUpper(strings.TrimSpace(capability))
		normalized = strings.TrimPrefix(normalized, "CAP_")
		if !allowedCapabilities[normalized] {
			return fmt.Errorf("service %q capability %q is denied", serviceName, capability)
		}
	}
	return nil
}

// validateEnvFiles ensures every env_file reference stays inside the application's workspace.
func validateEnvFiles(serviceName string, value interface{}, appDir string) error {
	checkPath := func(rawPath string) error {
		trimmed := strings.TrimSpace(rawPath)
		if trimmed == "" {
			return fmt.Errorf("service %q env_file path cannot be empty", serviceName)
		}
		return ensureWithinAppDir(serviceName, "env_file", trimmed, appDir)
	}
	switch typed := value.(type) {
	case string:
		return checkPath(typed)
	case []interface{}:
		for _, raw := range typed {
			switch item := raw.(type) {
			case string:
				if err := checkPath(item); err != nil {
					return err
				}
			case map[string]interface{}:
				pathValue, ok := item["path"].(string)
				if !ok {
					return fmt.Errorf("service %q env_file mapping must include a string path", serviceName)
				}
				if err := checkPath(pathValue); err != nil {
					return err
				}
			default:
				return fmt.Errorf("service %q env_file entries must be paths or mappings", serviceName)
			}
		}
		return nil
	default:
		return fmt.Errorf("service %q env_file must be a path or list of paths", serviceName)
	}
}

// ensureWithinAppDir rejects absolute or relative paths (including symlinks) that escape appDir.
func ensureWithinAppDir(serviceName, kind, rawPath, appDir string) error {
	source := rawPath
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
			return fmt.Errorf("service %q %s %q cannot be resolved", serviceName, kind, source)
		}
		source = resolved
	}
	absoluteAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return err
	}
	if resolvedAppDir, err := filepath.EvalSymlinks(absoluteAppDir); err == nil {
		absoluteAppDir = resolvedAppDir
	}
	relative, err := filepath.Rel(absoluteAppDir, filepath.Clean(source))
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("service %q %s %q is outside the app directory", serviceName, kind, source)
	}
	return nil
}
