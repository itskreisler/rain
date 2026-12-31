package build

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itskreisler/rain/internal/aar"
	"github.com/itskreisler/rain/internal/config"
	"github.com/itskreisler/rain/internal/hilt"
	"github.com/itskreisler/rain/internal/memenv"
	"github.com/itskreisler/rain/internal/toolchain"
	"github.com/itskreisler/rain/internal/ui"
)

type Config struct {
	// ProjectDir es la raíz del rain.toml. Las reglas [[assets.copy]] usan
	// rutas relativas a ella. Si está vacía se deduce de AppDir.
	ProjectDir  string
	AppDir      string
	BuildDir    string
	LibsDir     string
	AndroidJar  string
	Package     string
	Release     bool
	Signing     *config.Signing
	MinSdk      int
	TargetSdk   int
	VersionCode int
	VersionName string
	AppName     string
	// DepsDir contiene AAR/JAR preparados (classes.jar, res/, jni/) además de
	// los .jar sueltos de LibsDir. Viene de androidx/compose en modo completo.
	DepsDir string
	// Libs es el set de AAR/JAR preparados (si DepsDir está definido).
	Libs *aar.Set
	// ComposePlugin es la ruta a compose-compiler-plugin.jar; si está vacía se
	// autodetecta al compilar Kotlin.
	ComposePlugin string
	// JVMTarget es el target de bytecode (8 por defecto; 11 con Compose).
	JVMTarget int
	// Flavor es la variante de producto que se compila además de src/main.
	Flavor string
	// NativeLibsDir aporta .so adicionales en formato <abi>/*.so.
	NativeLibsDir string
	// ExcludeSources son globs relativos a la raíz del proyecto: los ficheros
	// que encajan no se compilan (tests, herramientas de host...).
	ExcludeSources []string
	// Sources y Resources son los sourceSets y las tareas Copy importadas de
	// Gradle. Vacío conserva la detección automática de siempre.
	Sources   config.Sources
	Resources config.Resources
	// ApplicationIDSuffix y ResValues son propios de la variante que se está
	// compilando (debug o release).
	ApplicationIDSuffix string
	ResValues           []config.ResValue
	// ExcludeAssets son rutas relativas a assets/ que no se empaquetan.
	ExcludeAssets []string
	// Assets son reglas de copia ejecutadas antes de compilar recursos.
	Assets config.Assets
	// Native ejecuta un script de compilación nativa antes de los recursos.
	Native config.Native
	// NoNativeLibs descarta todas las .so del APK (variante sin runtime nativo).
	NoNativeLibs bool
	// KotlinBackendThreads controla -Xbackend-threads de kotlinc.
	// El valor cero conserva el comportamiento por defecto de Rain.
	KotlinBackendThreads int
	// ProguardFiles son archivos de reglas ProGuard/R8 adicionales (los del
	// usuario y los consumer-rules de los AAR). Se pasan a R8 en release.
	ProguardFiles []string
	// AllowDebugSigning permite firmar un build release con la keystore de
	// debug. Por defecto NO: un release sin keystore propia es un error.
	AllowDebugSigning bool
	// CheckOnly detiene el pipeline tras compilar los fuentes (Java + Kotlin):
	// no genera DEX, no empaqueta y no firma. Es el modo de "rain check",
	// que valida los tipos del proyecto sin pagar el empaquetado.
	CheckOnly bool
	// FastCheck hace el chequeo de tipos de forma incremental: solo
	// recompila los ficheros modificados (y los que dependen de ellos)
	// contra las clases ya compiladas. Es mucho más rápido, pero menos
	// exhaustivo: un error en un fichero que no se recompila puede no
	// aparecer.
	FastCheck bool
	// Kapt son los annotation processors que se ejecutan antes de compilar
	// (Dagger, Hilt...). Si está vacío, el proyecto no usa kapt.
	Kapt *KaptConfig
}

var manifestPackageRe = regexp.MustCompile(`package="([^"]+)"`)

// SourceRoot devuelve el directorio de fuentes de un módulo: el layout Gradle
// (app/src/main) o el layout plano de android2apk (java/ y res/ en la raíz).
// Se exporta para que otros comandos (check, lint) usen la misma resolución.
func SourceRoot(appDir string) string { return sourceRoot(appDir) }

// sourceRoot soporta el layout Gradle (app/src/main) y el layout plano que
// usan los ejemplos de android2apk (AndroidManifest.xml, java/ y res/ en la raíz).
func sourceRoot(appDir string) string {
	gradleRoot := filepath.Join(appDir, "src", "main")
	if fileExists(filepath.Join(gradleRoot, "AndroidManifest.xml")) {
		return gradleRoot
	}
	return appDir
}

// flavorSourceDir devuelve app/src/<flavor> si la variante existe. El nombre
// se valida para que un rain.toml no pueda apuntar fuera del módulo.
var flavorNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func flavorSourceDir(appDir, flavor string) string {
	if flavor == "" || !flavorNameRe.MatchString(flavor) {
		return ""
	}
	dir := filepath.Join(appDir, "src", flavor)
	if !dirExists(dir) {
		return ""
	}
	return dir
}

// configuredSourceDirs resuelve los directorios de un sourceSet. Las rutas
// declaradas en rain.toml son relativas al módulo; sin declaración se usa la
// que corresponde al layout detectado.
func configuredSourceDirs(appDir string, configured []string, def string) []string {
	// El directorio por defecto ya viene resuelto (por ejemplo
	// app/src/main/res): solo las rutas declaradas son relativas al módulo.
	if len(configured) == 0 {
		if def == "" {
			return nil
		}
		return []string{filepath.Clean(def)}
	}
	out := make([]string, 0, len(configured))
	for _, dir := range configured {
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(appDir, filepath.FromSlash(dir))
		}
		out = append(out, filepath.Clean(dir))
	}
	if len(out) == 0 && def != "" {
		out = append(out, filepath.Clean(def))
	}
	return out
}

// javaDirs y kotlinDirs son los directorios que se compilan. Con sourceSets
// declarados se usan solo esos; sin ellos se mantiene el recorrido de siempre
// sobre la raíz de fuentes (necesario para el layout plano).
func (c Config) javaDirs() []string {
	return configuredSourceDirs(c.AppDir, c.Sources.JavaDirs, sourceRoot(c.AppDir))
}

func (c Config) kotlinDirs() []string {
	return configuredSourceDirs(c.AppDir, c.Sources.KotlinDirs, sourceRoot(c.AppDir))
}

func (c Config) resDirs() []string {
	return configuredSourceDirs(c.AppDir, c.Sources.ResDirs, resPath(c.AppDir))
}

func (c Config) assetDirs() []string {
	return configuredSourceDirs(c.AppDir, c.Sources.AssetsDirs, filepath.Join(sourceRoot(c.AppDir), "assets"))
}

// manifestFile es el manifest del módulo, que sourceSets puede colocar fuera
// de la raíz de fuentes habitual.
func (c Config) manifestFile() string {
	if c.Sources.Manifest == "" {
		return manifestPath(c.AppDir)
	}
	if filepath.IsAbs(c.Sources.Manifest) {
		return filepath.Clean(c.Sources.Manifest)
	}
	return filepath.Join(c.AppDir, filepath.FromSlash(c.Sources.Manifest))
}

// sourceExcludes prepara exclude_sources: prefijos de directorio y globs con
// comodines. Las rutas son relativas a la raíz del proyecto, igual que en
// exclude_assets, para que un patrón funcione tanto en layout plano como en
// módulos app/.
func (c Config) sourceExcludes() ([]string, []*regexp.Regexp) {
	var prefixes []string
	var patterns []string
	for _, item := range c.ExcludeSources {
		clean := strings.Trim(filepath.ToSlash(filepath.Clean(item)), "/")
		if clean == "" || clean == "." {
			continue
		}
		prefixes = append(prefixes, clean)
		if strings.ContainsAny(clean, "*?") {
			patterns = append(patterns, clean)
		}
	}
	return prefixes, compileAssetGlobs(patterns)
}

// excludedSource indica si un fichero debe quedar fuera de la compilación.
func (c Config) excludedSource(path string, prefixes []string, globs []*regexp.Regexp) bool {
	rel, err := filepath.Rel(c.projectRoot(), path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	for _, prefix := range prefixes {
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
	}
	return matchesAssetGlob(rel, globs)
}

// sourceFiles recoge las fuentes con la extensión dada en los directorios
// configurados, aplicando exclude_sources y evitando duplicados.
func (c Config) sourceFiles(ext string, dirs []string, skipDirs ...string) ([]string, error) {
	prefixes, globs := c.sourceExcludes()
	skips := skipDirSet(skipDirs)
	seen := map[string]bool{}
	var out []string
	for _, dir := range dirs {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				if skips[filepath.Clean(path)] {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ext) || c.excludedSource(path, prefixes, globs) {
				return nil
			}
			clean := filepath.Clean(path)
			if !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// assetGlobExpr convierte un glob en regexp. ** cruza directorios (y **/ puede
// casar con cero niveles), igual que en el resto de globs de Rain.
func assetGlobExpr(pattern string) string {
	var expr strings.Builder
	expr.WriteString("^")
	pattern = filepath.ToSlash(pattern)
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				if i+2 < len(pattern) && pattern[i+2] == '/' {
					expr.WriteString("(?:.*/)?")
					i += 2
				} else {
					expr.WriteString(".*")
					i++
				}
			} else {
				expr.WriteString("[^/]*")
			}
		case '?':
			expr.WriteString("[^/]")
		case '.', '+', '(', ')', '|', '^', '$', '{', '}', '[', ']', '\\':
			expr.WriteByte('\\')
			expr.WriteByte(pattern[i])
		default:
			expr.WriteByte(pattern[i])
		}
	}
	expr.WriteString("$")
	return expr.String()
}

func compileAssetGlobs(patterns []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		if re, err := regexp.Compile(assetGlobExpr(pattern)); err == nil {
			out = append(out, re)
		} else {
			ui.Warn("glob de assets ignorado (%q): %v", pattern, err)
		}
	}
	return out
}

func matchesAssetGlob(rel string, patterns []*regexp.Regexp) bool {
	for _, re := range patterns {
		if re.MatchString(filepath.ToSlash(rel)) {
			return true
		}
	}
	return false
}

// projectRoot devuelve la raíz del rain.toml. En proyectos sin configuración
// explícita se deduce del módulo app; en layout plano es el propio módulo.
func (c Config) projectRoot() string {
	if c.ProjectDir != "" {
		return c.ProjectDir
	}
	if filepath.Base(c.AppDir) == "app" {
		return filepath.Dir(c.AppDir)
	}
	return c.AppDir
}

// prepareAssets construye el directorio que se pasa a aapt2. Sin exclusiones
// ni reglas de copia devuelve el original. Con ellas genera build/assets con
// una copia filtrada de los assets del módulo y de las reglas [[assets.copy]].
// Todo lo que se empaqueta pasa por aquí, así que hashear este directorio
// basta para invalidar el APK base cuando cambia cualquier asset.
func (c Config) prepareAssets() (string, error) {
	dirs := c.assetDirs()
	src := dirs[0]
	// CLI pasa AppDir relativo ("app") mientras projectRoot es absoluto: sin
	// normalizar, filepath.Rel(src, to) falla aunque ambas rutas sean la misma.
	if abs, err := filepath.Abs(src); err == nil {
		src = abs
	}
	if len(dirs) == 1 && len(c.ExcludeAssets) == 0 && len(c.Assets.Copy) == 0 {
		return src, nil
	}

	dst := filepath.Join(c.BuildDir, "assets")
	if err := os.RemoveAll(dst); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}

	excluded := make([]string, 0, len(c.ExcludeAssets))
	for _, item := range c.ExcludeAssets {
		clean := filepath.ToSlash(filepath.Clean(item))
		if clean != "." && clean != "/" {
			excluded = append(excluded, strings.Trim(clean, "/"))
		}
	}
	isExcluded := func(rel string) bool {
		rel = filepath.ToSlash(rel)
		for _, prefix := range excluded {
			if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
				return true
			}
		}
		return false
	}

	// Ficheros de todos los directorios de assets declarados, salvo los
	// excluidos. Como en Gradle, el último directorio gana en caso de colisión.
	for _, dir := range dirs {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		if err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			if isExcluded(rel) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.IsDir() {
				return nil
			}
			dest := filepath.Join(dst, rel)
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			return copyFile(path, dest)
		}); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}

	root := c.projectRoot()
	for _, rule := range c.Assets.Copy {
		if rule.From == "" || rule.To == "" {
			return "", fmt.Errorf("[[assets.copy]] necesita from y to")
		}
		from := rule.From
		if !filepath.IsAbs(from) {
			from = filepath.Join(root, from)
		}
		to := rule.To
		if !filepath.IsAbs(to) {
			to = filepath.Join(root, to)
		}
		relTo, err := filepath.Rel(src, to)
		if err != nil || relTo == ".." || strings.HasPrefix(relTo, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("[[assets.copy]] to=%q debe estar dentro de %s", rule.To, src)
		}
		// exclude_assets manda también sobre las copias: si la variante actual
		// excluye "node", una regla que rellena assets/node no debe reintroducirlo.
		if isExcluded(relTo) {
			ui.VerboseLog("[[assets.copy]] omitida: %s está excluida de assets", rule.To)
			continue
		}
		if rule.Replace && relTo != "." {
			if err := os.RemoveAll(filepath.Join(dst, relTo)); err != nil {
				return "", err
			}
		}
		if !dirExists(from) {
			ui.Warn("[[assets.copy]]: no existe %s, se omite", from)
			continue
		}
		include := compileAssetGlobs(rule.Include)
		exclude := compileAssetGlobs(rule.Exclude)
		copied := 0
		err = filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(from, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if len(include) > 0 && !matchesAssetGlob(rel, include) {
				return nil
			}
			if matchesAssetGlob(rel, exclude) {
				return nil
			}
			dest := filepath.Join(dst, relTo, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := copyFile(path, dest); err != nil {
				return err
			}
			copied++
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("copiando assets de %s: %w", from, err)
		}
		ui.VerboseLog("%d assets copiados de %s a %s", copied, from, to)
	}
	return dst, nil
}

// prepareResourceCopies ejecuta las reglas [[resources.copy]] en un directorio
// de build, sin tocar los ficheros del proyecto. Cada directorio de recursos
// destino tiene su propio subdirectorio para que aapt2 los vea por separado.
func (c Config) prepareResourceCopies() ([]string, error) {
	if len(c.Resources.Copy) == 0 {
		return nil, nil
	}
	resDirs := c.resDirs()
	stageRoot := filepath.Join(c.BuildDir, "gen-res")
	if err := os.RemoveAll(stageRoot); err != nil {
		return nil, err
	}

	root := c.projectRoot()
	used := map[int]bool{}
	for _, rule := range c.Resources.Copy {
		if rule.From == "" || rule.To == "" {
			return nil, fmt.Errorf("[[resources.copy]] necesita from y to")
		}
		from := rule.From
		if !filepath.IsAbs(from) {
			from = filepath.Join(root, from)
		}
		to := rule.To
		if !filepath.IsAbs(to) {
			to = filepath.Join(root, to)
		}
		index := -1
		rel := ""
		for i, dir := range resDirs {
			// Los directorios configurados son relativos al módulo, pero `to`
			// ya está resuelto desde la raíz: sin normalizar, Rel falla.
			absDir := dir
			if !filepath.IsAbs(absDir) {
				var err error
				absDir, err = filepath.Abs(absDir)
				if err != nil {
					return nil, err
				}
			}
			candidate, err := filepath.Rel(absDir, to)
			if err != nil || candidate == ".." || strings.HasPrefix(candidate, ".."+string(filepath.Separator)) {
				continue
			}
			index, rel = i, candidate
			break
		}
		if index < 0 {
			ui.Warn("[[resources.copy]]: %s no está dentro de un directorio de recursos, se omite", rule.To)
			continue
		}
		destRoot := filepath.Join(stageRoot, strconv.Itoa(index))
		if rel != "." {
			destRoot = filepath.Join(destRoot, rel)
		}
		// from puede ser un fichero suelto (p. ej. un layout raw), no solo
		// un directorio. En ese caso se recorre su directorio y se filtra por
		// el nombre, para que el fichero llegue a la ruta completa de destino.
		fromInfo, err := os.Stat(from)
		if err != nil {
			ui.Warn("[[resources.copy]]: no existe %s, se omite", from)
			continue
		}
		soloFichero := ""
		if !fromInfo.IsDir() {
			soloFichero = filepath.Base(from)
			from = filepath.Dir(from)
		}
		include, exclude := compileAssetGlobs(rule.Include), compileAssetGlobs(rule.Exclude)
		copied := 0
		err = filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(from, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if soloFichero != "" && rel != soloFichero {
				return nil
			}
			if len(include) > 0 && !matchesAssetGlob(rel, include) {
				return nil
			}
			if matchesAssetGlob(rel, exclude) {
				return nil
			}
			dest := filepath.Join(destRoot, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := copyFile(path, dest); err != nil {
				return err
			}
			copied++
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("copiando recursos de %s: %w", from, err)
		}
		used[index] = true
		ui.VerboseLog("%d recursos copiados de %s a %s", copied, from, to)
	}

	var dirs []string
	for index := range used {
		dirs = append(dirs, filepath.Join(stageRoot, strconv.Itoa(index)))
	}
	sort.Strings(dirs)
	return dirs, nil
}

// prepareResValues genera el values/ que Gradle crea con resValue(...). Se
// escribe dentro de build/ y se añade al final de los directorios de recursos
// para que sobrescriba los valores del proyecto, igual que hace la variante.
func (c Config) prepareResValues() (string, error) {
	if len(c.ResValues) == 0 {
		return "", nil
	}
	resDir := filepath.Join(c.BuildDir, "res-values")
	if err := os.RemoveAll(resDir); err != nil {
		return "", err
	}
	valuesDir := filepath.Join(resDir, "values")
	if err := os.MkdirAll(valuesDir, 0o755); err != nil {
		return "", err
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n<resources>\n")
	for _, value := range c.ResValues {
		if !resNameRe.MatchString(value.Type) || !resNameRe.MatchString(value.Name) {
			return "", fmt.Errorf("resValue con tipo o nombre no válido: %q/%q", value.Type, value.Name)
		}
		var escapedValue, escapedName bytes.Buffer
		if err := xml.EscapeText(&escapedValue, []byte(value.Value)); err != nil {
			return "", err
		}
		if err := xml.EscapeText(&escapedName, []byte(value.Name)); err != nil {
			return "", err
		}
		fmt.Fprintf(&buf, "  <%s name=\"%s\">%s</%s>\n", value.Type, escapedName.String(), escapedValue.String(), value.Type)
	}
	buf.WriteString("</resources>\n")

	path := filepath.Join(valuesDir, "rain-resvalues.xml")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return resDir, nil
}

// resNameRe evita que un tipo o nombre de resValue rompa el XML generado.
var resNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

func manifestPath(appDir string) string {
	return filepath.Join(sourceRoot(appDir), "AndroidManifest.xml")
}

func resPath(appDir string) string {
	return filepath.Join(sourceRoot(appDir), "res")
}

func manifestPackage(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	match := manifestPackageRe.FindSubmatch(data)
	if len(match) == 2 {
		return string(match[1])
	}
	return ""
}

// PackageFromManifest devuelve el package declarado en AndroidManifest.xml.
func PackageFromManifest(appDir string) string {
	return manifestPackage(manifestPath(appDir))
}

// reManifestPlaceholder busca los marcadores sin resolver del manifest.
var reManifestPlaceholder = regexp.MustCompile(`\$\{([^}]+)\}`)

// reManifestTag busca la etiqueta de apertura del <manifest>.
var reManifestTag = regexp.MustCompile(`<manifest(\s[^>]*)?>`)

// renameManifestPackageFlags aplica el applicationIdSuffix al APK final sin
// cambiar el package que aapt2 usa para generar R.java: AGP genera las clases R
// en el namespace, no en el id de la variante.
func renameManifestPackageFlags(cfg Config) []string {
	if cfg.ApplicationIDSuffix == "" {
		return nil
	}
	return []string{"--rename-manifest-package", cfg.Package + cfg.ApplicationIDSuffix}
}

// dexEntryRe reconoce los DEX de multidex (classes.dex, classes2.dex...).
var dexEntryRe = regexp.MustCompile(`^classes\d*\.dex$`)

// substituteManifestPlaceholders sustituye los marcadores del manifest que
// Gradle resuelve al fusionarlo ("${applicationId}", "${versionName}"...).
//
// Gradle lo hace porque los manifests de un proyecto pueden usar el id de la
// app sin conocerlo de antemano. aapt2 no entiende los marcadores: si se
// quedan sin sustituir, el enlazado falla.
//
// También añade el atributo "package" al <manifest> si falta: desde AGP 7 el
// namespace va en el build.gradle.kts y el manifest ya no lo lleva, pero aapt2
// lo exige para compilar los recursos.
//
// Devuelve la ruta del manifest procesado, que es la original si no había
// ningún marcador ni faltaba el package.
func substituteManifestPlaceholders(src, dst string, cfg Config) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return src, err
	}
	content := string(data)
	needsPackage := false
	if m := reManifestTag.FindStringSubmatch(content); m != nil {
		needsPackage = !strings.Contains(m[1], "package=")
	}
	if !strings.Contains(content, "${") && !needsPackage {
		return src, nil
	}

	replacer := strings.NewReplacer(
		"${applicationId}", cfg.Package+cfg.ApplicationIDSuffix,
		"${applicationIdSuffix}", cfg.ApplicationIDSuffix,
		"${namespace}", cfg.Package,
		"${versionName}", cfg.VersionName,
		"${versionCode}", strconv.Itoa(cfg.VersionCode),
		"${minSdkVersion}", strconv.Itoa(cfg.MinSdk),
		"${targetSdkVersion}", strconv.Itoa(cfg.TargetSdk),
	)
	content = replacer.Replace(content)

	// Los marcadores que no se conocen se avisan: aapt2 fallaría con un
	// error poco descriptivo.
	if left := reManifestPlaceholder.FindAllStringSubmatch(content, -1); len(left) > 0 {
		names := make([]string, 0, len(left))
		for _, m := range left {
			names = append(names, m[1])
		}
		ui.Warn("marcadores sin sustituir en el manifest: %s", strings.Join(names, ", "))
	}

	if needsPackage {
		// El package que ve aapt2 debe ser el namespace del código: de él
		// deriva el R.java. El applicationId con sufijo se aplica después con
		// --rename-manifest-package al enlazar el APK.
		content = reManifestTag.ReplaceAllString(content, `<manifest package="`+cfg.Package+`"$1>`)
	}

	if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
		return src, err
	}
	return dst, nil
}

// nativeInputs son las rutas que invalidan el paso nativo. Si el proyecto no
// declara ninguna, se toman el script y los directorios de fuentes habituales.
func (c Config) nativeInputs() []string {
	root := c.projectRoot()
	paths := []string{}
	if c.Native.Script != "" {
		paths = append(paths, c.Native.Script)
	}
	if len(c.Native.Inputs) > 0 {
		paths = append(paths, c.Native.Inputs...)
	} else {
		for _, guess := range []string{"native", "third_party"} {
			if dirExists(filepath.Join(root, guess)) {
				paths = append(paths, guess)
			}
		}
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// nativeOutputs son los directorios en los que se esperan .so tras el script.
func (c Config) nativeOutputs() []string {
	root := c.projectRoot()
	paths := c.Native.Outputs
	if len(paths) == 0 {
		paths = []string{
			filepath.Join(root, "app", "src", "main", "jniLibs"),
			filepath.Join(sourceRoot(c.AppDir), "jniLibs"),
			filepath.Join(root, "build", "jni"),
		}
		if c.NativeLibsDir != "" {
			paths = append(paths, c.NativeLibsDir)
		}
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		out = append(out, p)
	}
	return out
}

func (c Config) nativeOutputsReady() bool {
	for _, dir := range c.nativeOutputs() {
		found := false
		_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				// Directorio ausente o sin permisos: se prueba el siguiente.
				return filepath.SkipAll
			}
			if info == nil || info.IsDir() {
				return nil
			}
			if strings.HasSuffix(info.Name(), ".so") {
				found = true
				return filepath.SkipAll
			}
			return nil
		})
		if found {
			return true
		}
	}
	return false
}

// nativeHash incluye el script, sus entradas y la versión del NDK. Cambiar
// cualquier fuente C o el NDK fuerza una nueva ejecución; no hace falta borrar
// marcas a mano como en los scripts externos. Los directorios `build` que el
// propio script genera dentro de las entradas se ignoran: si se hashearan, la
// segunda ejecución invalidaría siempre la marca.
func (c Config) nativeHash(ndk string) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte("rain-native-v2\x00"))
	_, _ = h.Write([]byte(toolchain.NDKVersion))
	_, _ = h.Write([]byte(ndk))

	for _, root := range c.nativeInputs() {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info == nil {
				return nil
			}
			if info.IsDir() {
				if path != root && (info.Name() == "build" || strings.HasPrefix(info.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(c.projectRoot(), path)
			if relErr != nil {
				return relErr
			}
			sum, err := hashFile(path)
			if err != nil {
				return err
			}
			_, _ = h.Write([]byte(filepath.ToSlash(rel)))
			_, _ = h.Write(sum)
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// prepareNative ejecuta el script de build nativo, si hay uno, antes de que el
// pipeline calcule hashes y compile recursos. El NDK se descarga solo si no
// existe; las .so resultantes se empaquetan después por nativeLibs().
func (c Config) prepareNative() error {
	if c.Native.Script == "" || c.NoNativeLibs {
		return nil
	}
	root := c.projectRoot()
	script := c.Native.Script
	if !filepath.IsAbs(script) {
		script = filepath.Join(root, script)
	}
	if !fileExists(script) {
		return fmt.Errorf("no se encontró el script nativo %s", script)
	}

	if err := os.MkdirAll(c.BuildDir, 0755); err != nil {
		return fmt.Errorf("creando directorio de build: %w", err)
	}

	manager, err := toolchain.New()
	if err != nil {
		return err
	}
	ndk, err := manager.EnsureNDK(context.Background())
	if err != nil {
		return fmt.Errorf("preparando NDK: %w", err)
	}
	ui.VerboseLog("NDK: %s", ndk)

	hash, err := c.nativeHash(ndk)
	if err != nil {
		return fmt.Errorf("hash nativo: %w", err)
	}
	stamp := filepath.Join(c.BuildDir, ".rain-native-hash")
	prev, _ := os.ReadFile(stamp)
	if string(prev) == hash && c.nativeOutputsReady() {
		ui.Info("código nativo sin cambios, reutilizando bibliotecas")
		return nil
	}

	ui.Info("compilando código nativo...")
	if err := runNativeScript(script, root, ndk); err != nil {
		return fmt.Errorf("script nativo %s: %w", c.Native.Script, err)
	}
	if !c.nativeOutputsReady() {
		return fmt.Errorf("el script nativo terminó pero no generó .so en %v", c.nativeOutputs())
	}
	if err := os.WriteFile(stamp, []byte(hash), 0644); err != nil {
		return fmt.Errorf("guardando marca nativa: %w", err)
	}
	return nil
}

// runNativeScript lanza el script desde la raíz del proyecto con el toolchain
// LLVM del NDK delante del PATH. Se respeta el NDK del usuario si ya lo tiene.
func runNativeScript(script, root, ndk string) error {
	var cmd *exec.Cmd
	lower := strings.ToLower(script)
	switch {
	case runtime.GOOS == "windows" && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")):
		cmd = exec.Command("cmd", "/C", script)
	case runtime.GOOS != "windows":
		if st, err := os.Stat(script); err == nil && st.Mode()&0111 != 0 {
			cmd = exec.Command(script)
		} else {
			cmd = exec.Command("bash", script)
		}
	default:
		cmd = exec.Command(script)
	}
	cmd.Dir = root

	env := append([]string{}, os.Environ()...)
	env = append(env, "ANDROID_NDK_HOME="+ndk, "ANDROID_NDK_ROOT="+ndk)
	if bin, err := filepath.Glob(filepath.Join(ndk, "toolchains", "llvm", "prebuilt", "*", "bin")); err == nil && len(bin) > 0 {
		env = append(env, "PATH="+bin[0]+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func hashFile(path string) ([]byte, error) {
	// filepath.Walk no sigue symlinks: un enlace a un directorio llega aquí
	// como "fichero" y os.Open+io.Copy fallaría con "is a directory". El
	// contenido relevante de un symlink es su destino, así que se hashea eso.
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, _ = h.Write([]byte("symlink\x00"))
		_, _ = h.Write([]byte(target))
		return h.Sum(nil), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// computeResourceHash devuelve un hash con el estado de los recursos.
//
// Se incluyen los recursos y los manifests de las librerías (extraPaths): si
// una dependencia cambia de versión, sus recursos cambian, y el APK base debe
// rehacerse aunque los recursos de la app no se hayan tocado.
func computeResourceHash(appDir, assetsDir string, extraPaths ...string) (string, error) {
	return computeConfigResourceHash(Config{AppDir: appDir}, assetsDir, extraPaths...)
}

// computeConfigResourceHash es la versión que tiene en cuenta los sourceSets
// declarados: todos los directorios de recursos, el manifest elegido y los
// directorios generados por las reglas de copia.
func computeConfigResourceHash(cfg Config, assetsDir string, extraPaths ...string) (string, error) {
	var files []string
	if assetsDir == "" {
		if dirs := cfg.assetDirs(); len(dirs) > 0 {
			assetsDir = dirs[0]
		}
	}

	for _, resDir := range cfg.resDirs() {
		if err := filepath.Walk(resDir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info != nil && !info.IsDir() {
				files = append(files, path)
			}
			return nil
		}); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	manifest := cfg.manifestFile()
	if _, err := os.Stat(manifest); err == nil {
		files = append(files, manifest)
	}
	// Los assets se empaquetan en el APK base: sin hashearlos, cambiar un
	// fichero de assets/node reutilizaba el APK anterior. Por eso los scripts
	// de algunos proyectos tenían que borrar .rain-res-hash a mano.
	if err := filepath.Walk(assetsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info != nil && !info.IsDir() {
			files = append(files, path)
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	for _, extra := range extraPaths {
		if extra == "" {
			continue
		}
		info, err := os.Stat(extra)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			files = append(files, extra)
			continue
		}
		if err := filepath.Walk(extra, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info != nil && !info.IsDir() {
				files = append(files, path)
			}
			return nil
		}); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	sort.Strings(files)

	global := sha256.New()
	for _, f := range files {
		h, err := hashFile(f)
		if err != nil {
			return "", err
		}
		global.Write(h)
		global.Write([]byte(filepath.Base(f)))
	}
	return fmt.Sprintf("%x", global.Sum(nil)), nil
}

// skipDirSet precalcula las rutas limpias de skipDirs. Consultar el mapa es
// O(1) por directorio visitado, frente al barrido lineal de la lista; se
// conserva la comparación exacta de rutas (tras filepath.Clean) de siempre.
func skipDirSet(skipDirs []string) map[string]bool {
	set := make(map[string]bool, len(skipDirs))
	for _, skip := range skipDirs {
		if skip != "" {
			set[filepath.Clean(skip)] = true
		}
	}
	return set
}

// collectJavaSources devuelve todas las rutas .java bajo root (recursivo).
// Un root inexistente devuelve (nil, nil): no tener fuentes es válido.
//
// skipDirs permite excluir subárboles que no son fuentes del proyecto. En el
// layout plano el root es el propio módulo, así que sin esto se colaría
// build/gen: los R.java generados se compilarían dos veces por build.
func collectJavaSources(root string, skipDirs ...string) ([]string, error) {
	skips := skipDirSet(skipDirs)
	var sources []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if skips[filepath.Clean(path)] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".java") {
			sources = append(sources, path)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return sources, nil
}

// Nombre de las marcas de compilación dentro del directorio de build.
//
// Son dos ficheros distintos a propósito: ver la nota de la fase de Java/DEX
// en el pipeline.
const (
	// javaHashFile marca que las fuentes actuales compilan sin errores.
	javaHashFile = ".rain-java-hash"
	// dexHashFile marca que el classes.dex corresponde a esas fuentes.
	dexHashFile = ".rain-dex-hash"
	// dexDepsHashFile marca que el DEX de dependencias cacheado corresponde a
	// los jars, el min-api y la versión de d8 actuales.
	dexDepsHashFile = ".rain-dex-deps-hash"
)

// dexDepsCacheVersion se incrementa cuando cambia el formato del DEX de
// dependencias o el filtrado de jars que lo alimenta. Un build antiguo con la
// misma versión reutilizaría un DEX construido con otras reglas.
const dexDepsCacheVersion = "1"

// dexIsUpToDate indica si el classes.dex que hay en el directorio de build
// se puede reutilizar.
//
// Solo se reutiliza si su marca coincide con el hash de las fuentes actuales
// y el fichero existe: un "rain check" no genera DEX, así que la marca de
// compilación no sirve aquí (si se usara, el APK llevaría código viejo).
func dexIsUpToDate(buildDir, currentHash string) bool {
	prev, err := os.ReadFile(filepath.Join(buildDir, dexHashFile))
	if err != nil {
		return false
	}
	if string(prev) != currentHash {
		return false
	}
	return fileExists(filepath.Join(buildDir, "dex", "classes.dex"))
}

func computeJavaHash(appDir, libsDir, genDir string, release bool, depsJars ...string) (string, error) {
	var files []string
	if err := filepath.Walk(sourceRoot(appDir), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		// build/ contiene artefactos (gen/, kapt/...), no fuentes del
		// proyecto; contarlos duplicaría el trabajo y el hash.
		if info.IsDir() && filepath.Clean(path) == filepath.Clean(filepath.Join(appDir, "build")) {
			return filepath.SkipDir
		}
		if strings.HasSuffix(path, ".java") || strings.HasSuffix(path, ".kt") {
			files = append(files, path)
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := filepath.Walk(genDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".java") {
			files = append(files, path)
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	// Las .so de jniLibs van dentro del APK: cambiar una debe invalidar la
	// compilación aunque las fuentes Java y Kotlin estén intactas.
	for _, path := range localNativeLibs(appDir, "") {
		files = append(files, path)
	}
	entries, _ := os.ReadDir(libsDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jar") {
			files = append(files, filepath.Join(libsDir, e.Name()))
		}
	}
	sort.Strings(files)

	global := sha256.New()
	if release {
		global.Write([]byte("release"))
	} else {
		global.Write([]byte("debug"))
	}
	for _, f := range files {
		h, err := hashFile(f)
		if err != nil {
			return "", err
		}
		global.Write(h)
		global.Write([]byte(filepath.Base(f)))
	}

	// Las dependencias también determinan el DEX: si cambia una versión en
	// rain.toml (o se quita) el classes.dex anterior ya no sirve. Sin esto,
	// cambiar una dependencia cuyas fuentes y R.java no cambian reutilizaba
	// el DEX viejo. Se usa tamaño+mtime en vez de hashear decenas de MiB: un
	// jar de una versión publicada no se modifica en disco.
	deps := append([]string(nil), depsJars...)
	if stdlib := findKotlinStdlib(); stdlib != "" {
		deps = append(deps, stdlib)
	}
	sort.Strings(deps)
	seen := make(map[string]bool)
	for _, path := range deps {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("stat de dependencia %s: %w", path, err)
		}
		fmt.Fprintf(global, "dep\x00%s\x00%d\x00%d\x00", path, st.Size(), st.ModTime().UnixNano())
	}

	return fmt.Sprintf("%x", global.Sum(nil)), nil
}

// computeConfigJavaHash añade a la clave del DEX lo que computeJavaHash no ve:
// las fuentes de la variante elegida y las .so de un directorio externo.
func computeConfigJavaHash(cfg Config, genDir string) (string, error) {
	base, err := computeJavaHash(cfg.AppDir, cfg.LibsDir, genDir, cfg.Release, cfg.libraryJars()...)
	if err != nil {
		return "", err
	}

	var files []string
	if flavor := flavorSourceDir(cfg.AppDir, cfg.Flavor); flavor != "" {
		javaFiles, err := collectJavaSources(filepath.Join(flavor, "java"))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		kotlinFiles, err := collectKotlinFiles(filepath.Join(flavor, "kotlin"))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		files = append(files, javaFiles...)
		files = append(files, kotlinFiles...)
	}
	if len(cfg.Sources.JavaDirs) > 0 || len(cfg.Sources.KotlinDirs) > 0 {
		for _, dir := range cfg.javaDirs() {
			javaFiles, err := cfg.sourceFiles(".java", []string{dir}, cfg.BuildDir)
			if err != nil {
				return "", err
			}
			files = append(files, javaFiles...)
		}
		for _, dir := range cfg.kotlinDirs() {
			kotlinFiles, err := cfg.sourceFiles(".kt", []string{dir}, cfg.BuildDir)
			if err != nil {
				return "", err
			}
			files = append(files, kotlinFiles...)
		}
	}
	if !cfg.NoNativeLibs {
		for _, path := range localNativeLibs(cfg.AppDir, cfg.nativeLibsExtraDir()) {
			files = append(files, path)
		}
	}
	sort.Strings(files)

	h := sha256.New()
	_, _ = h.Write([]byte(base))
	// El sufijo cambia el BuildConfig.java generado aunque no se toque ninguna
	// fuente: entra en la clave para no reutilizar un DEX con otro applicationId.
	_, _ = h.Write([]byte(cfg.ApplicationIDSuffix))
	// Cambiar la lista de exclusiones cambia lo que se compila aunque no se
	// toque ningún fichero: los patrones también entran en la clave.
	for _, pattern := range cfg.ExcludeSources {
		_, _ = h.Write([]byte(pattern))
	}
	for _, path := range files {
		sum, err := hashFile(path)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(sum)
		_, _ = h.Write([]byte(path))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// computeDexDepsHash calcula la clave del DEX de dependencias cacheado.
//
// La clave cubre los jars originales (en el orden en que se dexan, porque ese
// orden decide qué jar gana si hay clases repetidas), el min-api, android.jar,
// el jar de d8 y el propio binario de Rain. Los jars filtrados de build/dedupe
// no se incluyen: se reescriben en cada build y son un derivado determinista de
// los originales, así que su mtime invalidaría la caché siempre.
func computeDexDepsHash(androidJar string, minSdk int, jars []string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "rain-dex-deps\x00%s\x00%d\x00", dexDepsCacheVersion, minSdk)

	files := append([]string(nil), jars...)
	files = append(files, androidJar)
	if d8Jar := findD8Jar(); d8Jar != "" {
		files = append(files, d8Jar)
	}
	if d8, err := exec.LookPath("d8"); err == nil {
		files = append(files, d8)
	}
	if rain, err := os.Executable(); err == nil {
		files = append(files, rain)
	}

	// Se conserva el orden de la lista: solo se evitan repeticiones.
	seen := make(map[string]bool, len(files))
	for _, path := range files {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("stat de %s: %w", path, err)
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\x00", path, st.Size(), st.ModTime().UnixNano())
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// dexFilesIn devuelve los classes*.dex de un directorio en orden de multidex.
func dexFilesIn(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "classes*.dex"))
	sort.Slice(files, func(i, j int) bool {
		return dexNumber(files[i]) < dexNumber(files[j])
	})
	return files
}

// runD8 ejecuta d8 con el límite de heap que usa Rain en el resto del build.
func runD8(args []string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		d8Jar := findD8Jar()
		if d8Jar == "" {
			return fmt.Errorf("no se encontró d8.jar para R8")
		}
		argFile, err := writeD8ArgFile(args)
		if err != nil {
			return fmt.Errorf("creando archivo de argumentos de d8: %w", err)
		}
		defer func() { _ = os.Remove(argFile) }()
		heap := memenv.HeapLimit("2g")
		javaArgs := d8JavaArgs(argFile, d8Jar, heap)
		cmd = exec.Command("java", javaArgs...)
	} else {
		cmd = exec.Command("d8", args...)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Con 1g d8 pasa minutos haciendo GC en proyectos Compose; el wrapper de
	// Rain lee RAIN_JAVA_MAX_HEAP. HeapLimit recorta el valor si la máquina no
	// tiene memoria y respeta lo que fije el usuario.
	cmd.Env = append(os.Environ(), memenv.EnvJavaMaxHeap+"="+memenv.HeapLimit("2g"))
	return cmd.Run()
}

func d8JavaArgs(argFile, d8Jar, heap string) []string {
	javaArgs := []string{"-Xmx" + heap, "-cp", d8Jar, "com.android.tools.r8.D8"}
	return append(javaArgs, "@"+argFile)
}

func writeD8ArgFile(args []string) (string, error) {
	f, err := os.CreateTemp("", "rain-d8-*.txt")
	if err != nil {
		return "", err
	}
	path := f.Name()
	for _, arg := range args {
		if strings.ContainsAny(arg, " \t\r\n") {
			arg = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
		}
		if _, err := fmt.Fprintln(f, arg); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// buildSplitDex genera el DEX de debug en dos pasadas: dependencias (cacheado
// entre builds) y clases de la app (en cada build). El DEX de la app va primero
// como classes.dex para que los entry points queden en el DEX primario; los de
// dependencias van después como classes2.dex, classes3.dex...
//
// d8 procesa las dependencias como programa y las clases de la app por
// separado. En la pasada de la app los jars de dependencias se pasan como
// --classpath: d8 necesita sus tipos para desugar interfaces y resolver
// referencias, pero no debe volver a incluirlos en el DEX resultante.
func buildSplitDex(cfg Config, dexDir string, appClasses []string, stdlib string, deps []string) error {
	depInputs := make([]string, 0, len(deps)+1)
	if stdlib != "" {
		depInputs = append(depInputs, stdlib)
	}
	depInputs = append(depInputs, deps...)

	if len(appClasses) == 0 && len(depInputs) == 0 {
		return fmt.Errorf("dex: no hay clases que dexar")
	}

	depsDir := filepath.Join(cfg.BuildDir, "dexdeps")
	var cached []string
	if len(depInputs) > 0 {
		// La clave usa los jars originales, no los filtrados de dedupe (ver
		// computeDexDepsHash).
		keyJars := cfg.libraryJars()
		if stdlib != "" {
			keyJars = append(keyJars, stdlib)
		}
		depsHash, err := computeDexDepsHash(cfg.AndroidJar, cfg.MinSdk, keyJars)
		if err != nil {
			return fmt.Errorf("hash del DEX de dependencias: %w", err)
		}

		cached = dexFilesIn(depsDir)
		prevHash, _ := os.ReadFile(filepath.Join(depsDir, dexDepsHashFile))
		if string(prevHash) == depsHash && len(cached) > 0 {
			ui.Info("dependencias sin cambios, reutilizando su DEX")
		} else {
			ui.Info("generando DEX de dependencias con d8...")
			if err := os.RemoveAll(depsDir); err != nil {
				return fmt.Errorf("limpiando DEX de dependencias: %w", err)
			}
			if err := os.MkdirAll(depsDir, 0755); err != nil {
				return fmt.Errorf("creando directorio del DEX de dependencias: %w", err)
			}
			args := []string{"--output", depsDir, "--lib", cfg.AndroidJar, "--min-api", strconv.Itoa(cfg.MinSdk)}
			args = append(args, depInputs...)
			if err := runD8(args); err != nil {
				return fmt.Errorf("dex de dependencias: %w", err)
			}
			if err := os.WriteFile(filepath.Join(depsDir, dexDepsHashFile), []byte(depsHash), 0644); err != nil {
				return fmt.Errorf("guardando hash del DEX de dependencias: %w", err)
			}
			cached = dexFilesIn(depsDir)
			if len(cached) == 0 {
				return fmt.Errorf("no se generó DEX de dependencias")
			}
		}
	}

	var appDex []string
	if len(appClasses) > 0 {
		appDir := filepath.Join(cfg.BuildDir, "dexapp")
		if err := os.RemoveAll(appDir); err != nil {
			return fmt.Errorf("limpiando DEX de la app: %w", err)
		}
		if err := os.MkdirAll(appDir, 0755); err != nil {
			return fmt.Errorf("creando directorio del DEX de la app: %w", err)
		}
		ui.Info("generando DEX de la app con d8...")
		args := []string{"--output", appDir, "--lib", cfg.AndroidJar, "--min-api", strconv.Itoa(cfg.MinSdk)}
		for _, jar := range depInputs {
			args = append(args, "--classpath", jar)
		}
		args = append(args, appClasses...)
		if err := runD8(args); err != nil {
			return fmt.Errorf("dex de la app: %w", err)
		}
		appDex = dexFilesIn(appDir)
		if len(appDex) == 0 {
			return fmt.Errorf("no se generó DEX de la app")
		}
	}

	// Ensamblado final: la app ocupa los primeros números de multidex.
	if err := os.RemoveAll(dexDir); err != nil {
		return fmt.Errorf("limpiando DEX: %w", err)
	}
	if err := os.MkdirAll(dexDir, 0755); err != nil {
		return fmt.Errorf("creando directorio dex: %w", err)
	}
	all := append(append([]string(nil), appDex...), cached...)
	for i, src := range all {
		name := "classes.dex"
		if i > 0 {
			name = fmt.Sprintf("classes%d.dex", i+1)
		}
		if err := copyFile(src, filepath.Join(dexDir, name)); err != nil {
			return fmt.Errorf("preparando %s: %w", name, err)
		}
	}
	return nil
}

func Run(cfg Config) error {
	start := time.Now()
	if err := ValidateJVMTarget(cfg.JVMTarget); err != nil {
		return err
	}
	cfg.warnLibsWithDependencies()
	if cfg.MinSdk <= 0 {
		cfg.MinSdk = 21
	}
	if cfg.TargetSdk <= 0 {
		cfg.TargetSdk = 36
	}
	if cfg.VersionCode <= 0 {
		cfg.VersionCode = 1
	}
	if cfg.VersionName == "" {
		cfg.VersionName = "1.0"
	}
	if cfg.Package == "" {
		cfg.Package = manifestPackage(manifestPath(cfg.AppDir))
	}
	if cfg.Package == "" {
		return fmt.Errorf("no se pudo determinar el package desde AndroidManifest.xml")
	}

	if err := os.MkdirAll(cfg.BuildDir, 0755); err != nil {
		return fmt.Errorf("creando directorio de build: %w", err)
	}

	// El código nativo se genera antes de hashear recursos y fuentes: sus .so
	// entran en la caché del DEX y en el APK final.
	if err := cfg.prepareNative(); err != nil {
		return err
	}

	genDir := filepath.Join(cfg.BuildDir, "gen")
	if err := os.MkdirAll(genDir, 0755); err != nil {
		return fmt.Errorf("creando directorio gen: %w", err)
	}

	// --- Recursos ---
	resHashPath := filepath.Join(cfg.BuildDir, ".rain-res-hash")
	flatDir := filepath.Join(cfg.BuildDir, "res")
	baseApk := filepath.Join(cfg.BuildDir, "base.apk")

	assetsDir, err := cfg.prepareAssets()
	if err != nil {
		return fmt.Errorf("preparando assets: %w", err)
	}
	generatedRes, err := cfg.prepareResourceCopies()
	if err != nil {
		return fmt.Errorf("preparando copias de recursos: %w", err)
	}
	if valuesDir, err := cfg.prepareResValues(); err != nil {
		return fmt.Errorf("preparando resValues: %w", err)
	} else if valuesDir != "" {
		generatedRes = append(generatedRes, valuesDir)
	}
	resInputs := append(cfg.libraryResourceInputs(), generatedRes...)
	if flavor := flavorSourceDir(cfg.AppDir, cfg.Flavor); flavor != "" {
		if flavorRes := filepath.Join(flavor, "res"); dirExists(flavorRes) {
			resInputs = append(resInputs, flavorRes)
		}
	}
	currentResHash, err := computeConfigResourceHash(cfg, assetsDir, resInputs...)
	if err != nil {
		return fmt.Errorf("hash de recursos: %w", err)
	}
	prevResHash, _ := os.ReadFile(resHashPath)
	resUpToDate := string(prevResHash) == currentResHash && fileExists(baseApk)

	if resUpToDate {
		ui.Info("recursos sin cambios, reutilizando APK base")
	} else {
		ui.Info("compilando recursos...")
		// aapt2 link no limpia --java: los R.java de librerías retiradas
		// seguirían en gen/ y se compilarían (y dexarían) en cada build. Se
		// vacía para que solo quede lo que genera este build; BuildConfig.java
		// se escribe más abajo.
		if err := os.RemoveAll(genDir); err != nil {
			return fmt.Errorf("limpiando Java generado: %w", err)
		}
		if err := os.MkdirAll(genDir, 0755); err != nil {
			return fmt.Errorf("creando directorio gen: %w", err)
		}
		allResDirs := append(cfg.resDirs(), generatedRes...)
		manifest := cfg.manifestFile()
		if !fileExists(manifest) {
			return fmt.Errorf("no se encontró AndroidManifest.xml en %s", sourceRoot(cfg.AppDir))
		}

		// Cada directorio de recursos se compila por separado y se fusiona en
		// flatDir. Los directorios posteriores (generados, variante) sobrescriben
		// los .flat del mismo nombre, igual que el overlay de Gradle.
		var appFlatFiles []string
		flatNames := map[string]bool{}
		if err := os.RemoveAll(flatDir); err != nil {
			return fmt.Errorf("limpiando recursos planos: %w", err)
		}
		if err := os.MkdirAll(flatDir, 0755); err != nil {
			return fmt.Errorf("creando directorio de recursos planos: %w", err)
		}
		for i, resDir := range allResDirs {
			if !dirExists(resDir) {
				continue
			}
			compiled := filepath.Join(flatDir, "src"+strconv.Itoa(i))
			if err := os.MkdirAll(compiled, 0o755); err != nil {
				return err
			}
			cmd := exec.Command("aapt2", "compile", "--dir", resDir, "-o", compiled)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("aapt2 compile (%s): %w", resDir, err)
			}
			entries, err := os.ReadDir(compiled)
			if err != nil {
				return fmt.Errorf("leyendo recursos planos: %w", err)
			}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".flat") {
					continue
				}
				dest := filepath.Join(flatDir, e.Name())
				if err := copyFile(filepath.Join(compiled, e.Name()), dest); err != nil {
					return err
				}
				if !flatNames[e.Name()] {
					flatNames[e.Name()] = true
					appFlatFiles = append(appFlatFiles, dest)
				}
			}
		}
		if len(appFlatFiles) == 0 {
			ui.VerboseLog("sin directorio res/, se enlaza solo el manifest")
		}

		// Los recursos de la variante se compilan aparte y sobrescriben los de
		// src/main con el mismo nombre, igual que hace el overlay de Gradle.
		if flavor := flavorSourceDir(cfg.AppDir, cfg.Flavor); flavor != "" {
			if flavorRes := filepath.Join(flavor, "res"); dirExists(flavorRes) {
				flavorFlat := filepath.Join(cfg.BuildDir, "flavor-flat")
				if err := os.RemoveAll(flavorFlat); err != nil {
					return err
				}
				if err := os.MkdirAll(flavorFlat, 0o755); err != nil {
					return err
				}
				cmd := exec.Command("aapt2", "compile", "--dir", flavorRes, "-o", flavorFlat)
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
				if err := cmd.Run(); err != nil {
					return fmt.Errorf("aapt2 compile (variante %s): %w", cfg.Flavor, err)
				}
				entries, err := os.ReadDir(flavorFlat)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(flatDir, 0o755); err != nil {
					return err
				}
				for _, e := range entries {
					if e.IsDir() || !strings.HasSuffix(e.Name(), ".flat") {
						continue
					}
					if err := copyFile(filepath.Join(flavorFlat, e.Name()), filepath.Join(flatDir, e.Name())); err != nil {
						return err
					}
					if !flatNames[e.Name()] {
						flatNames[e.Name()] = true
						appFlatFiles = append(appFlatFiles, filepath.Join(flatDir, e.Name()))
					}
				}
				ui.VerboseLog("recursos de la variante %s fusionados", cfg.Flavor)
			}
		}

		ui.Info("enlazando recursos...")

		// Se fusionan los manifests de las librerías con el de la app. Sin
		// esto, los componentes que declaran (los providers de AndroidX
		// Startup, las activities de AppCompat...) no quedan registrados y la
		// app revienta en tiempo de ejecución con el ClassNotFoundException del
		// provider que faltaba.
		linkManifest := manifest

		// Un manifest de proyecto Gradle puede llevar marcadores ("${applicationId}")
		// que Gradle sustituye al fusionar. Rain hace lo mismo.
		if processed, err := substituteManifestPlaceholders(manifest, filepath.Join(cfg.BuildDir, "manifest.xml"), cfg); err != nil {
			ui.Warn("no se pudieron sustituir los marcadores del manifest: %v", err)
		} else if processed != manifest {
			linkManifest = processed
		}

		if cfg.Libs != nil {
			if libManifests := cfg.Libs.Manifests(); len(libManifests) > 0 {
				mergedPath := filepath.Join(cfg.BuildDir, "merged-manifest.xml")
				if err := aar.MergeManifests(linkManifest, libManifests, mergedPath); err != nil {
					ui.Warn("no se pudieron fusionar los manifests de las librerías: %v", err)
				} else {
					linkManifest = mergedPath
					ui.VerboseLog("manifest fusionado con %d librerías", len(libManifests))
				}
			}
		}

		// Los manifests de las librerías también traen marcadores y aapt2 no
		// los resuelve: AndroidX Core declara el permiso
		// "${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION" y
		// AndroidX Startup usa "${applicationId}.androidx-startup" como
		// autoridad. Sin sustituirlos, el APK declara un permiso con un
		// nombre literal y el provider de Startup no encuentra su paquete.
		// Gradle los resuelve al fusionar, así que se hace aquí también.
		if resolved, err := substituteManifestPlaceholders(linkManifest, filepath.Join(cfg.BuildDir, "manifest-resolved.xml"), cfg); err != nil {
			ui.Warn("no se pudieron sustituir los marcadores del manifest fusionado: %v", err)
		} else if resolved != linkManifest {
			linkManifest = resolved
		}

		// AGP inyecta permisos según el targetSdk (hoy POST_NOTIFICATIONS a
		// partir de API 33). Rain los añade igual para que el APK se comporte
		// como el de Gradle: sin ellos el sistema descarta las notificaciones
		// en silencio y la app parece no hacer nada. El resultado se escribe en
		// un fichero nuevo: el manifest del proyecto no se toca nunca.
		if manifestText, err := os.ReadFile(linkManifest); err == nil {
			withPerms, err := aar.WithImplicitPermissions(string(manifestText), cfg.TargetSdk)
			if err != nil {
				ui.Warn("no se pudieron añadir los permisos implícitos: %v", err)
			} else if withPerms != string(manifestText) {
				permsPath := filepath.Join(cfg.BuildDir, "manifest-with-permissions.xml")
				if err := os.WriteFile(permsPath, []byte(withPerms), 0644); err != nil {
					ui.Warn("no se pudo escribir el manifest con permisos implícitos: %v", err)
				} else {
					linkManifest = permsPath
					ui.VerboseLog("permisos implícitos añadidos al manifest")
				}
			}
		}

		args := []string{
			"link", "-o", baseApk, "-I", cfg.AndroidJar,
			"--manifest", linkManifest, "--java", genDir,
			"--min-sdk-version", strconv.Itoa(cfg.MinSdk),
			"--target-sdk-version", strconv.Itoa(cfg.TargetSdk),
			"--version-code", strconv.Itoa(cfg.VersionCode),
			"--version-name", cfg.VersionName,
			"--auto-add-overlay",
		}
		if dirExists(assetsDir) {
			args = append(args, "-A", assetsDir)
		}
		args = append(args, renameManifestPackageFlags(cfg)...)

		var libFlatFiles []string
		libRes, extraPackages, err := cfg.prepareLibraryResources(cfg.Libs)
		if err != nil {
			return fmt.Errorf("fusionando recursos de librerías: %w", err)
		}
		if libRes != "" {
			ui.Info("compilando recursos de librerías...")
			libFlat := filepath.Join(cfg.BuildDir, "libres-flat")
			if err := os.RemoveAll(libFlat); err != nil {
				return err
			}
			if err := os.MkdirAll(libFlat, 0o755); err != nil {
				return err
			}
			cmd := exec.Command("aapt2", "compile", "--dir", libRes, "-o", libFlat)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("aapt2 compile (librerías): %w", err)
			}
			entries, err := os.ReadDir(libFlat)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".flat") {
					libFlatFiles = append(libFlatFiles, filepath.Join(libFlat, e.Name()))
				}
			}
		}
		for _, pkg := range extraPackages {
			args = append(args, "--extra-packages", pkg)
		}

		// Los recursos de librerías forman la tabla base y los de la app se
		// enlazan como overlays (-R, "el último conflicto gana") para que un
		// nombre genérico de una librería, como string/app_name, no choque con
		// la definición de la app ni la sobrescriba.
		args = append(args, libFlatFiles...)
		for _, flat := range appFlatFiles {
			args = append(args, "-R", flat)
		}

		cmd := exec.Command("aapt2", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("aapt2 link: %w", err)
		}
		if err := os.WriteFile(resHashPath, []byte(currentResHash), 0644); err != nil {
			return fmt.Errorf("guardando hash de recursos: %w", err)
		}
	}

	// --- Generar BuildConfig.java ---
	buildConfigDir := filepath.Join(genDir, strings.ReplaceAll(cfg.Package, ".", "/"))
	if err := os.MkdirAll(buildConfigDir, 0755); err != nil {
		return fmt.Errorf("creando directorio BuildConfig: %w", err)
	}

	debugValue := "true"
	buildType := "debug"
	if cfg.Release {
		debugValue = "false"
		buildType = "release"
	}

	buildConfigContent := fmt.Sprintf(`package %s;

public final class BuildConfig {
    public static final boolean DEBUG = %s;
    public static final String APPLICATION_ID = "%s";
    public static final String BUILD_TYPE = "%s";
    public static final int VERSION_CODE = %d;
    public static final String VERSION_NAME = "%s";
}
`, cfg.Package, debugValue, cfg.Package+cfg.ApplicationIDSuffix, buildType, cfg.VersionCode, cfg.VersionName)

	buildConfigPath := filepath.Join(buildConfigDir, "BuildConfig.java")
	if err := os.WriteFile(buildConfigPath, []byte(buildConfigContent), 0644); err != nil {
		return fmt.Errorf("generando BuildConfig: %w", err)
	}

	// --- Java / DEX ---
	//
	// Hay dos marcas distintas y no se pueden mezclar:
	//
	//   - `.rain-java-hash`: las fuentes actuales compilan sin errores. La
	//     escribe cualquier compilación, también la de `rain check`.
	//   - `.rain-dex-hash`: el `classes.dex` de `build/dex` corresponde a esas
	//     mismas fuentes. Solo la escribe un build que llegó a generar el DEX.
	//
	// Si una sola marca sirviera para las dos cosas, un `rain check` seguido
	// de `rain build` reutilizaría el DEX de la compilación anterior y el APK
	// llevaría código que ya no está en el disco.
	javaHashPath := filepath.Join(cfg.BuildDir, javaHashFile)
	dexHashPath := filepath.Join(cfg.BuildDir, dexHashFile)

	currentJavaHash, err := computeConfigJavaHash(cfg, genDir)
	if err != nil {
		return fmt.Errorf("hash de java: %w", err)
	}
	// Las reglas de ProGuard/R8 cambian el classes.dex de release: si no se
	// incluyen en el hash, quitar o agregar una regla (por ejemplo
	// -dontobfuscate) reutilizaba el DEX anterior sin volver a pasar R8.
	if cfg.Release {
		rulesHash := sha256.New()
		rulesHash.Write([]byte(currentJavaHash))
		for _, ruleFile := range cfg.proguardFiles() {
			if !fileExists(ruleFile) {
				continue
			}
			ruleDigest, err := hashFile(ruleFile)
			if err != nil {
				return fmt.Errorf("hash de reglas proguard %s: %w", ruleFile, err)
			}
			rulesHash.Write(ruleDigest)
			rulesHash.Write([]byte(filepath.Base(ruleFile)))
		}
		currentJavaHash = fmt.Sprintf("%x", rulesHash.Sum(nil))
	}
	prevJavaHash, _ := os.ReadFile(javaHashPath)
	sourcesUpToDate := string(prevJavaHash) == currentJavaHash

	// En modo "check" solo importa el código: si las fuentes no han cambiado
	// desde la última compilación correcta no hay nada que comprobar.
	if cfg.CheckOnly && sourcesUpToDate {
		ui.Info("código sin cambios desde la última compilación correcta")
		return nil
	}

	// Chequeo incremental: solo se recompilan los ficheros modificados (y los
	// que dependen de ellos) contra las clases ya compiladas. Es mucho más
	// rápido, pero puede no pillar errores en ficheros que no se han
	// recompilado.
	if cfg.CheckOnly && cfg.FastCheck {
		return fastCheck(cfg, genDir)
	}

	javaUpToDate := dexIsUpToDate(cfg.BuildDir, currentJavaHash)

	// Proveedores de java.util.ServiceLoader declarados por las dependencias.
	// Los ficheros META-INF/services van dentro del APK (el ServiceLoader los
	// busca ahí en tiempo de ejecución) y hay que mantener vivos a los
	// proveedores: R8 no reescribe esos ficheros y los eliminaría.
	serviceProviders, err := cfg.serviceProviders()
	if err != nil {
		return fmt.Errorf("leyendo los servicios de las dependencias: %w", err)
	}

	if javaUpToDate {
		ui.Info("java sin cambios, reutilizando classes.dex")
	} else {
		objDir := filepath.Join(cfg.BuildDir, "obj")
		if err := os.MkdirAll(objDir, 0755); err != nil {
			return fmt.Errorf("creando directorio de objetos: %w", err)
		}

		kotlinSources, err := compileSources(cfg, genDir, objDir)
		if err != nil {
			return err
		}

		// Marca de compilación correcta: a partir de aquí "rain check --fast"
		// sabe qué ficheros son nuevos y cuáles se han quedaado intactos.
		if err := writeSourcesStamp(cfg.BuildDir); err != nil {
			ui.VerboseLog("no se pudo guardar la marca de compilación: %v", err)
		}

		// Las fuentes ya son válidas: a partir de aquí un "rain check"
		// posterior puede saltarse el trabajo. Ojo: esta marca NO dice que el
		// DEX esté al día (eso lo lleva `.rain-dex-hash`), porque un "check"
		// no genera DEX.
		if err := os.WriteFile(javaHashPath, []byte(currentJavaHash), 0644); err != nil {
			return fmt.Errorf("guardando hash de java: %w", err)
		}

		if cfg.CheckOnly {
			ui.Info("chequeo de tipos completado: sin errores")
			return nil
		}

		// Clases de la app: son las únicas que cambian entre builds. En debug
		// se dexan por separado de las dependencias para poder cachear el DEX
		// de estas últimas.
		var appClasses []string
		if err := filepath.Walk(objDir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if strings.HasSuffix(path, ".class") && !info.IsDir() {
				appClasses = append(appClasses, path)
			}
			return nil
		}); err != nil {
			return fmt.Errorf("buscando clases compiladas: %w", err)
		}

		// Las librerías de AndroidX/Compose deben entrar en el DEX: d8/R8 no
		// resuelven dependencias transitivas por sí solos. Se aplican incluso
		// en proyectos Java puros con dependencias.
		deps := dedupeJarsByClass(cfg.libraryJars(), filepath.Join(cfg.BuildDir, "dedupe"))
		if len(deps) > 0 {
			ui.VerboseLog("dex: %d jars de dependencias", len(deps))
		}

		var stdlib string
		if len(kotlinSources) > 0 {
			stdlib = findKotlinStdlib()
			if stdlib == "" {
				return fmt.Errorf("se compiló Kotlin pero no se encontró kotlin-stdlib.jar (revisa la instalación de kotlinc)")
			}
		}

		dexDir := filepath.Join(cfg.BuildDir, "dex")
		if err := os.MkdirAll(dexDir, 0755); err != nil {
			return fmt.Errorf("creando directorio dex: %w", err)
		}

		// RAIN_RELEASE_D8=1: benchmark sin shrink ni ofuscación. Usa el mismo
		// camino d8 que debug en lugar de R8 (no aplica reglas ProGuard).
		if cfg.Release && os.Getenv("RAIN_RELEASE_D8") == "" {
			// R8 trabaja sobre el programa completo y necesita ver todas las
			// clases juntas para aplicar reglas de optimización y de keep.
			classFiles := append([]string(nil), appClasses...)
			if stdlib != "" {
				// El stdlib debe ir antes que las dependencias: si alguna lo
				// duplica, se conserva la versión del toolchain.
				classFiles = append(classFiles, stdlib)
			}
			classFiles = append(classFiles, deps...)

			ui.Info("generando DEX con R8 (release)...")
			d8Jar := findD8Jar()
			if d8Jar == "" {
				return fmt.Errorf("no se encontró d8.jar para R8")
			}

			// Reglas base de Rain en un archivo generado (nunca pisa las del
			// usuario) + las reglas del usuario + los consumer-rules de los AAR.
			baseRules := filepath.Join(cfg.BuildDir, "r8-rain.pro")
			if err := os.WriteFile(baseRules, []byte(defaultProguardRules), 0644); err != nil {
				return fmt.Errorf("escribiendo reglas R8 base: %w", err)
			}

			r8Args := []string{"-cp", d8Jar, "com.android.tools.r8.R8",
				"--release", "--output", dexDir,
				"--min-api", strconv.Itoa(cfg.MinSdk), "--pg-conf", baseRules}

			for _, lib := range cfg.r8LibraryJars(classFiles) {
				r8Args = append(r8Args, "--lib", lib)
			}

			for _, pg := range cfg.proguardFiles() {
				ui.VerboseLog("reglas R8: %s", pg)
				r8Args = append(r8Args, "--pg-conf", pg)
			}

			// R8 no sabe que las clases de los proveedores de servicio están
			// vivas por el fichero META-INF/services: si no se le dice, las
			// elimina y la app falla al arrancar ("Module with the Main
			// dispatcher is missing").
			if len(serviceProviders) > 0 {
				svcRules := filepath.Join(cfg.BuildDir, "r8-services.pro")
				if err := os.WriteFile(svcRules, serviceKeepRules(serviceProviders), 0644); err != nil {
					return fmt.Errorf("escribiendo reglas R8 de servicios: %w", err)
				}
				ui.VerboseLog("reglas R8 de servicios: %s (%d servicios)", svcRules, len(serviceProviders))
				r8Args = append(r8Args, "--pg-conf", svcRules)
			}

			// mapping.txt para desofuscar crashes (nombre estable tras el build).
			mappingPath := filepath.Join(cfg.BuildDir, "mapping.txt")
			r8Args = append(r8Args, "--pg-map-output", mappingPath)

			r8Args = append(r8Args, classFiles...)
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				argFile, err := writeD8ArgFile(r8Args)
				if err != nil {
					return fmt.Errorf("creando archivo de argumentos de R8: %w", err)
				}
				defer func() { _ = os.Remove(argFile) }()
				cmd = exec.Command("java", "-Xmx"+memenv.HeapLimit("2g"), "@"+argFile)
			} else {
				cmd = exec.Command("java", r8Args...)
			}
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("dex: %w", err)
			}
		} else if err := buildSplitDex(cfg, dexDir, appClasses, stdlib, deps); err != nil {
			return err
		}
		// Solo ahora el DEX corresponde a estas fuentes: se guarda su marca
		// para que el siguiente build pueda reutilizarlo.
		if err := os.WriteFile(dexHashPath, []byte(currentJavaHash), 0644); err != nil {
			return fmt.Errorf("guardando hash del DEX: %w", err)
		}
	}
	// --- Empaquetado ---
	ui.Info("empaquetando...")
	dexFiles, err := filepath.Glob(filepath.Join(cfg.BuildDir, "dex", "classes*.dex"))
	if err != nil {
		return fmt.Errorf("buscando DEX: %w", err)
	}
	if len(dexFiles) == 0 {
		return fmt.Errorf("no se generó ningún classes*.dex")
	}
	sort.Slice(dexFiles, func(i, j int) bool {
		return dexNumber(dexFiles[i]) < dexNumber(dexFiles[j])
	})

	nativeLibs, err := cfg.nativeLibs()
	if err != nil {
		return err
	}
	if len(nativeLibs) > 0 {
		ui.Info("empaquetando %d bibliotecas nativas...", len(nativeLibs))
	}

	// Los recursos Java de las dependencias (META-INF/services) van dentro del
	// APK: el ServiceLoader los busca en el classpath y, sin ellos, la app no
	// encuentra al proveedor y revienta al arrancar.
	javaResources, err := writeServiceFiles(filepath.Join(cfg.BuildDir, "javares"), serviceProviders)
	if err != nil {
		return err
	}
	if len(javaResources) > 0 {
		ui.Info("empaquetando %d ficheros de servicio...", len(javaResources))
	}

	if err := appendDex(baseApk, dexFiles, nativeLibs, javaResources); err != nil {
		return err
	}

	ui.Info("alineando...")
	alignedApk := filepath.Join(cfg.BuildDir, "aligned.apk")
	cmd := exec.Command("zipalign", "-f", "4", baseApk, alignedApk)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("zipalign: %w", err)
	}

	ui.Info("firmando...")
	var keystore, ksPass, keyAlias, keyPass string

	if cfg.Release && cfg.Signing != nil {
		// Una keystore mal configurada debe fallar aquí con un mensaje claro,
		// no más tarde con un error críptico de apksigner.
		if cfg.Signing.StoreFile == "" {
			return fmt.Errorf("signing.store_file vacío en rain.toml")
		}
		if !fileExists(cfg.Signing.StoreFile) {
			return fmt.Errorf("signing.store_file no existe: %s", cfg.Signing.StoreFile)
		}
		if cfg.Signing.KeyAlias == "" {
			return fmt.Errorf("signing.key_alias vacío en rain.toml")
		}
		ui.Info("usando keystore de release: %s", cfg.Signing.StoreFile)
		keystore = cfg.Signing.StoreFile
		ksPass = "pass:" + cfg.Signing.StorePassword
		keyAlias = cfg.Signing.KeyAlias
		keyPass = "pass:" + cfg.Signing.KeyPassword
		// Muchos keystores son PKCS12 y no admiten una clave distinta a la del
		// almacén: si no se define key_password, se reutiliza store_password.
		if cfg.Signing.KeyPassword == "" {
			keyPass = ksPass
		}
	} else {
		// Ni debug ni release deberían firmarse en silencio con la keystore de
		// debug: un release sin keystore propia se avisa explícitamente.
		if cfg.Release && !cfg.AllowDebugSigning {
			ui.Warn("release sin keystore configurada: se firma con la de DEBUG (--allow-debug-signing para confirmarlo)")
		} else if cfg.Release {
			ui.Warn("release firmado con la keystore de DEBUG (--allow-debug-signing)")
		}
		keystore = debugKeystorePath(cfg.BuildDir)
		if !fileExists(keystore) {
			cmd = exec.Command("keytool", "-genkey", "-v", "-keystore", keystore,
				"-alias", "androiddebugkey", "-storepass", "android", "-keypass", "android",
				"-keyalg", "RSA", "-keysize", "2048", "-validity", "10000",
				"-dname", "CN=Android Debug,O=Android,C=US")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("generando keystore de debug: %w", err)
			}
		}
		ksPass = "pass:android"
		keyAlias = "androiddebugkey"
		keyPass = "pass:android"
	}

	apkName := "app-debug.apk"
	if cfg.Release {
		apkName = "app-release.apk"
	}
	finalApk := filepath.Join(cfg.BuildDir, apkName)

	apksignerArgs := []string{"sign", "--ks", keystore, "--ks-pass", ksPass}
	if keyAlias != "" {
		apksignerArgs = append(apksignerArgs, "--ks-key-alias", keyAlias)
	}
	if keyPass != "" {
		apksignerArgs = append(apksignerArgs, "--key-pass", keyPass)
	}
	apksignerArgs = append(apksignerArgs, "--out", finalApk, alignedApk)
	cmd = exec.Command("apksigner", apksignerArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("apksigner: %w", err)
	}

	// Verifica la firma para no entregar un APK silenciosamente inválido.
	verify := exec.Command("apksigner", "verify", "--print-certs", finalApk)
	var verifyOut bytes.Buffer
	verify.Stdout = &verifyOut
	verify.Stderr = &verifyOut
	if err := verify.Run(); err != nil {
		fmt.Println(verifyOut.String())
		return fmt.Errorf("el APK firmado no pasa apksigner verify")
	}
	if cfg.Release {
		ui.Info("firma verificada (release); mapping en %s", filepath.Join(cfg.BuildDir, "mapping.txt"))
	}

	// El APK alineado era solo un paso intermedio: se regenera en cada build y
	// ocupa lo mismo que el final.
	_ = os.Remove(alignedApk)

	// Copia descriptiva estilo android2apk: <nombre>-<version>-<abi>.apk.
	// Un hardlink evita reescribir el APK entero (~12 MiB) en cada build; si
	// el sistema de archivos no lo permite, se copia como siempre.
	namedApk := filepath.Join(cfg.BuildDir, apkNameFor(cfg))
	if err := os.Remove(namedApk); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("preparando %s: %w", namedApk, err)
	}
	if err := os.Link(finalApk, namedApk); err != nil {
		if err := copyFile(finalApk, namedApk); err != nil {
			return fmt.Errorf("creando %s: %w", namedApk, err)
		}
	}

	elapsed := time.Since(start)
	ui.Success("APK generado: %s (%s, tardó %d segundos)", namedApk, humanSize(namedApk), int(elapsed.Seconds()))
	ui.Info("ruta estable: %s", finalApk)
	return nil
}

// humanSize devuelve el tamaño de un archivo en un formato legible (B, KiB,
// MiB). Si no se puede leer, devuelve "?".
// compileSources compila todas las fuentes del proyecto (Java generado,
// Kotlin y Java de la app) dentro de objDir.
func compileSources(cfg Config, genDir, objDir string) ([]string, error) {
	// La compilación completa empieza de cero: si se ha borrado o renombrado
	// un fichero, sus clases viejas no deben quedarse en el DEX.
	if err := os.RemoveAll(objDir); err != nil {
		return nil, fmt.Errorf("limpiando el directorio de objetos: %w", err)
	}
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		return nil, fmt.Errorf("creando el directorio de objetos: %w", err)
	}

	kotlinFiles, err := cfg.sourceFiles(".kt", cfg.kotlinDirs(), cfg.BuildDir)
	if err != nil {
		return nil, fmt.Errorf("buscando fuentes Kotlin: %w", err)
	}
	javaFiles, err := cfg.sourceFiles(".java", cfg.javaDirs(), cfg.BuildDir)
	if err != nil {
		return nil, fmt.Errorf("buscando fuentes Java: %w", err)
	}
	if flavor := flavorSourceDir(cfg.AppDir, cfg.Flavor); flavor != "" {
		kotlinFlavor, err := cfg.sourceFiles(".kt", []string{filepath.Join(flavor, "kotlin")}, cfg.BuildDir)
		if err != nil {
			return nil, err
		}
		javaFlavor, err := cfg.sourceFiles(".java", []string{filepath.Join(flavor, "java")}, cfg.BuildDir)
		if err != nil {
			return nil, fmt.Errorf("buscando fuentes Java de la variante: %w", err)
		}
		kotlinFiles = append(kotlinFiles, kotlinFlavor...)
		javaFiles = append(javaFiles, javaFlavor...)
		if len(kotlinFlavor)+len(javaFlavor) > 0 {
			ui.VerboseLog("variante %s: %d fuentes añadidas", cfg.Flavor, len(kotlinFlavor)+len(javaFlavor))
		}
	}
	return compileSourceSet(cfg, genDir, objDir, kotlinFiles, javaFiles)
}

// collectKotlinFiles devuelve las rutas .kt bajo root (recursivo).
//
// skipDirs excluye subárboles que no contienen fuentes. En el layout plano el
// root es el módulo entero, así que sin esto se recorrerían los artefactos de
// build/ (decenas de MiB) en cada compilación.
func collectKotlinFiles(root string, skipDirs ...string) ([]string, error) {
	skips := skipDirSet(skipDirs)
	var sources []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info != nil && info.IsDir() {
			if skips[filepath.Clean(path)] {
				return filepath.SkipDir
			}
			return nil
		}
		if info != nil && strings.HasSuffix(path, ".kt") {
			sources = append(sources, path)
		}
		return nil
	})
	if err != nil && os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando fuentes Kotlin: %w", err)
	}
	return sources, nil
}

// compileSourceSet compila el conjunto de fuentes indicado dentro de objDir.
// El Java generado (R.java, BuildConfig.java) se compila siempre: es rápido y
// sus clases hacen falta en el classpath del resto.
//
// Devuelve las fuentes Kotlin compiladas (el DEX necesita el stdlib si las hay)
// o el error del compilador, con el diagnóstico ya impreso en pantalla.
func compileSourceSet(cfg Config, genDir, objDir string, kotlinFiles, javaFiles []string) ([]string, error) {
	// --- Compilar el Java generado (R.java, BuildConfig.java) primero ---
	// Así las clases generadas quedan en objDir y son visibles tanto desde
	// el código Kotlin (que se compila después con objDir en el classpath)
	// como desde el Java de la app.
	generatedSources, err := collectJavaSources(genDir)
	if err != nil {
		return nil, fmt.Errorf("buscando fuentes generadas: %w", err)
	}
	if len(generatedSources) > 0 {
		if err := compileGeneratedJava(cfg, objDir, generatedSources); err != nil {
			return nil, err
		}
	}

	// Con kapt hay una ronda de annotation processing antes de compilar: se
	// generan los stubs de las clases Kotlin y se pasan por los processors
	// (Dagger, Hilt...), que generan código Java. Ese Java se compila
	// después, con las clases Kotlin ya en el classpath.
	var kaptSources []string
	if len(kotlinFiles) > 0 && cfg.Kapt != nil && len(cfg.Kapt.ProcessorJars) > 0 {
		kaptDir := filepath.Join(cfg.BuildDir, "kapt")
		generated, err := runKapt(cfg, kotlinFiles, objDir, kaptDir)
		if err != nil {
			return nil, err
		}
		kaptSources, err = collectJavaSources(generated)
		if err != nil {
			return nil, fmt.Errorf("buscando el Java generado por kapt: %w", err)
		}
	}

	if len(kotlinFiles) > 0 {
		if err := compileKotlin(cfg, objDir, kotlinFiles); err != nil {
			return nil, err
		}
	}

	if len(kaptSources) > 0 {
		if err := compileJavaSources(cfg, objDir, kaptSources, "generado por kapt"); err != nil {
			return nil, err
		}
	}

	if len(javaFiles) > 0 {
		ui.Info("compilando Java...")
	}

	// Fuentes de la app. objDir ya contiene las clases generadas y las de
	// Kotlin, así que Java puede referenciarlas (y viceversa).
	if len(javaFiles) > 0 {
		if err := compileJavaSources(cfg, objDir, javaFiles, "Java"); err != nil {
			return nil, err
		}
	}

	// El transform de Hilt: las clases anotadas con @AndroidEntryPoint o
	// @HiltAndroidApp tienen que heredar de la clase base que genera el
	// processor (Hilt_MainActivity, Hilt_MyApp...). El plugin de Gradle lo
	// hace con ASM después de compilar; aquí se hace con el mismo efecto.
	if cfg.Kapt != nil && cfg.Kapt.isHiltProcessor() {
		count, err := hilt.TransformDir(objDir)
		if err != nil {
			return nil, fmt.Errorf("transformando las clases de Hilt: %w", err)
		}
		if count > 0 {
			ui.Info("Hilt: %d clases reescritas para heredar de su clase base", count)
		}
	}

	return kotlinFiles, nil
}

// compileKotlin compila las fuentes Kotlin del proyecto dentro de objDir.
func compileKotlin(cfg Config, objDir string, kotlinFiles []string) error {
	ui.Info("compilando Kotlin (%d archivos)...", len(kotlinFiles))

	jvmTarget := cfg.jvmTarget()

	var kotlinClasspath []string
	kotlinClasspath = append(kotlinClasspath, cfg.AndroidJar)
	kotlinClasspath = append(kotlinClasspath, cfg.libraryJars()...)
	// objDir contiene R.class/BuildConfig.class ya compilados, para que
	// el código Kotlin pueda referenciar R y BuildConfig.
	kotlinClasspath = append(kotlinClasspath, objDir)

	var kotlincArgs []string
	// PREFIX solo existe en Termux; sin él la ruta /lib/jansi no tiene
	// sentido y kotlinc la interpretaba como fichero fuente en Windows.
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		kotlincArgs = append(kotlincArgs, "-J-Dlibrary.jansi.path="+prefix+"/lib/jansi")
	}
	kotlincArgs = append(kotlincArgs,
		"-d", objDir,
		"-classpath", joinClasspath(kotlinClasspath),
		"-jvm-target", kotlinJVMTarget(jvmTarget),
		// El codegen de kotlinc usa un solo hilo por defecto. En un proyecto
		// Compose el frontend sigue siendo secuencial, pero repartir el
		// backend entre los núcleos disponibles reduce la fase de generación.
		kotlinBackendThreadsArg(cfg.KotlinBackendThreads))

	// La JVM de kotlinc reserva por defecto 1/4 de la RAM física. En
	// un contenedor con poca memoria libre eso es un OOM asegurado,
	// así que se acota al presupuesto real (detectado o indicado por
	// RAIN_JAVA_MAX_HEAP). Si el usuario ya fijó un heap con las
	// variables estándar, no se toca nada.
	if !memenv.UserHeapOverride() {
		heap := memenv.HeapLimit(memenv.DefaultKotlincHeap)
		ui.VerboseLog("heap de kotlinc: %s", heap)
		kotlincArgs = append(kotlincArgs, "-J-Xmx"+heap)
	}

	if cfg.appliesComposePlugin() {
		if plugin := cfg.composePlugin(); plugin != "" {
			ui.VerboseLog("plugin Compose: %s", plugin)
			kotlincArgs = append(kotlincArgs, "-Xplugin="+plugin)
		}
	}

	kotlincArgs = append(kotlincArgs, kotlinFiles...)

	// Separamos opciones -J (van a la JVM, no al compilador) para que el
	// argfile contenga solo argumentos de kotlinc/fuentes. Esto evita el
	// límite de longitud de línea de comandos en Windows con 1000+ .kt.
	jvmArgs := make([]string, 0, 2)
	compilerArgs := make([]string, 0, len(kotlincArgs))
	for _, arg := range kotlincArgs {
		if strings.HasPrefix(arg, "-J") {
			jvmArgs = append(jvmArgs, strings.TrimPrefix(arg, "-J"))
			continue
		}
		compilerArgs = append(compilerArgs, arg)
	}
	argFile, err := writeKotlincArgFile(objDir, compilerArgs)
	if err != nil {
		return fmt.Errorf("creando argfile de kotlinc: %w", err)
	}
	defer func() { _ = os.Remove(argFile) }()

	var kotlinStderr bytes.Buffer
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		preloaderJar := findKotlinLibJar("kotlin-preloader.jar")
		compilerJar := findKotlinLibJar("kotlin-compiler.jar")
		if preloaderJar == "" || compilerJar == "" {
			return fmt.Errorf("no se encontró el compilador Kotlin (rain doctor --fix --profile complex)")
		}
		kotlinHome := filepath.Dir(filepath.Dir(preloaderJar))
		javaArgs := append([]string{}, jvmArgs...)
		javaArgs = append(javaArgs, "-Dkotlin.home="+kotlinHome,
			"-cp", preloaderJar, "org.jetbrains.kotlin.preloading.Preloader",
			"-cp", compilerJar, "org.jetbrains.kotlin.cli.jvm.K2JVMCompiler",
			"@"+argFile)
		cmd = exec.Command("java", javaArgs...)
	} else {
		kotlincCmdArgs := make([]string, 0, len(jvmArgs)+1)
		for _, j := range jvmArgs {
			kotlincCmdArgs = append(kotlincCmdArgs, "-J"+j)
		}
		kotlincCmdArgs = append(kotlincCmdArgs, "@"+argFile)
		cmd = exec.Command("kotlinc", kotlincCmdArgs...)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = &kotlinStderr
	if err := cmd.Run(); err != nil {
		ui.Error("Errores de compilación Kotlin:")
		fmt.Println(kotlinStderr.String())
		return fmt.Errorf("kotlinc falló")
	}
	ui.Info("Kotlin compilado")
	return nil
}

// compileJavaSources compila un conjunto de fuentes Java dentro de objDir.
// El label solo se usa en los mensajes de error.
func compileJavaSources(cfg Config, objDir string, sources []string, label string) error {
	if len(sources) == 0 {
		return nil
	}
	var classpath []string
	classpath = append(classpath, cfg.AndroidJar)
	classpath = append(classpath, objDir)
	classpath = append(classpath, cfg.libraryJars()...)
	// El código Java generado por kapt (Room, por ejemplo) referencia kotlin.Unit,
	// kotlin.coroutines.Continuation y kotlin.jvm.functions.Function1. Rain inyecta
	// el stdlib al compilar Kotlin y al dexar, pero no al javac de los sources
	// generados; sin esto Room no compila en proyectos Kotlin.
	if stdlib := findKotlinStdlib(); stdlib != "" {
		classpath = append(classpath, stdlib)
	}
	args := []string{"-d", objDir, "--release", strconv.Itoa(cfg.jvmTarget()), "-encoding", "UTF-8", "-Xlint:-options",
		"-classpath", joinClasspath(classpath)}
	args = append(args, sources...)

	var stderrBuf bytes.Buffer
	cmd := exec.Command("javac", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		ui.Error("Errores de compilación Java (%s):", label)
		fmt.Println(stderrBuf.String())
		return fmt.Errorf("javac falló")
	}
	return nil
}

func joinClasspath(paths []string) string {
	return strings.Join(paths, string(os.PathListSeparator))
}

func humanSize(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "?"
	}
	return formatBytes(st.Size())
}

// formatBytes formatea un número de bytes con una unidad binaria y un decimal
// (p. ej. 12.3 MiB).
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	st, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// appendDex añade todos los classes*.dex al APK base (multidex) preservando
// el resto de entradas (manifest, resources.arsc...), igual que hace
// android2apk. No usamos "zip" porque machacaría resources.arsc y su alineado.
// nativeLibs mapea la ruta dentro del APK (lib/<abi>/x.so) al fichero origen.
// javaResources mapea la ruta dentro del APK (META-INF/services/...) al
// fichero origen: son los recursos Java de las dependencias, que el
// ServiceLoader busca en el APK en tiempo de ejecución.
func appendDex(baseApk string, dexFiles []string, nativeLibs map[string]string, javaResources map[string]string) error {
	src, err := zip.OpenReader(baseApk)
	if err != nil {
		return fmt.Errorf("abriendo APK base: %w", err)
	}
	defer func() { _ = src.Close() }()

	tmp := baseApk + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("creando APK temporal: %w", err)
	}

	writer := zip.NewWriter(out)
	fail := func(err error) error {
		_ = writer.Close()
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}

	// El APK base puede venir de un build anterior (se reutiliza si los
	// recursos no han cambiado) y entonces ya contiene los DEX y las
	// librerías nativas que se van a añadir ahora. Si se copiaran tal cual,
	// el APK tendría entradas duplicadas ("Multiple ZIP entries with the
	// same name: classes.dex") y apksigner lo rechazaría.
	//
	// Se descartan todos los classes*.dex, no solo los que se van a escribir:
	// si el build anterior tenía más DEX (p. ej. más dependencias) y el actual
	// genera menos, los sobrantes quedarían dentro con clases antiguas.
	skip := map[string]bool{}
	for _, dex := range dexFiles {
		skip[filepath.Base(dex)] = true
	}
	for name := range nativeLibs {
		skip[name] = true
	}
	for name := range javaResources {
		skip[name] = true
	}

	for _, file := range src.File {
		if skip[file.Name] || dexEntryRe.MatchString(file.Name) {
			continue
		}
		// Las librerías nativas y los servicios de ServiceLoader se escriben
		// desde cero en cada build. Si el APK base viene de un build anterior,
		// puede traer entradas de dependencias ya retiradas: conservarlas
		// dejaría .so y proveedores fantasma dentro del APK.
		if strings.HasPrefix(file.Name, "lib/") || strings.HasPrefix(file.Name, "META-INF/services/") {
			continue
		}
		if err := copyZipEntry(writer, file); err != nil {
			return fail(fmt.Errorf("copiando %s: %w", file.Name, err))
		}
	}

	for _, dex := range dexFiles {
		if err := addFileEntry(writer, filepath.Base(dex), dex); err != nil {
			return fail(fmt.Errorf("añadiendo %s: %w", dex, err))
		}
	}

	// Bibliotecas nativas de los AAR: lib/<abi>/x.so (orden determinista).
	names := make([]string, 0, len(nativeLibs))
	for name := range nativeLibs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := addFileEntry(writer, name, nativeLibs[name]); err != nil {
			return fail(fmt.Errorf("añadiendo %s: %w", name, err))
		}
	}

	// Recursos Java de las dependencias: META-INF/services/... (orden
	// determinista).
	resNames := make([]string, 0, len(javaResources))
	for name := range javaResources {
		resNames = append(resNames, name)
	}
	sort.Strings(resNames)
	for _, name := range resNames {
		if err := addFileEntry(writer, name, javaResources[name]); err != nil {
			return fail(fmt.Errorf("añadiendo %s: %w", name, err))
		}
	}

	if err := writer.Close(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("cerrando APK: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("cerrando archivo APK: %w", err)
	}
	if err := src.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("cerrando APK base: %w", err)
	}
	return os.Rename(tmp, baseApk)
}

// zipEpoch es la fecha fija que se escribe en las entradas del ZIP. Un APK
// reproducible necesita timestamps constantes: con time.Now() dos builds del
// mismo commit producen binarios distintos. 1980-01-01 es la fecha mínima que
// representa el formato ZIP y la que usa AGP para builds reproducibles.
var zipEpoch = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// zipTimestamp devuelve el timestamp fijo de las entradas del ZIP. Si se
// define SOURCE_DATE_EPOCH (convención estándar de builds reproducibles) se
// usa esa fecha; si no, la época del formato ZIP.
func zipTimestamp() time.Time {
	if raw := strings.TrimSpace(os.Getenv("SOURCE_DATE_EPOCH")); raw != "" {
		if secs, err := strconv.ParseInt(raw, 10, 64); err == nil && secs > 0 {
			moment := time.Unix(secs, 0).UTC()
			if moment.Year() >= 1980 {
				return moment
			}
		}
	}
	return zipEpoch
}

// debugKeystorePath devuelve la keystore de debug. Vive fuera del directorio
// de build (como la de AGP en ~/.android) porque, si se regenerara en cada
// build, la firma del APK cambiaría y el build dejaría de ser reproducible.
func debugKeystorePath(buildDir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		path := filepath.Join(home, ".rain", "debug.keystore")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			return path
		}
	}
	return filepath.Join(buildDir, "debug.keystore")
}

// addFileEntry escribe un fichero del disco dentro del ZIP con la ruta dada.
// Se hace en streaming: un .so o un .dex grande no necesita estar entero en
// memoria para empaquetarse.
func addFileEntry(writer *zip.Writer, name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return err
	}

	header := &zip.FileHeader{
		Name:               name,
		Method:             zip.Deflate,
		Modified:           zipTimestamp(),
		UncompressedSize64: uint64(st.Size()),
	}
	entry, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, f)
	return err
}

func copyZipEntry(writer *zip.Writer, file *zip.File) error {
	header := file.FileHeader
	// aapt2 pone la hora de compilación en sus entradas: se sustituye por el
	// timestamp fijo para que el APK sea reproducible.
	header.Modified = zipTimestamp()
	// CreateRaw exige tamaños y CRC reales en la cabecera, así que se quita el
	// flag de data descriptor si el APK de origen lo traía.
	header.Flags &^= 0x8
	// CreateRaw copia los bytes ya comprimidos tal cual. Descomprimir y
	// recomprimir cada recurso en cada build no cambia el resultado (los
	// recursos vienen de aapt2) y cuesta segundos con un APK grande.
	entry, err := writer.CreateRaw(&header)
	if err != nil {
		return err
	}
	reader, err := file.OpenRaw()
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, reader)
	return err
}

// apkNameFor construye el nombre descriptivo estilo android2apk:
// <nombre>-<versionName>-<abi>.apk, y deja también la ruta estable app-*.apk.
func apkNameFor(cfg Config) string {
	name := sanitizeTag(cfg.AppName)
	if name == "" {
		name = sanitizeTag(filepath.Base(filepath.Clean(cfg.AppDir)))
	}
	if name == "" {
		name = "app"
	}
	version := sanitizeTag(cfg.VersionName)
	if version == "" {
		version = "1.0"
	}
	apk := fmt.Sprintf("%s-%s-%s.apk", name, version, detectABI(cfg.AppDir))
	if cfg.Release {
		// El release lleva sufijo: si no, el nombre descriptivo del release
		// pisaría al del debug y solo quedaría una de las dos variantes.
		apk = strings.TrimSuffix(apk, ".apk") + "-release.apk"
	}
	return apk
}

func sanitizeTag(value string) string {
	var builder strings.Builder
	for _, r := range strings.TrimSpace(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == '.', r == '_', r == '-':
			builder.WriteRune(r)
		default:
			builder.WriteByte('-')
		}
	}
	return strings.Trim(builder.String(), "-")
}

// detectABI mira lib/<abi>/ dentro del proyecto; sin código nativo es "universal".
// Un solo Walk sustituye al ReadDir anidado: un conjunto recoge las ABIs que
// tienen algún .so directamente debajo, y luego se ordena para ser determinista.
func detectABI(appDir string) string {
	libDir := filepath.Join(appDir, "lib")
	st, err := os.Stat(libDir)
	if err != nil || !st.IsDir() {
		return "universal"
	}
	// Walk aplica Lstat a la raíz: si lib/ es un enlace simbólico se recorre la
	// ruta resuelta, igual que hacía os.ReadDir.
	if resolved, err := filepath.EvalSymlinks(libDir); err == nil {
		libDir = resolved
	}

	abis := make(map[string]bool)
	_ = filepath.Walk(libDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			// Un directorio de ABI ilegible se ignora, como antes.
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(libDir, path)
		if err != nil {
			// No debería pasar (ambas rutas son absolutas); se propaga para
			// no silenciar un error inesperado del recorrido.
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		// Solo cuentan los hijos directos de lib/<abi>/, no los .so anidados.
		if len(parts) == 2 && strings.HasSuffix(parts[1], ".so") {
			abis[parts[0]] = true
		}
		// El ReadDir original tampoco bajaba dentro de lib/<abi>/: podar aquí
		// evita recorrer subárboles que no pueden aportar ABIs.
		if info != nil && info.IsDir() && len(parts) >= 2 {
			return filepath.SkipDir
		}
		return nil
	})

	if len(abis) == 0 {
		return "universal"
	}
	names := make([]string, 0, len(abis))
	for abi := range abis {
		names = append(names, abi)
	}
	sort.Strings(names)
	if strings.Join(names, "_") == "arm64-v8a_armeabi-v7a_x86_x86_64" {
		return "universal"
	}
	return strings.Join(names, "_")
}

func dexNumber(path string) int {
	name := strings.TrimSuffix(filepath.Base(path), ".dex")
	name = strings.TrimPrefix(name, "classes")
	if name == "" {
		return 1
	}
	number, err := strconv.Atoi(name)
	if err != nil {
		return 1 << 30
	}
	return number
}

func findD8Jar() string {
	home, _ := os.UserHomeDir()
	paths := []string{
		filepath.Join(home, ".rain", "toolchain", "r8.jar"),
		filepath.Join(home, ".rain", "toolchain", "d8.jar"),
		"/data/data/com.termux/files/usr/share/java/d8.jar",
		os.Getenv("PREFIX") + "/share/java/d8.jar",
	}
	for _, p := range paths {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func findKotlinStdlib() string {
	home, _ := os.UserHomeDir()
	paths := []string{
		os.Getenv("KOTLIN_STDLIB"),
		filepath.Join(home, ".rain", "toolchain", "kotlinc", "lib", "kotlin-stdlib.jar"),
		filepath.Join(home, "kotlin", "kotlinc", "lib", "kotlin-stdlib.jar"),
		"/usr/share/kotlin/lib/kotlin-stdlib.jar",
		os.Getenv("PREFIX") + "/lib/kotlin-stdlib.jar",
	}
	if kotlinc, err := exec.LookPath("kotlinc"); err == nil {
		if real, err := filepath.EvalSymlinks(kotlinc); err == nil {
			paths = append(paths, filepath.Join(filepath.Dir(real), "..", "lib", "kotlin-stdlib.jar"))
		}
	}
	for _, p := range paths {
		if p != "" && fileExists(p) {
			return p
		}
	}
	return ""
}

// findKotlinLibJar localiza un jar de lib/ de la distribución de Kotlin.
func findKotlinLibJar(name string) string {
	home, _ := os.UserHomeDir()
	paths := []string{
		filepath.Join(home, ".rain", "toolchain", "kotlinc", "lib", name),
		filepath.Join(home, "kotlin", "kotlinc", "lib", name),
		os.Getenv("KOTLIN_HOME") + "/lib/" + name,
	}
	for _, p := range paths {
		if p != "" && fileExists(p) {
			return p
		}
	}
	return ""
}

// kotlinJavaArgs traduce los argumentos del script kotlinc a una invocación
// directa de java, igual que hace el lanzador oficial: las opciones -J van
// antes del preloader y el resto son argumentos del compilador.
func kotlinJavaArgs(kotlincArgs []string, kotlinHome, preloaderJar, compilerJar string) []string {
	jvmArgs := make([]string, 0, len(kotlincArgs)+1)
	compilerArgs := make([]string, 0, len(kotlincArgs))
	for _, arg := range kotlincArgs {
		if strings.HasPrefix(arg, "-J") {
			jvmArgs = append(jvmArgs, strings.TrimPrefix(arg, "-J"))
			continue
		}
		compilerArgs = append(compilerArgs, arg)
	}
	jvmArgs = append(jvmArgs, "-Dkotlin.home="+kotlinHome)
	args := append(jvmArgs,
		"-cp", preloaderJar, "org.jetbrains.kotlin.preloading.Preloader",
		"-cp", compilerJar, "org.jetbrains.kotlin.cli.jvm.K2JVMCompiler")
	return append(args, compilerArgs...)
}

// writeKotlincArgFile escribe los argumentos de kotlinc en un fichero de texto
// para evitar el límite de longitud de línea de comandos en Windows.
func writeKotlincArgFile(objDir string, args []string) (string, error) {
	f, err := os.CreateTemp(objDir, "kotlinc-args-*.txt")
	if err != nil {
		return "", err
	}
	path := f.Name()
	w := bufio.NewWriter(f)
	for _, arg := range args {
		// kotlinc @argfile usa formato propio; escapamos backslash/quotes.
		escaped := strings.ReplaceAll(arg, "\\", "\\\\")
		escaped = strings.ReplaceAll(escaped, "\"", "\\\"")
		if _, err := fmt.Fprintf(w, "\"%s\"\n", escaped); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// r8LibraryJars devuelve los jars que R8 debe tratar como librerías (--lib)
// además de android.jar. R8 valida las referencias del programa contra estas
// librerías y aborta con "Missing class" si no las encuentra (d8 no valida).
// Un proyecto Java con AAR de AndroidX que usan Kotlin necesita el stdlib del
// toolchain, aunque el propio proyecto no tenga fuentes Kotlin.
//
// programJars son los jars que ya entran como programa: si el stdlib o las
// anotaciones ya están ahí (proyecto con fuentes Kotlin), no se repiten como
// librería para evitar el aviso "defined by both the program and the library".
func (c Config) r8LibraryJars(programJars []string) []string {
	inProgram := make(map[string]bool, len(programJars))
	for _, j := range programJars {
		inProgram[j] = true
	}

	jars := []string{c.AndroidJar}
	if stdlib := findKotlinStdlib(); stdlib != "" && !inProgram[stdlib] {
		jars = append(jars, stdlib)
	}
	if annotations := findJetbrainsAnnotations(); annotations != "" && !inProgram[annotations] {
		jars = append(jars, annotations)
	}
	return jars
}

// findJetbrainsAnnotations localiza annotations.jar (org.jetbrains.annotations.*),
// que AndroidX y Kotlin referencian desde sus APIs públicas.
func findJetbrainsAnnotations() string {
	home, _ := os.UserHomeDir()
	paths := []string{
		os.Getenv("JB_ANNOTATIONS"),
		filepath.Join(home, ".rain", "toolchain", "kotlinc", "lib", "annotations-13.0.jar"),
		filepath.Join(home, "kotlin", "kotlinc", "lib", "annotations-13.0.jar"),
		"/usr/share/kotlin/lib/annotations-13.0.jar",
		os.Getenv("PREFIX") + "/lib/annotations-13.0.jar",
	}
	if kotlinc, err := exec.LookPath("kotlinc"); err == nil {
		if real, err := filepath.EvalSymlinks(kotlinc); err == nil {
			dir := filepath.Join(filepath.Dir(real), "..", "lib")
			if matches, _ := filepath.Glob(filepath.Join(dir, "annotations-*.jar")); len(matches) > 0 {
				paths = append(paths, matches...)
			}
		}
	}
	for _, p := range paths {
		if p != "" && fileExists(p) {
			return p
		}
	}
	return ""
}

// defaultJVMTarget es el nivel de bytecode por defecto. AGP moderno compila a
// Java 17 y AndroidX/Compose actuales ya se publican con ese nivel, así que
// bajar a 8 solo tiene sentido para código heredado.
const defaultJVMTarget = 17

// validJVMTargets son los niveles de bytecode que Rain sabe emitir.
var validJVMTargets = []int{8, 11, 17, 21}

// ValidateJVMTarget comprueba que el nivel de bytecode sea uno de los
// soportados. 0 significa "automático" y siempre es válido.
func ValidateJVMTarget(target int) error {
	if target == 0 {
		return nil
	}
	for _, valid := range validJVMTargets {
		if target == valid {
			return nil
		}
	}
	// Antes se repetía el literal "%d " y el mensaje mostraba marcadores en
	// vez de los valores reales. Se formatean los targets permitidos.
	valid := make([]string, len(validJVMTargets))
	for i, value := range validJVMTargets {
		valid[i] = strconv.Itoa(value)
	}
	return fmt.Errorf("java_target %d no válido: usa uno de %s",
		target, strings.Join(valid, " "))
}

// jvmTarget devuelve el target de bytecode: 17 por defecto (como AGP) y el
// valor de java_target si el proyecto lo fija.
func (c Config) jvmTarget() int {
	if c.JVMTarget > 0 {
		return c.JVMTarget
	}
	return defaultJVMTarget
}

// appliesComposePlugin indica si el proyecto realmente usa Compose y por tanto
// hay que aplicar el plugin del compilador y subir el target a JVM 11. Un
// proyecto Kotlin sin Compose (p. ej. khello) NO debe recibir el plugin: exige
// androidx.compose.runtime en el classpath y fallaría con
// "noRuntimeOnClasspathError".
func (c Config) appliesComposePlugin() bool {
	return c.composePlugin() != "" && c.usesCompose()
}

// usesCompose detecta si alguna fuente Kotlin importa algo de androidx.compose.
func (c Config) usesCompose() bool {
	found := false
	// Un único paseo: findKotlinSources enumera las fuentes y el callback
	// inspecciona su contenido. Antes se recorría el árbol y después se
	// releían todas las fuentes recogidas.
	c.findKotlinSources(func(path string) {
		if found {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		if strings.Contains(string(data), "androidx.compose") {
			found = true
		}
	})
	return found
}

// composePlugin localiza compose-compiler-plugin.jar (explícito, ~/.rain o la
// instalación de kotlinc).
func (c Config) composePlugin() string {
	if c.ComposePlugin != "" {
		if fileExists(c.ComposePlugin) {
			return c.ComposePlugin
		}
		return ""
	}
	home, _ := os.UserHomeDir()
	paths := []string{
		os.Getenv("COMPOSE_PLUGIN"),
		filepath.Join(home, ".rain", "toolchain", "kotlinc", "lib", "compose-compiler-plugin.jar"),
		filepath.Join(home, "kotlin", "kotlinc", "lib", "compose-compiler-plugin.jar"),
	}
	if kotlinc, err := exec.LookPath("kotlinc"); err == nil {
		if real, err := filepath.EvalSymlinks(kotlinc); err == nil {
			paths = append(paths, filepath.Join(filepath.Dir(real), "..", "lib", "compose-compiler-plugin.jar"))
		}
	}
	for _, p := range paths {
		if p != "" && fileExists(p) {
			return p
		}
	}
	return ""
}

// findKotlinSources lista las fuentes .kt del proyecto, en orden de Walk.
// El callback opcional permite examinar cada fuente durante el mismo paseo,
// sin recorrer el árbol dos veces cuando además hay que detectar Compose.
func (c Config) findKotlinSources(inspect ...func(string)) []string {
	sources, err := c.sourceFiles(".kt", c.kotlinDirs(), c.BuildDir)
	if err != nil || len(inspect) == 0 || inspect[0] == nil {
		return sources
	}
	for _, path := range sources {
		inspect[0](path)
	}
	return sources
}

func kotlinBackendThreadsArg(threads int) string {
	return fmt.Sprintf("-Xbackend-threads=%d", threads)
}

// kotlinJVMTarget traduce el target numérico al formato de kotlinc: Kotlin 2.x
// ya no acepta "8" (solo "1.8" y de "9" en adelante).
func kotlinJVMTarget(target int) string {
	if target <= 8 {
		return "1.8"
	}
	return strconv.Itoa(target)
}
