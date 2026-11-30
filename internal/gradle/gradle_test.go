package gradle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeProject crea un proyecto Gradle mínimo en un directorio temporal.
func writeProject(t *testing.T, settings string, buildFile string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.gradle.kts"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "build.gradle.kts"), []byte(buildFile), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDetectReadsAppModule(t *testing.T) {
	dir := writeProject(t,
		`rootProject.name = "Smart Island"
include(":app")
include(":baselineprofile")`,
		`plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.kapt")
}

android {
    namespace = "com.agupta07505.smartisland"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.agupta07505.smartisland"
        minSdk = 26
        targetSdk = 36
        versionCode = 9
        versionName = "7.6.0"
    }

    buildFeatures {
        compose = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
    }

    kotlin {
        compilerOptions {
            jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
        }
    }
}

dependencies {
    val composeBom = platform("androidx.compose:compose-bom:2026.02.01")

    implementation(composeBom)
    implementation("androidx.compose.ui:ui")
    implementation("androidx.core:core-ktx:1.18.0")
    "baselineProfile"(project(":baselineprofile"))
    implementation("com.google.dagger:hilt-android:2.60.1")
    kapt("com.google.dagger:hilt-compiler:2.60.1")

    debugImplementation("androidx.compose.ui:ui-tooling")

    testImplementation("junit:junit:4.13.2")
    androidTestImplementation("androidx.test.ext:junit:1.2.1")
}`)

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect() error: %v", err)
	}
	if proj.Name != "Smart Island" {
		t.Errorf("Name = %q, se esperaba %q", proj.Name, "Smart Island")
	}
	if len(proj.Modules) != 2 {
		t.Fatalf("Modules = %d, se esperaban 2", len(proj.Modules))
	}
	app := proj.App
	if app == nil {
		t.Fatal("App = nil")
	}
	if app.Namespace != "com.agupta07505.smartisland" {
		t.Errorf("Namespace = %q", app.Namespace)
	}
	if app.ApplicationID != "com.agupta07505.smartisland" {
		t.Errorf("ApplicationID = %q", app.ApplicationID)
	}
	if app.CompileSdk != 36 {
		t.Errorf("CompileSdk = %d, se esperaba 36", app.CompileSdk)
	}
	if app.MinSdk != 26 || app.TargetSdk != 36 {
		t.Errorf("MinSdk/TargetSdk = %d/%d, se esperaban 26/36", app.MinSdk, app.TargetSdk)
	}
	if app.VersionCode != 9 || app.VersionName != "7.6.0" {
		t.Errorf("Version = %d/%q, se esperaban 9/7.6.0", app.VersionCode, app.VersionName)
	}
	if app.JavaTarget != 17 {
		t.Errorf("JavaTarget = %d, se esperaba 17", app.JavaTarget)
	}

	// Dependencias: se ignoran las de test.
	if len(app.Dependencies) != 4 {
		t.Errorf("Dependencies = %d, se esperaban 4: %+v", len(app.Dependencies), app.Dependencies)
	}
	for _, d := range app.Dependencies {
		if d.Scope == "testImplementation" || d.Scope == "androidTestImplementation" {
			t.Errorf("no debería estar la dependencia de test %q", d.Coordinate)
		}
	}

	// Las de debug van aparte: en un release no están en el classpath.
	if len(app.DebugDependencies) != 1 ||
		app.DebugDependencies[0].Coordinate != "androidx.compose.ui:ui-tooling" {
		t.Errorf("DebugDependencies = %+v", app.DebugDependencies)
	}

	// El BOM es una platform, no una dependencia normal.
	var sawPlatform bool
	for _, d := range app.Dependencies {
		if d.Platform {
			sawPlatform = true
			if d.Coordinate != "androidx.compose:compose-bom:2026.02.01" {
				t.Errorf("BOM = %q", d.Coordinate)
			}
		}
	}
	if !sawPlatform {
		t.Error("no se detectó el BOM de Compose")
	}

	// Los annotation processors van aparte.
	if len(app.Kapt) != 1 {
		t.Fatalf("Kapt = %d, se esperaba 1", len(app.Kapt))
	}
	if app.Kapt[0].Coordinate != "com.google.dagger:hilt-compiler:2.60.1" {
		t.Errorf("processor = %q", app.Kapt[0].Coordinate)
	}

	// La dependencia de proyecto se registra como tal.
	if len(app.LocalProjects) != 1 || app.LocalProjects[0] != ":baselineprofile" {
		t.Errorf("LocalProjects = %v", app.LocalProjects)
	}
}

func TestParseDependenciesIgnoresTestScopes(t *testing.T) {
	sets := parseDependencies(`
    implementation("a:b:1.0")
    testImplementation("junit:junit:4.13.2")
    androidTestImplementation("androidx.test.ext:junit:1.2.1")
    kapt("com.google.dagger:hilt-compiler:2.60.1")
    "baselineProfile"(project(":baselineprofile"))
`, nil)

	if len(sets.Common) != 1 || sets.Common[0].Coordinate != "a:b:1.0" {
		t.Errorf("Common = %+v", sets.Common)
	}
	if len(sets.Kapt) != 1 {
		t.Errorf("Kapt = %+v", sets.Kapt)
	}
	if len(sets.Local) != 1 || sets.Local[0] != ":baselineprofile" {
		t.Errorf("Local = %v", sets.Local)
	}
}

// TestParseDependenciesSeparatesVariants comprueba que las dependencias de
// debug y de release no se mezclan con las comunes: en Gradle,
// debugImplementation solo está en la variante debug.
func TestParseDependenciesSeparatesVariants(t *testing.T) {
	sets := parseDependencies(`
    implementation("a:b:1.0")
    debugImplementation("androidx.compose.ui:ui-tooling")
    releaseImplementation("com.example:only-in-release:1.0")
`, nil)

	if len(sets.Common) != 1 || sets.Common[0].Coordinate != "a:b:1.0" {
		t.Errorf("Common = %+v", sets.Common)
	}
	if len(sets.Debug) != 1 || sets.Debug[0].Coordinate != "androidx.compose.ui:ui-tooling" {
		t.Errorf("Debug = %+v", sets.Debug)
	}
	if len(sets.Release) != 1 || sets.Release[0].Coordinate != "com.example:only-in-release:1.0" {
		t.Errorf("Release = %+v", sets.Release)
	}
}

// TestParseProguardFilesIgnoresSDKDefaults comprueba que solo se importan las
// reglas que están en el proyecto: las que trae getDefaultProguardFile viven
// en el SDK y rain usa las suyas.
func TestParseProguardFilesIgnoresSDKDefaults(t *testing.T) {
	files := parseProguardFiles(`
        proguardFiles(
            getDefaultProguardFile("proguard-android-optimize.txt"),
            "proguard-rules.pro"
        )
`)
	if len(files) != 1 || files[0] != "proguard-rules.pro" {
		t.Errorf("files = %v", files)
	}
}

func TestStripCommentsKeepsStrings(t *testing.T) {
	src := `// comentario
val x = "no // soy un comentario" /* otro */ val y = 1`
	out := stripComments(src)
	if got := stringValue(out, "x"); got != "no // soy un comentario" {
		t.Errorf("stringValue(x) = %q", got)
	}
	if got := intValue(out, "y"); got != 1 {
		t.Errorf("intValue(y) = %d", got)
	}
}

func TestFindBlockIgnoresBracesInStrings(t *testing.T) {
	src := `dependencies {
    implementation("a:b:1.0")
}`
	body, ok := findBlock(src, "dependencies")
	if !ok {
		t.Fatal("no se encontró el bloque dependencies")
	}
	if got := stringValue(body, "implementation"); got != "a:b:1.0" {
		t.Errorf("implementation = %q", got)
	}
}

// TestMatchBraceAuxiliar comprueba que el auxiliar clásico sigue disponible
// para búsquedas puntuales, aunque findBlocks use la tabla de braceEnds.
func TestMatchBraceAuxiliar(t *testing.T) {
	if got := matchBrace("{}", 0); got != 1 {
		t.Errorf("matchBrace({}) = %d, se esperaba 1", got)
	}
	if got := matchBrace("{", 0); got != -1 {
		t.Errorf("matchBrace({) = %d, se esperaba -1", got)
	}
}

func TestJavaVersionHistorica(t *testing.T) {
	casos := []struct {
		expr   string
		quiere int
	}{
		{"JavaVersion.VERSION_1_8", 8},
		{"JvmTarget.JVM_1_8", 8},
		{"JavaVersion.VERSION_17", 17},
		{"JvmTarget.JVM_21", 21},
	}
	for _, caso := range casos {
		if got := javaVersion(caso.expr); got != caso.quiere {
			t.Errorf("javaVersion(%q) = %d, se esperaba %d", caso.expr, got, caso.quiere)
		}
	}
}

const buildGradleTeclado = `plugins {
  id("com.android.application")
}

dependencies {
  implementation("androidx.core:core:1.16.0")
}

android {
  namespace = "org.example.teclado"
  compileSdkVersion = "android-36"

  defaultConfig {
    applicationId = "org.example.teclado"
    minSdk = 21
    versionCode = 58
    versionName = "2.2.1"
  }

  targetSdk { version = release(36) }

  sourceSets {
    named("main") {
      manifest.srcFile("AndroidManifest.xml")
      java.srcDirs("srcs/java", "vendor/cdict/java")
      res.srcDirs("res", "build/generated-resources")
      assets.srcDirs("assets")
    }
    named("test") {
      java.srcDirs("test")
    }
  }

  buildTypes {
    named("release") {
      proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
      resValue("string", "app_name", "@string/app_name_release")
    }
    named("debug") {
      applicationIdSuffix = ".debug"
      resValue("string", "app_name", "@string/app_name_debug")
      resValue("bool", "debug_logs", "true")
    }
  }
}

val copyRawQwerty by tasks.registering(Copy::class) {
  from("layouts/latn_qwerty_us.xml")
  into("build/generated-resources/raw")
}

val copyLayouts by tasks.registering(Copy::class) {
  from("layouts")
  include("*.xml")
  into("build/generated-resources/xml")
}
`

// containsAll comprueba conjuntos: el orden de los sourceSets no es parte del
// contrato y los tests no deben depender de él.
func containsAll(t *testing.T, got, want []string) {
	t.Helper()
	for _, item := range want {
		found := false
		for _, value := range got {
			if value == item {
				found = true
				break
			}
		}
		if !found {
			t.Errorf(" falta %q en %v", item, got)
		}
	}
}

func TestDetectModuloRaizSinInclude(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Teclado"`, buildGradleTeclado)
	// El fixture usa la raíz como módulo: writeProject crea app/ por defecto,
	// así que se traslada el build a la raíz y se retira app/ para que la
	// detección tenga que elegir el módulo raíz.
	rootBuild := filepath.Join(dir, "build.gradle.kts")
	if err := os.WriteFile(rootBuild, []byte(buildGradleTeclado), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "app")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "proguard-rules.pro"), []byte("-keep class * { *; }"), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil {
		t.Fatal("App == nil, se esperaba el módulo raíz")
	}
	if proj.App.Path != "." {
		t.Errorf("Path = %q, quiero \".\"", proj.App.Path)
	}
	if proj.App.CompileSdk != 36 || proj.App.TargetSdk != 36 {
		t.Errorf("SDK = %d/%d, quiero 36/36", proj.App.CompileSdk, proj.App.TargetSdk)
	}
	if len(proj.App.ProguardFiles) != 1 || proj.App.ProguardFiles[0] != "proguard-rules.pro" {
		t.Errorf("ProguardFiles = %v, quiero [proguard-rules.pro]", proj.App.ProguardFiles)
	}
	containsAll(t, proj.App.Sources.JavaDirs, []string{"srcs/java", "vendor/cdict/java"})
	containsAll(t, proj.App.Sources.ResDirs, []string{"res", "build/generated-resources"})
	if proj.App.Sources.Manifest != "AndroidManifest.xml" {
		t.Errorf("Manifest = %q", proj.App.Sources.Manifest)
	}

	var debug, release *BuildType
	for i := range proj.App.BuildTypes {
		switch proj.App.BuildTypes[i].Name {
		case "debug":
			debug = &proj.App.BuildTypes[i]
		case "release":
			release = &proj.App.BuildTypes[i]
		}
	}
	if debug == nil || release == nil {
		t.Fatalf("BuildTypes = %v, quiero debug y release", proj.App.BuildTypes)
	}
	if debug.ApplicationIDSuffix != ".debug" {
		t.Errorf("sufijo debug = %q", debug.ApplicationIDSuffix)
	}
	if len(debug.ResValues) != 2 || len(release.ResValues) != 1 {
		t.Fatalf("resValues = debug:%v release:%v", debug.ResValues, release.ResValues)
	}
	if debug.ResValues[0].Value == release.ResValues[0].Value {
		t.Error("debug y release comparten el mismo app_name")
	}

	if len(proj.App.CopyTasks) != 2 {
		t.Fatalf("CopyTasks = %v, quiero dos tareas", proj.App.CopyTasks)
	}
	var layoutTask *CopyTask
	for i := range proj.App.CopyTasks {
		if proj.App.CopyTasks[i].From == "layouts" {
			layoutTask = &proj.App.CopyTasks[i]
		}
	}
	if layoutTask == nil || layoutTask.To != "build/generated-resources/xml" {
		t.Fatalf("tarea de layouts = %+v", layoutTask)
	}
	containsAll(t, layoutTask.Include, []string{"*.xml"})
}

// TestDetectConCatalogoDeVersiones reproduce proyectos que declaran los
// plugins y las dependencias con alias de gradle/libs.versions.toml, como
// OpenCalc o Floating Ghost Image.
func TestDetectConCatalogoDeVersiones(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Catalogo"
include(":app")`, `plugins {
  alias(libs.plugins.androidApplication)
  alias(libs.plugins.kotlin.android)
}

android {
  namespace = "com.ejemplo.catalogo"
  compileSdk = 36

  defaultConfig {
    applicationId = "com.ejemplo.catalogo"
    minSdk = 26
    targetSdk = 36
    versionCode = 3
    versionName = "1.2.3"
  }
}

dependencies {
  implementation(libs.androidx.core.ktx)
  implementation(libs.material)
  debugImplementation(libs.ui.tooling)
}`)

	catalogDir := filepath.Join(dir, "gradle")
	if err := os.MkdirAll(catalogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `[versions]
agp = "8.13.2"
kotlin = "2.0.21"
coreKtx = "1.17.0"
tooling = "1.10.4"

[libraries]
androidx-core-ktx = { module = "androidx.core:core-ktx", version.ref = "coreKtx" }
material = { group = "com.google.android.material", name = "material", version = "1.12.0" }
ui-tooling = { module = "androidx.compose.ui:ui-tooling", version.ref = "tooling" }

[plugins]
androidApplication = { id = "com.android.application", version.ref = "agp" }
kotlin-android = { id = "org.jetbrains.kotlin.android", version.ref = "kotlin" }
`
	if err := os.WriteFile(filepath.Join(catalogDir, "libs.versions.toml"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil {
		t.Fatalf("App = nil, quiero el módulo con el plugin alias")
	}
	containsAll(t, proj.App.Plugins, []string{"com.android.application", "org.jetbrains.kotlin.android"})

	coordinates := map[string]bool{}
	for _, dep := range proj.App.Dependencies {
		coordinates[dep.Coordinate] = true
	}
	containsAll(t, keys(coordinates), []string{
		"androidx.core:core-ktx:1.17.0",
		"com.google.android.material:material:1.12.0",
	})
	if len(proj.App.DebugDependencies) != 1 || proj.App.DebugDependencies[0].Coordinate != "androidx.compose.ui:ui-tooling:1.10.4" {
		t.Errorf("DebugDependencies = %+v", proj.App.DebugDependencies)
	}
}

func TestParseVersionCatalogAliasConPuntos(t *testing.T) {
	catalog := parseVersionCatalog(`[libraries]
"androidx.core.ktx" = "androidx.core:core-ktx:1.17.0"
`)
	coord, ok := catalog.library("libs.androidx.core.ktx")
	if !ok || coord != "androidx.core:core-ktx:1.17.0" {
		t.Errorf("library() = %q, %v", coord, ok)
	}
}

func keys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	return out
}

func TestDetectIncludeModuloRaiz(t *testing.T) {
	dir := writeProject(t,
		`rootProject.name = "Teclado"
include(":")`,
		buildGradleTeclado)
	rootBuild := filepath.Join(dir, "build.gradle.kts")
	if err := os.WriteFile(rootBuild, []byte(buildGradleTeclado), 0o644); err != nil {
		t.Fatal(err)
	}
	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil || proj.App.Path != "." {
		t.Fatalf("App = %+v, quiero el módulo raíz", proj.App)
	}
}

func TestDetectModulosAnidados(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Multimodulo"
include(":app", ":libreria:core")`, `plugins {
  id("com.android.application")
}`)
	if err := os.MkdirAll(filepath.Join(dir, "libreria", "core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "libreria", "core", "build.gradle.kts"),
		[]byte(`plugins { id("com.android.library") }`), 0o644); err != nil {
		t.Fatal(err)
	}
	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	paths := map[string]bool{}
	for _, mod := range proj.Modules {
		paths[mod.Path] = true
	}
	if !paths["app"] || !paths[filepath.Join("libreria", "core")] {
		t.Errorf("Paths = %v", paths)
	}
}

func TestCopyTasksSoloLasQueDependePreBuild(t *testing.T) {
	conPreBuild := buildGradleTeclado + `
tasks.named("preBuild") {
  dependsOn(copyLayouts)
}
`
	dir := writeProject(t, `rootProject.name = "Teclado"`, conPreBuild)
	rootBuild := filepath.Join(dir, "build.gradle.kts")
	if err := os.WriteFile(rootBuild, []byte(conPreBuild), 0o644); err != nil {
		t.Fatal(err)
	}
	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if len(proj.App.CopyTasks) != 1 {
		t.Fatalf("CopyTasks = %v, quiero solo copyLayouts", proj.App.CopyTasks)
	}
	if proj.App.CopyTasks[0].Name != "copyLayouts" {
		t.Errorf("tarea = %q, quiero copyLayouts", proj.App.CopyTasks[0].Name)
	}
}

func TestParseSourceSetsConAsignaciones(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Asignaciones"`, `plugins {
  id("com.android.application")
}
android {
  namespace = "com.example.asignaciones"
  sourceSets {
    named("main") {
      java.srcDirs = listOf("src/main/java", "src/generated/java")
      java.srcDir("src/extra/java")
      res.srcDirs = listOf("src/main/res")
    }
  }
}`)
	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	containsAll(t, proj.App.Sources.JavaDirs,
		[]string{"src/main/java", "src/generated/java", "src/extra/java"})
	containsAll(t, proj.App.Sources.ResDirs, []string{"src/main/res"})
}

func TestDetectAvisaProductFlavors(t *testing.T) {
	dir := writeProject(t,
		`rootProject.name = "Sabores"
include(":app")`,
		`plugins {
    id("com.android.application")
}
android {
    namespace = "com.example.sabores"
    productFlavors {
        create("free") { dimension = "tienda" }
    }
}`)
	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect() error: %v", err)
	}
	if proj.App == nil || !proj.App.HasFlavors {
		t.Fatalf("HasFlavors = false, se esperaba true")
	}
	if len(proj.App.Flavors) != 1 || proj.App.Flavors[0] != "free" {
		t.Errorf("Flavors = %v, quiero [free]", proj.App.Flavors)
	}
	var avisado bool
	for _, w := range proj.Warnings {
		if strings.Contains(w, "productFlavors") {
			avisado = true
		}
	}
	if !avisado {
		t.Errorf("Warnings = %v, falta el aviso de productFlavors", proj.Warnings)
	}
}
