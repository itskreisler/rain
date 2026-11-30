package gradle

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// conventionPlugins guarda el id de los plugins que aplica cada plugin de
// convención ("image.toolbox.application" → "com.android.application") y el
// código de los included build, donde suelen estar los niveles de API.
type conventionPlugins struct {
	Applies map[string][]string
	Sources string
}

var (
	reIncludeBuild       = regexp.MustCompile(`includeBuild\s*\(\s*"([^"]+)"\s*\)`)
	reConventionRegister = regexp.MustCompile(`register\s*\(\s*"[^"]+"\s*\)\s*\{([^{}]*)\}`)
	reConventionID       = regexp.MustCompile(`(?m)\bid\s*=\s*"([^"]+)"`)
	reConventionClass    = regexp.MustCompile(`(?m)implementationClass\s*=\s*"([^"]+)"`)
	reClassDeclaration   = regexp.MustCompile(`class\s+([A-Za-z_]\w*)`)
	reApplyPlugin        = regexp.MustCompile(`apply\s*\(\s*plugin\s*=\s*"([^"]+)"\s*\)`)
)

// loadConventionPlugins lee los included build declarados en settings y
// descubre qué plugins aplica cada plugin de convención. Rain no ejecuta
// Gradle, pero estos módulos suelen aplicar el plugin de Android de forma
// indirecta y, sin este mapa, parecerían módulos normales.
func loadConventionPlugins(root, settings string) conventionPlugins {
	out := conventionPlugins{Applies: map[string][]string{}}
	for _, m := range reIncludeBuild.FindAllStringSubmatch(stripComments(settings), -1) {
		dir := filepath.Join(root, m[1])
		sources := map[string]string{}
		var scripts []string
		var kotlinSources []string
		_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			clean := stripComments(string(data))
			switch {
			case strings.HasSuffix(path, ".kt"):
				kotlinSources = append(kotlinSources, clean)
				for _, class := range reClassDeclaration.FindAllStringSubmatch(clean, -1) {
					sources[class[1]] = clean
				}
			case strings.HasSuffix(path, ".gradle.kts"):
				scripts = append(scripts, clean)
			}
			return nil
		})

		for _, script := range scripts {
			for _, reg := range reConventionRegister.FindAllStringSubmatch(script, -1) {
				id := reConventionID.FindStringSubmatch(reg[1])
				implementation := reConventionClass.FindStringSubmatch(reg[1])
				if id == nil || implementation == nil {
					continue
				}
				class := implementation[1]
				if i := strings.LastIndex(class, "."); i >= 0 {
					class = class[i+1:]
				}
				source, ok := sources[class]
				if !ok {
					continue
				}
				for _, applied := range reApplyPlugin.FindAllStringSubmatch(source, -1) {
					out.Applies[id[1]] = appendUnique(out.Applies[id[1]], applied[1])
				}
			}
		}
		out.Sources += strings.Join(kotlinSources, "\n")
	}
	return out
}

func appendUnique(values []string, value string) []string {
	for _, current := range values {
		if current == value {
			return values
		}
	}
	return append(values, value)
}
