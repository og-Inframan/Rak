// Package dataimport brings a customer's existing records (customers,
// orders, bookings, products) into the app RAK built for them on
// rak-engine: files they upload (CSV, a .zip of CSVs, JSON arrays, or a
// plain pg_dump's COPY blocks) are read into tables, each table's columns
// are matched to the app's collections and fields (Propose: by their
// names, their types and their values, never by a model), the customer
// adjusts the match and sees the first rows as they would land (Preview),
// and the Runner sends the rows to the app's engine in batches
// (POST /api/_import/rows), which writes them without firing a flow's
// effects or a notification and keeps which rows it wrote, so the whole
// import can be undone (POST /api/_import/undo). The engine's half is
// engine/core/imports.go; the routes, api/internal/web/data_import.go.
package dataimport

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The limits of what is read.
const (
	// MaxUploadBytes is the most an upload's files may hold in all.
	MaxUploadBytes = 50 << 20
	// MaxTables is the most tables an upload may hold.
	MaxTables = 30
	// MaxRows is the most rows an upload's tables may hold in all.
	MaxRows = 250_000
	// MaxColumns is the most columns a table may have.
	MaxColumns = 200
	// MaxCell is the longest a cell is kept (longer is cut).
	MaxCell = 32 << 10
	// maxUnzipped is the most a .zip's files may hold once decompressed.
	maxUnzipped = 200 << 20
)

// Table is one table read from an uploaded file: its columns, and its rows
// as text, "" for an empty cell.
type Table struct {
	Name    string     `json:"name"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// ReadError is a file that could not be read, in a sentence for the
// customer.
type ReadError struct{ Msg string }

func (e *ReadError) Error() string { return e.Msg }

func readErr(format string, args ...any) error { return &ReadError{Msg: fmt.Sprintf(format, args...)} }

// Read reads one uploaded file into its tables: a CSV (or TSV) is one, a
// JSON array of objects one (an object of arrays one per key), a .zip one
// per CSV or JSON file in it, and a plain SQL dump one per COPY block.
func Read(name string, data []byte) ([]Table, error) {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := strings.ToLower(path.Ext(base))
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) && (ext == ".xlsx" || ext == ".xls" || ext == ".ods"):
		return nil, readErr("%s is a spreadsheet: save each sheet as CSV (File → Download → CSV, or Save as → CSV) and upload those.", base)
	case ext == ".xlsx" || ext == ".xls" || ext == ".ods" || ext == ".numbers":
		return nil, readErr("%s is a spreadsheet: save each sheet as CSV and upload those.", base)
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) || ext == ".zip":
		return readZip(base, data)
	case ext == ".json" || ext == ".ndjson" || ext == ".jsonl":
		return readJSON(base, data)
	case ext == ".sql" || ext == ".dump" || ext == ".pgsql":
		return readDump(base, data)
	case ext == ".csv" || ext == ".tsv" || ext == ".txt" || ext == "":
		trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")
		if len(trimmed) > 0 && (trimmed[0] == '[' || trimmed[0] == '{') && ext != ".csv" && ext != ".tsv" {
			return readJSON(base, data)
		}
		t, err := readCSV(base, data)
		if err != nil {
			return nil, err
		}
		return []Table{t}, nil
	}
	return nil, readErr("%s is not a file RAK reads: upload CSV files, a .zip of them, JSON, or a plain SQL dump.", base)
}

// tableName is a file's name without its extension.
func tableName(name string) string {
	return strings.TrimSuffix(name, path.Ext(name))
}

// readCSV reads a CSV, its delimiter the one its first line uses most of
// comma, semicolon and tab, its first row the columns' names.
func readCSV(name string, data []byte) (Table, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		data = latin1(data)
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sniffDelimiter(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = false
	t := Table{Name: tableName(name)}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return Table{}, readErr("%s could not be read as CSV at line %d: %v.", name, pe.Line, pe.Err)
			}
			return Table{}, readErr("%s could not be read as CSV.", name)
		}
		if t.Columns == nil {
			if blankRow(rec) {
				continue
			}
			t.Columns = columnNames(rec)
			if len(t.Columns) > MaxColumns {
				return Table{}, readErr("%s has %d columns: RAK reads %d at most.", name, len(t.Columns), MaxColumns)
			}
			continue
		}
		if blankRow(rec) {
			continue
		}
		t.Rows = append(t.Rows, fitRow(rec, len(t.Columns)))
		if len(t.Rows) > MaxRows {
			return Table{}, readErr("%s has more than %d rows: split it, and import the parts one after another.", name, MaxRows)
		}
	}
	if t.Columns == nil {
		return Table{}, readErr("%s is empty: it has no row of column names.", name)
	}
	return t, nil
}

// latin1 is Windows-1252 or Latin-1 text as UTF-8 (a spreadsheet saved as
// "CSV" on Windows).
func latin1(b []byte) []byte {
	var out bytes.Buffer
	for _, c := range b {
		out.WriteRune(rune(c))
	}
	return out.Bytes()
}

// sniffDelimiter is the delimiter the first line uses most, outside quotes.
func sniffDelimiter(data []byte) rune {
	line, _, _ := bufio.NewReader(bytes.NewReader(data)).ReadLine()
	counts := map[rune]int{}
	quoted := false
	for _, c := range string(line) {
		switch {
		case c == '"':
			quoted = !quoted
		case !quoted && (c == ',' || c == ';' || c == '\t' || c == '|'):
			counts[c]++
		}
	}
	best, n := ',', counts[',']
	for _, c := range []rune{'\t', ';', '|'} {
		if counts[c] > n {
			best, n = c, counts[c]
		}
	}
	return best
}

func blankRow(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// columnNames are a header row's names, trimmed, each one: an empty one
// "column_<n>", a second of a name "<name>_2".
func columnNames(rec []string) []string {
	out := make([]string, len(rec))
	seen := map[string]int{}
	for i, c := range rec {
		c = strings.TrimSpace(strings.Trim(strings.TrimSpace(c), `"`))
		if c == "" {
			c = "column_" + strconv.Itoa(i+1)
		}
		if n := seen[strings.ToLower(c)]; n > 0 {
			seen[strings.ToLower(c)] = n + 1
			c = c + "_" + strconv.Itoa(n+1)
		} else {
			seen[strings.ToLower(c)] = 1
		}
		out[i] = c
	}
	// Trailing columns with no name and no value are dropped by fitRow's
	// callers; keep the header as it is.
	return out
}

// fitRow is rec cut or padded to n cells, each trimmed of nothing but kept
// to MaxCell.
func fitRow(rec []string, n int) []string {
	out := make([]string, n)
	for i := 0; i < n && i < len(rec); i++ {
		out[i] = cut(rec[i])
	}
	return out
}

func cut(s string) string {
	if len(s) <= MaxCell {
		return s
	}
	s = s[:MaxCell]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

// readZip reads every CSV, JSON and SQL file in a .zip.
func readZip(name string, data []byte) ([]Table, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, readErr("%s could not be read as a .zip.", name)
	}
	var out []Table
	var total uint64
	files := append([]*zip.File(nil), zr.File...)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	for _, f := range files {
		base := path.Base(f.Name)
		if f.FileInfo().IsDir() || strings.HasPrefix(base, ".") || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		switch strings.ToLower(path.Ext(base)) {
		case ".csv", ".tsv", ".json", ".ndjson", ".jsonl", ".sql":
		default:
			continue
		}
		total += f.UncompressedSize64
		if total > maxUnzipped {
			return nil, readErr("%s holds more than %d MB once unzipped: upload its files in parts.", name, maxUnzipped>>20)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, readErr("%s in %s could not be read.", base, name)
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxUnzipped+1))
		rc.Close()
		if err != nil || len(b) > maxUnzipped {
			return nil, readErr("%s in %s could not be read.", base, name)
		}
		ts, err := Read(base, b)
		if err != nil {
			return nil, err
		}
		out = append(out, ts...)
	}
	if len(out) == 0 {
		return nil, readErr("%s holds no CSV or JSON file.", name)
	}
	return out, nil
}

// readJSON reads a JSON array of objects (one table), an object whose
// values are arrays of objects (one table each, by key; a Firebase or a
// "rows"/"data" export), or lines of objects (NDJSON).
func readJSON(name string, data []byte) ([]Table, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, readErr("%s could not be read as JSON: %v.", name, err)
	}
	if d.More() { // lines of objects
		items := []any{v}
		for d.More() {
			var x any
			if err := d.Decode(&x); err != nil {
				return nil, readErr("%s could not be read as JSON lines.", name)
			}
			items = append(items, x)
		}
		v = items
	}
	switch x := v.(type) {
	case []any:
		t, err := tableOfObjects(tableName(name), x)
		if err != nil {
			return nil, readErr("%s: %v", name, err)
		}
		return []Table{t}, nil
	case map[string]any:
		for _, k := range []string{"rows", "data", "records", "items"} {
			if arr, ok := x[k].([]any); ok && len(x) <= 3 {
				t, err := tableOfObjects(tableName(name), arr)
				if err != nil {
					return nil, readErr("%s: %v", name, err)
				}
				return []Table{t}, nil
			}
		}
		var out []Table
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			arr, ok := x[k].([]any)
			if !ok {
				if m, ok := x[k].(map[string]any); ok { // Firebase: id -> object
					arr = objectsByID(m)
				} else {
					continue
				}
			}
			t, err := tableOfObjects(k, arr)
			if err != nil {
				return nil, readErr("%s, %s: %v", name, k, err)
			}
			out = append(out, t)
		}
		if len(out) == 0 {
			return nil, readErr("%s holds no list of records.", name)
		}
		return out, nil
	}
	return nil, readErr("%s is not a list of records.", name)
}

// objectsByID is a map of id to object as a list of objects, the id as
// "id" where the object has none.
func objectsByID(m map[string]any) []any {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []any
	for _, k := range keys {
		obj, ok := m[k].(map[string]any)
		if !ok {
			return nil
		}
		if _, has := obj["id"]; !has {
			cp := map[string]any{"id": k}
			for kk, vv := range obj {
				cp[kk] = vv
			}
			obj = cp
		}
		out = append(out, obj)
	}
	return out
}

// tableOfObjects is a list of objects as a table: its columns every key in
// the order first met.
func tableOfObjects(name string, items []any) (Table, error) {
	t := Table{Name: name}
	index := map[string]int{}
	for _, it := range items {
		obj, ok := it.(map[string]any)
		if !ok {
			return Table{}, errors.New("it is a list of something other than records")
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys) // a decoded map has no order of its own
		for _, k := range keys {
			if _, ok := index[k]; !ok {
				index[k] = len(t.Columns)
				t.Columns = append(t.Columns, k)
			}
		}
	}
	if len(t.Columns) > MaxColumns {
		return Table{}, fmt.Errorf("it has %d fields: RAK reads %d at most", len(t.Columns), MaxColumns)
	}
	if len(items) > MaxRows {
		return Table{}, fmt.Errorf("it has more than %d records", MaxRows)
	}
	for _, it := range items {
		obj := it.(map[string]any)
		row := make([]string, len(t.Columns))
		for k, v := range obj {
			row[index[k]] = cut(cellOf(v))
		}
		t.Rows = append(t.Rows, row)
	}
	if t.Columns == nil {
		t.Columns = []string{}
	}
	return t, nil
}

// cellOf is a JSON value as a cell's text: a nested value as JSON.
func cellOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// readDump reads the COPY blocks of a plain SQL dump (pg_dump, or
// supabase db dump --data-only --use-copy): one table each, its rows
// tab-separated, \N an empty cell.
func readDump(name string, data []byte) ([]Table, error) {
	var out []Table
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var cur *Table
	rows := 0
	for sc.Scan() {
		line := sc.Text()
		if cur == nil {
			if !strings.HasPrefix(line, "COPY ") || !strings.HasSuffix(strings.TrimSpace(line), "FROM stdin;") {
				continue
			}
			t, ok := copyHeader(line)
			if !ok {
				continue
			}
			cur = &t
			continue
		}
		if line == `\.` {
			out = append(out, *cur)
			cur = nil
			continue
		}
		cells := strings.Split(line, "\t")
		row := make([]string, len(cur.Columns))
		for i := range row {
			if i < len(cells) {
				row[i] = cut(copyValue(cells[i]))
			}
		}
		cur.Rows = append(cur.Rows, row)
		if rows++; rows > MaxRows {
			return nil, readErr("%s has more than %d rows.", name, MaxRows)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, readErr("%s could not be read: %v.", name, err)
	}
	if len(out) == 0 {
		return nil, readErr("%s holds no COPY block of rows. Dump the data with pg_dump --data-only (or supabase db dump --data-only --use-copy), or export each table as CSV.", name)
	}
	return out, nil
}

// copyHeader reads `COPY public.orders (id, "customer id") FROM stdin;`.
func copyHeader(line string) (Table, bool) {
	rest := strings.TrimPrefix(line, "COPY ")
	open := strings.Index(rest, "(")
	closeAt := strings.LastIndex(rest, ")")
	if open < 0 || closeAt < open {
		return Table{}, false
	}
	name := strings.TrimSpace(rest[:open])
	parts := strings.Split(name, ".")
	for i, p := range parts {
		parts[i] = strings.Trim(p, `"`)
	}
	t := Table{Name: strings.Join(parts, ".")}
	if len(parts) == 2 && parts[0] == "public" {
		t.Name = parts[1]
	}
	for _, c := range strings.Split(rest[open+1:closeAt], ",") {
		t.Columns = append(t.Columns, strings.Trim(strings.TrimSpace(c), `"`))
	}
	return t, len(t.Columns) > 0
}

// copyValue is a COPY text value: \N empty, its escapes read.
func copyValue(s string) string {
	if s == `\N` {
		return ""
	}
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch n := s[i]; n {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case 'x':
			j := i + 1
			for j < len(s) && j < i+3 && strings.IndexByte("0123456789abcdefABCDEF", s[j]) >= 0 {
				j++
			}
			if v, err := strconv.ParseUint(s[i+1:j], 16, 8); err == nil && j > i+1 {
				b.WriteByte(byte(v))
				i = j - 1
			} else {
				b.WriteByte('x')
			}
		default:
			if n >= '0' && n <= '7' {
				j := i
				for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
					j++
				}
				v, _ := strconv.ParseUint(s[i:j], 8, 8)
				b.WriteByte(byte(v))
				i = j - 1
				continue
			}
			b.WriteByte(n)
		}
	}
	return b.String()
}

// ReadAll reads every uploaded file, each table named once (a second of a
// name "<name> (2)"), within the limits.
func ReadAll(files map[string][]byte, order []string) ([]Table, error) {
	var out []Table
	rows := 0
	seen := map[string]int{}
	for _, name := range order {
		ts, err := Read(name, files[name])
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			if n := seen[t.Name]; n > 0 {
				seen[t.Name] = n + 1
				t.Name = fmt.Sprintf("%s (%d)", t.Name, n+1)
			} else {
				seen[t.Name] = 1
			}
			rows += len(t.Rows)
			out = append(out, t)
		}
	}
	if len(out) > MaxTables {
		return nil, readErr("The files hold %d tables: RAK reads %d at a time.", len(out), MaxTables)
	}
	if rows > MaxRows {
		return nil, readErr("The files hold %d rows: RAK reads %d at a time. Import them in parts.", rows, MaxRows)
	}
	if len(out) == 0 {
		return nil, readErr("The files hold no table.")
	}
	return out, nil
}
