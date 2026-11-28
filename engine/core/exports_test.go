package core

import (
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
