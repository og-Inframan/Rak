package core

import (
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
)

func TestNormPhone(t *testing.T) {
	for in, want := range map[string]string{
		"9811111111": "+919811111111", "98111 11111": "+919811111111", "+91 98111-11111": "+919811111111",
		"919811111111": "+919811111111", "09811111111": "+919811111111", "(981) 111.1111": "+919811111111",
	} {
		if got, ok := normPhone(in); !ok || got != want {
			t.Errorf("normPhone(%q) = %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "12345", "5811111111", "+1 415 555 0100", "98111111111"} {
		if got, ok := normPhone(in); ok {
			t.Errorf("normPhone(%q) = %q, want none", in, got)
		}
	}
}

func TestSlugifyAndLabel(t *testing.T) {
	for in, want := range map[string]string{
		"Tanya Agency": "tanya-agency", "  Gupta  Kirana!! ": "gupta-kirana", "Café 24/7": "caf-24-7",
		"टान्या": "item", "": "item", "--a--b--": "a-b",
	} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if label("house_street") != "House street" || lower("delivery_areas") != "delivery areas" {
		t.Error(label("house_street"), lower("delivery_areas"))
	}
}

func TestCursor(t *testing.T) {
	n, err := decodeCursor(encodeCursor(40))
	if err != nil || n != 40 {
		t.Fatal(n, err)
	}
	if n, err := decodeCursor(""); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for _, bad := range []string{"x", encodeCursor(-1), "bzp4"} {
		if _, err := decodeCursor(bad); err == nil {
			t.Errorf("decodeCursor(%q) is no page", bad)
		}
	}
}

func TestCoerce(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		typ  string
		in   any
		want any
	}{
		{spec.TypeMoney, 40.005, 40.01},
		{spec.TypeMoney, int64(40), 40.0},
		{spec.TypeInt, 3.0, int64(3)},
		{spec.TypeInt, 2.6, int64(3)},
		{spec.TypeTimestamp, map[string]any{"at": at, "time": "08:34"}, at},
		{spec.TypeTimestamp, "2026-01-02T03:04:05Z", at},
		{spec.TypeRef, "", nil},
		{spec.TypeText, int64(7), "7"},
		{spec.TypeBool, "true", true},
	} {
		if got := coerce(&spec.Field{Name: "x", Type: c.typ}, c.in); got != c.want {
			t.Errorf("coerce(%s, %v) = %#v, want %#v", c.typ, c.in, got, c.want)
		}
	}
}

func TestTemplatePieces(t *testing.T) {
	got := templatePieces("{shop.name} is closed. Orders open at {shop.opens_at}.")
	if len(got) != 2 || got[0] != "shop.name" || got[1] != "shop.opens_at" {
		t.Fatal(got)
	}
}

func TestOrderOf(t *testing.T) {
	e := &Engine{}
	c := &spec.Collection{Name: "orders", Fields: []*spec.Field{{Name: "position", Type: spec.TypeInt}},
		Flows: []*spec.Flow{{Name: "status"}}}
	o, err := e.orderOf(c, []string{"-id"})
	// by id is creation order; the store breaks its ties by insertion
	// order, never by the random id
	if err != nil || len(o) != 1 || o[0].Field != "created_at" || !o[0].Desc {
		t.Fatal(o, err)
	}
	if o, _ := e.orderOf(c, nil); len(o) != 1 || o[0].Field != "created_at" {
		t.Fatal(o)
	}
	if o, err := e.orderOf(c, []string{"position", "-status_since"}); err != nil || len(o) != 2 || !o[1].Desc {
		t.Fatal(o, err)
	}
	if _, err := e.orderOf(c, []string{"price"}); err == nil {
		t.Fatal("no column, no order")
	}
}
