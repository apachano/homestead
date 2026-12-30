package core

import (
	"embed"
	"strings"
)

//go:embed templates/caddy/docker-compose.yml templates/authelia/docker-compose.yml templates/authelia/configuration.yml
var coreTemplates embed.FS

// renderTemplate loads an embedded YAML template and substitutes only allowlisted placeholders.
func renderTemplate(path string, values map[string]string) string {
	raw, err := coreTemplates.ReadFile(path)
	if err != nil {
		panic("missing embedded core template: " + path + ": " + err.Error())
	}
	replacements := make([]string, 0, len(values)*2)
	for key, val := range values {
		replacements = append(replacements, "${"+key+"}", val)
	}
	return strings.NewReplacer(replacements...).Replace(string(raw))
}
