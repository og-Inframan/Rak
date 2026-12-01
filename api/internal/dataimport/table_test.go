package dataimport

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadCSVAsSpreadsheetsWriteThem(t *testing.T) {
	// Supabase's table editor: quoted, comma-separated, a header row.
	supabase := "id,full_name,phone,email,created_at\n" +
		`"3f1c2b9e-1d2a-4c5e-9f00-0a1b2c3d4e5f","Asha Rao","+91 98765 43210","asha@example.in","2025-01-15 10:23:45.123456+00"` + "\n" +
		`"7a2b9c10-2222-4c5e-9f00-0a1b2c3d4e5f","Ravi, Jr.","9123456789","","2025-02-01 08:00:00+00"` + "\n\n"
	ts, err := Read("profiles_rows.csv", []byte(supabase))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].Name != "profiles_rows" || strings.Join(ts[0].Columns, "|") != "id|full_name|phone|email|created_at" {
		t.Fatalf("table %+v", ts)
	}
	if len(ts[0].Rows) != 2 || ts[0].Rows[1][1] != "Ravi, Jr." {
		t.Fatalf("rows %q", ts[0].Rows)
	}
	// Excel in India: a BOM, semicolons, a header with a name twice and none.
	excel := "\xef\xbb\xbfName;Mobile;Name;;Amount\r\nMeera;98200 00001;M;x;\"₹1,250.00\"\r\n"
	ts, err = Read("Customers.csv", []byte(excel))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ts[0].Columns, "|"); got != "Name|Mobile|Name_2|column_4|Amount" {
		t.Fatalf("columns %s", got)
	}
	if ts[0].Rows[0][4] != "₹1,250.00" {
		t.Fatalf("row %q", ts[0].Rows[0])
	}
	// A tab-separated file, and a short row padded.
	ts, err = Read("visits.tsv", []byte("a\tb\tc\n1\t2\n"))
	if err != nil || len(ts[0].Rows[0]) != 3 || ts[0].Rows[0][2] != "" {
		t.Fatalf("%+v %v", ts, err)
	}
}

func TestReadJSONExports(t *testing.T) {
	ts, err := Read("orders.json", []byte(`[{"id": 7, "total": 450.5, "paid": true, "items": [{"sku": "a"}]}, {"id": 8, "note": null}]`))
	if err != nil {
		t.Fatal(err)
	}
	tb := ts[0]
	if strings.Join(tb.Columns, ",") != "id,items,paid,total,note" || tb.Rows[0][0] != "7" || tb.Rows[0][2] != "true" ||
		tb.Rows[0][1] != `[{"sku":"a"}]` || tb.Rows[1][4] != "" {
		t.Fatalf("%+v", tb)
	}
	// Firebase's export: collections of objects by id.
	ts, err = Read("export.json", []byte(`{"customers": {"c1": {"name": "Asha"}, "c2": {"name": "Ravi"}}, "orders": [{"id": "o1", "customer": "c1"}]}`))
	if err != nil || len(ts) != 2 || ts[0].Name != "customers" || ts[0].Rows[1][indexOf(ts[0].Columns, "id")] != "c2" {
		t.Fatalf("%+v %v", ts, err)
	}
	// Lines of objects.
	ts, err = Read("log.jsonl", []byte("{\"a\":1}\n{\"a\":2}\n"))
	if err != nil || len(ts[0].Rows) != 2 {
		t.Fatalf("%+v %v", ts, err)
	}
}

func TestReadAZipOfCSVs(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"export/customers.csv":      "id,name\n1,Asha\n",
		"export/orders.csv":         "id,customer_id\n9,1\n",
		"__MACOSX/export/._x.csv":   "junk",
		"export/README.txt":         "not data",
		"export/.hidden/notes.csv":  "a\n1\n",
		"export/sub/categories.csv": "slug\nsweets\n",
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	ts, err := Read("export.zip", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tb := range ts {
		names = append(names, tb.Name)
	}
	if strings.Join(names, ",") != "notes,customers,orders,categories" {
		t.Fatalf("tables %v", names)
	}
}

func TestReadAPlainDumpsCopyBlocks(t *testing.T) {
	dump := `--
-- PostgreSQL database dump
--
SET statement_timeout = 0;

COPY auth.users (id, email, phone, raw_user_meta_data) FROM stdin;
11111111-1111-1111-1111-111111111111	asha@example.in	919876543210	{"full_name": "Asha"}
\.

COPY public.orders (id, "customer id", note, amount) FROM stdin;
1	11111111-1111-1111-1111-111111111111	Two\tlines\nhere	\N
\.
`
	ts, err := Read("backup.sql", []byte(dump))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 || ts[0].Name != "auth.users" || ts[1].Name != "orders" || ts[1].Columns[1] != "customer id" {
		t.Fatalf("%+v", ts)
	}
	if ts[1].Rows[0][2] != "Two\tlines\nhere" || ts[1].Rows[0][3] != "" {
		t.Fatalf("row %q", ts[1].Rows[0])
	}
	if _, err := Read("schema.sql", []byte("CREATE TABLE x (a int);")); err == nil {
		t.Fatal("a dump of no rows was read")
	}
}

func TestReadRefusesWhatItCannotRead(t *testing.T) {
	var re *ReadError
	for name, data := range map[string]string{
		"Customers.xlsx": "PK\x03\x04 a spreadsheet",
		"photo.png":      "\x89PNG",
		"empty.csv":      "\n\n",
		"bad.json":       "{not json",
		"list.json":      "[1, 2]",
	} {
		if _, err := Read(name, []byte(data)); !errors.As(err, &re) {
			t.Errorf("%s: %v, want a ReadError", name, err)
		}
	}
	if _, err := Read("Customers.xlsx", []byte("PK\x03\x04")); err == nil || !strings.Contains(err.Error(), "save each sheet as CSV") {
		t.Fatalf("a spreadsheet: %v", err)
	}
}

func TestReadAllNamesEachTableOnce(t *testing.T) {
	ts, err := ReadAll(map[string][]byte{"a/orders.csv": []byte("x\n1\n"), "b/orders.csv": []byte("y\n2\n")}, []string{"a/orders.csv", "b/orders.csv"})
	if err != nil || ts[0].Name != "orders" || ts[1].Name != "orders (2)" {
		t.Fatalf("%+v %v", ts, err)
	}
}

func TestTablesKeptAsTheyWere(t *testing.T) {
	in := Table{Name: "x", Columns: []string{"a"}, Rows: [][]string{{"₹1"}, {""}}}
	b, err := EncodeTable(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeTable(b)
	if err != nil || out.Name != "x" || out.Rows[0][0] != "₹1" || len(out.Rows) != 2 {
		t.Fatalf("%+v %v", out, err)
	}
}
