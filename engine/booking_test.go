package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/mem"
)

// TestTheBookingExampleWorks: FORMAT.md's booking app does what the format
// says it does.
func TestTheBookingExampleWorks(t *testing.T) {
	app, err := spec.Load("testdata/booking.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 5, 0, 0, 0, time.UTC) // 10:30 in Agra
	e, err := core.New(app, mem.New(), core.Options{Staff: []string{"owner@glow.in"}, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	me := func(u core.User) core.Me {
		m, err := e.Me(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	refused := func(what string, err error, status int, says string) {
		t.Helper()
		var r *core.Refusal
		if !errors.As(err, &r) || r.Status != status || r.Message != says {
			t.Fatalf("%s: %v, want %d %q", what, err, status, says)
		}
	}
	owner := me(core.User{ID: "u-owner", Email: "owner@glow.in", Name: "Owner"})
	if _, err := e.Create(ctx, owner, "stylists", core.Record{"name": "Riya Sharma", "phone": "9876500001"}); err != nil {
		t.Fatal(err)
	}
	riya := me(core.User{ID: "u-riya", Phone: "+919876500001", Name: "Riya"})
	if riya.Scope["stylist"] != "riya-sharma" {
		t.Fatalf("the stylist's scope: %v %v", riya.Roles, riya.Scope)
	}
	asha := me(core.User{ID: "u-asha", Phone: "+919123456789", Name: "Asha"})
	bob := me(core.User{ID: "u-bob", Phone: "+919123456780", Name: "Bob"})

	// A booking: its code, its price from the service, its first step kept.
	at := "2026-11-28T09:30:00Z"
	a, err := e.Create(ctx, asha, "appointments", core.Record{"service": "haircut", "stylist": "riya-sharma", "starts_at": at})
	if err != nil || a["code"] != "GS-101" || a["status"] != "requested" || a["price"] != 300.0 || a["customer"] != asha.Profile {
		t.Fatalf("a booking: %v %v", err, a)
	}
	if ev, _ := a["appointment_events"].([]core.Record); len(ev) != 1 || ev[0]["status"] != "requested" {
		t.Fatalf("its history: %v", a["appointment_events"])
	}
	_, err = e.Create(ctx, bob, "appointments", core.Record{"service": "manicure", "stylist": "riya-sharma", "starts_at": at})
	refused("the same stylist at the same time", err, 409, "That stylist and starts at are taken.")
	_, err = e.Create(ctx, asha, "appointments", core.Record{"service": "haircut", "stylist": "riya-sharma", "starts_at": "2026-11-27T09:30:00Z"})
	refused("a time gone", err, 400, "Choose a time that has not passed.")
	_, err = e.Create(ctx, asha, "appointments", core.Record{"stylist": "riya-sharma", "starts_at": "2026-11-29T09:30:00Z"})
	refused("no service", err, 400, "Choose a service.")
	_, err = e.Create(ctx, asha, "appointments", core.Record{"service": "nope", "stylist": "riya-sharma", "starts_at": "2026-11-29T09:30:00Z"})
	refused("a service not there", err, 400, "That service was not found.")
	if got, err := e.Get(ctx, asha, "appointments", "GS-101"); err != nil || got["id"] != a["id"] {
		t.Fatalf("a customer's booking by its code: %v %v", err, got)
	}
	if _, err := e.Get(ctx, bob, "appointments", "GS-101"); err == nil {
		t.Fatal("another customer's booking was answered")
	}

	// The stylist confirms it; the customer may not.
	id := a["id"].(string)
	_, err = e.Transition(ctx, asha, "appointments", id, "status", "confirm", nil)
	refused("a customer confirming", err, 403, "You may not do that.")
	c, err := e.Transition(ctx, riya, "appointments", id, "status", "confirm", nil)
	if err != nil || c["status"] != "confirmed" {
		t.Fatalf("the stylist confirms: %v %v", err, c)
	}
	if can, _ := json.Marshal(c["_can"]); !strings.Contains(string(can), `"transitions":["status.done","status.no_show","status.cancel"]`) ||
		!strings.Contains(string(can), `"actions":["reminder_sent"]`) {
		t.Fatalf("what the stylist may do next: %s", can)
	}
	_, err = e.Transition(ctx, riya, "appointments", id, "status", "cancel", nil)
	refused("a stylist cancelling with no reason", err, 400, "Write a reason for cancelling.")
	if r, err := e.Action(ctx, riya, "appointments", id, "reminder_sent", nil); err != nil || r["reminder_sent_at"] == nil {
		t.Fatalf("the reminder: %v %v", err, r)
	}

	// A request nobody confirms lapses after 4 hours.
	b, err := e.Create(ctx, asha, "appointments", core.Record{"service": "manicure", "stylist": "riya-sharma", "starts_at": "2026-11-29T09:30:00Z"})
	if err != nil || b["code"] != "GS-102" {
		t.Fatalf("a second booking: %v %v", err, b)
	}
	if n, err := e.RunTimers(ctx, now.Add(3*time.Hour)); err != nil || n != 0 {
		t.Fatalf("a timer before its time: %d %v", n, err)
	}
	if n, err := e.RunTimers(ctx, now.Add(5*time.Hour)); err != nil || n != 1 {
		t.Fatalf("the timer: %d %v", n, err)
	}
	if g, err := e.Get(ctx, asha, "appointments", "GS-102"); err != nil || g["status"] != "cancelled" || g["cancel_reason"] != "Not confirmed in time" {
		t.Fatalf("after the timer: %v %v", err, g)
	}

	// The stylist's day, the booking page, the owner's export.
	rep, err := e.Report(ctx, riya, "today", nil)
	if err != nil || fmt.Sprint(rep["booked"]) != "1" || fmt.Sprint(rep["to_confirm"]) != "0" {
		t.Fatalf("the report: %v %v", err, rep)
	}
	if next, _ := rep["next"].([]core.Record); len(next) != 1 || next[0]["code"] != "GS-101" || next[0]["service"] != "Haircut" || next[0]["customer"] != "Asha" {
		t.Fatalf("the report's list: %v", rep["next"])
	}
	v, err := e.View(ctx, core.Me{Roles: []string{"anyone"}}, "booking")
	if err != nil || len(v["services"]) != 3 || len(v["stylists"]) != 1 || len(v["studio"]) != 1 || v["stylists"][0]["phone"] != nil {
		t.Fatalf("the booking page: %v %v", err, v)
	}
	x, err := e.Export(ctx, owner, "appointments", core.Record{"from": "2026-11-01", "to": "2026-11-30"})
	if err != nil || x.File != "appointments-2026-11-01-to-2026-11-30.csv" ||
		!strings.Contains(string(x.Body), "GS-101,2026-11-28,15:00,Haircut,Riya Sharma,Asha,300.00,confirmed,") ||
		!strings.Contains(string(x.Body), "GS-102,2026-11-29,15:00,Manicure,Riya Sharma,Asha,400.00,cancelled,Not confirmed in time") {
		t.Fatalf("the export: %v %s %s", err, x.File, x.Body)
	}
	_, err = e.Export(ctx, owner, "appointments", core.Record{"from": "2026-01-01", "to": "2026-11-30"})
	refused("an export of a year", err, 400, "Choose a range of 92 days or less.")
	_, err = e.Export(ctx, owner, "appointments", core.Record{"from": "2026-11-30", "to": "2026-11-01"})
	refused("an export backwards", err, 400, "Choose the first and the last day to export.")

	// A stylist changes their photo, and nothing else of their row.
	if _, err := e.Update(ctx, riya, "stylists", "riya-sharma", core.Record{"name": "X", "photo": "https://kit.example/x.jpg"}); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.Get(ctx, owner, "stylists", "riya-sharma"); g["name"] != "Riya Sharma" || g["photo"] != "https://kit.example/x.jpg" {
		t.Fatalf("the stylist's own update: %v", g)
	}
}
