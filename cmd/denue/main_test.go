package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"denue-mx/internal/denue"
)

func invoke(t *testing.T, args ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := run(context.Background(), args, &b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDemoAndExport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	expected := invoke(t, "demo")
	rows, err := csv.NewReader(bytes.NewReader(expected)).ReadAll()
	if err != nil || len(rows) != 4 || len(rows[0]) != 21 || rows[1][2] != "FICTICIO Café, Ñandú" || rows[2][2] != `FICTICIO "Mérida"` {
		t.Fatalf("tabla: %v %v", rows, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal("demo debe funcionar sin crear una caché")
	}
	data := invoke(t, "demo", "--json")
	var s denue.Snapshot
	if json.Unmarshal(data, &s) != nil || s.Source != "synthetic" || s.Total != 3 {
		t.Fatal("ejemplo sin identificar")
	}
	src := filepath.Join(dir, "ejemplo.json")
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := invoke(t, "export", "--input", src); !bytes.Equal(expected, got) {
		t.Fatal("exportación distinta")
	}
	dst := filepath.Join(dir, "tabla.csv")
	invoke(t, "export", "--input", src, "--output", dst)
	checkFile(t, dst, expected)
	if run(context.Background(), []string{"export", "--input", src, "--output", src}, io.Discard) == nil {
		t.Fatal("aceptó sobrescribir la copia")
	}
	checkFile(t, src, data)
}
func checkFile(t *testing.T, path string, expect []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, expect) {
		t.Fatalf("archivo distinto: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("se esperaba archivo privado")
	}
}

func TestExactOfflineQuery(t *testing.T) {
	dir := t.TempDir()
	s := sample()
	path := denue.CachePath(dir, s.Query)
	if err := denue.Save(path, s); err != nil {
		t.Fatal(err)
	}
	args := []string{"search", "--offline", "--estado", "Chiapas", "--municipio", "Comitán", "--giro", "621211", "--data-dir", dir}
	expected := invoke(t, "demo")
	if !bytes.Equal(invoke(t, append(args, "--csv")...), expected) {
		t.Fatal("CSV distinto")
	}
	file := filepath.Join(dir, "salida.csv")
	data := invoke(t, append(args, "--csv-file", file)...)
	checkFile(t, file, expected)
	var result struct {
		Total   int
		Offline bool
	}
	if json.Unmarshal(data, &result) != nil || !result.Offline || result.Total != 3 {
		t.Fatal("faltan metadatos")
	}
	if run(context.Background(), append(args, "--csv-file", path), io.Discard) == nil {
		t.Fatal("se permitió sobrescribir la copia")
	}
	if _, err := denue.Load(path, &s.Query); err != nil {
		t.Fatal(err)
	}
	args[5] = "020"
	if run(context.Background(), args, io.Discard) == nil {
		t.Fatal("no se rechazó la búsqueda sin copia")
	}
}

func TestRejectBeforeConnecting(t *testing.T) {
	for _, args := range [][]string{
		{"search", "--token", "EXAMPLE_ONLY"}, {"demo", "--deliver", "EXAMPLE_ONLY"},
		{"auth-status", "--token=EXAMPLE_ONLY"}, {"ficha", "EXAMPLE_ONLY"},
		{"count", "--estado", "07", "--municipio", "019", "--giro", "café"},
		{"search", "--estado", "07", "--municipio", "019", "--giro", "621211", "--page-size", "0"},
		{"search", "--estado", "07", "--municipio", "019", "--giro", "621211", "--csv", "--csv-file", "x"},
		{"search", "--giro", "dental"}, {"export"}, {"otra-cosa"},
	} {
		var b bytes.Buffer
		err := run(context.Background(), args, &b)
		if err == nil || b.Len() != 0 || strings.Contains(err.Error(), "EXAMPLE_ONLY") {
			t.Fatalf("rechazo incorrecto para %s", args[0])
		}
	}
}

func TestPrivateCSVFile(t *testing.T) {
	dir := t.TempDir()
	s := sample()
	s.Records[0]["Correo_e"] = "negocio@example.invalid"
	s.Records[0]["Extra"] = "solo en la copia"
	path := denue.CachePath(dir, s.Query)
	if err := denue.Save(path, s); err != nil {
		t.Fatal(err)
	}
	args := []string{"search", "--offline", "--estado", "07", "--municipio", "019", "--giro", "621211", "--data-dir", dir}
	file := filepath.Join(dir, "tablas", "consulta.csv")
	save := append(args, "--csv-file", file)
	t.Run("summary", func(t *testing.T) {
		out := invoke(t, save...)
		var summary map[string]any
		if json.Unmarshal(out, &summary) != nil || len(summary) != 2 || summary["total"] != float64(3) || summary["offline"] != true {
			t.Fatal("la salida debe incluir solo total y offline")
		}
		want := invoke(t, append(args, "--csv")...)
		if !bytes.Contains(want, []byte("negocio@example.invalid")) {
			t.Fatal("falta el contacto ficticio en la tabla")
		}
		checkFile(t, file, want)
		if info, err := os.Stat(filepath.Dir(file)); err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("la carpeta nueva debe ser privada")
		}
	})
	t.Run("explicit JSON", func(t *testing.T) {
		var full struct {
			denue.Snapshot
			Cache string `json:"cache_path"`
			File  string `json:"csv_path"`
		}
		out := invoke(t, append(save, "--json")...)
		if json.Unmarshal(out, &full) != nil || full.Cache != path || full.File != file ||
			len(full.Records) != 3 || full.Records[0]["Extra"] != s.Records[0]["Extra"] {
			t.Fatal("la salida completa debe conservar los datos y las rutas")
		}
		checkFile(t, file, invoke(t, append(args, "--csv")...))
	})
	t.Run("errors", func(t *testing.T) {
		for _, opts := range [][]string{
			{"--csv-file", dir},
			{"--csv-file="},
			{"--csv", "--json"},
			{"--csv", "--csv-file", file},
		} {
			var out bytes.Buffer
			err := run(context.Background(), append(args, opts...), &out)
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), dir) {
				t.Fatal("no se debe mostrar un resumen, datos o rutas al fallar")
			}
		}
	})
}

func TestExportPrivateOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ejemplo.json")
	if err := denue.Save(path, sample()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "tabla.csv")
	if out := invoke(t, "export", "--input", path, "--output", file); len(out) != 0 {
		t.Fatal("export no debe imprimir la tabla al guardarla")
	}
	checkFile(t, file, invoke(t, "demo"))
	var out bytes.Buffer
	if err := run(context.Background(), []string{"export", "--input", path, "--output="}, &out); err == nil || out.Len() != 0 {
		t.Fatal("una ruta vacía no debe imprimir la tabla")
	}
}
