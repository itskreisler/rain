package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itskreisler/rain/internal/config"
)

// TestFuentesConfiguradasRespetaExclusiones comprueba que sourceSets y
// exclude_sources sustituyen al recorrido amplio que hacía rain sobre la raíz
// del módulo (los tests de JUnit acababan en javac).
func TestFuentesConfiguradasRespetaExclusiones(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "app")
	for _, rel := range []string{
		"srcs/java/Main.java", "srcs/java/Otro.java", "srcs/generado/Gen.java",
		"test/Prueba.java", "herramientas/Herramienta.java", "AndroidManifest.xml",
	} {
		writeFile(t, filepath.Join(mod, filepath.FromSlash(rel)), "class X {}")
	}

	cfg := Config{
		ProjectDir: root,
		AppDir:     filepath.Join(root, "app"),
		BuildDir:   filepath.Join(root, "app", "build"),
		Sources: config.Sources{
			JavaDirs: []string{"srcs/java", "srcs/generado"},
		},
		ExcludeSources: []string{"app/test/**", "app/herramientas"},
	}
	got, err := cfg.sourceFiles(".java", cfg.javaDirs(), cfg.BuildDir)
	if err != nil {
		t.Fatalf("sourceFiles: %v", err)
	}
	quiere := map[string]bool{"Main.java": true, "Otro.java": true, "Gen.java": true}
	if len(got) != len(quiere) {
		t.Fatalf("fuentes = %v, quiero %v", got, quiere)
	}
	for _, path := range got {
		if !quiere[filepath.Base(path)] {
			t.Errorf("fuente inesperada %s", path)
		}
	}
}

// TestCopiasDeRecursosNoTocanElProyecto simula las tareas Copy que llenan
// build/generated-resources en el teclado: se copian en un stage de build, con
// filtros, y los ficheros originales siguen donde estaban.
func TestCopiasDeRecursosNoTocanElProyecto(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "res", "values", "strings.xml"),
		`<resources><string name="app_name">Teclado</string></resources>`)
	writeFile(t, filepath.Join(root, "layouts", "latn_qwerty_us.xml"), "<keyboard/>")
	writeFile(t, filepath.Join(root, "layouts", "README.txt"), "no empaquetar")
	writeFile(t, filepath.Join(root, "layouts", "ignorada.xml"), "<keyboard/>")
	writeFile(t, filepath.Join(root, "raw", "latn_qwerty_us.xml"), "<keyboard/>")

	// El CLI pasa rutas relativas al directorio de trabajo, igual que en un
	// módulo raíz real. Las reglas de copia se resuelven desde la raíz.
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(previous) }()

	cfg := Config{
		ProjectDir: root,
		AppDir:     ".",
		BuildDir:   "build",
		Sources: config.Sources{
			ResDirs: []string{"res", "build/generated-resources"},
		},
		Resources: config.Resources{Copy: []config.AssetCopy{
			{
				From:    "layouts",
				To:      "build/generated-resources/xml",
				Include: []string{"*.xml"},
				Exclude: []string{"ignorada.xml"},
			},
			{
				From: "raw/latn_qwerty_us.xml",
				To:   "build/generated-resources/raw",
			},
		}},
	}
	dirs, err := cfg.prepareResourceCopies()
	if err != nil {
		t.Fatalf("prepareResourceCopies: %v", err)
	}
	if len(dirs) != 1 {
		t.Fatalf("directorios generados = %v, quiero uno", dirs)
	}
	copiados := listaFicheros(t, dirs[0])
	if len(copiados) != 2 {
		t.Fatalf("copiados = %v, quiero dos ficheros", copiados)
	}
	for _, rel := range []string{"xml/latn_qwerty_us.xml", "raw/latn_qwerty_us.xml"} {
		if !fileExists(filepath.Join(dirs[0], filepath.FromSlash(rel))) {
			t.Errorf("falta %s en %v", rel, copiados)
		}
	}
	if fileExists(filepath.Join(root, "build", "generated-resources", "xml", "latn_qwerty_us.xml")) {
		t.Error("la copia escribió dentro del directorio del proyecto")
	}
}

func listaFicheros(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestResValuesEscapanElValor genera el values/ que Gradle crea con resValue y
// comprueba que los caracteres XML no rompen el fichero.
func TestResValuesEscapanElValor(t *testing.T) {
	cfg := Config{
		BuildDir: t.TempDir(),
		ResValues: []config.ResValue{
			{Type: "string", Name: "app_name", Value: "Teclado & <teclado>"},
			{Type: "bool", Name: "debug_logs", Value: "true"},
		},
	}
	dir, err := cfg.prepareResValues()
	if err != nil {
		t.Fatalf("prepareResValues: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "values", "rain-resvalues.xml"))
	if err != nil {
		t.Fatal(err)
	}
	contenido := string(data)
	if !strings.Contains(contenido, `name="debug_logs">true</bool>`) {
		t.Errorf("falta el bool en %s", contenido)
	}
	if !strings.Contains(contenido, `name="app_name">Teclado &amp; &lt;teclado&gt;</string>`) {
		t.Errorf("el valor no está escapado: %s", contenido)
	}
}

func TestResValuesRechazaNombreNoValido(t *testing.T) {
	cfg := Config{BuildDir: t.TempDir(), ResValues: []config.ResValue{
		{Type: "string", Name: "mal nombre", Value: "x"},
	}}
	if _, err := cfg.prepareResValues(); err == nil {
		t.Error("prepareResValues aceptó un nombre con espacio")
	}
}

// TestSufijoDeIdEnManifiestoSinPackage comprueba que un manifest de AGP 8, que
// no declara package, hereda el namespace: el sufijo se aplica al enlazar, no
// al package con el que se genera R.java.
func TestSufijoDeIdEnManifiestoSinPackage(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "AndroidManifest.xml")
	writeFile(t, src, `<manifest xmlns:android="http://schemas.android.com/apk/res/android">
  <application android:label="@string/app_name" />
</manifest>`)
	cfg := testConfig()
	cfg.ApplicationIDSuffix = ".debug"
	dst := filepath.Join(dir, "manifest.xml")
	got, err := substituteManifestPlaceholders(src, dst, cfg)
	if err != nil {
		t.Fatalf("substituteManifestPlaceholders: %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `package="com.ejemplo.app"`) {
		t.Errorf("package = %s", data)
	}
}

func TestRenameManifestPackageSoloConSufijo(t *testing.T) {
	cfg := testConfig()
	if flags := renameManifestPackageFlags(cfg); len(flags) != 0 {
		t.Errorf("sin sufijo = %v, quiero ninguno", flags)
	}
	cfg.ApplicationIDSuffix = ".free"
	flags := renameManifestPackageFlags(cfg)
	if len(flags) != 2 || flags[0] != "--rename-manifest-package" || flags[1] != "com.ejemplo.app.free" {
		t.Errorf("flags = %v", flags)
	}
}

// TestHashDistingueVariantes detecta cambios que no tocan ficheros: el sufijo
// del id y la lista de exclusiones también deben invalidar el DEX cacheado.
func TestHashDistingueVariantes(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "app")
	writeFile(t, filepath.Join(mod, "src", "main", "java", "Main.java"), "class Main {}")
	gen := filepath.Join(mod, "build", "genclasses")
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}

	base := Config{
		ProjectDir: root,
		AppDir:     mod,
		BuildDir:   filepath.Join(mod, "build"),
		LibsDir:    filepath.Join(root, "libs"),
	}
	hashDe := func(cfg Config) string {
		t.Helper()
		hash, err := computeConfigJavaHash(cfg, gen)
		if err != nil {
			t.Fatalf("computeConfigJavaHash: %v", err)
		}
		return hash
	}

	normal := hashDe(base)
	conSufijo := base
	conSufijo.ApplicationIDSuffix = ".debug"
	conExclusion := base
	conExclusion.ExcludeSources = []string{"app/src/main/java/Main.java"}
	if normal == hashDe(conSufijo) {
		t.Error("cambiar el sufijo no cambió el hash")
	}
	if normal == hashDe(conExclusion) {
		t.Error("cambiar exclude_sources no cambió el hash")
	}
}
