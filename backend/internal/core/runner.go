package core

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"homestead/internal/system"
)

//go:embed catalog/caddy/manifest.json catalog/caddy/docker-compose.yml catalog/rauthy/manifest.json catalog/rauthy/docker-compose.yml catalog/rauthy/config.toml catalog/rauthy/bootstrap/clients.json catalog/rauthy/bootstrap/groups.json
var coreCatalog embed.FS

var secretNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,31}$`)

// AppProvides declares generic capability targets an app exposes for Homestead Settings.
type AppProvides struct {
	Proxy *system.ProvidesProxy `json:"proxy,omitempty"`
	SSO   *system.ProvidesSSO   `json:"sso,omitempty"`
}

// AppManifest is the declarative package format shared by bundled core apps and future Marketplace apps.
type AppManifest struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Category    string              `json:"category"`
	Version     string              `json:"version,omitempty"`
	Role        string              `json:"role,omitempty"`
	ComposeFile string              `json:"compose_file"`
	ConfigFiles []string            `json:"config_files,omitempty"`
	Secrets     []system.SecretSpec `json:"secrets,omitempty"`
	Routes      []system.Route      `json:"routes,omitempty"`
	Provides    AppProvides         `json:"provides,omitempty"`
}

// LoadCoreManifest loads and validates an embedded core app manifest by catalog ID.
func LoadCoreManifest(id string) (AppManifest, error) {
	if !system.IsValidDNSLabel(id) {
		return AppManifest{}, fmt.Errorf("invalid core app id %q", id)
	}
	raw, err := coreCatalog.ReadFile("catalog/" + id + "/manifest.json")
	if err != nil {
		return AppManifest{}, fmt.Errorf("read core manifest %q: %w", id, err)
	}
	var manifest AppManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return AppManifest{}, fmt.Errorf("decode core manifest %q: %w", id, err)
	}
	if manifest.ID != id || strings.TrimSpace(manifest.ComposeFile) == "" {
		return AppManifest{}, fmt.Errorf("core manifest %q is incomplete", id)
	}
	for _, spec := range manifest.Secrets {
		if !secretNamePattern.MatchString(spec.Name) {
			return AppManifest{}, fmt.Errorf("core manifest %q has invalid secret name %q", id, spec.Name)
		}
		if spec.Format != "base64_32" && spec.Format != "hex_32" {
			return AppManifest{}, fmt.Errorf("core manifest %q has unsupported secret format %q", id, spec.Format)
		}
	}
	for _, route := range manifest.Routes {
		if err := system.ValidateRoute(route); err != nil {
			return AppManifest{}, fmt.Errorf("core manifest %q: %w", id, err)
		}
	}
	return manifest, nil
}

// PrepareCoreApp prepares an app directory identically for bundled core apps and Marketplace apps:
// creates persistent dirs, generates missing 0600 secrets once, writes declared Compose/config files,
// and emits a 0600 .env file read natively by docker compose.
func PrepareCoreApp(appDir string, manifest AppManifest, serverName string, extraEnv map[string]string) (map[string]string, error) {
	return prepareCoreApp(appDir, manifest, serverName, extraEnv, nil)
}

// prepareCoreApp writes the app bundle while optionally preserving existing config files listed in skipExisting.
func prepareCoreApp(appDir string, manifest AppManifest, serverName string, extraEnv map[string]string, skipExisting map[string]bool) (map[string]string, error) {
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		return nil, fmt.Errorf("create app dir %s: %w", appDir, err)
	}
	name := strings.ToLower(strings.TrimSpace(serverName))
	if !system.IsValidDNSLabel(name) {
		name = system.DefaultServerName
	}

	env := map[string]string{
		"HOMESTEAD_SERVER_NAME": name,
		"HOMESTEAD_DOMAIN":      name + ".local",
		"HOMESTEAD_SSO_HOST":    system.AuthProviderRauthy,
		"HOMESTEAD_DATA_DIR":    appDir,
		"HOMESTEAD_UID":         strconv.Itoa(os.Getuid()),
		"HOMESTEAD_GID":         strconv.Itoa(os.Getgid()),
	}
	for key, val := range extraEnv {
		env[key] = val
	}

	if len(manifest.Secrets) > 0 {
		secretsDir := filepath.Join(appDir, "secrets")
		if err := os.MkdirAll(secretsDir, 0o700); err != nil {
			return nil, fmt.Errorf("create secrets dir %s: %w", secretsDir, err)
		}
		if err := os.Chmod(secretsDir, 0o700); err != nil {
			return nil, fmt.Errorf("secure secrets dir %s: %w", secretsDir, err)
		}
		for _, spec := range manifest.Secrets {
			val, err := ensureDeclaredSecret(filepath.Join(secretsDir, spec.Name), spec)
			if err != nil {
				return nil, err
			}
			env["HOMESTEAD_SECRET_"+strings.ToUpper(spec.Name)] = val
		}
	}

	composePath := "catalog/" + manifest.ID + "/" + manifest.ComposeFile
	composeBytes, err := coreCatalog.ReadFile(composePath)
	if err != nil {
		return nil, fmt.Errorf("read compose template %s: %w", composePath, err)
	}
	if err := writeFileAtomic(filepath.Join(appDir, "docker-compose.yml"), composeBytes, 0o600); err != nil {
		return nil, fmt.Errorf("write docker-compose.yml for %s: %w", manifest.ID, err)
	}

	for _, rel := range manifest.ConfigFiles {
		target := filepath.Join(appDir, filepath.FromSlash(rel))
		if skipExisting[rel] {
			if _, statErr := os.Stat(target); statErr == nil {
				continue
			}
		}
		srcPath := "catalog/" + manifest.ID + "/" + rel
		raw, readErr := coreCatalog.ReadFile(srcPath)
		if readErr != nil {
			return nil, fmt.Errorf("read config template %s: %w", srcPath, readErr)
		}
		rendered := substituteEnv(string(raw), env)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, fmt.Errorf("create config dir for %s: %w", rel, err)
		}
		if err := writeFileAtomic(target, []byte(rendered), 0o600); err != nil {
			return nil, fmt.Errorf("write config %s for %s: %w", rel, manifest.ID, err)
		}
	}

	composeEnv := make(map[string]string, len(env))
	composeText := string(composeBytes)
	for key, val := range env {
		if strings.HasPrefix(key, "HOMESTEAD_SECRET_") && !strings.Contains(composeText, key) {
			continue
		}
		composeEnv[key] = val
	}
	if err := writeEnvFile(filepath.Join(appDir, ".env"), composeEnv); err != nil {
		return nil, fmt.Errorf("write .env for %s: %w", manifest.ID, err)
	}
	return env, nil
}

// ensureDeclaredSecret reads an existing 0600 secret (repairing permissions if needed)
// or generates a new random secret according to spec.Format.
func ensureDeclaredSecret(path string, spec system.SecretSpec) (string, error) {
	existing, err := os.ReadFile(path)
	if err == nil {
		if chmodErr := os.Chmod(path, 0o600); chmodErr != nil {
			return "", fmt.Errorf("secure secret %s: %w", spec.Name, chmodErr)
		}
		return strings.TrimSpace(string(existing)), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read secret %s: %w", spec.Name, err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate secret %s: %w", spec.Name, err)
	}
	var encoded string
	switch spec.Format {
	case "base64_32":
		encoded = base64.StdEncoding.EncodeToString(raw)
	case "hex_32":
		encoded = hex.EncodeToString(raw)
	default:
		return "", fmt.Errorf("unsupported secret format %q", spec.Format)
	}
	value := spec.Prefix + encoded
	if err := writeFileAtomic(path, []byte(value), 0o600); err != nil {
		return "", fmt.Errorf("write secret %s: %w", spec.Name, err)
	}
	return value, nil
}

// substituteEnv replaces ${KEY} placeholders with values from env without shell execution.
func substituteEnv(text string, env map[string]string) string {
	replacements := make([]string, 0, len(env)*2)
	for key, val := range env {
		replacements = append(replacements, "${"+key+"}", val)
	}
	return strings.NewReplacer(replacements...).Replace(text)
}

// writeEnvFile writes a deterministic 0600 .env file with single-line safe values for docker compose.
func writeEnvFile(path string, env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		val := strings.ReplaceAll(env[k], "\n", "")
		val = strings.ReplaceAll(val, "\r", "")
		fmt.Fprintf(&b, "%s=%s\n", k, val)
	}
	return writeFileAtomic(path, []byte(b.String()), 0o600)
}
