package gradle

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// versionCatalog es el contenido relevante de gradle/libs.versions.toml.
// Gradle permite declarar plugins y dependencias con alias (libs.android.core),
// y Rain necesita resolverlos sin ejecutar Gradle.
type versionCatalog struct {
	Versions  map[string]string
	Plugins   map[string]string
	Libraries map[string]string
}

var (
	reCatalogSection = regexp.MustCompile(`^\[([^]]+)\]$`)
	reCatalogPlugin  = regexp.MustCompile(`id\s*=\s*"([^"]+)"`)
	reCatalogModule  = regexp.MustCompile(`module\s*=\s*"([^"]+)"`)
	reCatalogGroup   = regexp.MustCompile(`group\s*=\s*"([^"]+)"`)
	reCatalogName    = regexp.MustCompile(`name\s*=\s*"([^"]+)"`)
	reCatalogVersion = regexp.MustCompile(`version\s*=\s*"([^"]+)"`)
	reCatalogRef     = regexp.MustCompile(`version\.ref\s*=\s*"([^"]+)"`)
)

// loadVersionCatalog lee el catálogo de versiones de un proyecto. Si no hay
// catálogo, devuelve uno vacío: los proyectos que escriben coordenadas o ids
// literalos siguen funcionando igual.
func loadVersionCatalog(root string) *versionCatalog {
	catalog := newVersionCatalog()
	data, err := os.ReadFile(filepath.Join(root, "gradle", "libs.versions.toml"))
	if err != nil {
		return catalog
	}
	return parseVersionCatalog(string(data))
}

func newVersionCatalog() *versionCatalog {
	return &versionCatalog{
		Versions:  map[string]string{},
		Plugins:   map[string]string{},
		Libraries: map[string]string{},
	}
}

// parseVersionCatalog interpreta las tablas [versions], [libraries] y
// [plugins] con un escaneo de líneas: los alias son literales y no dependen de
// expresiones de Kotlin.
func parseVersionCatalog(src string) *versionCatalog {
	catalog := newVersionCatalog()
	versions := map[string]string{}
	section := ""

	for _, raw := range strings.Split(stripComments(src), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := reCatalogSection.FindStringSubmatch(line); m != nil {
			section = m[1]
			continue
		}
		key, value, ok := splitTOMLAssignment(line)
		if !ok {
			continue
		}

		switch section {
		case "versions":
			value := unquoteTOML(value)
			versions[key] = value
			catalog.Versions[key] = value
		case "plugins":
			if m := reCatalogPlugin.FindStringSubmatch(value); m != nil {
				catalog.Plugins[normalizeCatalogAlias(key)] = m[1]
			}
		case "libraries":
			if coord := catalogCoordinate(value, versions); coord != "" {
				catalog.Libraries[normalizeCatalogAlias(key)] = coord
			}
		}
	}
	return catalog
}

// splitTOMLAssignment separa "clave = valor". La clave puede ir entre comillas
// (los alias con puntos suelen escribirse así).
func splitTOMLAssignment(line string) (string, string, bool) {
	i := strings.Index(line, "=")
	if i < 0 {
		return "", "", false
	}
	key := strings.TrimSpace(line[:i])
	if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') {
		key = unquoteTOML(key)
	}
	return key, strings.TrimSpace(line[i+1:]), true
}

// catalogCoordinate convierte una entrada de [libraries] en "grupo:artefacto:
// versión". Acepta tanto `module = "g:a"` como `group`/`name` por separado,
// con versión literal o `version.ref`.
func catalogCoordinate(value string, versions map[string]string) string {
	if strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'") {
		return unquoteTOML(value)
	}

	coord := ""
	if m := reCatalogModule.FindStringSubmatch(value); m != nil {
		coord = m[1]
	} else {
		group, name := "", ""
		if m := reCatalogGroup.FindStringSubmatch(value); m != nil {
			group = m[1]
		}
		if m := reCatalogName.FindStringSubmatch(value); m != nil {
			name = m[1]
		}
		if group != "" && name != "" {
			coord = group + ":" + name
		}
	}
	if coord == "" {
		return ""
	}

	version := ""
	if m := reCatalogVersion.FindStringSubmatch(value); m != nil {
		version = m[1]
	} else if m := reCatalogRef.FindStringSubmatch(value); m != nil {
		version = versions[m[1]]
	}
	if version != "" {
		coord += ":" + version
	}
	return coord
}

func unquoteTOML(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		return strings.Trim(value, `"'`)
	}
	return value
}

// normalizeCatalogAlias unifica la forma del TOML con la del acceso en Kotlin:
// `androidApplication`, `android-application` y `libs.plugins.android.application`
// apuntan al mismo alias.
func normalizeCatalogAlias(alias string) string {
	alias = strings.TrimSpace(alias)
	var out strings.Builder
	runes := []rune(alias)
	for i, r := range runes {
		switch {
		case r == '.' || r == '_' || r == '-':
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "-") {
				out.WriteByte('-')
			}
		case unicode.IsUpper(r):
			if i > 0 && !strings.HasSuffix(out.String(), "-") {
				out.WriteByte('-')
			}
			out.WriteRune(unicode.ToLower(r))
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// plugin resuelve `libs.plugins.androidApplication` al id del plugin.
func (c *versionCatalog) plugin(alias string) (string, bool) {
	alias = strings.TrimPrefix(strings.TrimSpace(alias), "libs.plugins.")
	if id, ok := c.Plugins[alias]; ok {
		return id, true
	}
	id, ok := c.Plugins[normalizeCatalogAlias(alias)]
	return id, ok
}

// library resuelve `libs.androidx.core.ktx` a una coordenada Maven.
func (c *versionCatalog) library(alias string) (string, bool) {
	alias = strings.TrimPrefix(strings.TrimSpace(alias), "libs.")
	if coord, ok := c.Libraries[alias]; ok {
		return coord, true
	}
	coord, ok := c.Libraries[normalizeCatalogAlias(alias)]
	return coord, ok
}

var reVersionAccessor = regexp.MustCompile(
	`^libs\.versions\.([A-Za-z0-9_.]+)\.get\(\)(?:\.toIntOrNull\(\))?$`)

// versionExpression resuelve `libs.versions.versionCode.get()` y su variante
// `.toIntOrNull()`, usadas para la versión en proyectos como ImageToolbox.
func (c *versionCatalog) versionExpression(expr string) (string, bool) {
	m := reVersionAccessor.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		return "", false
	}
	alias := m[1]
	if value, ok := c.Versions[alias]; ok {
		return value, true
	}
	value, ok := c.Versions[normalizeCatalogAlias(alias)]
	return value, ok
}
