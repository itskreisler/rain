package gradle

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetectVersionDesdeFicheroLeidoConRegex reproduce el patrón de Buddy:
// versionName y versionCode se leen de BuildInfo.java con Regex(...).find().
func TestDetectVersionDesdeFicheroLeidoConRegex(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Buddy"
include(":app")`, `plugins {
  id("com.android.application")
}

val buildInfo = file("src/main/java/app/buddy/assistant/BuildInfo.java").readText()
val appVersionName = Regex("""VERSION = "([^"]+)"""").find(buildInfo)!!.groupValues[1]
val appVersionCode = Regex("""VERSION_CODE = (\d+)""").find(buildInfo)!!.groupValues[1].toInt()

android {
  namespace = "app.buddy.assistant"
  compileSdk = 36

  defaultConfig {
    applicationId = "app.buddy.assistant"
    minSdk = 30
    targetSdk = 36
    versionCode = appVersionCode
    versionName = appVersionName
  }
}`)

	infoDir := filepath.Join(dir, "app", "src", "main", "java", "app", "buddy", "assistant")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	info := `package app.buddy.assistant;

final class BuildInfo {
    static final String VERSION = "2.6.1";
    static final int VERSION_CODE = 367;
}
`
	if err := os.WriteFile(filepath.Join(infoDir, "BuildInfo.java"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil {
		t.Fatal("App = nil, quiero el módulo de la app")
	}
	if proj.App.VersionName != "2.6.1" {
		t.Errorf("VersionName = %q, quiero 2.6.1", proj.App.VersionName)
	}
	if proj.App.VersionCode != 367 {
		t.Errorf("VersionCode = %d, quiero 367", proj.App.VersionCode)
	}
}

// TestDetectVersionDesdeCatalogoConElvis cubre los accessors de
// libs.versions.* y el operador ?: usados por ImageToolbox.
func TestDetectVersionDesdeCatalogoConElvis(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "CatalogoVersiones"
include(":app")`, `plugins {
  id("com.android.application")
}

android {
  namespace = "com.ejemplo.catalogo"
  compileSdk = 36

  defaultConfig {
    versionCode = libs.versions.versionCode.get().toIntOrNull()
    versionName = System.getenv("VERSION_NAME") ?: libs.versions.versionName.get()
  }
}`)

	catalogDir := filepath.Join(dir, "gradle")
	if err := os.MkdirAll(catalogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `[versions]
versionCode = "91"
versionName = "4.5.6"
`
	if err := os.WriteFile(filepath.Join(catalogDir, "libs.versions.toml"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil {
		t.Fatal("App = nil, quiero el módulo de la app")
	}
	if proj.App.VersionCode != 91 {
		t.Errorf("VersionCode = %d, quiero 91", proj.App.VersionCode)
	}
	if proj.App.VersionName != "4.5.6" {
		t.Errorf("VersionName = %q, quiero 4.5.6", proj.App.VersionName)
	}
}

// TestDetectConPluginDeConvencion reproduce un included build que aplica el
// plugin de Android de forma indirecta, como ImageToolbox.
func TestDetectConPluginDeConvencion(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Convencion"
includeBuild("build-logic")
include(":app")`, `plugins {
  alias(libs.plugins.mi.app)
}

android {
  namespace = "com.ejemplo.convencion"
  compileSdk = 36

  defaultConfig {
    applicationId = "com.ejemplo.convencion"
    versionCode = 1
    versionName = "1.0"
  }
}`)

	catalogDir := filepath.Join(dir, "gradle")
	if err := os.MkdirAll(catalogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `[plugins]
mi-app = { id = "mi.app", version = "unspecified" }
`
	if err := os.WriteFile(filepath.Join(catalogDir, "libs.versions.toml"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}

	conventionDir := filepath.Join(dir, "build-logic", "convention")
	sourceDir := filepath.Join(conventionDir, "src", "main", "kotlin")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	buildScript := `gradlePlugin {
  plugins {
    register("miApp") {
      id = "mi.app"
      implementationClass = "MiAppPlugin"
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(conventionDir, "build.gradle.kts"), []byte(buildScript), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginSource := `class MiAppPlugin : Plugin<Project> {
  fun apply(target: Project) {
    target.pluginManager.apply(plugin = "com.android.application")
  }
}
`
	if err := os.WriteFile(filepath.Join(sourceDir, "MiAppPlugin.kt"), []byte(pluginSource), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil || !proj.App.hasPlugin("com.android.application") {
		t.Errorf("App = %+v, quiero el plugin de aplicación vía convención", proj.App)
	}
}

// TestDetectVersionConRegexEntreComillas cubre la misma idea con un patrón
// escrito como cadena normal en lugar de triple comilla.
func TestDetectVersionConRegexEntreComillas(t *testing.T) {
	dir := writeProject(t, `rootProject.name = "Versiones"
include(":app")`, `plugins {
  id("com.android.application")
}

val info = file("version.properties").readText()
val version = Regex("name=([^\\r\\n]+)").find(info)!!.groupValues[1]

android {
  namespace = "com.ejemplo.versiones"
  compileSdk = 36

  defaultConfig {
    versionCode = 4
    versionName = version
  }
}`)
	if err := os.WriteFile(filepath.Join(dir, "app", "version.properties"),
		[]byte("name=1.4.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil || proj.App.VersionName != "1.4.2" {
		t.Errorf("VersionName = %+v, quiero 1.4.2", proj.App)
	}
}

// TestDetectGroovyConValoresDelBuildRaiz reproduce el settings.gradle sin
// paréntesis y los valores comunes definidos en subprojects, como Shizuku-Next.
func TestDetectGroovyConValoresDelBuildRaiz(t *testing.T) {
	dir := t.TempDir()
	settings := `rootProject.name = "Groovy"
include ":manager", ":common"
`
	if err := os.WriteFile(filepath.Join(dir, "settings.gradle"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	rootBuild := `plugins {
  id "com.android.library" apply false
}

subprojects {
  plugins.withId("com.android.base") {
    android {
      compileSdk = 36
      defaultConfig {
        minSdk = 24
        targetSdk = 36
      }
      compileOptions {
        targetCompatibility = JavaVersion.VERSION_21
      }
    }
  }
}

def baseVersion = "14.0.41"
ext {
  versionCode = 367
  versionName = "${baseVersion}-next"
}
`
	if err := os.WriteFile(filepath.Join(dir, "build.gradle"), []byte(rootBuild), 0o644); err != nil {
		t.Fatal(err)
	}
	managerDir := filepath.Join(dir, "manager")
	if err := os.MkdirAll(managerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	managerBuild := `plugins {
  id "com.android.application"
}

android {
  namespace = "moe.shizuku.manager"
  defaultConfig {
    applicationId = "moe.shizuku.privileged.api"
    versionCode = rootProject.ext.versionCode
    versionName = rootProject.ext.versionName
  }
}
`
	if err := os.WriteFile(filepath.Join(managerDir, "build.gradle"), []byte(managerBuild), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil || proj.App.Path != "manager" {
		t.Fatalf("App = %+v, quiero el módulo manager", proj.App)
	}
	if proj.App.MinSdk != 24 || proj.App.TargetSdk != 36 || proj.App.CompileSdk != 36 {
		t.Errorf("API levels = %d/%d/%d, quiero 24/36/36",
			proj.App.MinSdk, proj.App.TargetSdk, proj.App.CompileSdk)
	}
	if proj.App.JavaTarget != 21 {
		t.Errorf("JavaTarget = %d, quiero 21", proj.App.JavaTarget)
	}
	if proj.App.VersionCode != 367 || proj.App.VersionName != "14.0.41-next" {
		t.Errorf("versión = %d/%q, quiero 367/14.0.41-next",
			proj.App.VersionCode, proj.App.VersionName)
	}
}

// TestDetectEligeModuloConApplicationId comprueba la preferencia entre varios
// módulos que aplican el plugin de aplicación, como shell y manager de Shizuku.
func TestDetectEligeModuloConApplicationId(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.gradle"),
		[]byte("include \":shell\", \":manager\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, build := range map[string]string{
		"shell": `plugins { id "com.android.application" }
android {
  namespace = "moe.shizuku.shell"
  defaultConfig { versionCode = 1 }
}
`,
		"manager": `plugins { id "com.android.application" }
android {
  namespace = "moe.shizuku.manager"
  defaultConfig {
    applicationId = "moe.shizuku.privileged.api"
    versionCode = 367
  }
}
`,
	} {
		moduleDir := filepath.Join(dir, name)
		if err := os.MkdirAll(moduleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(moduleDir, "build.gradle"), []byte(build), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil || proj.App.Path != "manager" {
		t.Errorf("App = %+v, quiero el módulo manager", proj.App)
	}
}

// TestDetectConvencionConNivelesDeAPI comprueba que los included build pueden
// fijar compileSdk, minSdk y targetSdk desde libs.versions.*, como ImageToolbox.
func TestDetectConvencionConNivelesDeAPI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.gradle.kts"),
		[]byte("rootProject.name = \"ConvencionAPI\"\nincludeBuild(\"build-logic\")\ninclude(\":app\")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	appBuild := `plugins {
  alias(libs.plugins.mi.app)
}

android {
  namespace = "com.ejemplo.api"
  defaultConfig {
    applicationId = "com.ejemplo.api"
    versionCode = 1
    versionName = "1.0"
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "app", "build.gradle.kts"), []byte(appBuild), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "gradle"), 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `[versions]
min = "24"
target = "36"
compile = "37"

[plugins]
mi-app = { id = "mi.app", version = "unspecified" }
`
	if err := os.WriteFile(filepath.Join(dir, "gradle", "libs.versions.toml"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	conventionDir := filepath.Join(dir, "build-logic", "convention")
	sourceDir := filepath.Join(conventionDir, "src", "main", "kotlin")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `gradlePlugin {
  plugins {
    register("miApp") {
      id = "mi.app"
      implementationClass = "MiAppPlugin"
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(conventionDir, "build.gradle.kts"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginSource := `class MiAppPlugin : Plugin<Project> {
  fun apply(target: Project) {
    apply(plugin = "com.android.application")
  }
}

fun configureAndroid() {
  compileSdk = libs.versions.compile.get().toIntOrNull()
  defaultConfig.minSdk = libs.versions.min.get().toIntOrNull()
  defaultConfig.targetSdk = libs.versions.target.get().toIntOrNull()
}
`
	if err := os.WriteFile(filepath.Join(sourceDir, "MiAppPlugin.kt"), []byte(pluginSource), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := Detect(dir)
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if proj.App == nil {
		t.Fatal("App = nil, quiero el módulo de la app")
	}
	if proj.App.CompileSdk != 37 || proj.App.MinSdk != 24 || proj.App.TargetSdk != 36 {
		t.Errorf("API levels = %d/%d/%d, quiero 37/24/36",
			proj.App.CompileSdk, proj.App.MinSdk, proj.App.TargetSdk)
	}
}
