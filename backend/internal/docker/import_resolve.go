package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"homestead/internal/system"
)

// ImportPreview describes what importing a Compose-backed Foreign container will copy and adopt.
type ImportPreview struct {
	ContainerID      string   `json:"container_id"`
	ProjectName      string   `json:"project_name"`
	SuggestedAppName string   `json:"suggested_app_name"`
	SourceFiles      []string `json:"source_files,omitempty"`
	ProjectDir       string   `json:"project_dir,omitempty"`
	ResolvedMounts   []string `json:"resolved_mounts,omitempty"`
	EnvFiles         []string `json:"env_files,omitempty"`
	HostFeatures     []string `json:"host_features,omitempty"`
	RestartPolicy    string   `json:"restart_policy,omitempty"`
	CanImport        bool     `json:"can_import"`
	BlockedReason    string   `json:"blocked_reason,omitempty"`
}

// ImportResult summarizes a completed import into <DataDir>/apps/<appName>/.
type ImportResult struct {
	AppName             string `json:"app_name"`
	ProjectName         string `json:"project_name"`
	OriginalComposeFile string `json:"original_compose_file"`
	CopiedEnvFiles      int    `json:"copied_env_files"`
}

type envFileMapping struct {
	sourcePath string
	targetRel  string
}

type resolvedImportCompose struct {
	yamlBytes      []byte
	envFiles       []envFileMapping
	resolvedMounts []string
	hostFeatures   []string
	restartPolicy  string
	hasBuild       bool
}

// resolveComposeForImport rewrites relative bind-mount sources to absolute host paths rooted at
// projectDir, collects env_file entries to copy into the internal app directory, flags host-level
// Compose features, and detects unsupported build: contexts.
func resolveComposeForImport(composeYAML []byte, projectDir string) (resolvedImportCompose, error) {
	var doc map[string]interface{}
	if err := yaml.Unmarshal(composeYAML, &doc); err != nil {
		return resolvedImportCompose{}, fmt.Errorf("parse Compose YAML: %w", err)
	}
	result := resolvedImportCompose{}
	featureSet := make(map[string]bool)
	mountSet := make(map[string]bool)
	envIndex := 0
	envBySrc := make(map[string]string)
	restartSet := make(map[string]bool)

	recordEnvFile := func(raw string) (string, bool) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return raw, false
		}
		abs := trimmed
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(projectDir, abs)
		}
		clean := filepath.Clean(abs)
		if info, err := os.Stat(clean); err != nil || !info.Mode().IsRegular() {
			return raw, false
		}
		if existing, ok := envBySrc[clean]; ok {
			return existing, true
		}
		envIndex++
		base := filepath.Base(clean)
		if base == "" || base == "." || base == string(filepath.Separator) {
			base = ".env"
		}
		targetRel := fmt.Sprintf("env/%d-%s", envIndex, base)
		envBySrc[clean] = targetRel
		result.envFiles = append(result.envFiles, envFileMapping{
			sourcePath: clean,
			targetRel:  targetRel,
		})
		return targetRel, true
	}

	// Flag external volumes / networks.
	for _, section := range []struct {
		key   string
		label string
	}{
		{"volumes", "external volumes"},
		{"networks", "external networks"},
	} {
		if defs, ok := doc[section.key].(map[string]interface{}); ok {
			for _, rawDef := range defs {
				if def, ok := rawDef.(map[string]interface{}); ok {
					if ext, ok := def["external"].(bool); ok && ext {
						featureSet[section.label] = true
					}
				}
			}
		}
	}

	services, _ := doc["services"].(map[string]interface{})
	for _, rawService := range services {
		svc, ok := rawService.(map[string]interface{})
		if !ok {
			continue
		}
		if _, hasBuild := svc["build"]; hasBuild {
			result.hasBuild = true
		}
		if restart, ok := svc["restart"].(string); ok && strings.TrimSpace(restart) != "" {
			restartSet[strings.TrimSpace(restart)] = true
		}
		if priv, ok := svc["privileged"].(bool); ok && priv {
			featureSet["privileged"] = true
		}
		if netMode, ok := svc["network_mode"].(string); ok && strings.TrimSpace(netMode) == "host" {
			featureSet["network_mode: host"] = true
		}
		for _, key := range []string{"devices", "shm_size", "tmpfs", "cap_add", "ports"} {
			if _, exists := svc[key]; exists {
				featureSet[key] = true
			}
		}

		// Rewrite relative bind mounts to absolute host paths.
		if vols, ok := svc["volumes"].([]interface{}); ok {
			for i, rawVol := range vols {
				switch vol := rawVol.(type) {
				case string:
					parts := strings.SplitN(vol, ":", 3)
					if len(parts) >= 2 && isRelativeBindSource(parts[0]) {
						abs := filepath.Clean(filepath.Join(projectDir, parts[0]))
						parts[0] = abs
						vols[i] = strings.Join(parts, ":")
						mountSet[abs] = true
					} else if len(parts) >= 2 && filepath.IsAbs(parts[0]) {
						mountSet[filepath.Clean(parts[0])] = true
					}
				case map[string]interface{}:
					if typ, _ := vol["type"].(string); typ == "bind" {
						if src, ok := vol["source"].(string); ok && src != "" {
							if isRelativeBindSource(src) {
								abs := filepath.Clean(filepath.Join(projectDir, src))
								vol["source"] = abs
								mountSet[abs] = true
							} else if filepath.IsAbs(src) {
								mountSet[filepath.Clean(src)] = true
							}
						}
					}
				}
			}
			svc["volumes"] = vols
		}

		// Collect and rewrite referenced env_file entries.
		switch envField := svc["env_file"].(type) {
		case string:
			if mapped, ok := recordEnvFile(envField); ok {
				svc["env_file"] = mapped
			}
		case []interface{}:
			for i, rawEntry := range envField {
				switch entry := rawEntry.(type) {
				case string:
					if mapped, ok := recordEnvFile(entry); ok {
						envField[i] = mapped
					}
				case map[string]interface{}:
					if path, ok := entry["path"].(string); ok {
						if mapped, ok := recordEnvFile(path); ok {
							entry["path"] = mapped
						}
					}
				}
			}
			svc["env_file"] = envField
		}
	}

	for mount := range mountSet {
		result.resolvedMounts = append(result.resolvedMounts, mount)
	}
	sort.Strings(result.resolvedMounts)

	for feat := range featureSet {
		result.hostFeatures = append(result.hostFeatures, feat)
	}
	sort.Strings(result.hostFeatures)

	if len(restartSet) > 0 {
		policies := make([]string, 0, len(restartSet))
		for p := range restartSet {
			policies = append(policies, p)
		}
		sort.Strings(policies)
		result.restartPolicy = strings.Join(policies, ", ")
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return resolvedImportCompose{}, fmt.Errorf("encode resolved Compose YAML: %w", err)
	}
	result.yamlBytes = out
	return result, nil
}

// isRelativeBindSource reports whether a Compose volume source is a relative host path rather than a named volume.
func isRelativeBindSource(src string) bool {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" || filepath.IsAbs(trimmed) {
		return false
	}
	return strings.HasPrefix(trimmed, "./") ||
		strings.HasPrefix(trimmed, "../") ||
		trimmed == "." ||
		strings.Contains(trimmed, string(filepath.Separator))
}

// deriveImportedAppName turns a Compose project name into a unique, valid lowercase DNS label.
func deriveImportedAppName(projectName string, existing map[string]system.AppRecord) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(projectName)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 28 {
			break
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "app"
	}
	candidate := base
	for i := 2; i < 100; i++ {
		if _, taken := existing[candidate]; !taken && system.IsValidDNSLabel(candidate) {
			return candidate
		}
		suffix := fmt.Sprintf("-%d", i)
		trimmed := base
		if len(trimmed)+len(suffix) > 32 {
			trimmed = strings.TrimRight(trimmed[:32-len(suffix)], "-")
		}
		candidate = trimmed + suffix
	}
	return importDirectoryName(projectName)
}
