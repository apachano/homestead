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

// allowedTopLevelKeys lists the top-level Compose keys permitted in managed apps.
var allowedTopLevelKeys = map[string]bool{
	"services": true,
	"volumes":  true,
	"networks": true,
}

// allowedServiceKeys lists Compose service keys accepted by the security policy.
var allowedServiceKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true,
	"env_file": true, "depends_on": true, "restart": true, "ports": true,
	"expose": true, "volumes": true, "networks": true, "healthcheck": true,
	"labels": true, "container_name": true, "working_dir": true, "user": true,
	"stop_grace_period": true, "cap_drop": true, "cap_add": true,
	"privileged": true, "pid": true, "ipc": true, "uts": true,
	"cgroup": true, "userns_mode": true, "network_mode": true,
}

var allowedCapabilities = map[string]bool{
	"NET_BIND_SERVICE": true,
}

// ValidatePolicy rejects unsafe Compose configuration before files are written.
func ValidatePolicy(appName, composeYAML, dataDir string, hostPort int) error {
	if !system.IsValidDNSLabel(appName) {
		return fmt.Errorf("invalid app_name")
	}
	if hostPort < 1 || hostPort > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	var document map[string]interface{}
	if err := yaml.Unmarshal([]byte(composeYAML), &document); err != nil {
		return fmt.Errorf("invalid Compose YAML: %w", err)
	}
	for topKey := range document {
		if !allowedTopLevelKeys[topKey] {
			return fmt.Errorf("top-level Compose key %q is denied", topKey)
		}
	}
	declaredVolumes, err := validateTopLevelVolumes(document["volumes"])
	if err != nil {
		return err
	}
	if err := validateTopLevelNetworks(document["networks"]); err != nil {
		return err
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
		if err := validateServiceKeys(serviceName, service, appDir, hostPort); err != nil {
			return err
		}
		if err := validateHostNamespaces(serviceName, service); err != nil {
			return err
		}
		if err := validateVolumes(serviceName, service, appDir, declaredVolumes); err != nil {
			return err
		}
	}
	return nil
}

// validateTopLevelVolumes rejects external volumes, custom names/drivers, driver options, and unknown keys.
func validateTopLevelVolumes(raw interface{}) (map[string]bool, error) {
	declared := make(map[string]bool)
	if raw == nil {
		return declared, nil
	}
	volumes, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("top-level volumes must be a mapping")
	}
	for name, entry := range volumes {
		declared[name] = true
		if entry == nil {
			continue
		}
		cfg, ok := entry.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("volume %q definition must be a mapping or null", name)
		}
		for key, val := range cfg {
			switch key {
			case "labels":
			case "external":
				if val != false && val != nil {
					return nil, fmt.Errorf("volume %q cannot be external", name)
				}
			case "driver_opts":
				if val != nil {
					return nil, fmt.Errorf("volume %q driver_opts is denied", name)
				}
			case "name":
				return nil, fmt.Errorf("volume %q custom name is denied", name)
			case "driver":
				if val != nil && val != "local" {
					return nil, fmt.Errorf("volume %q custom driver is denied", name)
				}
			default:
				return nil, fmt.Errorf("volume %q key %q is denied", name, key)
			}
		}
	}
	return declared, nil
}

// validateTopLevelNetworks rejects external networks, custom names/drivers, driver options, and unknown keys.
func validateTopLevelNetworks(raw interface{}) error {
	if raw == nil {
		return nil
	}
	networks, ok := raw.(map[string]interface{})
	if !ok {
		return fmt.Errorf("top-level networks must be a mapping")
	}
	for name, entry := range networks {
		if entry == nil {
			continue
		}
		cfg, ok := entry.(map[string]interface{})
		if !ok {
			return fmt.Errorf("network %q definition must be a mapping or null", name)
		}
		for key, val := range cfg {
			switch key {
			case "labels", "internal":
			case "external":
				if val != false && val != nil {
					return fmt.Errorf("network %q cannot be external", name)
				}
			case "driver_opts":
				if val != nil {
					return fmt.Errorf("network %q driver_opts is denied", name)
				}
			case "name":
				return fmt.Errorf("network %q custom name is denied", name)
			case "driver":
				if val != nil && val != "bridge" {
					return fmt.Errorf("network %q custom driver is denied", name)
				}
			default:
				return fmt.Errorf("network %q key %q is denied", name, key)
			}
		}
	}
	return nil
}

// validateServiceKeys enforces the per-service allowlist and field-level policies.
func validateServiceKeys(serviceName string, service map[string]interface{}, appDir string, hostPort int) error {
	for key, value := range service {
		if !allowedServiceKeys[key] {
			return fmt.Errorf("service %q key %q is denied", serviceName, key)
		}
		switch key {
		case "ports":
			if err := validatePublishedPorts(serviceName, value, hostPort); err != nil {
				return err
			}
		case "privileged":
			priv, ok := value.(bool)
			if !ok || priv {
				return fmt.Errorf("service %q key \"privileged\" is denied", serviceName)
			}
		case "cap_add":
			if err := validateCapAdd(serviceName, value); err != nil {
				return err
			}
		case "env_file":
			if err := validateEnvFiles(serviceName, value, appDir); err != nil {
				return err
			}
		case "container_name":
			name, ok := value.(string)
			if !ok || strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "homestead") {
				return fmt.Errorf("service %q container_name cannot use the reserved homestead prefix", serviceName)
			}
		case "labels":
			if err := validateLabels(serviceName, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateLabels rejects Compose, Homestead, or Appliance ownership labels inside user-provided YAML.
func validateLabels(serviceName string, value interface{}) error {
	checkKey := func(rawKey string) error {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if strings.HasPrefix(key, "com.docker.compose.") ||
			strings.HasPrefix(key, "homestead.") ||
			strings.HasPrefix(key, "io.appliance.") {
			return fmt.Errorf("service %q cannot set reserved label %q", serviceName, rawKey)
		}
		return nil
	}
	switch typed := value.(type) {
	case map[string]interface{}:
		for key := range typed {
			if err := checkKey(key); err != nil {
				return err
			}
		}
		return nil
	case []interface{}:
		for _, raw := range typed {
			entry, ok := raw.(string)
			if !ok {
				return fmt.Errorf("service %q labels list entries must be strings", serviceName)
			}
			key, _, _ := strings.Cut(entry, "=")
			if err := checkKey(key); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("service %q labels must be a mapping or list", serviceName)
	}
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

// validateHostNamespaces prevents services from sharing host or sibling container namespaces.
func validateHostNamespaces(serviceName string, service map[string]interface{}) error {
	for _, key := range []string{"pid", "ipc", "uts", "cgroup", "userns_mode", "network_mode"} {
		value, exists := service[key]
		if !exists {
			continue
		}
		raw, ok := value.(string)
		if !ok {
			return fmt.Errorf("service %q key %q must be a string", serviceName, key)
		}
		lower := strings.ToLower(strings.TrimSpace(raw))
		if lower == "host" || strings.HasPrefix(lower, "container:") || strings.HasPrefix(lower, "service:") {
			return fmt.Errorf("service %q key %q cannot share host or container namespaces", serviceName, key)
		}
	}
	return nil
}

// validateVolumes strictly parses short- and long-form volume entries and rejects host escapes.
func validateVolumes(serviceName string, service map[string]interface{}, appDir string, declaredVolumes map[string]bool) error {
	rawVolumes, exists := service["volumes"]
	if !exists || rawVolumes == nil {
		return nil
	}
	volumes, ok := rawVolumes.([]interface{})
	if !ok {
		return fmt.Errorf("service %q volumes must be a list", serviceName)
	}
	for _, raw := range volumes {
		switch typed := raw.(type) {
		case string:
			entry := strings.TrimSpace(typed)
			colon := strings.Index(entry, ":")
			if colon < 0 {
				continue
			}
			source := strings.TrimSpace(entry[:colon])
			if err := validateBindSource(serviceName, source, appDir, false); err != nil {
				return err
			}
		case map[string]interface{}:
			volType, _ := typed["type"].(string)
			volType = strings.ToLower(strings.TrimSpace(volType))
			switch volType {
			case "tmpfs":
				continue
			case "volume":
				if src, ok := typed["source"].(string); ok && strings.TrimSpace(src) != "" {
					if !declaredVolumes[strings.TrimSpace(src)] {
						return fmt.Errorf("service %q references undeclared volume %q", serviceName, strings.TrimSpace(src))
					}
				}
				continue
			case "bind":
				source, ok := typed["source"].(string)
				if !ok || strings.TrimSpace(source) == "" {
					return fmt.Errorf("service %q bind volume must specify a source path", serviceName)
				}
				if err := validateBindSource(serviceName, strings.TrimSpace(source), appDir, true); err != nil {
					return err
				}
			default:
				return fmt.Errorf("service %q volume type %q is denied", serviceName, volType)
			}
		default:
			return fmt.Errorf("service %q volume entries must be strings or mappings", serviceName)
		}
	}
	return nil
}

// validateBindSource rejects interpolated paths, Docker socket mounts, and paths outside appDir.
func validateBindSource(serviceName, source, appDir string, forceBind bool) error {
	if source == "" {
		if forceBind {
			return fmt.Errorf("service %q bind mount source cannot be empty", serviceName)
		}
		return nil
	}
	if strings.Contains(source, "$") || strings.HasPrefix(source, "~") {
		return fmt.Errorf("service %q volume source cannot use environment or home expansion", serviceName)
	}
	if !forceBind && !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, ".") {
		// Named volume (e.g. "nginx_data:/data").
		return nil
	}
	cleaned := filepath.Clean(source)
	if cleaned == "/var/run/docker.sock" || cleaned == "/run/docker.sock" {
		return fmt.Errorf("service %q cannot mount the Docker socket", serviceName)
	}
	return ensureWithinAppDir(serviceName, "bind mount", source, appDir)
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
		if strings.Contains(trimmed, "$") || strings.HasPrefix(trimmed, "~") {
			return fmt.Errorf("service %q env_file cannot use environment or home expansion", serviceName)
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

// isWithinDir reports whether target is equal to or nested beneath baseDir lexically.
func isWithinDir(baseDir, target string) bool {
	relative, err := filepath.Rel(baseDir, target)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator))
}

// ensureWithinAppDir rejects absolute or relative paths (including symlinks) that escape appDir.
// It validates lexical containment before touching the filesystem, then checks every existing
// path segment beneath appDir so symlinked or dangling ancestors cannot escape.
func ensureWithinAppDir(serviceName, kind, rawPath, appDir string) error {
	absAppDir, err := filepath.Abs(appDir)
	if err != nil {
		return fmt.Errorf("service %q app directory cannot be resolved", serviceName)
	}
	absAppDir = filepath.Clean(absAppDir)

	source := rawPath
	if !filepath.IsAbs(source) {
		source = filepath.Join(absAppDir, source)
	}
	absSource, err := filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("service %q %s cannot be resolved", serviceName, kind)
	}
	absSource = filepath.Clean(absSource)

	if absSource == "/var/run/docker.sock" || absSource == "/run/docker.sock" {
		return fmt.Errorf("service %q cannot mount the Docker socket", serviceName)
	}
	// Reject escapes lexically before calling os.Lstat or filepath.EvalSymlinks.
	if !isWithinDir(absAppDir, absSource) {
		return fmt.Errorf("service %q %s must stay within the app directory", serviceName, kind)
	}

	resolvedAppDir := absAppDir
	if evaluated, evalErr := filepath.EvalSymlinks(absAppDir); evalErr == nil {
		resolvedAppDir = filepath.Clean(evaluated)
	}

	rel, err := filepath.Rel(absAppDir, absSource)
	if err != nil || rel == "." {
		return nil
	}
	current := resolvedAppDir
	for _, segment := range strings.Split(rel, string(os.PathSeparator)) {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			return fmt.Errorf("service %q %s must stay within the app directory", serviceName, kind)
		}
		entries, readErr := os.ReadDir(current)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				// Remaining segments do not exist yet, and current is already verified inside resolvedAppDir.
				return nil
			}
			return fmt.Errorf("service %q %s cannot be resolved", serviceName, kind)
		}
		var matched os.DirEntry
		for _, entry := range entries {
			if entry.Name() == segment {
				matched = entry
				break
			}
		}
		if matched == nil {
			// Segment does not exist yet under verified directory current.
			return nil
		}
		candidate := filepath.Join(current, matched.Name())
		if matched.Type()&os.ModeSymlink != 0 {
			target, evalErr := filepath.EvalSymlinks(candidate)
			if evalErr != nil {
				return fmt.Errorf("service %q %s cannot be resolved", serviceName, kind)
			}
			target = filepath.Clean(target)
			if target == "/var/run/docker.sock" || target == "/run/docker.sock" {
				return fmt.Errorf("service %q cannot mount the Docker socket", serviceName)
			}
			if !isWithinDir(resolvedAppDir, target) {
				return fmt.Errorf("service %q %s must stay within the app directory", serviceName, kind)
			}
			current = target
			continue
		}
		current = candidate
	}
	return nil
}
