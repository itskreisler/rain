package gradle

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// valueResolver resuelve los val del build.gradle.kts que no son literales.
// Buddy, por ejemplo, lee BuildInfo.java y saca la versión con Regex(...).
// Rain no ejecuta Gradle, pero puede reproducir ese caso sin evaluar Kotlin.
type valueResolver struct {
	files   map[string]string
	values  map[string]string
	catalog *versionCatalog
}

var (
	reFileReadText = regexp.MustCompile(
		`val\s+([A-Za-z_]\w*)\s*=\s*file\(\s*"([^"]+)"\s*\)\s*\.\s*readText\s*\(\s*\)`)
	reRegexCapture = regexp.MustCompile(
		`(?s)val\s+([A-Za-z_]\w*)\s*=\s*Regex\(\s*(?:"""(.*)"""|"((?:\\.|[^"\\])*)")\s*\)` +
			`\s*\.\s*find\s*\(\s*([A-Za-z_]\w*)\s*\)\s*!!\s*\.` +
			`groupValues\s*\[\s*(\d+)\s*\]`)
	reStringVal      = regexp.MustCompile(`val\s+([A-Za-z_]\w*)\s*=\s*"([^"]*)"`)
	reIdentifier     = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*$`)
	reNumericLiteral = regexp.MustCompile(`^\d+$`)
)

// newValueResolver lee los ficheros referenciados con file(...).readText() y
// calcula las capturas de Regex(...).find(...).groupValues[n]. Los ficheros se
// buscan desde el directorio del módulo.
func newValueResolver(moduleDir, src string, catalog *versionCatalog) *valueResolver {
	r := &valueResolver{
		files:   map[string]string{},
		values:  map[string]string{},
		catalog: catalog,
	}

	for _, line := range strings.Split(src, "\n") {
		if m := reFileReadText.FindStringSubmatch(line); m != nil {
			data, err := os.ReadFile(filepath.Join(moduleDir, m[2]))
			if err == nil {
				r.files[m[1]] = string(data)
			}
			continue
		}
		if m := reStringVal.FindStringSubmatch(line); m != nil {
			r.values[m[1]] = m[2]
		}
	}

	// Una captura puede usar otra captura, así que se repite hasta que no
	// aparezcan valores nuevos. El límite evita dar vueltas con patrones raros.
	for pass := 0; pass <= len(r.files)+len(r.values)+1; pass++ {
		changed := false
		for _, line := range strings.Split(src, "\n") {
			m := reRegexCapture.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			if _, done := r.values[m[1]]; done {
				continue
			}

			pattern := m[2]
			if pattern == "" {
				unescaped, err := strconv.Unquote(`"` + m[3] + `"`)
				if err != nil {
					continue
				}
				pattern = unescaped
			}
			source, ok := r.files[m[4]]
			if !ok {
				source, ok = r.values[m[4]]
			}
			if !ok {
				continue
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				continue
			}
			match := re.FindStringSubmatch(source)
			index, err := strconv.Atoi(m[5])
			if err != nil || index >= len(match) {
				continue
			}
			r.values[m[1]] = match[index]
			changed = true
		}
		if !changed {
			break
		}
	}
	return r
}

// resolveExpression interpreta el valor derecho de una asignación sencilla:
// literales, val calculados, libs.versions... y el operador ?: de Kotlin.
func (r *valueResolver) resolveExpression(expr string) (string, bool) {
	expr = strings.TrimSpace(expr)
	if i := strings.Index(expr, "?:"); i >= 0 {
		if value, ok := r.resolveExpression(expr[:i]); ok && value != "" {
			return value, true
		}
		return r.resolveExpression(expr[i+2:])
	}
	if len(expr) >= 2 && (expr[0] == '"' || expr[0] == '\'') {
		return expandTemplate(strings.Trim(expr, "\"'"), r.values), true
	}
	if reNumericLiteral.MatchString(expr) {
		return expr, true
	}
	if value, ok := r.values[expr]; ok {
		return value, true
	}
	for _, prefix := range []string{"rootProject.ext.", "project.ext.", "rootProject."} {
		if strings.HasPrefix(expr, prefix) {
			if value, ok := r.values[strings.TrimPrefix(expr, prefix)]; ok {
				return value, true
			}
		}
	}
	if m := reIdentifier.FindStringSubmatch(expr); m != nil {
		if value, ok := r.values[m[1]]; ok {
			return value, true
		}
	}
	if r.catalog != nil {
		return r.catalog.versionExpression(expr)
	}
	return "", false
}

// setDefaults incorpora los valores del build raíz. Los valores del módulo
// tienen prioridad, por eso solo se copian los que aún no están definidos.
func (r *valueResolver) setDefaults(defaults *gradleDefaults) {
	if defaults == nil {
		return
	}
	for key, value := range defaults.Values {
		if _, exists := r.values[key]; !exists {
			r.values[key] = value
		}
	}
}

// resolvedStringValue busca `key = "literal"` y, si no está, resuelve la
// expresión derecha (por ejemplo un val calculado desde un fichero).
func resolvedStringValue(src, key string, r *valueResolver) string {
	if value := stringValue(src, key); value != "" {
		return value
	}
	if r == nil {
		return ""
	}
	re := cachedRegex(`(?m)` + regexp.QuoteMeta(key) + `\s*=\s*(.+?)\s*$`)
	if m := re.FindStringSubmatch(src); m != nil {
		if value, ok := r.resolveExpression(m[1]); ok {
			return value
		}
	}
	return ""
}

// resolvedIntValue es la versión numérica de resolvedStringValue.
func resolvedIntValue(src, key string, r *valueResolver) int {
	if value := intValue(src, key); value != 0 {
		return value
	}
	value := resolvedStringValue(src, key, r)
	return atoiSafe(value)
}
