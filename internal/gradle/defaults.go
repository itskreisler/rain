package gradle

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// gradleDefaults guarda los valores que el build raíz aplica a todos los
// módulos (por ejemplo dentro de subprojects) y los val definidos con ext.
// Shizuku-Next y los included build de convenciones lo usan para no dejar
// minSdk, targetSdk o la versión a cero.
type gradleDefaults struct {
	CompileSdk int
	MinSdk     int
	TargetSdk  int
	JavaTarget int
	Values     map[string]string
}

var (
	reDefValue  = regexp.MustCompile(`(?m)^\s*def\s+([A-Za-z_]\w*)\s*=\s*(.+?)\s*$`)
	reExtValue  = regexp.MustCompile(`(?m)^\s*(?:ext\.)?([A-Za-z_]\w*)\s*=\s*(.+?)\s*$`)
	reTemplate  = regexp.MustCompile(`\$\{([^{}]*)\}`)
	reSDKInCode = regexp.MustCompile(`(?m)(?:defaultConfig\s*\.\s*)?(compileSdk|minSdk|targetSdk)\s*=\s*(.+?)\s*$`)
)

// loadGradleDefaults lee el build.gradle de la raíz. Solo interpreta
// asignaciones literales, accessors del catálogo y plantillas sencillas: no
// ejecuta código de Gradle.
func loadGradleDefaults(root string, catalog *versionCatalog) *gradleDefaults {
	d := &gradleDefaults{Values: map[string]string{}}
	buildFile := ""
	for _, name := range []string{"build.gradle.kts", "build.gradle"} {
		candidate := filepath.Join(root, name)
		if _, err := os.Stat(candidate); err == nil {
			buildFile = candidate
			break
		}
	}
	if buildFile == "" {
		return d
	}
	data, err := os.ReadFile(buildFile)
	if err != nil {
		return d
	}
	src := stripComments(string(data))
	resolver := newValueResolver(root, src, catalog)

	for _, m := range reDefValue.FindAllStringSubmatch(src, -1) {
		if value, ok := resolver.resolveExpression(m[2]); ok {
			d.Values[m[1]] = value
			resolver.values[m[1]] = value
		}
	}
	for _, block := range findBlocks(src, "ext") {
		for _, m := range reExtValue.FindAllStringSubmatch(block, -1) {
			if value, ok := resolver.resolveExpression(m[2]); ok {
				d.Values[m[1]] = value
				resolver.values[m[1]] = value
			}
		}
	}
	for _, match := range reExtValue.FindAllStringSubmatch(src, -1) {
		if value, ok := resolver.resolveExpression(match[2]); ok {
			d.Values[match[1]] = value
			resolver.values[match[1]] = value
		}
	}
	// Las plantillas pueden usar valores definidos antes, por lo que se
	// expanden en una segunda pasada.
	for key, value := range d.Values {
		d.Values[key] = expandTemplate(value, d.Values)
	}

	for _, android := range findBlocks(src, "android") {
		d.CompileSdk = firstNonZero(d.CompileSdk, compileSdkValue(android))
		if target, ok := findBlock(android, "targetSdk"); ok {
			if m := cachedRegex(`(\d+)`).FindStringSubmatch(target); m != nil {
				d.TargetSdk = firstNonZero(d.TargetSdk, atoiSafe(m[1]))
			}
		}
		if config, ok := findBlock(android, "defaultConfig"); ok {
			d.MinSdk = firstNonZero(d.MinSdk, intValue(config, "minSdk"))
			d.TargetSdk = firstNonZero(d.TargetSdk, intValue(config, "targetSdk"))
		}
	}
	for _, options := range findBlocks(src, "compileOptions") {
		d.JavaTarget = firstNonZero(d.JavaTarget, javaVersion(options))
	}
	return d
}

// sdkDefaultsFromSource saca los niveles de API de los ficheros de un
// included build de convenciones. configureKotlinAndroid(...) y funciones
// parecidas definen compileSdk o minSdk fuera del build.gradle del módulo.
func sdkDefaultsFromSource(src string, catalog *versionCatalog) *gradleDefaults {
	d := &gradleDefaults{Values: map[string]string{}}
	resolver := newValueResolver("", stripComments(src), catalog)
	for _, m := range reSDKInCode.FindAllStringSubmatch(stripComments(src), -1) {
		value, ok := resolver.resolveExpression(m[2])
		if !ok {
			continue
		}
		n := atoiSafe(value)
		switch m[1] {
		case "compileSdk":
			d.CompileSdk = firstNonZero(d.CompileSdk, n)
		case "minSdk":
			d.MinSdk = firstNonZero(d.MinSdk, n)
		case "targetSdk":
			d.TargetSdk = firstNonZero(d.TargetSdk, n)
		}
	}
	return d
}

func firstNonZero(current, candidate int) int {
	if current != 0 {
		return current
	}
	return candidate
}

// expandTemplate resuelve "${nombre}" y descarta condicionales que Rain no
// puede evaluar, dejando el sufijo literal: "${base}-next" → "14.0.41-next".
func expandTemplate(value string, values map[string]string) string {
	return reTemplate.ReplaceAllStringFunc(value, func(match string) string {
		expr := strings.TrimSpace(match[2 : len(match)-1])
		if strings.HasPrefix(expr, "if ") {
			return ""
		}
		if resolved, ok := values[expr]; ok {
			return resolved
		}
		return ""
	})
}
