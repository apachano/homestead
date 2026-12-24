// Package marketplace loads the locally curated app catalog.
package marketplace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"homestead/internal/compose"
	"homestead/internal/system"
)

// App describes an approved marketplace entry and its server-owned deployment template.
type App struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Version     string `json:"version,omitempty"`
	AppName     string `json:"app_name"`
	Domain      string `json:"domain"`
	Port        int    `json:"port"`
	Compose     string `json:"-"`
}

// Catalog is the validated set of apps available for one-click installation.
type Catalog struct {
	Apps []App `json:"apps"`
}

// catalogFile is the on-disk format, including server-owned Compose templates.
type catalogFile struct {
	Apps []catalogEntry `json:"apps"`
}

// catalogEntry holds one unvalidated JSON entry during catalog loading.
type catalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Version     string `json:"version"`
	AppName     string `json:"app_name"`
	Domain      string `json:"domain"`
	Port        int    `json:"port"`
	Compose     string `json:"compose"`
}

// Load reads and validates the local marketplace catalog.
func Load(path, dataDir string) (Catalog, error) {
	file, err := os.Open(path)
	if err != nil {
		return Catalog{}, fmt.Errorf("open marketplace catalog %q: %w", path, err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var fileContents catalogFile
	if err := decoder.Decode(&fileContents); err != nil {
		return Catalog{}, fmt.Errorf("decode marketplace catalog %q: %w", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return Catalog{}, fmt.Errorf("decode marketplace catalog %q: unexpected trailing data", path)
		}
		return Catalog{}, fmt.Errorf("decode marketplace catalog %q: %w", path, err)
	}
	catalog := Catalog{Apps: make([]App, 0, len(fileContents.Apps))}
	for _, entry := range fileContents.Apps {
		catalog.Apps = append(catalog.Apps, App{
			ID: entry.ID, Name: entry.Name, Description: entry.Description,
			Category: entry.Category, Version: entry.Version, AppName: entry.AppName,
			Domain: entry.Domain, Port: entry.Port, Compose: entry.Compose,
		})
	}
	if err := catalog.Validate(dataDir); err != nil {
		return Catalog{}, fmt.Errorf("validate marketplace catalog %q: %w", path, err)
	}
	return catalog, nil
}

// Validate checks each catalog entry and rejects duplicate install identities or ports.
func (catalog Catalog) Validate(dataDir string) error {
	ids := make(map[string]struct{}, len(catalog.Apps))
	appNames := make(map[string]struct{}, len(catalog.Apps))
	domains := make(map[string]struct{}, len(catalog.Apps))
	ports := make(map[int]struct{}, len(catalog.Apps))
	for index, app := range catalog.Apps {
		if !system.IsValidDNSLabel(app.ID) {
			return fmt.Errorf("apps[%d].id must be a lowercase slug", index)
		}
		if strings.TrimSpace(app.Name) == "" || strings.TrimSpace(app.Description) == "" ||
			strings.TrimSpace(app.Category) == "" {
			return fmt.Errorf("app %q must have a name, description, and category", app.ID)
		}
		if _, exists := ids[app.ID]; exists {
			return fmt.Errorf("duplicate marketplace id %q", app.ID)
		}
		if _, exists := appNames[app.AppName]; exists {
			return fmt.Errorf("duplicate app name %q", app.AppName)
		}
		if _, exists := domains[app.Domain]; exists {
			return fmt.Errorf("duplicate app domain %q", app.Domain)
		}
		if _, exists := ports[app.Port]; exists {
			return fmt.Errorf("duplicate app port %d", app.Port)
		}
		request := compose.DeployRequest{
			AppName: app.AppName,
			Compose: app.Compose,
			Domain:  app.Domain,
			Port:    app.Port,
		}
		if err := request.Validate(); err != nil {
			return fmt.Errorf("app %q: %w", app.ID, err)
		}
		if err := compose.ValidatePolicy(app.AppName, app.Compose, dataDir, app.Port); err != nil {
			return fmt.Errorf("app %q Compose template: %w", app.ID, err)
		}
		ids[app.ID] = struct{}{}
		appNames[app.AppName] = struct{}{}
		domains[app.Domain] = struct{}{}
		ports[app.Port] = struct{}{}
	}
	return nil
}

// Find returns an approved app with the requested catalog ID.
func (catalog Catalog) Find(id string) (App, bool) {
	for _, app := range catalog.Apps {
		if app.ID == id {
			return app, true
		}
	}
	return App{}, false
}

// IsNewerVersion reports whether available represents a newer release than installed.
// Both values must be non-empty numeric dot-separated versions (with optional leading "v").
func IsNewerVersion(installed, available string) bool {
	currentParts, ok := parseNumericVersion(installed)
	if !ok {
		return false
	}
	targetParts, ok := parseNumericVersion(available)
	if !ok {
		return false
	}
	maxLen := len(currentParts)
	if len(targetParts) > maxLen {
		maxLen = len(targetParts)
	}
	for i := 0; i < maxLen; i++ {
		var cur, tgt int
		if i < len(currentParts) {
			cur = currentParts[i]
		}
		if i < len(targetParts) {
			tgt = targetParts[i]
		}
		if tgt != cur {
			return tgt > cur
		}
	}
	return false
}

// parseNumericVersion splits a version like "1.2.3" or "v1.2.3" into integer segments.
func parseNumericVersion(raw string) ([]int, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if trimmed == "" {
		return nil, false
	}
	// Strip optional prerelease or build metadata when comparing release numbers.
	if idx := strings.IndexAny(trimmed, "-+"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	segments := strings.Split(trimmed, ".")
	parts := make([]int, 0, len(segments))
	for _, segment := range segments {
		if segment == "" {
			return nil, false
		}
		num, err := strconv.Atoi(segment)
		if err != nil || num < 0 {
			return nil, false
		}
		parts = append(parts, num)
	}
	return parts, len(parts) > 0
}
