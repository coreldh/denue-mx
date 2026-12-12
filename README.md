# DENUE para macOS

Busca establecimientos de México por actividad y municipio. Guarda una copia y abre los resultados en una hoja de cálculo. Puedes probar el flujo completo de exportación con tres establecimientos ficticios antes de configurar el acceso al INEGI.

## Prueba sin cuenta

Requisitos para compilar: macOS y [Go](https://go.dev/dl/) 1.26.10 o posterior. La herramienta usa únicamente la biblioteca estándar. Desde la carpeta descomprimida, abre Terminal y ejecuta lo siguiente.

```sh
GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 go build -trimpath -buildvcs=false -o denue ./cmd/denue
./denue --help
./denue demo > ejemplo.csv
```

Abre `ejemplo.csv` como texto UTF-8 separado por comas. Debes ver tres filas de datos y una de encabezados. La primera fila contiene «FICTICIO Café, Ñandú» dentro de una sola celda. Los registros identifican una simulación y no contienen contactos reales.

Para practicar cómo volver a exportar una copia, ejecuta lo siguiente.

```sh
./denue demo --json > ejemplo.json
./denue export --input ejemplo.json --output otra-tabla.csv
cmp ejemplo.csv otra-tabla.csv
```

Si las dos tablas coinciden, `cmp` termina sin imprimir diferencias. La demostración no requiere conexión, no consulta el Llavero y no modifica la caché de búsquedas.

## Consultas reales opcionales

Se necesita acceso individual a la [API del DENUE](https://www.inegi.org.mx/servicios/api_denue.html), el servicio de consulta del INEGI. El cliente espera una contraseña de tipo genérico en el Llavero de macOS, con el nombre de servicio `inegi-denue`. Configúrala en Acceso a Llaveros. No pegues tu clave en la terminal, archivos de configuración ni mensajes de soporte. `auth-status` comprueba si el sistema puede proporcionar la clave. Solo una consulta al servicio permite saber si está vigente.

El siguiente ejemplo guarda la tabla en una carpeta personal fuera del código. Elige una ruta nueva si ya tienes una tabla con ese nombre.

```sh
./denue auth-status
./denue count --estado 07 --municipio 019 --giro 621211
./denue search --estado Chiapas --municipio Comitán --giro 621211 --csv-file "$HOME/Tablas-DENUE/consultorios.csv"
```

El código 621211 corresponde a consultorios dentales del sector privado. `dentistas` combina 621211 y 621212. Para varias clases del Sistema de Clasificación Industrial de América del Norte (SCIAN), sepáralas con comas sin espacios. `search` también admite texto de actividad como «panificación». Esa modalidad consulta el municipio completo y filtra el campo de actividad, por lo que puede tardar más.

Los estados aceptan nombre o clave. Para municipios utiliza la clave de tres cifras. También se reconocen Comitán de Domínguez o Comitán en Chiapas y Huatusco en Veracruz. Los resultados abarcan el municipio completo, incluidas localidades fuera de la cabecera.

## Reutilizar y exportar

Después de la consulta anterior, puedes crear otra tabla sin conectarte al INEGI.

```sh
./denue search --estado 07 --municipio 019 --giro 621211 --offline --csv-file "$HOME/Tablas-DENUE/copia.csv"
```

Al guardar con `--csv-file`, la terminal muestra solo el total y si usaste una copia local. Por ejemplo, `{"total":3,"offline":true}` indica tres establecimientos leídos sin conexión. La tabla conserva los datos.

**Cambio para scripts.** Si tu programa leía los registros y las rutas al guardar, añade `--json` a `--csv-file ARCHIVO` para recuperar la salida anterior. El resultado completo incluye los registros, la fecha de consulta y las rutas. Evita esa opción en terminales compartidas o con registros automáticos.

- Sin opciones de salida, `search` muestra el resultado completo en JSON. Con `--csv` imprime la tabla. Usa `--csv` por separado.
- Para convertir una copia existente sin imprimirla, usa `export --input RUTA.json --output RUTA.csv`. Si omites `--output`, la tabla aparece en la terminal.
- `ficha ID` muestra los datos de un establecimiento en línea. `count` obtiene conteos por clase. Ninguno guarda una búsqueda para reutilizarla sin conexión.

### Privacidad de las consultas

Las búsquedas en línea guardan una copia en `~/.local/share/denue-mx/snapshots/`. Puede contener teléfonos, correos, ubicaciones y campos adicionales a los de la tabla. Cambia la carpeta con `--data-dir` y usa la misma carpeta y consulta al trabajar sin conexión. Otra búsqueda equivalente reemplaza la copia. Las copias no caducan automáticamente.

Guarda los datos reales fuera de carpetas compartidas y del repositorio. Usa `--csv-file` o `--output` para guardar en disco. El programa reserva el archivo y las carpetas nuevas para tu usuario. Conserva los permisos de las carpetas que ya existen. Estos permisos no cifran los datos. Si usas `>`, la terminal controla los permisos y otros usuarios podrían leer el archivo. Usa rutas nuevas para evitar sustituir tablas anteriores.

La tabla conserva 21 columnas. Para reducir la interpretación de fórmulas, el exportador antepone una comilla simple a campos que empiezan por determinados signos, incluidos los valores negativos. Importa los identificadores como texto para conservar ceros iniciales.

## Pruebas y límites

```sh
sh scripts/verify.sh
```

Las pruebas usan datos inventados y un servidor local de prueba. No necesitan una clave ni hacen consultas al INEGI. Un resultado correcto comprueba el funcionamiento local. La disponibilidad del servicio y la cobertura de un municipio se comprueban por separado.

## Procedencia

Fuente de las consultas en línea: INEGI, Directorio Estadístico Nacional de Unidades Económicas (DENUE). [Servicio](https://www.inegi.org.mx/servicios/api_denue.html) · [Condiciones de uso](https://www.inegi.org.mx/inegi/terminos.html). El filtrado, la selección de columnas y la exportación son transformaciones del cliente independiente. No existe aval del INEGI. La fecha de consulta puede diferir de la fecha de actualización del directorio. Cita la fuente y la fecha que correspondan cuando reutilices los resultados.

El código se distribuye bajo [Apache 2.0](LICENSE). Consulta [NOTICE](NOTICE) para conocer los créditos. Esta licencia corresponde al código del cliente. Los datos del directorio conservan sus condiciones de uso.
