// Package denue consulta el directorio del INEGI y exporta copias locales.
package denue

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const BaseURL = "https://www.inegi.org.mx/app/api/denue/v1/consulta"

var ErrToken = errors.New("pendiente: token en el Llavero macOS, servicio inegi-denue")
var digits = regexp.MustCompile(`^[0-9]+$`)

type Record map[string]string
type Query struct {
	Estado    string `json:"estado"`
	Municipio string `json:"municipio"`
	Giro      string `json:"giro"`
}
type Snapshot struct {
	Version   int      `json:"version"`
	Source    string   `json:"source"`
	FetchedAt string   `json:"fetched_at"`
	Query     Query    `json:"query"`
	Total     int      `json:"total"`
	Universe  int      `json:"municipal_activity_universe"`
	Records   []Record `json:"records"`
}
type Client struct {
	HTTP     *http.Client
	base     string
	token    string
	PageSize int
	Delay    time.Duration
}

// KeychainToken never puts the token in argv, an environment variable or a file.
func KeychainToken(ctx context.Context) (string, error) {
	b, e := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "inegi-denue", "-w").Output()
	if e != nil || len(strings.TrimSpace(string(b))) == 0 {
		return "", ErrToken
	}
	return strings.TrimSpace(string(b)), nil
}
func New(ctx context.Context, timeout time.Duration) (*Client, error) {
	token, e := KeychainToken(ctx)
	if e != nil {
		return nil, e
	}
	// Disable proxy inheritance and redirects: the provider requires its token in the path.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{HTTP: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: BaseURL, token: token, PageSize: 250, Delay: 250 * time.Millisecond}, nil
}
func Normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch r {
		case 'á', 'à', 'ä':
			return 'a'
		case 'é', 'è', 'ë':
			return 'e'
		case 'í', 'ì', 'ï':
			return 'i'
		case 'ó', 'ò', 'ö':
			return 'o'
		case 'ú', 'ù', 'ü':
			return 'u'
		case 'ñ':
			return 'n'
		}
		return r
	}, s)), " ")
}

var states = []string{"aguascalientes", "baja california", "baja california sur", "campeche", "coahuila de zaragoza", "colima", "chiapas", "chihuahua", "ciudad de mexico", "durango", "guanajuato", "guerrero", "hidalgo", "jalisco", "mexico", "michoacan de ocampo", "morelos", "nayarit", "nuevo leon", "oaxaca", "puebla", "queretaro", "quintana roo", "san luis potosi", "sinaloa", "sonora", "tabasco", "tamaulipas", "tlaxcala", "veracruz de ignacio de la llave", "yucatan", "zacatecas"}

func Resolve(estado, municipio, giro string) (Query, error) {
	e := Normalize(estado)
	m := Normalize(municipio)
	g := Normalize(giro)
	aliases := map[string]string{"cdmx": "09", "estado de mexico": "15", "veracruz": "30", "coahuila": "05", "michoacan": "16"}
	if v, ok := aliases[e]; ok {
		e = v
	}
	for i, s := range states {
		if e == s {
			e = fmt.Sprintf("%02d", i+1)
			break
		}
	}
	if digits.MatchString(e) {
		n, _ := strconv.Atoi(e)
		if n >= 1 && n <= 32 {
			e = fmt.Sprintf("%02d", n)
		}
	}
	if len(e) != 2 || !digits.MatchString(e) || e < "01" || e > "32" {
		return Query{}, errors.New("estado inválido: use nombre o clave 01–32")
	}
	if e == "07" && (m == "comitan" || m == "comitan de dominguez") {
		m = "019"
	}
	if e == "30" && m == "huatusco" {
		m = "071"
	}
	if digits.MatchString(m) {
		n, _ := strconv.Atoi(m)
		if n > 0 && n <= 999 {
			m = fmt.Sprintf("%03d", n)
		}
	}
	if len(m) != 3 || !digits.MatchString(m) || m == "000" {
		return Query{}, errors.New("municipio inválido: use clave de 3 dígitos; alias disponibles: Comitán y Huatusco")
	}
	if g == "" {
		return Query{}, errors.New("giro requerido: texto de actividad o clase SCIAN de 6 dígitos")
	}
	if len(g) > 160 || strings.ContainsAny(g, "/\\\r\n") {
		return Query{}, errors.New("giro inválido")
	}
	if g == "dentistas" || g == "consultorios dentales" || g == "dental" {
		g = "621211,621212"
	}
	if strings.Contains(g, ",") || digits.MatchString(g) {
		parts := strings.Split(g, ",")
		seen := map[string]bool{}
		for _, part := range parts {
			if len(part) != 6 || !digits.MatchString(part) {
				return Query{}, errors.New("cada clase SCIAN debe tener 6 dígitos")
			}
			if seen[part] {
				return Query{}, errors.New("clase SCIAN repetida")
			}
			seen[part] = true
		}
		sort.Strings(parts)
		g = strings.Join(parts, ",")
	}
	return Query{e, m, g}, nil
}
func (c *Client) get(ctx context.Context, parts ...string) ([]map[string]any, error) {
	escaped := make([]string, 0, len(parts)+1)
	for _, v := range append(parts, c.token) {
		escaped = append(escaped, url.PathEscape(v))
	}
	req, e := http.NewRequestWithContext(ctx, "GET", c.base+"/"+strings.Join(escaped, "/"), nil)
	if e != nil {
		return nil, errors.New("no se pudo crear solicitud DENUE")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "denue-mx/0.1 (read-only)")
	var data []byte
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, errors.New("consulta DENUE cancelada")
			}
			return nil, errors.New("falló la conexión DENUE; URL y token omitidos")
		}
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024+1))
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			if attempt == 2 {
				return nil, fmt.Errorf("DENUE HTTP %d tras 3 intentos", resp.StatusCode)
			}
			if e := wait(ctx, time.Duration(attempt+1)*time.Second); e != nil {
				return nil, e
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("DENUE HTTP %d; cuerpo omitido", resp.StatusCode)
		}
		if readErr != nil || len(b) > 16*1024*1024 {
			return nil, errors.New("respuesta DENUE incompleta o demasiado grande")
		}
		// Provider-controlled bodies must not echo a credential into records, cache or output.
		data = []byte(strings.ReplaceAll(string(b), c.token, "[REDACTED]"))
		break
	}
	// INEGI uses HTTP 200 for credential rejection. Cuantificar can wrap
	// the rejection in quotes inside the JSON string; BuscarEntidad does not.
	// Recognize only the observed message and never expose provider text.
	var message string
	if err := json.Unmarshal(data, &message); err == nil {
		if message == "No autorizado. Utilice una clave válida." ||
			message == `"No autorizado. Utilice una clave válida."` {
			return nil, errors.New("DENUE rechazó la credencial; revise la clave y su activación con INEGI (servicio inegi-denue)")
		}
		// Ficha can return its array encoded as a JSON string. Unwrap once,
		// then apply the same array and null checks as for a direct response.
		if len(parts) == 2 && parts[0] == "Ficha" && message != "" {
			data = []byte(strings.ReplaceAll(message, c.token, "[REDACTED]"))
		}
	}
	var rows []map[string]any
	if e := json.Unmarshal(data, &rows); e != nil {
		return nil, errors.New("DENUE devolvió una respuesta JSON inesperada; cuerpo omitido")
	}
	if rows == nil {
		return nil, errors.New("DENUE devolvió null; no se puede acreditar un resultado vacío")
	}
	return rows, nil
}
func wait(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return errors.New("consulta cancelada")
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return errors.New("consulta cancelada")
	case <-t.C:
		return nil
	}
}
func textValue(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case nil:
		return ""
	default:
		return fmt.Sprint(n)
	}
}
func (c *Client) Count(ctx context.Context, q Query, class string) (int, error) {
	rows, e := c.get(ctx, "Cuantificar", class, q.Estado+q.Municipio, "0")
	if e != nil {
		return 0, e
	}
	if len(rows) != 1 {
		return 0, errors.New("conteo DENUE inesperado; no se asume cero")
	}
	if textValue(rows[0]["AE"]) != class || textValue(rows[0]["AG"]) != q.Estado+q.Municipio {
		return 0, errors.New("conteo DENUE pertenece a otra actividad o municipio")
	}
	n, e := strconv.Atoi(textValue(rows[0]["Total"]))
	if e != nil || n < 0 {
		return 0, errors.New("conteo DENUE sin Total válido")
	}
	return n, nil
}
func (c *Client) Search(ctx context.Context, q Query) (Snapshot, error) {
	result := Snapshot{Version: 1, Source: BaseURL, FetchedAt: time.Now().UTC().Format(time.RFC3339), Query: q, Records: []Record{}}
	classes := []string{"0"}
	isClass := digits.MatchString(strings.ReplaceAll(q.Giro, ",", ""))
	if isClass {
		classes = strings.Split(q.Giro, ",")
	}
	seen := map[string]bool{}
	for _, class := range classes {
		expected, e := c.Count(ctx, q, class)
		if e != nil {
			return Snapshot{}, e
		}
		result.Universe += expected
		found := 0
		pageSize := c.PageSize
		if pageSize < 1 || pageSize > 1000 {
			return Snapshot{}, errors.New("page-size debe ser 1–1000")
		}
		for start := 1; found < expected; {
			if e := wait(ctx, c.Delay); e != nil {
				return Snapshot{}, e
			}
			end := start + pageSize - 1
			if end > expected {
				end = expected
			}
			rows, e := c.get(ctx, "BuscarAreaAct", q.Estado, q.Municipio, "0", "0", "0", "0", "0", "0", class, "0", strconv.Itoa(start), strconv.Itoa(end), "0")
			if e != nil {
				return Snapshot{}, e
			}
			if len(rows) == 0 {
				return Snapshot{}, errors.New("paginación incompleta: DENUE terminó antes del conteo")
			}
			for _, row := range rows {
				r := Record{}
				for k, v := range row {
					r[k] = textValue(v)
				}
				id := r["Id"]
				if id == "" || r["Nombre"] == "" {
					return Snapshot{}, errors.New("registro DENUE sin Id o Nombre; posible error de API")
				}
				area := r["AreaGeo"]
				if area == "" {
					area = r["CLEE"]
				}
				if !strings.HasPrefix(area, q.Estado+q.Municipio) {
					return Snapshot{}, errors.New("DENUE devolvió un registro fuera del municipio solicitado")
				}
				if class != "0" && r["CLASE_ACTIVIDAD_ID"] != class {
					return Snapshot{}, errors.New("DENUE devolvió una clase distinta de la solicitada")
				}
				if seen[id] {
					return Snapshot{}, errors.New("DENUE repitió un Id: no se acredita paginación completa")
				}
				seen[id] = true
				found++
				if isClass || strings.Contains(Normalize(r["Clase_actividad"]), q.Giro) {
					result.Records = append(result.Records, r)
				}
			}
			if found > expected {
				return Snapshot{}, errors.New("conteo y páginas DENUE no coinciden")
			}
			start += len(rows)
		}
	}
	sort.Slice(result.Records, func(i, j int) bool { return result.Records[i]["Id"] < result.Records[j]["Id"] })
	result.Total = len(result.Records)
	return result, nil
}
func (c *Client) Ficha(ctx context.Context, id string) ([]map[string]any, error) {
	if !digits.MatchString(id) {
		return nil, errors.New("Id debe ser numérico")
	}
	return c.get(ctx, "Ficha", id)
}
func CachePath(dir string, q Query) string {
	b, _ := json.Marshal(q)
	h := sha256.Sum256(b)
	return filepath.Join(dir, hex.EncodeToString(h[:16])+".json")
}
func AtomicWrite(path string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".denue-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(tmp, path)
}
func Save(path string, s Snapshot) error {
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	return AtomicWrite(path, append(b, '\n'))
}
func Load(path string, q *Query) (Snapshot, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return Snapshot{}, errors.New("copia local no disponible")
	}
	var s Snapshot
	if e = json.Unmarshal(b, &s); e != nil || s.Version != 1 || s.Records == nil || s.Total != len(s.Records) {
		return Snapshot{}, errors.New("copia local inválida")
	}
	if q != nil && s.Query != *q {
		return Snapshot{}, errors.New("la copia local pertenece a otra consulta")
	}
	return s, nil
}
func safeCell(s string) string {
	trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
	if trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + s
	}
	return s
}
func WriteCSV(w io.Writer, records []Record) error {
	cols := []string{"Id", "CLEE", "Nombre", "Razon_social", "Clase_actividad", "CLASE_ACTIVIDAD_ID", "Estrato", "Telefono", "Correo_e", "Sitio_internet", "Tipo_vialidad", "Calle", "Num_Exterior", "Num_Interior", "Colonia", "CP", "Ubicacion", "AreaGeo", "Latitud", "Longitud", "Fecha_Alta"}
	c := csv.NewWriter(w)
	if e := c.Write(cols); e != nil {
		return e
	}
	for _, r := range records {
		row := make([]string, len(cols))
		for i, col := range cols {
			row[i] = safeCell(r[col])
		}
		if e := c.Write(row); e != nil {
			return e
		}
	}
	c.Flush()
	return c.Error()
}
