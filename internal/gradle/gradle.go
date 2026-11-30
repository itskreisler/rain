// Package gradle lee la configuración de un proyecto Gradle (Kotlin DSL) para
// convertirla en un rain.toml.
//
// El objetivo no es reimplementar Gradle, sino leer lo justo que hace falta
// para compilar el proyecto con rain: el namespace, los niveles de API, las
// versiones y las dependencias (incluidos los BOM y los annotation processors
// de kapt).
package gradle

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// reFlavorCreate extrae los nombres de create("...") dentro de productFlavors.
var reFlavorCreate = regexp.MustCompile(`create\(\s*"([^"]+)"`)

// Project es el resultado de analizar un proyecto Gradle.
type Project struct {
	// RootDir es el directorio donde está settings.gradle.kts.
	RootDir string
	// Name es el nombre del proyecto (rootProject.name).
	Name string
	// Modules son los módulos declarados con include(...) en settings.
	Modules []Module
	// App es el módulo de aplicación (el que aplica el plugin
	// com.android.application), si lo hay.
	App *Module
	// Warnings recoge lo que no se ha podido traducir al rain.toml.
	Warnings []string
}

// Module es un módulo de Gradle (un subproyecto).
type Module struct {
	// Name es el nombre del módulo con su prefijo de Gradle (":app").
	Name string
	// Path es la ruta del módulo relativa a la raíz del proyecto ("app").
	Path string
	// Plugins son los ids de los plugins que aplica ("com.android.application").
	Plugins []string
	// Namespace es el namespace de Android (el paquete del código).
	Namespace string
	// ApplicationID es el id de la app en el dispositivo.
	ApplicationID string
	// CompileSdk, MinSdk y TargetSdk son los niveles de API.
	CompileSdk int
	MinSdk     int
	TargetSdk  int
	// VersionCode y VersionName son la versión de la app.
	VersionCode int
	VersionName string
	// JavaTarget es el nivel de bytecode del código Java/Kotlin.
	JavaTarget int
	// Dependencies son las dependencias de compilación y runtime.
	Dependencies []Dependency
	// DebugDependencies son las que solo van en la variante debug
	// (debugImplementation). En un release no están en el classpath.
	DebugDependencies []Dependency
	// ReleaseDependencies son las que solo van en la variante release
	// (releaseImplementation).
	ReleaseDependencies []Dependency
	// Kapt son los annotation processors (kapt).
	Kapt []Dependency
	// LocalProjects son las dependencias que apuntan a otro módulo del
	// proyecto ("project(":baselineprofile")").
	LocalProjects []string
	// ProguardFiles son las reglas de R8/ProGuard del módulo, con la ruta
	// relativa a la raíz del proyecto ("app/proguard-rules.pro").
	ProguardFiles []string
	// HasFlavors indica si el módulo declara productFlavors.
	HasFlavors bool
	// Flavors son los nombres declarados en productFlavors, en orden. El
	// importador elige el primero como variante por defecto.
	Flavors []string
	// Sources son los directorios declarados en android.sourceSets.main.
	Sources SourceSets
	// ResValues son los resValue(...) de defaultConfig, que se aplican a
	// todas las variantes.
	ResValues []ResValue
	// BuildTypes recoge lo relevante de cada buildTypes { ... }.
	BuildTypes []BuildType
	// CopyTasks son las tareas Copy conectadas a preBuild que copian dentro
	// de un directorio de recursos declarado en sourceSets.
	CopyTasks []CopyTask
	// Warnings recoge lo que no se ha podido traducir de este módulo.
	Warnings []string
}

// SourceSets es el equivalente a android.sourceSets.main.
// Las rutas son relativas al directorio del módulo.
type SourceSets struct {
	Manifest   string
	JavaDirs   []string
	KotlinDirs []string
	ResDirs    []string
	AssetsDirs []string
}

// ResValue es un resValue("tipo", "nombre", "valor") de Gradle.
type ResValue struct {
	Type  string
	Name  string
	Value string
}

// BuildType es la configuración de un buildType que rain puede importar.
type BuildType struct {
	Name                string
	ApplicationIDSuffix string
	ResValues           []ResValue
}

// CopyTask es una tarea Copy de Gradle que copia ficheros en un directorio de
// recursos. Las rutas son relativas al directorio del módulo.
type CopyTask struct {
	Name    string
	From    string
	To      string
	Include []string
	Exclude []string
}

// Dependency es una dependencia declarada en el bloque dependencies.
type Dependency struct {
	// Scope es la configuración de Gradle (implementation, api, kapt...).
	Scope string
	// Coordinate es "grupo:artifacto" o "grupo:artifacto:version". La
	// versión puede faltar si la fija un BOM.
	Coordinate string
	// Platform indica que es un BOM (platform(...)).
	Platform bool
	// Local indica que apunta a otro módulo del proyecto.
	Local bool
}

// reInclude busca include(":app", ":lib") en settings.gradle.kts.
var reInclude = regexp.MustCompile(`include\s*\(([^)]*)\)`)

// rePluginID busca id("com.android.application") en Kotlin DSL y
// id "com.android.application" en Groovy DSL.
var (
	rePluginID       = regexp.MustCompile(`id\s*\(\s*"([^"]+)"\s*\)`)
	rePluginIDGroovy = regexp.MustCompile(`(?m)^\s*id\s+"([^"]+)"`)
)

// rePluginAlias busca alias(libs.plugins.android.application) en el bloque
// plugins: los proyectos que usan gradle/libs.versions.toml no escriben el id.
var rePluginAlias = regexp.MustCompile(`alias\s*\(\s*(libs\.plugins\.[A-Za-z0-9_.]+)\s*\)`)

// Detect analiza el proyecto Gradle que hay en dir.
func Detect(dir string) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	settingsPath := findSettingsFile(abs)
	if settingsPath == "" {
		return nil, fmt.Errorf("no se encontró settings.gradle.kts ni settings.gradle en %s", abs)
	}

	settings, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, err
	}
	root := filepath.Dir(settingsPath)
	settingsSrc := string(settings)
	catalog := loadVersionCatalog(root)
	conventions := loadConventionPlugins(root, settingsSrc)
	defaults := loadGradleDefaults(root, catalog)

	projectName := stringValue(settingsSrc, "rootProject.name")
	if projectName == "" {
		projectName = filepath.Base(root)
	}
	proj := &Project{
		RootDir: root,
		Name:    projectName,
	}

	// Los módulos declarados con include(...). include(":") declara el módulo
	// raíz, cuya ruta es "." y no el nombre del directorio.
	seen := map[string]bool{}
	addModule := func(name, path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		proj.Modules = append(proj.Modules, Module{Name: name, Path: path})
	}
	for _, m := range reInclude.FindAllStringSubmatch(settingsSrc, -1) {
		for _, name := range splitStrings(m[1]) {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			addModule(name, modulePath(name))
		}
	}
	// settings.gradle (Groovy) también permite `include ":app", ":lib"` sin
	// paréntesis, como en Shizuku-Next.
	for _, line := range strings.Split(settingsSrc, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "include ") {
			continue
		}
		names := strings.TrimSpace(strings.TrimPrefix(line, "include"))
		if strings.HasPrefix(names, "(") {
			continue
		}
		for _, name := range splitStrings(names) {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			addModule(name, modulePath(name))
		}
	}

	// Sin include(...), el proyecto puede ser de un solo módulo con el
	// build.gradle.kts en la raíz o seguir la convención de app/. Se prueban
	// los dos: gana el que aplique com.android.application, y la raíz tiene
	// prioridad si ambos lo aplican.
	guessed := len(proj.Modules) == 0
	if guessed {
		addModule(":", ".")
		addModule(":app", "app")
	}

	bestAppScore := -1
	for i := range proj.Modules {
		mod, err := ParseModule(filepath.Join(root, proj.Modules[i].Path), proj.Modules[i].Path, catalog, conventions, defaults)
		if err != nil {
			if !guessed {
				proj.Warnings = append(proj.Warnings,
					fmt.Sprintf("no se pudo leer el módulo %s: %v", proj.Modules[i].Name, err))
			}
			continue
		}
		// ParseModule no conoce el nombre Gradle ni la ruta elegida en
		// settings: los conserva tal como se declararon allí.
		mod.Name = proj.Modules[i].Name
		mod.Path = proj.Modules[i].Path
		for _, w := range mod.Warnings {
			proj.Warnings = append(proj.Warnings, fmt.Sprintf("%s: %s", mod.Name, w))
		}
		proj.Modules[i] = *mod
		if mod.hasPlugin("com.android.application") {
			// Algunos proyectos tienen varios módulos con el plugin de
			// aplicación (Shizuku, por ejemplo, incluye shell y manager).
			// El que declara applicationId literal es la app principal.
			score := 0
			if mod.ApplicationID != "" {
				score += 2
			}
			if mod.Namespace != "" {
				score++
			}
			if score > bestAppScore {
				bestAppScore = score
				app := proj.Modules[i]
				proj.App = &app
			}
		}
	}

	if proj.App != nil && proj.App.HasFlavors {
		proj.Warnings = append(proj.Warnings,
			"el proyecto usa productFlavors: rain compila solo la variante indicada en [build] flavor del rain.toml")
	}

	if proj.App == nil {
		return proj, fmt.Errorf("no se encontró ningún módulo de aplicación (plugin com.android.application)")
	}
	return proj, nil
}

// findSettingsFile busca el fichero de settings del proyecto.
func findSettingsFile(dir string) string {
	for _, name := range []string{"settings.gradle.kts", "settings.gradle"} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// moduleBlocks reúne los bloques que ParseModule necesita leer de un archivo
// de build. Los que empiezan por "kotlin" se guardan por separado: el global
// y el que está dentro de "android" (donde suele estar jvmTarget).
type moduleBlocks struct {
	plugins         string
	android         string
	dependencies    string
	kotlin          string
	defaultConfig   string
	compileOptions  string
	kotlinInAndroid string

	hasPlugins         bool
	hasAndroid         bool
	hasDependencies    bool
	hasKotlin          bool
	hasDefaultConfig   bool
	hasCompileOptions  bool
	hasKotlinInAndroid bool

	androidOpen  int
	androidClose int
}

// buildBlocks hace stripComments una sola vez, calcula los pares de llaves
// una sola vez y recorre el código una sola vez para sacar todos los bloques.
// Así ParseModule no repite el escaneo de findBlock para cada bloque.
func buildBlocks(src string) moduleBlocks {
	clean := stripComments(src)
	ends := braceEnds(clean)
	var b moduleBlocks

	for i := 0; i < len(clean); i++ {
		switch clean[i] {
		case 'p':
			if !b.hasPlugins {
				if body, _, _, ok := tryBlock(clean, ends, "plugins", i, len(clean)); ok {
					b.plugins, b.hasPlugins = body, true
				}
			}
		case 'a':
			if !b.hasAndroid {
				if body, open, end, ok := tryBlock(clean, ends, "android", i, len(clean)); ok {
					b.android, b.hasAndroid = body, true
					b.androidOpen, b.androidClose = open, end
				}
			}
		case 'd':
			if !b.hasDependencies {
				if body, _, _, ok := tryBlock(clean, ends, "dependencies", i, len(clean)); ok {
					b.dependencies, b.hasDependencies = body, true
				}
			}
			// Los bloques internos se buscan solo dentro del cuerpo de
			// android, con el mismo criterio que findBlock(android, ...).
			if b.hasAndroid && !b.hasDefaultConfig && i > b.androidOpen {
				if body, _, _, ok := tryBlock(clean, ends, "defaultConfig", i, b.androidClose); ok {
					b.defaultConfig, b.hasDefaultConfig = body, true
				}
			}
		case 'c':
			if b.hasAndroid && !b.hasCompileOptions && i > b.androidOpen {
				if body, _, _, ok := tryBlock(clean, ends, "compileOptions", i, b.androidClose); ok {
					b.compileOptions, b.hasCompileOptions = body, true
				}
			}
		case 'k':
			if !b.hasKotlin {
				if body, _, _, ok := tryBlock(clean, ends, "kotlin", i, len(clean)); ok {
					b.kotlin, b.hasKotlin = body, true
				}
			}
			if b.hasAndroid && !b.hasKotlinInAndroid && i > b.androidOpen {
				if body, _, _, ok := tryBlock(clean, ends, "kotlin", i, b.androidClose); ok {
					b.kotlinInAndroid, b.hasKotlinInAndroid = body, true
				}
			}
		}
	}
	return b
}

// ParseModule lee el build.gradle.kts o build.gradle de un módulo.
// moduleDirPath es la ruta del módulo relativa a la raíz del proyecto ("." para
// el módulo raíz), que es la que deben usar las rutas guardadas en el rain.toml.
// El catálogo resuelve alias, las convenciones indican qué plugins aplica un
// plugin propio y defaults aporta los valores del build raíz.
func ParseModule(dir, moduleDirPath string, catalog *versionCatalog, conventions conventionPlugins, defaults *gradleDefaults) (*Module, error) {
	var buildFile string
	for _, name := range []string{"build.gradle.kts", "build.gradle"} {
		candidate := filepath.Join(dir, name)
		if _, err := os.Stat(candidate); err == nil {
			buildFile = candidate
			break
		}
	}
	if buildFile == "" {
		return nil, fmt.Errorf("no se encontró build.gradle.kts en %s", dir)
	}

	data, err := os.ReadFile(buildFile)
	if err != nil {
		return nil, err
	}
	src := string(data)
	blocks := buildBlocks(src)
	resolver := newValueResolver(dir, src, catalog)
	resolver.setDefaults(defaults)
	usesConvention := false

	mod := &Module{
		Name: ":" + filepath.Base(dir),
		Path: moduleDirPath,
	}

	if blocks.hasPlugins {
		seenPlugins := map[string]bool{}
		addPlugin := func(id string) {
			if id == "" || seenPlugins[id] {
				return
			}
			seenPlugins[id] = true
			mod.Plugins = append(mod.Plugins, id)
		}
		addPluginWithConventions := func(id string) {
			addPlugin(id)
			if underlying, ok := conventions.Applies[id]; ok {
				usesConvention = true
				for _, plugin := range underlying {
					addPlugin(plugin)
				}
			}
		}
		for _, m := range rePluginID.FindAllStringSubmatch(blocks.plugins, -1) {
			addPluginWithConventions(m[1])
		}
		for _, m := range rePluginIDGroovy.FindAllStringSubmatch(blocks.plugins, -1) {
			addPluginWithConventions(m[1])
		}
		if catalog != nil {
			for _, m := range rePluginAlias.FindAllStringSubmatch(blocks.plugins, -1) {
				if id, ok := catalog.plugin(m[1]); ok {
					addPluginWithConventions(id)
				}
			}
		}
	}

	android := blocks.android
	if android != "" {
		mod.Namespace = stringValue(android, "namespace")
		mod.CompileSdk = compileSdkValue(android)
		if target, ok := findBlock(android, "targetSdk"); ok {
			// AGP 8 permite targetSdk { version = release(36) }.
			if m := cachedRegex(`version\s*=\s*(?:release\s*\(\s*)?(\d+)`).FindStringSubmatch(target); m != nil {
				mod.TargetSdk = atoiSafe(m[1])
			}
		}
		if flavors, ok := findBlock(android, "productFlavors"); ok {
			mod.HasFlavors = true
			for _, m := range reFlavorCreate.FindAllStringSubmatch(flavors, -1) {
				mod.Flavors = append(mod.Flavors, m[1])
			}
		}
		if blocks.hasDefaultConfig {
			mod.ApplicationID = stringValue(blocks.defaultConfig, "applicationId")
			mod.MinSdk = intValue(blocks.defaultConfig, "minSdk")
			// defaultConfig puede traer el targetSdk clásico; el bloque
			// android.targetSdk de AGP 8 detectado arriba tiene prioridad.
			if target := intValue(blocks.defaultConfig, "targetSdk"); target > 0 {
				mod.TargetSdk = target
			}
			// Buddy y otros proyectos leen la versión de un fichero con
			// Regex(...).find(...).groupValues[n] en lugar de literal.
			mod.VersionCode = resolvedIntValue(blocks.defaultConfig, "versionCode", resolver)
			mod.VersionName = resolvedStringValue(blocks.defaultConfig, "versionName", resolver)
		}
		if blocks.hasCompileOptions {
			mod.JavaTarget = javaVersion(blocks.compileOptions)
		}
		if blocks.hasKotlinInAndroid {
			if target := javaVersion(blocks.kotlinInAndroid); target > 0 {
				mod.JavaTarget = target
			}
		}
	}

	// Los included build de convenciones y el build raíz pueden fijar los
	// niveles de API para todos los módulos; se usan solo cuando el módulo no
	// los define, para no sobrescribir una configuración explícita.
	if usesConvention && conventions.Sources != "" {
		conventionDefaults := sdkDefaultsFromSource(conventions.Sources, catalog)
		mod.CompileSdk = firstNonZero(mod.CompileSdk, conventionDefaults.CompileSdk)
		mod.MinSdk = firstNonZero(mod.MinSdk, conventionDefaults.MinSdk)
		mod.TargetSdk = firstNonZero(mod.TargetSdk, conventionDefaults.TargetSdk)
	}
	if defaults != nil {
		mod.CompileSdk = firstNonZero(mod.CompileSdk, defaults.CompileSdk)
		mod.MinSdk = firstNonZero(mod.MinSdk, defaults.MinSdk)
		mod.TargetSdk = firstNonZero(mod.TargetSdk, defaults.TargetSdk)
		mod.JavaTarget = firstNonZero(mod.JavaTarget, defaults.JavaTarget)
	}

	// Recursos y fuentes declarados a mano. Rain no ejecuta Gradle, así que
	// tienen que viajar al rain.toml para que el build use los mismos
	// directorios que usaba Gradle.
	if android != "" {
		var warnings []string
		mod.Sources, warnings = parseSourceSets(android)
		mod.Warnings = append(mod.Warnings, warnings...)
		mod.ResValues = parseResValues(blocks.defaultConfig)
		mod.BuildTypes = parseBuildTypes(android)
		mod.CopyTasks = parseCopyTasks(src)
	}

	// El bloque dependencies.
	if blocks.hasDependencies {
		sets := parseDependencies(blocks.dependencies, catalog)
		mod.Dependencies = sets.Common
		mod.DebugDependencies = sets.Debug
		mod.ReleaseDependencies = sets.Release
		mod.Kapt = sets.Kapt
		mod.LocalProjects = sets.Local
	}

	// El target de Java también puede estar fuera del bloque android
	// (kotlin { compilerOptions { ... } }).
	if mod.JavaTarget == 0 && blocks.hasKotlin {
		mod.JavaTarget = javaVersion(blocks.kotlin)
	}

	// Las reglas de R8 del módulo. Solo se importan las que están dentro del
	// proyecto: las que salen de getDefaultProguardFile() viven en el SDK de
	// Android y rain las sustituye por sus propias reglas base.
	for _, p := range parseProguardFiles(src) {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			continue
		}
		mod.ProguardFiles = append(mod.ProguardFiles, filepath.Join(mod.Path, p))
	}

	return mod, nil
}

// hasPlugin indica si el módulo aplica el plugin dado.
func (m *Module) hasPlugin(id string) bool {
	for _, p := range m.Plugins {
		if p == id {
			return true
		}
	}
	return false
}

// modulePath convierte el nombre Gradle de un módulo en una ruta relativa a la
// raíz. El módulo raíz se escribe ":" en Gradle y se traduce a ".".
func modulePath(name string) string {
	p := strings.Trim(name, ":")
	if p == "" {
		return "."
	}
	return filepath.FromSlash(strings.ReplaceAll(p, ":", "/"))
}

// splitStrings divide una lista de cadenas entre comas.
func splitStrings(src string) []string {
	var out []string
	for _, part := range strings.Split(src, ",") {
		part = strings.TrimSpace(part)
		part = strings.Trim(part, `"`)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
