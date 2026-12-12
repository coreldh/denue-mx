package denue

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testToken = "NONSECRET_TEST_PLACEHOLDER"

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Client{HTTP: s.Client(), base: s.URL, token: testToken, PageSize: 2}
}
func record(id, class string) map[string]any {
	return map[string]any{"Id": id, "Nombre": "FICTICIO CONSULTORIO " + id, "AreaGeo": "070190001", "CLASE_ACTIVIDAD_ID": class, "Clase_actividad": "Consultorios dentales del sector privado", "Telefono": "=HYPERLINK(\"malicious\")"}
}
func TestSearchPaginationLocalCopyAndCSV(t *testing.T) {
	var pages []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if p[len(p)-1] != testToken {
			t.Error("token absent")
		}
		if p[0] == "Cuantificar" {
			n := "3"
			if p[1] == "621212" {
				n = "0"
			}
			json.NewEncoder(w).Encode([]map[string]string{{"AE": p[1], "AG": p[2], "Total": n}})
			return
		}
		if len(p) != 15 {
			t.Errorf("wrong path: %d segments", len(p))
			w.WriteHeader(400)
			return
		}
		pages = append(pages, p[11]+"-"+p[12])
		rows := []map[string]any{record("3", "621211")}
		if p[11] == "1" {
			rows = []map[string]any{record("1", "621211"), record("2", "621211")}
		}
		json.NewEncoder(w).Encode(rows)
	})
	q, e := Resolve("Chiapas", "Comitán", "consultorios dentales")
	if e != nil {
		t.Fatal(e)
	}
	s, e := c.Search(context.Background(), q)
	if e != nil {
		t.Fatal(e)
	}
	if s.Total != 3 || s.Universe != 3 || strings.Join(pages, ",") != "1-2,3-3" {
		t.Fatalf("total=%d universe=%d pages=%v", s.Total, s.Universe, pages)
	}
	path := CachePath(t.TempDir(), q)
	if e = Save(path, s); e != nil {
		t.Fatal(e)
	}
	loaded, e := Load(path, &q)
	if e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Error("cache must be private")
	}
	var out bytes.Buffer
	if e = WriteCSV(&out, loaded.Records); e != nil {
		t.Fatal(e)
	}
	rows, e := csv.NewReader(&out).ReadAll()
	if e != nil || len(rows) != 4 {
		t.Fatalf("CSV rows %d err %v", len(rows), e)
	}
	if !strings.HasPrefix(rows[1][7], "'=") {
		t.Errorf("formula not neutralized: %q", rows[1][7])
	}
	b, _ := os.ReadFile(path)
	if bytes.Contains(b, []byte(testToken)) {
		t.Fatal("token persisted")
	}
}
func TestSearchRejectsIncompleteDuplicateAndWrongArea(t *testing.T) {
	for _, kind := range []string{"incomplete", "duplicate", "area", "class", "api-error"} {
		t.Run(kind, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "Cuantificar") {
					fmt.Fprint(w, `[{"AE":"621211","AG":"07019","Total":"2"}]`)
					return
				}
				row := record("1", "621211")
				rows := []map[string]any{row, row}
				switch kind {
				case "incomplete":
					rows = nil
				case "area":
					row["AreaGeo"] = "30071"
				case "class":
					row["CLASE_ACTIVIDAD_ID"] = "621212"
				case "api-error":
					rows = []map[string]any{{"Error": "TOKEN " + testToken}}
				}
				json.NewEncoder(w).Encode(rows)
			})
			q, _ := Resolve("07", "019", "621211")
			_, e := c.Search(context.Background(), q)
			if e == nil {
				t.Fatal("incorrectly accepted incomplete or invalid result")
			}
			if strings.Contains(e.Error(), testToken) {
				t.Fatal("token leaked")
			}
		})
	}
}
func TestCountRejectsErrorAndWrongScope(t *testing.T) {
	for _, body := range []string{`[{"Error":"bad token"}]`, `[]`, `null`, `[{"AE":"621211","AG":"30071","Total":"0"}]`, `[{"AE":"621211","AG":"07019","Total":"-1"}]`, `<html>error</html>`} {
		t.Run(body, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
			q, _ := Resolve("07", "019", "621211")
			if _, e := c.Count(context.Background(), q, "621211"); e == nil {
				t.Fatal("count falsely succeeded")
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTransportErrorsNeverLeakToken(t *testing.T) {
	c := &Client{base: BaseURL, token: testToken, HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) { return nil, fmt.Errorf("failed %s", r.URL) })}}
	_, e := c.Ficha(context.Background(), "123")
	if e == nil || strings.Contains(e.Error(), testToken) || strings.Contains(e.Error(), "https://") {
		t.Fatalf("unsafe error %v", e)
	}
}
func TestResponseCannotEchoTokenIntoCache(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{{"Id": "1", "Nombre": testToken}})
	})
	rows, e := c.Ficha(context.Background(), "1")
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(rows)
	if bytes.Contains(b, []byte(testToken)) {
		t.Fatal("token echoed")
	}
}
func TestResolve(t *testing.T) {
	for _, q := range [][3]string{{"Chiapas", "Comitán", "dentistas"}, {"07", "19", "621211"}, {"Veracruz", "Huatusco", "panaderías"}} {
		if _, e := Resolve(q[0], q[1], q[2]); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range [][3]string{{"33", "019", "dentistas"}, {"07", "000", "dental"}, {"07", "019", "6212"}, {"07", "019", ""}, {"07", "019", "x/y"}, {"07", "Comitán desconocido", "dental"}} {
		if _, e := Resolve(q[0], q[1], q[2]); e == nil {
			t.Fatalf("invalid accepted %v", q)
		}
	}
}
func TestCacheRejectsCorruptionAndWrongQuery(t *testing.T) {
	dir := t.TempDir()
	q, _ := Resolve("07", "019", "621211")
	p := filepath.Join(dir, "x.json")
	os.WriteFile(p, []byte(`{"version":1,"total":0,"records":null}`), 0600)
	if _, e := Load(p, nil); e == nil {
		t.Fatal("null accepted")
	}
	s := Snapshot{Version: 1, Query: q, Records: []Record{}, Total: 0}
	if e := Save(p, s); e != nil {
		t.Fatal(e)
	}
	q.Giro = "621212"
	if _, e := Load(p, &q); e == nil {
		t.Fatal("wrong query accepted")
	}
}
func TestCancellationAndHTTPErrorRedaction(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403); fmt.Fprint(w, testToken) })
	_, e := c.Ficha(context.Background(), "1")
	if e == nil || strings.Contains(e.Error(), testToken) {
		t.Fatal("unsafe HTTP error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = wait(ctx, 1); e == nil {
		t.Fatal("cancellation ignored")
	}
}
func TestCSVWhitespaceFormulaAndQuotedNames(t *testing.T) {
	var b bytes.Buffer
	err := WriteCSV(&b, []Record{{"Nombre": "Clínica, \"Árbol\"", "Telefono": "\t =1+1", "Longitud": "-92.1"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, e := csv.NewReader(&b).ReadAll()
	if e != nil || rows[1][2] != "Clínica, \"Árbol\"" || !strings.HasPrefix(rows[1][7], "'") {
		t.Fatalf("CSV failed %v %v", rows, e)
	}
}

// INEGI returned HTTP 200 and a JSON string containing quoted rejection text.
// The fixture preserves that wire shape, without any real credential.
func TestCredentialRejectionJSON(t *testing.T) {
	for _, body := range []string{
		`"\"No autorizado. Utilice una clave válida.\""`,
		`"No autorizado. Utilice una clave válida."`,
	} {
		t.Run(body, func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				fmt.Fprint(w, body)
			})
			q, _ := Resolve("07", "019", "dentistas")
			snapshot, err := c.Search(context.Background(), q)
			if err == nil || err.Error() != "DENUE rechazó la credencial; revise la clave y su activación con INEGI (servicio inegi-denue)" {
				t.Fatalf("expected clear credential rejection, got %v", err)
			}
			if calls != 1 || snapshot.Records != nil || snapshot.Total != 0 {
				t.Fatal("rejection must stop before pages and return no snapshot")
			}
			if strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), body) || strings.Contains(err.Error(), c.base) {
				t.Fatal("credential, provider body or URL leaked")
			}
		})
	}
}

func TestUnknownJSONStringsRemainRejected(t *testing.T) {
	for _, body := range []string{`"unrecognized provider failure"`, `"No autorizado. OTHER ` + testToken + `"`, `{"message":"No autorizado. Utilice una clave válida."}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		_, err := c.Count(context.Background(), Query{Estado: "07", Municipio: "019"}, "621211")
		if err == nil || err.Error() != "DENUE devolvió una respuesta JSON inesperada; cuerpo omitido" {
			t.Fatalf("unknown response accepted or exposed: %v", err)
		}
	}
}

func TestFichaResponseFormats(t *testing.T) {
	const direct = `[{"Id":"123","Nombre":"FICTICIO Café \"Ñandú\""}]`
	wrapped, err := json.Marshal(direct)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, body string }{
		{"direct", direct},
		{"wrapped", string(wrapped)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, tc.body)
			})
			rows, err := c.Ficha(context.Background(), "123")
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0]["Id"] != "123" || rows[0]["Nombre"] != `FICTICIO Café "Ñandú"` {
				t.Fatal("unexpected ficha after decoding")
			}
		})
	}
}

func TestFichaRejectsInvalidEnvelopes(t *testing.T) {
	for _, inner := range []string{`"[]"`, "null", `{"error":"hidden"}`, "[broken", "unknown " + testToken} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(inner)
		})
		rows, err := c.Ficha(context.Background(), "123")
		if rows != nil || err == nil || strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), testToken) {
			t.Fatal("invalid ficha accepted or provider text exposed")
		}
	}
}

func TestWrappedArraysOnlyForFicha(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode("[]")
	})
	for _, op := range []string{"Cuantificar", "BuscarAreaAct"} {
		if rows, err := c.get(context.Background(), op, "123"); err == nil || rows != nil {
			t.Fatalf("%s unexpectedly accepted a wrapped list", op)
		}
	}
}
