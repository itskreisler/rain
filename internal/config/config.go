package config

import (
	"bytes"
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Project      Project      `toml:"project"`
	Build        Build        `toml:"build"`
	Mode         string       `toml:"mode"`
	Dependencies []string     `toml:"dependencies"`
	Kapt         Kapt         `toml:"kapt"`
	Signing      *Signing     `toml:"signing"`
	Modules      []Module     `toml:"modules"`
	Repositories Repositories `toml:"repositories"`
	Lint         Lint         `toml:"lint"`
	Format       Format       `toml:"format"`
	Assets       Assets       `toml:"assets"`
	Resources    Resources    `toml:"resources"`
	Sources      Sources      `toml:"sources"`
	Variants     Variants     `toml:"variants"`
	Native       Native       `toml:"native"`
}

// Variants contiene la configuración específica de debug y release. Está
// fuera de [build] porque ahí "debug" ya es el booleano de depuración.
type Variants struct {
	Debug   Variant `toml:"debug"`
	Release Variant `toml:"release"`
}

// Sources describe los directorios declarados en sourceSets de Gradle. Todas
// las rutas son relativas al módulo (app/ por defecto). Vacío conserva el
// layout Gradle/android2apk detectado automáticamente.
type Sources struct {
	Manifest   string   `toml:"manifest"`
	JavaDirs   []string `toml:"java_dirs"`
	KotlinDirs []string `toml:"kotlin_dirs"`
	ResDirs    []string `toml:"res_dirs"`
	AssetsDirs []string `toml:"assets_dirs"`
}

// Resources contiene reglas de copia previas a la compilación de recursos,
// equivalentes a las tareas Copy que Gradle conecta a preBuild.
type Resources struct {
	Copy []AssetCopy `toml:"copy"`
}

// Variant agrupa la configuración que Gradle declara dentro de buildTypes.
type Variant struct {
	ApplicationIDSuffix string     `toml:"application_id_suffix"`
	ResValues           []ResValue `toml:"res_values"`
}

// ResValue es el equivalente a resValue("tipo", "nombre", "valor").
type ResValue struct {
	Type  string `toml:"type"`
	Name  string `toml:"name"`
	Value string `toml:"value"`
}

// Native describe un paso de compilación nativa previo al empaquetado. Rain
// ejecuta Script desde la raíz del proyecto con ANDROID_NDK_HOME apuntando al
// NDK gestionado (o al que ya tenga el usuario) y empaqueta las .so resultantes
// como cualquier otra librería. No sustituye al sistema de build del proyecto:
// lo invoca, para no reimplementar Makefiles propios de cada app.
type Native struct {
	// Script es la ruta al script de build nativo, relativa a rain.toml.
	Script string `toml:"script"`
	// Inputs son ficheros o directorios que afectan al resultado. Por defecto
	// se usan el propio script, native/ y third_party/ cuando existen.
	Inputs []string `toml:"inputs"`
	// Outputs son directorios donde el script debe dejar .so. Por defecto se
	// comprueban jniLibs/<abi>/ y native_libs_dir. Si el script termina bien
	// pero no hay .so en ellos, Rain falla en lugar de cachear un build vacío.
	Outputs []string `toml:"outputs"`
}

// Assets prepara los recursos del APK antes de compilar. Cada regla copia
// ficheros de From a To con filtros opcionales; las rutas son relativas a la
// raíz del proyecto. Se usa, por ejemplo, para llevar el runtime de un bridge
// JavaScript a app/assets/node sin scripts externos.
type Assets struct {
	Copy []AssetCopy `toml:"copy"`
}

// AssetCopy es una regla de copia de assets. Include y Exclude admiten los
// globs de [format] (** cruza directorios). Sin Include se copia todo.
type AssetCopy struct {
	From    string   `toml:"from"`
	To      string   `toml:"to"`
	Include []string `toml:"include"`
	Exclude []string `toml:"exclude"`
	// Replace borra el contenido previo del directorio de destino antes de
	// copiar. Útil cuando el destino trae ficheros generados en revisiones
	// anteriores que ya no deben empaquetarse.
	Replace bool `toml:"replace"`
}

// Kapt configura los annotation processors que se ejecutan antes de compilar
// (el mecanismo kapt de Kotlin).
//
// Sirve para processors que generan código a partir del código Kotlin:
// Dagger/Hilt, Room, AutoValue...
type Kapt struct {
	// Processors lista los artefactos de los annotation processors, en
	// formato "grupo:artifacto:version" (p. ej.
	// "com.google.dagger:hilt-compiler:2.60.1"). Se resuelven igual que las
	// dependencias normales, con su cierre transitivo.
	Processors []string `toml:"processors"`
	// Options son opciones para los processors, en formato "clave=valor"
	// (se pasan al processor como -Aclave=valor).
	Options []string `toml:"options"`
}

// Lint configura "rain lint", el comando que ejecuta los analizadores
// estáticos opcionales (ktlint, detekt, pmd).
type Lint struct {
	// Tools lista los analizadores a ejecutar. Vacío o con "auto" usa los que
	// estén instalados en el entorno.
	Tools []string `toml:"tools"`
	// FailOn decide si "rain lint" devuelve error: "never", "warning" (por
	// defecto) o "error".
	FailOn string `toml:"fail_on"`
	// TypeResolution pasa el classpath del proyecto a detekt. Detecta más
	// cosas, pero es más lento y puede fallar con algunas versiones.
	TypeResolution bool `toml:"type_resolution"`
	// PmdRuleset permite usar un ruleset propio en lugar del quickstart de
	// PMD. La ruta es relativa a la raíz del proyecto.
	PmdRuleset string `toml:"pmd_ruleset"`
	// PmdBaseline lista los avisos de PMD ya aceptados, en formato
	// "fichero|regla". La ruta es relativa a la raíz del proyecto.
	PmdBaseline string `toml:"pmd_baseline"`
}

// Format configura "rain fmt". Solo tiene opciones para Java: Kotlin ya toma
// su estilo de .editorconfig a través de ktlint.
type Format struct {
	// JavaStyle es "google" (2 espacios) o "aosp" (4 espacios). Por defecto,
	// "aosp", que es lo habitual en proyectos Android.
	JavaStyle string `toml:"java_style"`
	// JavaLineLength es la columna máxima. 0 usa 120.
	JavaLineLength int `toml:"java_line_length"`
	// JavaSkipImports conserva el orden de los imports y no elimina los que
	// parecen sin usar. Por defecto se hace así para no reescribir código
	// heredado. Ponlo a false para dejar que google-java-format los ordene.
	JavaSkipImports *bool `toml:"java_skip_imports"`
	// JavaFiles limita el formateo a estas rutas o globs (relativos a la raíz
	// del proyecto). Vacío significa todos los .java del módulo.
	JavaFiles []string `toml:"java_files"`
	// JavaExclude quita del formateo los ficheros que encajen con estos
	// patrones. Tiene prioridad sobre JavaFiles.
	JavaExclude []string `toml:"java_exclude"`
}

// Repositories permite declarar repositorios Maven adicionales. Google Maven y
// Maven Central siempre están presentes, y JitPack se añade automáticamente
// para grupos com.github.* / io.github.*; aquí solo hace falta lo demás (p. ej.
// un Nexus propio o un repositorio de terceros).
type Repositories struct {
	Extra []string `toml:"extra"`
}

type Project struct {
	Name    string `toml:"name"`
	Package string `toml:"package"`
	Version string `toml:"version"`
}

type Build struct {
	Debug bool `toml:"debug"`
	// MinSdk y TargetSdk son enteros de API. 0 = valor por defecto de Rain.
	MinSdk int `toml:"min_sdk"`
	// TargetSdk 0 = valor por defecto de Rain.
	TargetSdk int `toml:"target_sdk"`
	// VersionCode 0 = 1. VersionName vacío = Project.Version o "1.0".
	VersionCode int    `toml:"version_code"`
	VersionName string `toml:"version_name"`
	// ApplicationID permite separar el id de la app del namespace del código.
	ApplicationID string `toml:"application_id"`
	// JavaTarget es el nivel de bytecode del código Java/Kotlin. 0 = automático.
	JavaTarget int `toml:"java_target"`
	// Flavor elige la variante de producto de Gradle que se compila: Rain
	// incluye app/src/<flavor>/java y app/src/<flavor>/res además de src/main.
	// Vacío compila solo src/main.
	Flavor string `toml:"flavor"`
	// NativeLibsDir es un directorio adicional con librerías <abi>/*.so (por
	// ejemplo build/jni). Se empaquetan junto a las de jniLibs y los AAR.
	NativeLibsDir string `toml:"native_libs_dir"`
	// ExcludeAssets son rutas relativas a assets/ que no se empaquetan en el
	// APK. "node" excluye assets/node y todo su contenido.
	ExcludeAssets []string `toml:"exclude_assets"`
	// NoNativeLibs descarta todas las .so del APK (variante sin runtime nativo).
	NoNativeLibs bool `toml:"no_native_libs"`
	// ProguardFiles son archivos con reglas de R8/ProGuard adicionales a las
	// que rain encuentra por su cuenta (proguard-rules.pro en el módulo).
	// Las rutas son relativas a la raíz del proyecto.
	ProguardFiles []string `toml:"proguard_files"`
	// DebugDependencies son las dependencias que solo van en la variante
	// debug (en Gradle, debugImplementation). En un release se excluyen.
	DebugDependencies []string `toml:"debug_dependencies"`
	// ReleaseDependencies son las que solo van en la variante release
	// (en Gradle, releaseImplementation).
	ReleaseDependencies []string `toml:"release_dependencies"`
	// ExcludeSources son globs relativos a la raíz del proyecto que no deben
	// compilarse (tests, herramientas de host, etc.).
	ExcludeSources []string `toml:"exclude_sources"`
}

type Module struct {
	Name string `toml:"name"`
	Path string `toml:"path"`
}

type Signing struct {
	StoreFile     string `toml:"store_file"`
	StorePassword string `toml:"store_password"`
	KeyAlias      string `toml:"key_alias"`
	KeyPassword   string `toml:"key_password"`
}

func Write(path string, cfg Config) error {
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// Read carga el rain.toml. El parseo es estricto: una clave desconocida o mal
// ubicada devuelve error en lugar de ignorarse en silencio.
//
// El error más común es colocar claves raíz (mode, dependencies, modules) DESPUÉS
// de una cabecera de tabla: en TOML todo lo que sigue a [build] pertenece a esa
// tabla, así que "dependencies = [...]" acababa dentro de [build] y se perdía.
// El build continuaba sin dependencias y fallaba más tarde con errores de
// compilación confusos ("unresolved reference"), por eso ahora se falla ya.
func Read(path string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w (las claves raíz mode/dependencies/modules deben ir ANTES de cualquier cabecera [tabla])", path, err)
	}
	return cfg, nil
}
