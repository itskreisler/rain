package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/itskreisler/rain/internal/config"
	"github.com/itskreisler/rain/internal/gradle"
)

// conjunto convierte una lista en un mapa para comparar sin depender del orden
// en que Gradle haya declarado los directorios o las reglas de copia.
func conjunto(items ...string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func compruebaConjunto(t *testing.T, nombre string, got []string, want map[string]bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s = %v, quiero %v", nombre, got, want)
		return
	}
	for _, item := range got {
		if !want[item] {
			t.Errorf("%s contiene %q, que no estaba en %v", nombre, item, want)
		}
	}
}

// TestGradleConfigImportaSourceSetsYVariantes usa un proyecto parecido al
// teclado: módulo raíz, sourceSets explícitos, tests fuera de ellos, dos tareas
// Copy y resValue distintos por buildType.
func TestGradleConfigImportaSourceSetsYVariantes(t *testing.T) {
	root := t.TempDir()
	// Estos directorios existen de verdad: exclude_sources solo incluye los
	// directorios de test presentes en el disco.
	for _, dir := range []string{
		"test", "src/androidTest", "assets", "res",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	app := &gradle.Module{
		Plugins:       []string{"com.android.application"},
		Namespace:     "org.example.teclado",
		ApplicationID: "org.example.teclado",
		VersionName:   "2.2.1",
		VersionCode:   58,
		MinSdk:        21,
		TargetSdk:     36,
		Path:          ".",
		Sources: gradle.SourceSets{
			Manifest:   "AndroidManifest.xml",
			JavaDirs:   []string{"srcs/juloo.keyboard2", "vendor/cdict/java"},
			ResDirs:    []string{"res", "build/generated-resources"},
			AssetsDirs: []string{"assets"},
		},
		ResValues: []gradle.ResValue{{Type: "bool", Name: "csv", Value: "true"}},
		BuildTypes: []gradle.BuildType{
			{Name: "debug", ApplicationIDSuffix: ".debug", ResValues: []gradle.ResValue{
				{Type: "string", Name: "app_name", Value: "Teclado (debug)"},
			}},
			{Name: "release", ResValues: []gradle.ResValue{
				{Type: "string", Name: "app_name", Value: "Teclado"},
			}},
		},
		CopyTasks: []gradle.CopyTask{
			{Name: "copiaRaw", From: "layouts/us.xml", To: "build/generated-resources/raw"},
			{Name: "copiaLayouts", From: "layouts", To: "build/generated-resources/xml", Include: []string{"*.xml"}},
		},
	}
	proj := &gradle.Project{RootDir: root, Name: "Teclado", App: app, Modules: []gradle.Module{*app}}

	cfg, err := gradleConfig(proj)
	if err != nil {
		t.Fatalf("gradleConfig: %v", err)
	}

	if cfg.Sources.Manifest != "AndroidManifest.xml" {
		t.Errorf("Manifest = %q", cfg.Sources.Manifest)
	}
	compruebaConjunto(t, "Sources.JavaDirs", cfg.Sources.JavaDirs,
		conjunto("srcs/juloo.keyboard2", "vendor/cdict/java"))
	compruebaConjunto(t, "Sources.ResDirs", cfg.Sources.ResDirs,
		conjunto("res", "build/generated-resources"))
	compruebaConjunto(t, "Build.ExcludeSources", cfg.Build.ExcludeSources,
		conjunto("test/**", "src/androidTest/**"))

	compruebaConjunto(t, "Resources.Copy.From", copyFroms(cfg),
		conjunto("layouts/us.xml", "layouts"))
	compruebaConjunto(t, "Resources.Copy.To", copyTos(cfg),
		conjunto("build/generated-resources/raw", "build/generated-resources/xml"))
	for _, rule := range cfg.Resources.Copy {
		if rule.From == "layouts" {
			compruebaConjunto(t, "Include", rule.Include, conjunto("*.xml"))
		}
	}

	// csv está en las dos variantes; app_name se sobrescribe en cada una.
	if cfg.Variants.Debug.ApplicationIDSuffix != ".debug" {
		t.Errorf("sufijo debug = %q", cfg.Variants.Debug.ApplicationIDSuffix)
	}
	if cfg.Variants.Release.ApplicationIDSuffix != "" {
		t.Errorf("sufijo release = %q", cfg.Variants.Release.ApplicationIDSuffix)
	}
	debugValor := resValue(cfg.Variants.Debug.ResValues, "string", "app_name")
	releaseValor := resValue(cfg.Variants.Release.ResValues, "string", "app_name")
	if debugValor != "Teclado (debug)" || releaseValor != "Teclado" {
		t.Errorf("app_name debug/release = %q/%q", debugValor, releaseValor)
	}
	if resValue(cfg.Variants.Debug.ResValues, "bool", "csv") != "true" ||
		resValue(cfg.Variants.Release.ResValues, "bool", "csv") != "true" {
		t.Error("los resValues de defaultConfig no llegaron a las dos variantes")
	}
}

func copyFroms(cfg config.Config) []string {
	out := make([]string, 0, len(cfg.Resources.Copy))
	for _, rule := range cfg.Resources.Copy {
		out = append(out, rule.From)
	}
	return out
}

func copyTos(cfg config.Config) []string {
	out := make([]string, 0, len(cfg.Resources.Copy))
	for _, rule := range cfg.Resources.Copy {
		out = append(out, rule.To)
	}
	return out
}

func resValue(values []config.ResValue, tipo, nombre string) string {
	for _, value := range values {
		if value.Type == tipo && value.Name == nombre {
			return value.Value
		}
	}
	return ""
}
