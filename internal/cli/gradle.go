package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/itskreisler/rain/internal/config"
	"github.com/itskreisler/rain/internal/gradle"
	"github.com/itskreisler/rain/internal/pom"
	"github.com/itskreisler/rain/internal/ui"
)

func newGradleCmd() *cobra.Command {
	devlog("newGradleCmd", "", "Crea el subcomando gradle para importar proyectos Gradle")
	var (
		output string
		force  bool
	)

	cmd := &cobra.Command{
		Use:   "gradle [dir]",
		Short: "Importa un proyecto Gradle y genera su rain.toml",
		Long: "Lee la configuración de un proyecto Gradle (Kotlin DSL o Groovy DSL) y\n" +
			"escribe un rain.toml equivalente, para poder compilarlo con \"rain build\"\n" +
			"sin Gradle.\n\n" +
			"Se importan el namespace, los niveles de API, las versiones, las\n" +
			"dependencias (resolviendo los BOM y los alias de libs.versions.toml) y\n" +
			"los annotation processors de kapt. Las versiones calculadas con\n" +
			"Regex(...).find(file(...).readText()) también se importan. Se reconocen\n" +
			"los valores comunes del build raíz y los plugins de convención de los\n" +
			"included build.\n" +
			"También se importan sourceSets, resValue, applicationIdSuffix y las\n" +
			"tareas Copy conectadas a preBuild. Detecta módulos en la raíz del\n" +
			"proyecto, incluido include(\":\"). Si hay productFlavors, se elige la\n" +
			"primera variante como [build] flavor.\n\n" +
			"El rain.toml se escribe en la raíz del proyecto Gradle.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}

			proj, err := gradle.Detect(dir)
			if err != nil {
				return err
			}
			app := proj.App
			if app == nil {
				return fmt.Errorf("el proyecto no tiene ningún módulo de aplicación")
			}

			for _, w := range proj.Warnings {
				ui.Warn("%s", w)
			}

			cfg, err := gradleConfig(proj)
			if err != nil {
				return err
			}

			outPath := output
			if outPath == "" {
				outPath = filepath.Join(proj.RootDir, "rain.toml")
			}
			if _, err := os.Stat(outPath); err == nil && !force {
				return fmt.Errorf("%s ya existe (usa --force para sobrescribirlo)", outPath)
			}

			if err := config.Write(outPath, cfg); err != nil {
				return fmt.Errorf("escribiendo %s: %w", outPath, err)
			}

			ui.Success("rain.toml generado en %s", outPath)
			ui.Info("Proyecto: %s (%s)", cfg.Project.Name, cfg.Project.Package)
			ui.Info("Dependencias: %d | processors de kapt: %d", len(cfg.Dependencies), len(cfg.Kapt.Processors))
			for _, w := range importWarnings {
				ui.Warn("%s", w)
			}
			ui.Info("Siguiente paso: cd %s && rain build", filepath.Dir(outPath))
			return nil
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "fichero de salida (por defecto <proyecto>/rain.toml)")
	cmd.Flags().BoolVar(&force, "force", false, "sobrescribir el rain.toml existente")

	return cmd
}

// importWarnings recoge los avisos de la última importación.
var importWarnings []string

// gradleConfig traduce un proyecto Gradle a la configuración de rain.
func gradleConfig(proj *gradle.Project) (config.Config, error) {
	devlog("gradleConfig", fmt.Sprintf("proj=%+v", proj), "Traduce la configuración de un proyecto Gradle a una estructura de rain")
	importWarnings = nil

	app := proj.App
	if app == nil {
		return config.Config{}, fmt.Errorf("el proyecto no tiene ningún módulo de aplicación")
	}

	name := proj.Name
	if name == "" {
		name = app.ApplicationID
	}

	// Gradle no tiene una variante única: se elige la primera declarada y se
	// escribe en el rain.toml para que el usuario pueda cambiarla.
	var flavor string
	if len(app.Flavors) > 0 {
		flavor = app.Flavors[0]
	}

	cfg := config.Config{
		Mode: "completo",
		Project: config.Project{
			Name:    name,
			Package: app.Namespace,
			Version: app.VersionName,
		},
		Build: config.Build{
			Debug:          true,
			MinSdk:         app.MinSdk,
			TargetSdk:      app.TargetSdk,
			VersionCode:    app.VersionCode,
			VersionName:    app.VersionName,
			ApplicationID:  app.ApplicationID,
			JavaTarget:     app.JavaTarget,
			Flavor:         flavor,
			ProguardFiles:  app.ProguardFiles,
			ExcludeSources: gradleExcludedTestDirs(proj.RootDir, app.Path),
		},
		Sources: config.Sources{
			Manifest:   app.Sources.Manifest,
			JavaDirs:   app.Sources.JavaDirs,
			KotlinDirs: app.Sources.KotlinDirs,
			ResDirs:    app.Sources.ResDirs,
			AssetsDirs: app.Sources.AssetsDirs,
		},
		Modules: []config.Module{{Name: "app", Path: app.Path}},
	}

	if cfg.Project.Package == "" {
		cfg.Project.Package = app.ApplicationID
	}

	// Las versiones gestionadas por los BOM se leen de todos los artefactos
	// (los BOM suelen estar en las dependencias comunes, pero las de una
	// variante pueden declarar la versión sin ella).
	all := make([]gradle.Dependency, 0, len(app.Dependencies)+len(app.DebugDependencies)+len(app.ReleaseDependencies))
	all = append(all, app.Dependencies...)
	all = append(all, app.DebugDependencies...)
	all = append(all, app.ReleaseDependencies...)
	managed, err := managedVersions(all)
	if err != nil {
		return config.Config{}, err
	}

	deps, err := expandDependencies(app.Dependencies, managed)
	if err != nil {
		return config.Config{}, err
	}
	cfg.Dependencies = deps

	// Las dependencias por variante: en Gradle, debugImplementation solo está
	// en el debug y releaseImplementation solo en el release. Rain lo respeta
	// para que un release no lleve dependencias de depuración, que además
	// referencian clases opcionales y rompen R8.
	debugDeps, err := expandDependencies(app.DebugDependencies, managed)
	if err != nil {
		return config.Config{}, err
	}
	cfg.Build.DebugDependencies = debugDeps

	releaseDeps, err := expandDependencies(app.ReleaseDependencies, managed)
	if err != nil {
		return config.Config{}, err
	}
	cfg.Build.ReleaseDependencies = releaseDeps

	for _, k := range app.Kapt {
		if k.Platform {
			continue
		}
		cfg.Kapt.Processors = append(cfg.Kapt.Processors, k.Coordinate)
	}

	cfg.Resources = gradleResourceCopies(app.Path, app.CopyTasks)
	cfg.Variants.Debug, cfg.Variants.Release = gradleVariants(app.ResValues, app.BuildTypes)

	// Los módulos que la app declara como dependencia de proyecto no se
	// pueden importar: rain no construye librerías Android.
	for _, local := range app.LocalProjects {
		importWarnings = append(importWarnings,
			fmt.Sprintf("la dependencia de proyecto %q se ha omitido: rain no compila módulos de librería", local))
	}

	return cfg, nil
}

// gradleProjectPath devuelve una ruta del módulo relativa a la raíz del
// proyecto, que es como las guardan las reglas de assets y recursos de rain.
func gradleProjectPath(modulePath, path string) string {
	devlog("gradleProjectPath", fmt.Sprintf("modulePath=%s, path=%s", modulePath, path), "Resuelve una ruta Gradle relativa al módulo como ruta relativa al proyecto")
	if path == "" {
		return modulePath
	}
	if modulePath == "" || modulePath == "." {
		return filepath.ToSlash(filepath.Clean(path))
	}
	return filepath.ToSlash(filepath.Clean(filepath.Join(modulePath, path)))
}

// gradleExcludedTestDirs marca los directorios de test que existen de verdad.
// En el layout plano rain recorre todo el módulo al buscar fuentes, y los
// tests de JUnit acabarían en javac si no se excluyen.
func gradleExcludedTestDirs(root, modulePath string) []string {
	devlog("gradleExcludedTestDirs", fmt.Sprintf("root=%s, modulePath=%s", root, modulePath), "Detecta directorios de test para excluirlos de la compilación")
	var out []string
	for _, dir := range []string{"test", "androidTest", "src/test", "src/androidTest"} {
		if info, err := os.Stat(filepath.Join(root, modulePath, dir)); err == nil && info.IsDir() {
			out = append(out, gradleProjectPath(modulePath, dir)+"/**")
		}
	}
	return out
}

// gradleResourceCopies traduce las tareas Copy de Gradle a reglas de
// [[resources.copy]], con las rutas relativas a la raíz del proyecto.
func gradleResourceCopies(modulePath string, tasks []gradle.CopyTask) config.Resources {
	devlog("gradleResourceCopies", fmt.Sprintf("modulePath=%s, tasks=%v", modulePath, tasks), "Traduce las tareas Copy de Gradle a reglas de copia de recursos")
	var cfg config.Resources
	for _, task := range tasks {
		cfg.Copy = append(cfg.Copy, config.AssetCopy{
			From:    gradleProjectPath(modulePath, task.From),
			To:      gradleProjectPath(modulePath, task.To),
			Include: task.Include,
			Exclude: task.Exclude,
		})
	}
	return cfg
}

// gradleVariants convierte defaultConfig + buildTypes en las dos variantes de
// rain. Los resValue de defaultConfig se aplican a ambas; los de cada
// buildType sobrescriben el valor con el mismo nombre.
func gradleVariants(defaults []gradle.ResValue, types []gradle.BuildType) (config.Variant, config.Variant) {
	devlog("gradleVariants", fmt.Sprintf("defaults=%v, types=%v", defaults, types), "Traduce los buildTypes de Gradle a variantes de rain")
	base := gradleResValues(defaults)
	debug := config.Variant{ResValues: append([]config.ResValue(nil), base...)}
	release := config.Variant{ResValues: append([]config.ResValue(nil), base...)}
	for _, bt := range types {
		variant := config.Variant{
			ApplicationIDSuffix: bt.ApplicationIDSuffix,
			ResValues:           mergeResValues(base, gradleResValues(bt.ResValues)),
		}
		switch bt.Name {
		case "debug":
			debug = variant
		case "release":
			release = variant
		}
	}
	return debug, release
}

func gradleResValues(values []gradle.ResValue) []config.ResValue {
	devlog("gradleResValues", fmt.Sprintf("values=%v", values), "Convierte los resValue de Gradle al formato de rain")
	out := make([]config.ResValue, 0, len(values))
	for _, value := range values {
		out = append(out, config.ResValue{Type: value.Type, Name: value.Name, Value: value.Value})
	}
	return out
}

// mergeResValues aplica los valores de la variante sobre los comunes. Un
// resValue repetido sustituye al anterior, igual que hace Gradle.
func mergeResValues(base, override []config.ResValue) []config.ResValue {
	devlog("mergeResValues", fmt.Sprintf("base=%v, override=%v", base, override), "Fusiona los resValues de defaultConfig y del buildType")
	out := append([]config.ResValue(nil), base...)
	for _, value := range override {
		found := false
		for i := range out {
			if out[i].Type == value.Type && out[i].Name == value.Name {
				out[i] = value
				found = true
				break
			}
		}
		if !found {
			out = append(out, value)
		}
	}
	return out
}

// managedVersions lee de los BOM declarados las versiones que gestionan.
//
// El BOM no es un artefacto que se pueda descargar: solo declara versiones en
// su dependencyManagement, así que se lee su POM y se usa como tabla de
// versiones.
func managedVersions(deps []gradle.Dependency) (map[string]string, error) {
	devlog("managedVersions", fmt.Sprintf("deps=%v", deps), "Obtiene las versiones gestionadas por BOMs")
	managed := map[string]string{}
	for _, d := range deps {
		if !d.Platform {
			continue
		}
		versions, err := pom.ManagedVersions(d.Coordinate, "cache")
		if err != nil {
			return nil, fmt.Errorf("leyendo el BOM %s: %w", d.Coordinate, err)
		}
		for k, v := range versions {
			managed[k] = v
		}
	}
	return managed, nil
}

// expandDependencies resuelve las versiones que faltan en las dependencias.
//
// Las dependencias declaradas sin versión heredan la que fija un BOM
// (platform(...)).
func expandDependencies(deps []gradle.Dependency, managed map[string]string) ([]string, error) {
	devlog("expandDependencies", fmt.Sprintf("deps=%v, managed=%+v", deps, managed), "Expande y resuelve las versiones faltantes en dependencias")
	var out []string
	seen := map[string]bool{}
	for _, d := range deps {
		if d.Platform {
			continue
		}
		coord := d.Coordinate
		parts := strings.Split(coord, ":")
		switch len(parts) {
		case 2:
			version, ok := managed[coord]
			if !ok {
				return nil, fmt.Errorf(
					"no se pudo resolver la versión de %s: no está en ningún BOM y no trae versión", coord)
			}
			coord = coord + ":" + version
		case 3:
		default:
			return nil, fmt.Errorf("coordenada no válida: %s", d.Coordinate)
		}
		if seen[coord] {
			continue
		}
		seen[coord] = true
		out = append(out, coord)
	}
	return out, nil
}
