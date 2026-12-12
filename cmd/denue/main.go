// Copyright 2026 coreldh and contributors. Licensed under Apache-2.0.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"denue-mx/internal/denue"
)

const help = `denue · consultas del directorio de negocios de México para macOS

  demo [--json]                         Tres negocios ficticios, sin internet
  search --estado E --municipio M --giro G [--offline] [--data-dir DIR]
         [--csv | --csv-file ARCHIVO [--json]] [--page-size N]
  count --estado E --municipio M --giro G
  ficha ID                             Datos de un establecimiento
  export --input COPIA.json [--output TABLA.csv]
  auth-status                          Comprobar acceso al Llavero

Prueba rápida: denue demo
--csv-file guarda la tabla y muestra solo total y offline.
Añade --json para mostrar también los registros y las rutas.
Sin opciones de salida, search muestra el resultado completo.
Giro: clase de seis cifras, lista de clases o texto de actividad (solo search).
En línea: requiere el servicio inegi-denue en el Llavero de macOS.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "denue:", err)
		os.Exit(1)
	}
}

func sample() denue.Snapshot {
	q, _ := denue.Resolve("Chiapas", "Comitán", "621211")
	var rows []denue.Record
	for i, name := range []string{"FICTICIO Café, Ñandú", `FICTICIO "Mérida"`, "FICTICIO Comitán"} {
		rows = append(rows, denue.Record{"Id": strconv.Itoa(i + 1), "Nombre": name, "AreaGeo": "070190001", "Clase_actividad": "Ejemplo ficticio", "CLASE_ACTIVIDAD_ID": q.Giro})
	}
	return denue.Snapshot{Version: 1, Source: "synthetic", FetchedAt: "2000-01-01T00:00:00Z", Query: q, Total: len(rows), Universe: len(rows), Records: rows}
}

func connect(ctx context.Context) (*denue.Client, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("las consultas en línea requieren macOS")
	}
	return denue.New(ctx, 30*time.Second)
}

func writeTable(out io.Writer, rows []denue.Record, filename string) error {
	if filename == "" {
		return denue.WriteCSV(out, rows)
	}
	var buf bytes.Buffer
	if err := denue.WriteCSV(&buf, rows); err != nil {
		return err
	}
	if err := denue.AtomicWrite(filename, buf.Bytes()); err != nil {
		return errors.New("no se pudo guardar la tabla. Comprueba el destino, los permisos y el espacio disponible")
	}
	return nil
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(out, help)
		return err
	}
	op := args[0]
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var estado, city, activity, dir, file, input string
	var csv, offline, asJSON bool
	// An explicitly empty output path must not fall back to printing the data.
	setFile := func(value string) error {
		if strings.TrimSpace(value) == "" {
			return errors.New("ruta de salida vacía")
		}
		file = value
		return nil
	}
	page := 250
	switch op {
	case "demo":
		fs.BoolVar(&asJSON, "json", false, "")
	case "export":
		fs.StringVar(&input, "input", "", "")
		fs.Func("output", "", setFile)
	case "search", "count":
		fs.StringVar(&estado, "estado", "", "")
		fs.StringVar(&city, "municipio", "", "")
		fs.StringVar(&activity, "giro", "", "")
		if op == "search" {
			fs.BoolVar(&offline, "offline", false, "")
			fs.BoolVar(&csv, "csv", false, "")
			fs.Func("csv-file", "", setFile)
			fs.BoolVar(&asJSON, "json", false, "")
			fs.StringVar(&dir, "data-dir", "", "")
			fs.IntVar(&page, "page-size", 250, "")
		}
	case "ficha", "auth-status":
	default:
		return errors.New("comando desconocido. Consulta denue --help")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(out, help)
			return err
		}
		return errors.New("opción inválida o incompleta. Consulta denue --help")
	}
	if (op == "ficha" && fs.NArg() != 1) || (op != "ficha" && fs.NArg() != 0) {
		return errors.New("argumentos incorrectos. Consulta denue --help")
	}
	emit := json.NewEncoder(out).Encode
	switch op {
	case "demo":
		s := sample()
		if asJSON {
			return emit(s)
		}
		return writeTable(out, s.Records, "")
	case "export":
		if input == "" {
			return errors.New("falta --input")
		}
		if file != "" && samePath(input, file) {
			return errors.New("la tabla y la copia deben tener rutas distintas")
		}
		s, err := denue.Load(input, nil)
		if err != nil {
			return err
		}
		return writeTable(out, s.Records, file)
	case "auth-status":
		if _, err := connect(ctx); err != nil {
			return err
		}
		return emit(map[string]any{"service": "inegi-denue", "available": true})
	case "ficha":
		if id := fs.Arg(0); id == "" || strings.Trim(id, "0123456789") != "" {
			return errors.New("se requiere un identificador numérico")
		}
		c, err := connect(ctx)
		if err != nil {
			return err
		}
		info, err := c.Ficha(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		return emit(info)
	}
	q, err := denue.Resolve(estado, city, activity)
	if err != nil {
		return err
	}
	if op == "count" {
		if strings.Trim(q.Giro, "0123456789,") != "" {
			return errors.New("count requiere clases de seis cifras o el alias dentistas")
		}
		c, err := connect(ctx)
		if err != nil {
			return err
		}
		total := 0
		counts := map[string]int{}
		for _, class := range strings.Split(q.Giro, ",") {
			n, err := c.Count(ctx, q, class)
			if err != nil {
				return err
			}
			counts[class] = n
			total += n
		}
		return emit(map[string]any{"total": total, "by_class": counts, "query": q, "source": denue.BaseURL})
	}
	if page < 1 || page > 1000 {
		return errors.New("page-size debe estar entre 1 y 1000")
	}
	if csv && (file != "" || asJSON) {
		return errors.New("--csv no se combina con --csv-file ni --json")
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "share", "denue-mx", "snapshots")
	}
	path := denue.CachePath(dir, q)
	if file != "" && samePath(path, file) {
		return errors.New("el CSV sobrescribiría la copia local")
	}
	var snap denue.Snapshot
	if offline {
		snap, err = denue.Load(path, &q)
	} else {
		c, e := connect(ctx)
		if e != nil {
			return e
		}
		c.PageSize = page
		snap, err = c.Search(ctx, q)
		if err == nil {
			err = denue.Save(path, snap)
		}
	}
	if err != nil {
		return err
	}
	if csv {
		return writeTable(out, snap.Records, "")
	}
	if file != "" {
		if err := writeTable(out, snap.Records, file); err != nil {
			return err
		}
		if !asJSON {
			return emit(struct {
				Total   int  `json:"total"`
				Offline bool `json:"offline"`
			}{snap.Total, offline})
		}
	}
	return emit(struct {
		denue.Snapshot
		Offline bool   `json:"offline"`
		Cache   string `json:"cache_path"`
		Table   string `json:"csv_path,omitempty"`
	}{snap, offline, path, file})
}

func samePath(a, b string) bool {
	x, ex := filepath.Abs(a)
	y, ey := filepath.Abs(b)
	if ex != nil || ey != nil || strings.EqualFold(x, y) {
		return true
	}
	f, ea := os.Stat(a)
	g, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(f, g)
}
