package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	original := Config{
		Project:      Project{Name: "Demo", Package: "com.demo.app", Version: "2.1"},
		Build:        Build{Debug: true},
		Mode:         "completo",
		Dependencies: []string{"androidx.core:core:1.12.0"},
		Modules:      []Module{{Name: "app", Path: "app"}},
	}
	if err := Write(path, original); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	if got.Project != original.Project {
		t.Errorf("Project = %+v, quiero %+v", got.Project, original.Project)
	}
	if got.Mode != original.Mode {
		t.Errorf("Mode = %q, quiero %q", got.Mode, original.Mode)
	}
	if len(got.Dependencies) != 1 || got.Dependencies[0] != original.Dependencies[0] {
		t.Errorf("Dependencies = %v, quiero %v", got.Dependencies, original.Dependencies)
	}
	if len(got.Modules) != 1 || got.Modules[0] != original.Modules[0] {
		t.Errorf("Modules = %v, quiero %v", got.Modules, original.Modules)
	}
	if got.Signing != nil {
		t.Errorf("Signing = %+v, quiero nil", got.Signing)
	}
}

func TestReadFlavor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")
	if err := os.WriteFile(path, []byte("[build]\nflavor = \"github\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Build.Flavor != "github" {
		t.Errorf("Flavor = %q, quiero github", got.Build.Flavor)
	}
}

func TestReadNativeLibsYAssets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")
	contenido := `[build]
native_libs_dir = 'build/jni'
exclude_assets = ['node']
no_native_libs = true

[[assets.copy]]
from = 'bridge'
to = 'app/assets/node'
include = ['**/*.ts', 'package.json']
exclude = ['**/*.d.ts']
replace = true

[native]
script = 'native/build.sh'
inputs = ['native', 'third_party']
outputs = ['app/src/main/jniLibs']
`
	if err := os.WriteFile(path, []byte(contenido), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Build.NativeLibsDir != "build/jni" || !got.Build.NoNativeLibs {
		t.Errorf("Build = %+v", got.Build)
	}
	if !reflect.DeepEqual(got.Build.ExcludeAssets, []string{"node"}) {
		t.Errorf("ExcludeAssets = %v", got.Build.ExcludeAssets)
	}
	if len(got.Assets.Copy) != 1 {
		t.Fatalf("Assets.Copy = %+v", got.Assets.Copy)
	}
	rule := got.Assets.Copy[0]
	if rule.From != "bridge" || rule.To != "app/assets/node" {
		t.Errorf("regla = %+v", rule)
	}
	if !reflect.DeepEqual(rule.Include, []string{"**/*.ts", "package.json"}) ||
		!reflect.DeepEqual(rule.Exclude, []string{"**/*.d.ts"}) || !rule.Replace {
		t.Errorf("filtros = %+v", rule)
	}
	if got.Native.Script != "native/build.sh" ||
		!reflect.DeepEqual(got.Native.Inputs, []string{"native", "third_party"}) ||
		!reflect.DeepEqual(got.Native.Outputs, []string{"app/src/main/jniLibs"}) {
		t.Errorf("Native = %+v", got.Native)
	}
}

func TestReadOpcionesDeLintYFormato(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")
	contenido := `[lint]
tools = ["pmd"]
pmd_ruleset = "config/pmd-ruleset.xml"
pmd_baseline = "config/pmd-baseline.txt"

[format]
java_style = "aosp"
java_line_length = 120
java_skip_imports = false
java_files = ["app/java/Mirrors.java", "test/java/WizardFlowTest.java"]
java_exclude = ["**/R.java"]
`
	if err := os.WriteFile(path, []byte(contenido), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Lint.PmdRuleset != "config/pmd-ruleset.xml" {
		t.Errorf("PmdRuleset = %q", got.Lint.PmdRuleset)
	}
	if got.Lint.PmdBaseline != "config/pmd-baseline.txt" {
		t.Errorf("PmdBaseline = %q", got.Lint.PmdBaseline)
	}
	if got.Format.JavaStyle != "aosp" || got.Format.JavaLineLength != 120 {
		t.Errorf("Format = %+v", got.Format)
	}
	if got.Format.JavaSkipImports == nil || *got.Format.JavaSkipImports {
		t.Errorf("JavaSkipImports = %v, quiero false explícito", got.Format.JavaSkipImports)
	}
	if len(got.Format.JavaFiles) != 2 {
		t.Errorf("JavaFiles = %v, quiero 2 rutas", got.Format.JavaFiles)
	}
	if len(got.Format.JavaExclude) != 1 || got.Format.JavaExclude[0] != "**/R.java" {
		t.Errorf("JavaExclude = %v", got.Format.JavaExclude)
	}
}

func TestReadMissingFile(t *testing.T) {
	if _, err := Read(filepath.Join(t.TempDir(), "noexiste.toml")); err == nil {
		t.Fatal("Read con archivo inexistente debería fallar")
	}
}

func TestReadInvalidTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rain.toml")
	if err := os.WriteFile(path, []byte("esto no es = toml valido ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Fatal("Read con TOML inválido debería fallar")
	}
}

func TestSigningRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	original := Config{
		Project: Project{Name: "Firma", Package: "com.firma", Version: "1"},
		Signing: &Signing{
			StoreFile:     "release.keystore",
			StorePassword: "secreto",
			KeyAlias:      "release",
			KeyPassword:   "otro",
		},
	}
	if err := Write(path, original); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Signing == nil {
		t.Fatal("Signing quedó nil tras el round-trip")
	}
	if *got.Signing != *original.Signing {
		t.Errorf("Signing = %+v, quiero %+v", *got.Signing, *original.Signing)
	}
}

func TestConfigBuildFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	original := Config{
		Project: Project{Name: "Demo", Package: "com.demo.app", Version: "2.1"},
		Build: Build{
			Debug:         true,
			MinSdk:        24,
			TargetSdk:     34,
			VersionCode:   2,
			VersionName:   "2.1",
			ApplicationID: "com.demo.app.id",
			JavaTarget:    17,
		},
	}
	if err := Write(path, original); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// El TOML no distingue la lista vacía de la ausente: al leer, las listas
	// vacías vienen como [] y no como nil. Se comparan como iguales.
	gotBuild, wantBuild := got.Build, original.Build
	for _, p := range []*[]string{
		&gotBuild.ExcludeAssets, &wantBuild.ExcludeAssets,
		&gotBuild.ProguardFiles, &wantBuild.ProguardFiles,
		&gotBuild.DebugDependencies, &wantBuild.DebugDependencies,
		&gotBuild.ReleaseDependencies, &wantBuild.ReleaseDependencies,
		&gotBuild.ExcludeSources, &wantBuild.ExcludeSources,
	} {
		if len(*p) == 0 {
			*p = nil
		}
	}
	if !reflect.DeepEqual(gotBuild, wantBuild) {
		t.Errorf("Build = %+v, quiero %+v", got.Build, original.Build)
	}
}

// TestConfigNuevasTablasRoundTrip comprueba que las opciones importadas de
// Gradle sobreviven a Write+Read. Sin esto, rain gradle escribía un rain.toml
// que el propio rain no sabía leer.
func TestConfigNuevasTablasRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	original := Config{
		Mode: "completo",
		Build: Build{
			ExcludeSources: []string{"test/**"},
		},
		Sources: Sources{
			Manifest:   "AndroidManifest.xml",
			JavaDirs:   []string{"srcs/java"},
			KotlinDirs: []string{"srcs/kotlin"},
			ResDirs:    []string{"res", "build/generated-resources"},
			AssetsDirs: []string{"assets"},
		},
		Resources: Resources{Copy: []AssetCopy{{
			From:    "layouts",
			To:      "build/generated-resources/xml",
			Include: []string{"*.xml"},
			Exclude: []string{"ignore.xml"},
		}}},
		Variants: Variants{
			Debug: Variant{
				ApplicationIDSuffix: ".debug",
				ResValues:           []ResValue{{Type: "string", Name: "app_name", Value: "Debug"}},
			},
			Release: Variant{
				ResValues: []ResValue{{Type: "string", Name: "app_name", Value: "Final"}},
			},
		},
	}
	if err := Write(path, original); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reflect.DeepEqual(got.Sources, original.Sources) {
		t.Errorf("Sources = %+v, quiero %+v", got.Sources, original.Sources)
	}
	if !reflect.DeepEqual(got.Resources, original.Resources) {
		t.Errorf("Resources = %+v, quiero %+v", got.Resources, original.Resources)
	}
	if !reflect.DeepEqual(got.Variants, original.Variants) {
		t.Errorf("Variants = %+v, quiero %+v", got.Variants, original.Variants)
	}
	if len(got.Build.ExcludeSources) != 1 || got.Build.ExcludeSources[0] != "test/**" {
		t.Errorf("ExcludeSources = %v", got.Build.ExcludeSources)
	}
}

// bloqueTOMLDelReadme extrae el primer bloque ```toml y normaliza CRLF, como
// puede traer el checkout en Windows.
func bloqueTOMLDelReadme(data []byte) (string, bool) {
	readme := strings.ReplaceAll(string(data), "\r\n", "\n")
	inicio := strings.Index(readme, "```toml\n")
	if inicio < 0 {
		return "", false
	}
	resto := readme[inicio+len("```toml\n"):]
	fin := strings.Index(resto, "```")
	if fin < 0 {
		return "", false
	}
	return resto[:fin], true
}

// TestEjemploReadmeEsValido evita que la referencia de rain.toml se desync de
// el parser: si una clave cambia de nombre o de tabla, el ejemplo deja de
// compilar y el test falla antes de que el usuario copie un TOML roto.
func TestEjemploReadmeEsValido(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	block, ok := bloqueTOMLDelReadme(data)
	if !ok {
		t.Fatal("no hay bloque toml en README.md")
	}
	path := filepath.Join(t.TempDir(), "rain.toml")
	if err := os.WriteFile(path, []byte(block), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err != nil {
		t.Errorf("el ejemplo de README.md no es válido: %v", err)
	}
}

// TestBloqueTOMLDelReadmeConCRLF cubre el fallo del job de Windows, donde
// README.md llega con \r\n y la búsqueda literal de \n no encontraba el bloque.
func TestBloqueTOMLDelReadmeConCRLF(t *testing.T) {
	data := []byte("texto\r\n```toml\r\nmode = \"completo\"\r\n```\r\n")
	block, ok := bloqueTOMLDelReadme(data)
	if !ok {
		t.Fatal("no se encontró el bloque toml con CRLF")
	}
	if block != "mode = \"completo\"\n" {
		t.Errorf("bloque = %q", block)
	}
}

// TestReadRejectsMisplacedRootKeys comprueba que una clave raíz colocada DESPUÉS
// de una cabecera de tabla falla en lugar de ignorarse en silencio. En TOML todo
// lo que sigue a [build] pertenece a [build]; "dependencies" se perdía y el build
// continuaba sin dependencias.
func TestReadRejectsMisplacedRootKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	content := `[project]
name = "Demo"
package = "com.demo.app"
version = "1.0"

[build]
debug = true

mode = "completo"

dependencies = [
    "androidx.activity:activity-compose:1.8.2",
]
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("escribiendo rain.toml: %v", err)
	}

	if _, err := Read(path); err == nil {
		t.Fatal("Read aceptó claves raíz situadas dentro de [build]; quiero error")
	}
}

// TestReadAcceptsRootKeysBeforeTables es el caso correcto: las claves raíz van
// antes de cualquier cabecera de tabla.
func TestReadAcceptsRootKeysBeforeTables(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rain.toml")

	content := `mode = "completo"

dependencies = [
    "androidx.activity:activity-compose:1.8.2",
]

[project]
name = "Demo"
package = "com.demo.app"
version = "1.0"

[build]
debug = true
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("escribiendo rain.toml: %v", err)
	}

	cfg, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if cfg.Mode != "completo" {
		t.Errorf("Mode = %q, quiero %q", cfg.Mode, "completo")
	}
	if len(cfg.Dependencies) != 1 {
		t.Fatalf("Dependencies = %v, quiero 1 dependencia", cfg.Dependencies)
	}
	if cfg.Project.Name != "Demo" {
		t.Errorf("Project.Name = %q, quiero %q", cfg.Project.Name, "Demo")
	}
}
