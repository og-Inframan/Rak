package core

import (
	"context"
	"encoding/csv"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
)

func TestCSVTextGuardsFormulas(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "",
		"Tanya Agency":            "Tanya Agency",
		"=HYPERLINK(\"x\",\"y\")": "'=HYPERLINK(\"x\",\"y\")",
		"+cmd|' /C calc'!A0":      "'+cmd|' /C calc'!A0",
		"-2+3+cmd|' /C calc'!A0":  "'-2+3+cmd|' /C calc'!A0",
		"@SUM(A1:A2)":             "'@SUM(A1:A2)",
		"\t=1":                    "'\t=1",
		"+918171516616":           "+918171516616", // a phone is a number, not a formula
		"-20.00":                  "-20.00",
		"5 x Bisleri Water (1 L)": "5 x Bisleri Water (1 L)",
	} {
		if got := csvText(in); got != want {
			t.Errorf("csvText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCSVCells(t *testing.T) {
	e := &Engine{App: &spec.App{Timezone: "Asia/Kolkata"}}
	at := time.Date(2026, 11, 28, 18, 45, 0, 0, time.UTC) // 00:15 on the 29th in Kolkata
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, ""},
		{int64(5), "5"},
		{float64(100), "100.00"},
		{float64(40.5), "40.50"},
		{true, "true"},
		{at, "2026-11-29 00:15:00"},
		{[]any{"a", int64(2)}, "a; 2"},
		{"=1+1", "'=1+1"},
	} {
		if got := e.csvCell(c.in); got != c.want {
			t.Errorf("csvCell(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSafeFileName(t *testing.T) {
	for in, want := range map[string]string{
		"orders-2026-11-01-to-2026-11-28.csv": "orders-2026-11-01-to-2026-11-28.csv",
		"a\"b\r\nc.csv":                       "a-b--c.csv",
		"../../etc/passwd":                    "etc-passwd",
		"":                                    "orders.csv",
	} {
		if got := safeFileName(in, "orders"); got != want {
			t.Errorf("safeFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportRange(t *testing.T) {
	e := &Engine{App: &spec.App{Timezone: "Asia/Kolkata"}}
	x := &spec.Export{Range: spec.Range{Field: "created_at", MaxDays: 366, Message: "Choose a from and a to date, the first not after the second."}}
	zone := e.appZone()
	for _, c := range []struct {
		from, to any
		ok       bool
		msg      string
		field    string
	}{
		{"2026-11-28", "2026-11-28", true, "", ""},
		{"2026-01-01", "2026-12-31", true, "", ""},
		{"2025-11-28", "2026-11-29", true, "", ""}, // 366 days
		{"2025-11-28", "2026-11-30", false, "Choose a range of one year or less.", "to"},
		{"2026-11-28", "2020-01-01", false, x.Range.Message, "to"},
		{nil, "2026-11-28", false, x.Range.Message, "from"},
		{"28/11/2026", "2026-11-28", false, x.Range.Message, "from"},
		{"2026-11-28", "", false, x.Range.Message, "to"},
	} {
		from, _, bad := e.exportRange(x, Record{"from": c.from, "to": c.to}, zone)
		if c.ok != (bad == nil) {
			t.Errorf("%v..%v: refused %v, want ok %v", c.from, c.to, bad, c.ok)
			continue
		}
		if bad != nil {
			if bad.Message != c.msg || bad.Field != c.field || bad.Status != 400 {
				t.Errorf("%v..%v: %+v, want %q on %s", c.from, c.to, bad, c.msg, c.field)
			}
			continue
		}
		if from.Location() != zone || from.Hour() != 0 {
			t.Errorf("%v: from %v is not the start of a day in Kolkata", c.from, from)
		}
	}
}

// ── the orders export ─────────────────────────────────────────────────────

func csvLines(t *testing.T, x Export) [][]string {
	t.Helper()
	body := string(x.Body)
	if !strings.HasPrefix(body, "\xef\xbb\xbf") {
		t.Errorf("the export has no BOM")
	}
	if strings.Contains(strings.ReplaceAll(body, "\r\n", ""), "\n") {
		t.Errorf("a line ends with a bare newline")
	}
	recs, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xef\xbb\xbf"))).ReadAll()
	if err != nil {
		t.Fatalf("the export is not a CSV: %v", err)
	}
	return recs
}

func TestOrdersExport(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	day := Record{"from": "2026-11-28", "to": "2026-11-28"}
	x, err := w.e.Export(ctx, w.owner, "orders", day)
	if err != nil {
		t.Fatal(err)
	}
	if x.File != "orders-2026-11-28-to-2026-11-28.csv" || !strings.HasPrefix(x.ContentType, "text/csv") {
		t.Errorf("file %q, type %q", x.File, x.ContentType)
	}
	if w.n.find > 3 || w.n.get+w.n.getBy > 0 {
		t.Errorf("%d finds and %d gets; want the orders, their items and their shops read once each", w.n.find, w.n.get+w.n.getBy)
	}
	lines := csvLines(t, x)
	if len(lines) != 6 {
		t.Fatalf("%d lines, want a header and today's 5 orders (the cancelled one too): %q", len(lines), lines)
	}
	if lines[0][0] != "Order ID" || lines[0][17] != "Cancel reason" || len(lines[0]) != 18 {
		t.Errorf("header %q", lines[0])
	}
	// by when they were placed: 00:30, Gupta's 08:00, 09:00, 10:00, 11:00
	var times []string
	for _, l := range lines[1:] {
		times = append(times, l[1]+" "+l[2])
	}
	if !reflect.DeepEqual(times, []string{"2026-11-28 00:30", "2026-11-28 08:00", "2026-11-28 09:00", "2026-11-28 10:00", "2026-11-28 11:00"}) {
		t.Errorf("dates and times in Kolkata, in order: %v", times)
	}
	o1 := lines[3]
	want := []string{"AD-1001", "2026-11-28", "09:00", "Tanya Agency", "Ramesh", "+919811111111", "pickup", "", "5 x Bisleri Water (1 L)",
		"100.00", "0.00", "100.00", "cod", "cod_due", "", "delivered", "", ""}
	if !reflect.DeepEqual(o1, want) {
		t.Errorf("an order's line:\n got %q\nwant %q", o1, want)
	}
	if got := lines[4][8]; got != "1 x Sprite (750 ml); 1 x Toffee (1)" {
		t.Errorf("two items: %q", got)
	}
	if got := lines[4][4]; got != `'=HYPERLINK("http://x","y")` {
		t.Errorf("a name a spreadsheet would run is written as text: %q", got)
	}
	if lines[2][3] != "Gupta Kirana" {
		t.Errorf("Gupta's order names its shop: %q", lines[2])
	}

	for _, c := range []struct {
		who  string
		me   Me
		in   Record
		rows int
	}{
		{"Tanya's shopkeeper", w.keeper, day, 4},
		{"Tanya's shopkeeper asking for Gupta's", w.keeper, Record{"from": "2026-11-28", "to": "2026-11-28", "shop": w.gupta}, 4},
		{"the owner, of Gupta", w.owner, Record{"from": "2026-11-28", "to": "2026-11-28", "shop": w.gupta}, 1},
		{"the owner, this month", w.owner, Record{"from": "2026-11-01", "to": "2026-11-30"}, 7},
		{"the owner, a day with none", w.owner, Record{"from": "2026-11-29", "to": "2026-11-29"}, 0},
	} {
		x, err := w.e.Export(ctx, c.me, "orders", c.in)
		if err != nil {
			t.Errorf("%s: %v", c.who, err)
			continue
		}
		if n := len(csvLines(t, x)) - 1; n != c.rows {
			t.Errorf("%s: %d orders, want %d", c.who, n, c.rows)
		}
	}
}

func TestOrdersExportRefusals(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	_, err := w.e.Export(ctx, w.owner, "orders", Record{"from": "2026-11-28", "to": "2020-01-01"})
	if r := readsRefusal(err); r == nil || r.Status != 400 || r.Message != "Choose a from and a to date, the first not after the second." {
		t.Errorf("a range backwards: %v", err)
	}
	_, err = w.e.Export(ctx, w.owner, "orders", Record{"from": "2020-01-01", "to": "2026-11-28"})
	if r := readsRefusal(err); r == nil || r.Status != 400 {
		t.Errorf("a range of years: %v", err)
	}
	_, err = w.e.Export(ctx, w.owner, "orders", nil)
	if r := readsRefusal(err); r == nil || r.Status != 400 {
		t.Errorf("no range: %v", err)
	}
	_, err = w.e.Export(ctx, w.customer, "orders", Record{"from": "2026-11-28", "to": "2026-11-28"})
	if r := readsRefusal(err); r == nil || r.Status != 403 {
		t.Errorf("a customer exports nothing: %v", err)
	}
	_, err = w.e.Export(ctx, w.owner, "nothing", nil)
	if r := readsRefusal(err); r == nil || r.Status != 404 {
		t.Errorf("an unknown export: %v", err)
	}
}
