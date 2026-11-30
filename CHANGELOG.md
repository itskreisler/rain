# Changelog

Todos los cambios notables de Rain se documentan aquí. El formato sigue
[Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/) y el proyecto usa
[Versionado Semántico](https://semver.org/lang/es/).

Las versiones se calculan automáticamente a partir de los mensajes de commit
(Conventional Commits): `feat:` sube la *minor*, `fix:`/`perf:`/`refactor:` la
*patch*, y `!`/`BREAKING CHANGE` la *major*.

## [No publicado]

### Añadido

- **CI puede saltar un ejemplo concreto.** Los tokens
  `[skip example:<nombre>]`, `[skip example:<nombre>-debug]` y
  `[skip example:<nombre>-release]` permiten omitir solo el catálogo de iconos
  u otro ejemplo, sin desactivar todas las compilaciones. Los tokens de job
  también se leen del título del PR.
- **`rain gradle` resuelve alias de `libs.versions.toml`.** Los plugins y las
  dependencias declarados con `alias(libs.plugins...)` o `implementation(libs...)`
  ya se importan con su id o coordenada real, sin ejecutar Gradle.
- **`rain gradle` importa versiones leídas de un fichero.** Comprende el patrón
  `Regex(...).find(file("...").readText()).groupValues[n]`, usado por Buddy para
  tomar `versionName` y `versionCode` de `BuildInfo.java`.
- **`rain gradle` entiende Groovy DSL y Convenciones.** Acepta `include ":app"`
  y `id "com.android.application"`, y toma los niveles de API y los valores `ext`
  del build raíz o de los plugins de convención cuando el módulo no los define.
- **`rain gradle` importa `sourceSets` y tareas `Copy`.** Los directorios de
  Java/Kotlin, recursos y assets declarados en `android.sourceSets.main` pasan
  a `[sources]`, y las tareas `Copy` conectadas a `preBuild` a
  `[[resources.copy]]`. Las rutas se resuelven desde la raíz del proyecto y las
  copias se hacen en `build/gen-res`, sin modificar los ficheros del proyecto.
- **`rain gradle` importa variantes de Gradle.** Los `resValue` de
  `defaultConfig` y de cada `buildType` se escriben en
  `[variants.debug]`/`[variants.release]` (`res_values`), junto con
  `application_id_suffix`. Rain genera el XML de valores y aplica el sufijo al
  `applicationId` del manifiesto y de `BuildConfig`.
- **`exclude_sources` en `[build]`.** Globs relativos a la raíz del proyecto
  para dejar fuera de `javac` los tests y las herramientas de host. `rain gradle`
  los rellena automáticamente con los directorios de test que existen.
- **Plantilla `completo` con demo de confeti.** Incluye ConfettiKit y un botón
  que lanza confeti.
- **Binarios de Windows en los releases.** Junto a Linux amd64/arm64 se publican
  `rain-windows-amd64.exe` y `rain-windows-arm64.exe`, con sus hashes en
  `SHA256SUMS`.
- **CI: APK de prueba en Windows.** El job `windows-smoke` crea proyectos con
  `rain init --template simple` y `rain init --template completo`, compila sus
  APK debug y verifica que se genera `app/build/app-debug.apk`. La plantilla
  `completo` cubre además Compose y ConfettiKit en Windows.
- **PMD gestionado por Rain para Java y Kotlin.** `rain lint --install` (y
  `rain doctor --fix --lint`) descargan PMD en `~/.rain/toolchain`, así que
  `rain lint --tools pmd` funciona sin instalarlo a mano. Se puede usar un
  ruleset propio con `pmd_ruleset` en `[lint]` o con `pmd-ruleset.xml` /
  `config/pmd-ruleset.xml` en la raíz del proyecto.
- **Línea base de PMD en `rain lint`.** Con `pmd_baseline` en `[lint]` (o con
  `pmd-baseline.txt` / `config/pmd-baseline.txt`) se ocultan los avisos ya
  aceptados, así que `--fail-on warning` solo falla por avisos nuevos. El
  formato es `fichero|regla`, una entrada por línea.
- **`rain fmt` también formatea Java.** Usa google-java-format con estilo AOSP,
  120 columnas e imports respetados por defecto. Se ajusta con `[format]` en
  `rain.toml` (`java_style`, `java_line_length`, `java_skip_imports`,
  `java_files` para acotarlo a archivos nuevos) y se instala con
  `rain lint --install`. `java_files` acepta globs con `**` y exclusiones con
  `!`, así que no hay que listar los ficheros uno a uno. `rain fmt --check`
  comprueba el formato sin escribir y falla si algún fichero lo necesita,
  para sustituir los scripts de validación externos.
- **Ejemplo de Material 3 Expressive.** `examples/expressive` muestra en una
  sola app la guía de atención, los *hero moments*, los springs espaciales y de
  efectos del `MotionScheme`, los estilos enfatizados con peso variable, las 35
  `MaterialShapes` con morph real y los componentes nuevos (`ButtonGroup`,
  `SplitButtonLayout`, `HorizontalFloatingToolbar`, `LoadingIndicator` y
  `LinearWavyProgressIndicator`), manteniendo objetivos táctiles amplios,
  `semantics` y respeto al movimiento reducido.
- **Tokens `[skip ...]` en la CI.** El mensaje del último commit puede incluir
  `[skip test]`, `[skip windows]`, `[skip examples]` y `[skip release]` para
  omitir jobs completos. Los nuevos `[skip windows-tests]`, `[skip windows-apk]`,
  `[skip examples-debug]` y `[skip examples-release]` omiten solo esas partes.
  Los jobs o pasos saltados no bloquean la publicación, pero un fallo real sí.
- **Ayuda del CLI más completa y en español.** `rain --help` muestra ahora el
  flujo típico (doctor → init → build), dónde están el toolchain y el store
  compartido, y las variables de entorno (`RAIN_ANDROID_JAR`,
  `RAIN_JAVA_MAX_HEAP`, `RAIN_GOMEMLIMIT`, `RAIN_GOGC`, `NO_COLOR`). Los
  textos automáticos de Cobra (comandos, flags y encabezados) están traducidos,
  y `clean`, `deps tree`, `doctor`, `build` y `check` explican mejor su alcance.
- **`rain doctor`: informe alineado con un contrato por herramienta.** Cada
  comprobación muestra ahora `instalado` (con su versión), `no instalado`,
  `no se encuentra` o `advertencia`, y las fallidas incluyen el comando
  concreto para arreglarlas. El JSON incorpora `status`, `reason` e `install`
  (esquema `2`). Se corrige el parser de versiones, que confundía los avisos
  de cgroup de la JVM (`[0.001s]`) con la versión de `javac`.
- **`rain doctor --install`:** descarga el toolchain gestionado y, con el
  gestor detectado (`apt`, `apk`, `pkg`, `winget` o `choco`), instala las
  dependencias del sistema que sigan faltando. Admite `--yes` y `--dry-run`.
  `--fix` descarga también `aapt2` y `zipalign` desde build-tools de Google en
  las plataformas con soporte oficial; en Linux arm64 usa los del sistema.
- **CI: smoke test en Windows y cobertura release de los ejemplos.** El job
  `windows-smoke` compila, analiza y prueba el CLI en `windows-latest` y
  verifica el script de instalación de Chocolatey. Los ejemplos se compilan
  ahora en debug y release, con verificación de firma en ambos casos.
- **`rain fmt`: formatear el código Kotlin.** Reescribe las fuentes con
  ktlint usando el estilo del proyecto (el `.editorconfig` manda) y avisa de
  los ficheros que ha tocado. Es la parte de `rain lint` que se puede
  corregir sola: lo que ktlint no sabe arreglar (nombres, complejidad,
  "code smells") se sigue viendo en `rain lint`.
- **`rain lint` respeta la configuración de detekt del proyecto.** Si el
  proyecto tiene un `detekt.yml`, Rain se lo pasa a detekt. Antes no lo
  hacía: detekt solo usa su configuración por defecto si se le pasa
  `--config`, así que un proyecto que quisiera ajustar umbrales o reglas no
  tenía manera de hacerlo.
- **`examples/contador-cofres`: contador de cofres para Android.** Port móvil
  del [Contador de cofres para
  Windows](https://github.com/Axxon-g/contador-cofres-fornite). En el móvil
  Fortnite no guarda repeticiones, así que el recuento es manual y la app
  aporta una superposición flotante por encima del juego (servicio en primer
  plano, permiso del sistema, arrastrable, plegable y bloqueable), la
  rejilla de contenedores, el historial por cuenta, los desgloses por tipo y
  la exportación a CSV.

- **`rain check`: comprobación de tipos sin generar APK.** Compila el código
  (Kotlin y Java) con el mismo `android.jar`, el mismo classpath y el mismo
  plugin de Compose que `rain build`, y se detiene ahí: sin DEX, sin
  empaquetado y sin firma. Es la única forma de detectar errores como
  `unresolved reference 'setContentTitle'` sin pagar un build completo, porque
  esos errores son del compilador y ningún linter de estilo los ve.
  - `rain check --fast` hace el chequeo incremental: solo recompila los
    ficheros modificados desde la última compilación correcta (y los que
    dependen de ellos, detectados por las declaraciones que mencionan)
    contra las clases ya compiladas. Es más rápido, pero menos exhaustivo: un
    error en un fichero que no se recompila puede no aparecer.
- **`rain lint`: analizadores estáticos opcionales.** Ejecuta ktlint, detekt y
  pmd sobre las fuentes y agrupa los avisos por fichero, con un resumen por
  herramienta. Se configura con la sección `[lint]` de `rain.toml`
  (`tools`, `fail_on`, `type_resolution`) o con los flags `--tools`,
  `--fail-on` y `--type-resolution`. La resolución de tipos de detekt viene
  desactivada por defecto: con el compilador de Kotlin embebido provoca un
  `NullPointerException` interno (`PrimitiveTypeUtil.unsignedType`).
- **ktlint y detekt en `rain doctor`.** Aparecen como comprobaciones
  opcionales (no bloquean el estado `Ready`) y se descargan con
  `rain doctor --fix --lint` o con `rain lint --install`; quedan en
  `~/.rain/toolchain` (ktlint 1.8.0 y detekt 1.23.8).
- **Caché de dependencias preparadas.** El conjunto de AAR/JAR ya extraídos se
  guarda en `.rain-deps/.rain-deps.json` junto con el hash de sus
  coordenadas. Si las dependencias no han cambiado, la siguiente ejecución los
  reutiliza en lugar de volver a descargarlos y extraerlos: en un proyecto con
  Compose son decenas de artefactos y se ahorran entre 8 y 14 s por
  ejecución.
- **Store global de AAR/JAR entre proyectos.** Los bytes originales de cada
  dependencia descargada se guardan en `~/.rain/store/v1`, con una clave por
  repositorio y coordenada. Cada proyecto enlaza simbólicamente esos originales
  en su `.rain-deps/`, de modo que varios builds comparten una sola descarga
  sin copiarla. Al pasar de un ejemplo a otro solo se descargan las
  coordenadas nuevas (p. ej. `compose` llena el store con 72 originales y
  `liquid-glass` añade solo 3 pese a compartir Material 3). No se comparte la
  extracción preparada: el orden del classpath y las regresiones KMP se
  mantienen intactos.
- Repositorios Maven por coordenada: JitPack se consulta solo para grupos
  `com.github.*`/`io.github.*`, y `[repositories].extra` en `rain.toml` permite
  declarar repos de terceros sin afectar al resto de builds.
- Test de integración que compila y firma un APK real con una librería AndroidX
  sintética y verifica el manifiesto fusionado, la tabla de recursos y el dex
  (`internal/build/integration_test.go`).
- **Detección automática del layout plano.** `rain build` y `rain check` sin
  argumentos ya no exigen `rain.toml`: si el directorio actual tiene un
  `AndroidManifest.xml` (en la raíz o en `src/main/`), compilan con el layout
  plano estilo android2apk, igual que `rain build <dir>`.
- Aviso cuando `libs/` contiene jars sueltos además de un conjunto de
  dependencias resuelto: pueden ser restos de versiones antiguas cuyas clases
  únicas acabarían en el APK. Se siguen incluyendo, pero ya no pasa
  desapercibido.
- **Ejemplo `examples/backdrop-music` completo.** El reproductor de cristal
  pasa de una demo de dos pestañas a una app real con Inicio (recientes,
  álbumes y acceso al reproductor), Biblioteca (canciones, artistas, álbumes,
  géneros y carpetas, con búsqueda y filtros), Reproductor (portada, progreso,
  controles, cola y ecualizador real) y Configuración (audio, apariencia,
  biblioteca, reproducción y almacenamiento). Añade aleatorio, repetición,
  mini-reproductor, ajustes persistidos en `SharedPreferences`, acento
  dinámico extraído de la carátula y transiciones animadas entre páginas y al
  cambiar de canción. El README incluye una checklist con lo implementado y lo
  pendiente (servicio en segundo plano, preajustes de ecualizador, letras,
  temporizador, radio por Internet, widgets y Android Auto).
- **Dependencias `local:`.** `dependencies = ['local:foo:1.0']` lee
  `native/foo-1.0.aar` (o `.jar`) sin consultar Maven ni resolver POMs. Así un
  proyecto con un AAR propio no necesita copiarlo a mano en `.rain-deps/aars`.
- **Variantes de producto.** `[build] flavor = "github"` compila
  `app/src/<flavor>/java` y `app/src/<flavor>/res` además de `src/main`; los
  recursos de la variante sobrescriben los del main. `rain gradle` elige la
  primera variante declarada y avisa de que solo se compila esa.
- **Librerías nativas del proyecto.** `rain build` empaqueta las `.so` de
  `src/main/jniLibs/<abi>/` (o `jniLibs/<abi>/` en layout plano) y de
  `<raíz>/build/jni/<abi>/` (configurable con `[build] native_libs_dir`), con
  prioridad sobre las de los AAR. Cambiar una invalida la caché incremental.
- **Assets sin scripts externos.** `[[assets.copy]]` copia ficheros con globs
  (`**` incluido) a `assets/` antes de compilar recursos; `replace = true`
  descarta los ficheros anteriores del destino. Los assets empaquetados
  entran en el hash de recursos: ya no hay que borrar `.rain-res-hash` a mano
  tras regenerarlos. Los symlinks dentro de `assets/` se hashean por su
  destino en lugar de abrirse como ficheros.
- **Variante sin nativos.** `[build] exclude_assets` y `[build] no_native_libs`
  (o `--exclude-assets` y `--no-native-libs`) permiten generar un APK sin el
  runtime Node ni las `.so`, sin scripts que escondan carpetas ni reemplacen el
  APK firmado.
- **Compilación nativa desde Rain.** `[native] script = "native/build.sh"`
  ejecuta el script del proyecto antes de compilar, con `ANDROID_NDK_HOME`
  apuntando al NDK existente o al gestionado (`rain doctor --fix --ndk` lo
  descarga). El paso se cachea por hash de entradas y versión de NDK, y las
  `.so` resultantes se empaquetan y firman en el pipeline normal.
  `--skip-native-build` reutiliza las bibliotecas ya generadas. El hash ignora
  los directorios `build/` generados por el propio script, para que la caché no
  se invalide a sí misma.

### Rendimiento

- **Resolución de dependencias compartida.** Se resuelven todas las raíces en un
  único DFS con `visited` y caché de cadenas de parents: antes cada raíz volvía
  a descargar y parsear el subgrafo común. Las propiedades de los POM se
  sustituyen con un `strings.Replacer` reutilizable en vez de recorrer todas las
  propiedades por cada campo. Los parents con ciclos se detectan en lugar de
  no terminar.
- **Chequeo incremental lineal.** `changedSources` usa un set de fuentes
  modificadas y tokeniza cada archivo una sola vez, en vez de buscar cada
  declaración en todo el texto; `hasClassFiles` corta el recorrido en cuanto
  encuentra una clase. Sin marca de compilación se comprueban todas las fuentes.
- **Menos trabajo repetido.** La deduplicación de servicios y la detección de
  ABIs usan mapas, los globs de `rain fmt` se compilan una sola vez, los
  directorios ignorados se consultan en O(1), y el ZIP de build-tools se abre
  una sola vez. La memoria de `doctor` se lee una sola vez y las firmas de
  archivos se calculan en streaming.
- **Salida reproducible.** Los atributos de recursos se escriben en orden
  determinista y los proveedores de servicio conservan el orden de inserción.

### Corregido

- **`rain gradle` detecta módulos en la raíz.** Antes asumía `app/` si no había
  `include(...)` y traducía `include(":")` a una ruta vacía, así que los
  proyectos de un solo módulo en la raíz no se podían importar sin editar
  `settings.gradle.kts`. Ahora se prueba la raíz antes que `app/` y se conserva
  la ruta `.` del módulo raíz. También se lee `compileSdkVersion =
  "android-36"` y `targetSdk { version = release(36) }`. Las reglas de
  ProGuard de un módulo raíz ya se importan como `proguard-rules.pro` en lugar
  de `Unexpected-Keyboard/proguard-rules.pro`, que hacía fallar R8 al no
  encontrar el fichero.
- **`rain gradle` traducía `JavaVersion.VERSION_1_8` como `java_target = 1`.**
  El prefijo `1_` no es el nivel de bytecode, así que el `rain.toml` generado
  fallaba al compilar; ahora se importa como `8`. Lo mismo aplica a
  `JvmTarget.JVM_1_8`.
- **Smoke test de Windows.** Las pruebas del toolchain usan lanzadores `.cmd`
  válidos y eliminan también las copias sin extensión de `aapt2` y `zipalign`
  que puedan haber dejado versiones anteriores.
- **`rain doctor --fix` rompía aapt2 en Linux arm64.** Google solo publica
  `build-tools` para Linux x86-64, y Rain copiaba ese binario a `~/.rain/bin`,
  tapando el del sistema. Ahora solo descarga `apksigner.jar` y usa `aapt2` y
  `zipalign` nativos. Las copias x86-64 de versiones anteriores se retiran al
  iniciar el CLI, y `doctor` ejecuta `zipalign` para detectar lanzadores rotos.
- **La plantilla `completo` no compilaba en Windows.** El wrapper `kotlinc.cmd`
  hacía que `cmd.exe` partiera el classpath (`;`) y las opciones `-X=...` (`=`),
  así que kotlinc interpretaba los jars como fuentes. En Windows Rain llama
  directamente a `K2JVMCompiler` con `java.exe`, sin pasar por `cmd.exe`.
  Tampoco se pasa `-J-Dlibrary.jansi.path=/lib/jansi` cuando no existe
  `PREFIX`.
- **Los classpaths JVM usaban el separador de Unix en Windows.** `javac`,
  `kotlinc`, kapt, Detekt y PMD unían las entradas con `:` en lugar de `;`, así
  que no encontraban `android.jar` y el build fallaba. Ahora usan
  `os.PathListSeparator` en todas las invocaciones.
- **`doctor --fix` fallaba en Windows.** El toolchain intentaba extraer
  `libc++.so` del paquete de build-tools de Windows, que solo existe en el de
  Linux. Ahora `libc++.so` se usa únicamente en Linux, donde lo necesita el
  wrapper de `zipalign`.
- **`rain lint --tools pmd` funcionaba solo con PMD 7.** Rain ahora detecta la
  versión instalada y usa la sintaxis correcta: `check` y `--aux-classpath` en
  PMD 7, y los flags clásicos en PMD 6.
- **Los manifests de las librerías se quedaban con sus marcadores sin
  sustituir.** Rain sustituye los marcadores del manifest de la app
  (`${applicationId}`, `${versionName}`…) antes de fusionarlo con los de las
  librerías, pero no los del manifest ya fusionado. AndroidX Core declara el
  permiso `${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION` y
  AndroidX Startup usa `${applicationId}.androidx-startup` como autoridad, y
  aapt2 no los resuelve: el APK acababa con un permiso de nombre literal y
  el provider de Startup sin encontrar su paquete. Ahora los marcadores se
  sustituyen también después de la fusión, como hace Gradle.

- **Los alias de Compose Multiplatform vaciaban el classpath.** Al depender de
  una librería KMP como `io.github.kyant0:backdrop:2.0.1`, su metadata arrastra
  artefactos `org.jetbrains.compose.*` (`foundation-android`, `ui-android`…).
  En Android no son más que alias: publican un AAR casi vacío cuyo único
  contenido útil es la dependencia `androidx.compose.*` equivalente. Como
  comparten nombre de archivo con el AAR real, al descargarse en paralelo lo
  sobrescribían en `.rain-deps/aars`, y kotlinc fallaba con cientos de
  `unresolved reference` en `androidx.compose.*` de forma no determinista.
  Ahora `ResolveTransitive` sigue recorriendo sus POMs para descubrir AndroidX,
  pero los excluye del conjunto final y de la deduplicación
  (`isComposeMultiplatformAlias`, tests en `internal/pom/pom_test.go`).
- **Un `rain check` envenenaba el `rain build` siguiente, que empaquetaba el
  DEX viejo.** El estado de compilación se guardaba en un único fichero de
  marca (`.rain-java-hash`) que servía para dos cosas distintas: saber si las
  fuentes compilan (lo necesita `check`) y decidir si el `classes.dex` se puede
  reutilizar (lo necesita `build`). Pero `check` no genera DEX: al terminar
  escribía la marca y el `build` siguiente veía "las fuentes no han cambiado",
  reutilizaba el `classes.dex` de la compilación anterior y generaba un APK
  **con código que ya no estaba en el disco**. Se hacía visible al compilar,
  instalar y ver en el dispositivo un comportamiento antiguo sin haber
  tocado el código. Ahora hay dos marcas: `.rain-java-hash` (las fuentes
  compilan) y `.rain-dex-hash` (el DEX corresponde a esas fuentes), y solo un
  build que llega a generar el DEX escribe la segunda
  (tests en `internal/build/dexcache_test.go`).
- **Las clases de los ficheros borrados se quedaban en el DEX.** La
  compilación completa no limpiaba el directorio de objetos, así que al
  borrar o renombrar un fichero, sus clases viejas seguían ahí y se
  empaquetaban en el APK. Ahora la compilación completa empieza de cero.
- **Un APK con `classes.dex` duplicado hacía fallar la firma.** El APK base se
  reutiliza cuando los recursos no cambian, y tras empaquetarlo ya contenía
  el `classes.dex` y las librerías nativas. Al empaquetar de nuevo, esas
  entradas se copiaban *y* se añadían otra vez, así que el APK acababa con
  dos `classes.dex` y `apksigner` lo rechazaba con `Multiple ZIP entries with
  the same name: classes.dex` (reproducible con `examples/neko` al recompilar
  sin tocar los recursos). Ahora `appendDex` omite del APK base las entradas
  que va a añadir, de modo que el empaquetado es idempotente
  (tests en `internal/build/packaging_test.go`).
- **Sobrevivían artefactos de builds anteriores.** Al reutilizar el APK base se
  descartan todos los `classes*.dex`, no solo los que este build va a escribir:
  si antes había más dependencias, los DEX sobrantes se quedaban con clases
  viejas. Además solo se empaquetan las `.so` del set actual, no todo
  `.rain-deps/jni`, y cada AAR extrae las suyas en su propio subdirectorio para
  que dos dependencias con el mismo nombre (p. ej. `libc++_shared.so`) no se
  pisen al prepararse en paralelo.
- **El classpath podía contaminarse con artefactos rancios del caché.** Al
  resolver dependencias, `libraryJars()` metía en el classpath *todos* los jars
  encontrados en el caché local, no solo los del conjunto resuelto. Bastaba un
  jar antiguo con contenido distinto en el caché para que el APK cambiase entre
  builds supposedamente idénticos. Ahora, cuando hay dependencias resueltas, el
  classpath sale exclusivamente de ese conjunto. Con el fallo, el hash del APK
  de `JetIsland_Dynamic-Island-Jetpack-Compose` pasaba de
  `cac4405bc08276ded203550d1d7d3d027bec1810dc3637f011b7202109612323` a
  `5ea858fe…`; con el arreglo, el hash vuelve a ser estable.
- **La fusión de manifests dejaba prefijos sin enlazar.** Los fragmentos
  copiados de las librerías conservaban sus atributos con prefijo (por ejemplo
  `tools:node="merge"` de AndroidX Startup) pero no la declaración
  `xmlns:tools`, que solo vivía en el manifest de la librería. El manifest
  fusionado quedaba mal formado y **aapt2 rechazaba el build** con
  `unbound prefix` (reproducible con `examples/compose` y `examples/neko`).
  Ahora los namespaces que usan los fragmentos copiados se declaran en el
  elemento raíz del manifest fusionado.
- **Las variantes Android de los módulos KMP se perdían.** La búsqueda de la
  variante Android en el Gradle Module Metadata (`.module`) solo aceptaba el
  atributo `org.gradle.jvm.environment`, que no todos los módulos publican.
  `androidx.compose.material:material-icons-core:1.7.8`, por ejemplo, identifica
  su variante Android solo con `org.jetbrains.kotlin.platform.type=androidJvm`
  y con el módulo al que apunta (`material-icons-core-android`). Resultado: la
  raíz KMP se quedaba como AAR "cáscara" (sin clases) y kotlinc fallaba con
  `unresolved reference 'Icons'`. Ahora la variante Android se reconoce por
  cualquiera de los tres indicios, sin dejar de preferir la que declara el
  entorno (tests en `internal/pom/module_test.go`).
- `rain doctor` ya no mostraba la ruta de una versión como válida cuando el
  comando fallaba al ejecutarse (`runVersion`).

### Cambiado

- **Icono propio en `examples/backdrop-music`.** La app deja el icono por
  defecto del sistema y estrena un icono adaptativo vectorial (degradado
  índigo, nota musical y halo) con capa monocroma para los iconos temáticos de
  Android 13+. El README añade capturas reales de Inicio, Biblioteca y
  Reproductor.
- **Etiquetas de acción de Configuración en blanco.** En
  `examples/backdrop-music`, “Abrir” y “Escanear” dejan de usar el acento
  dinámico y pasan a blanco con una cápsula algo más opaca, para asegurar el
  contraste del texto pequeño sobre el cristal. El acento se mantiene en
  iconos, selección, progreso y escena, y su extracción queda documentada en el
  README del ejemplo.
- **El build es mucho más rápido, sobre todo con un cambio de código.** Varias
  fases dejaron de repetir trabajo en cada ejecución:
  - El cierre transitivo de dependencias se cachea por coordenadas y repos
    (`cache/.rain-resolved-*.json`), sin recorrer cientos de POMs por build.
  - Los AAR/JAR se preparan en paralelo y el conjunto extraído se reutiliza
    (`.rain-deps/.rain-deps.json`).
  - El Java generado (`R.java`, `BuildConfig.java`) se compila una vez y se
    cachea en `build/genclasses/` (`.rain-gen-hash`).
  - En debug, el DEX de dependencias se cachea en `build/dexdeps/`
    (`.rain-dex-deps-hash`) y solo se regenera si cambian los jars, `min-api`,
    `android.jar`, d8 o el propio binario. La app se dexa aparte y ocupa
    `classes.dex`; las dependencias van después como `classes2.dex`,
    `classes3.dex`… En release se mantiene la pasada única de R8.
  - d8/R8 usan un heap de 2 GB por defecto (`RAIN_JAVA_MAX_HEAP`), que evita
    minutos de GC en proyectos Compose.
  - El empaquetado evita copias intermedias y ya no conserva `aligned.apk`.

  Medido en `examples/compose`: build con cambio de código ~199 s → ~60 s;
  build frío con la red ya cacheada ~735 s → ~160–210 s; sin cambios
  ~7,7 s → ~5–9 s.
- El hash de las fuentes compiladas se guarda **después** de compilar, no
  después de generar el DEX. Así un `rain check` posterior puede saltarse el
  trabajo si el código no ha cambiado, y un `rain build` reutiliza la
  compilación en lugar de repetirla.
- `javaTarget` por defecto 17 (el mismo valor que usa AGP); se admiten 8, 11,
  17 y 21.

### Eliminado

- Código muerto: el paquete `internal/resolver` (`DownloadAAR`/
  `DownloadArtifact`, sin ningún importador) y `Project.EffectiveProperties`
  (obsoleto frente a `MergeProperties`).

## [0.1.0] - 2026-10-21

Primera versión etiquetada. Núcleo funcional: compila, firma y verifica APKs
reales de Android desde Termux/Alpine, sin Gradle ni Android Studio.

### Añadido

- CLI basada en Cobra: `init`, `build`, `clean`, `doctor`, `version`.
- `rain doctor` con motor de recomendaciones y toolchain autoprovisionado en
  `~/.rain` (Kotlin 2.4.21, R8 9.5.28, android.jar, apksigner).
- Matriz de compatibilidad JDK/R8/Kotlin/SDK (`docs/compatibilidad.md`).
- Scaffolding real de proyectos: plantilla `simple` (Java) y `completo`
  (Kotlin + Compose con AndroidX).
- Resolución de dependencias leyendo POMs de Maven (transitivas, "highest wins",
  properties y `dependencyManagement`).
- Soporte AAR completo: `classes.jar`, `res/`, `jni/<abi>/*.so`, manifest,
  `R.txt` y reglas ProGuard; fusión de recursos tipo AGP.
- Multidex y build de release con R8 real (reglas base + de AAR, `mapping.txt`,
  `apksigner verify`).
- Modo release con firma PKCS12 y soporte de keystore; APK nombrado
  `<nombre>-<versionName>-<abi>.apk` al estilo android2apk.
- Configuración completa en `rain.toml` (`[build]` con `min_sdk`, `target_sdk`,
  `version_code`, `version_name`, `application_id`, `java_target`), con
  `app.properties` como fallback.
- `BuildConfig.java` real (`DEBUG`, `APPLICATION_ID`, `BUILD_TYPE`,
  `VERSION_CODE`, `VERSION_NAME`).
- Mensaje final del build con tamaño del APK y tiempo empleado.

### Cambiado

- Plugin de Compose aplicado solo si el proyecto importa `androidx.compose`.
- Orden de compilación: Java generado (R.java/BuildConfig.java) → Kotlin → Java
  de la app, con `objDir` en el classpath de `kotlinc`.
- Dedupe global de dependencias por `group:artifact` (una sola versión, la más
  alta) para evitar clases contradictorias en el classpath.
- Si un JAR es un stub de Kotlin Multiplatform (sin `.class`), se descarga la
  variante `-jvm`.

[No publicado]: https://github.com/itskreisler/rain/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/itskreisler/rain/releases/tag/v0.1.0
