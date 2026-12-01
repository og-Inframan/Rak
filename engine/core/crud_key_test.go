package core

import (
	"errors"
	"testing"
)

const slotsApp = `
app: slots
roles:
  customer: { from: signed_in, profile: customers }
collections:
  customers:
    profile_of: users
    fields: { name: text }
  stylists:
    key: slug
    fields: { slug: slug, name: text }
    access: { list: anyone, get: anyone }
    seed: [{ slug: riya, name: Riya }]
  bookings:
    owner: { field: customer, is: me.profile }
    key: [stylist, at]
    fields:
      customer: { type: ref, to: customers }
      stylist: { type: ref, to: stylists }
      at: { type: timestamp }
      note: text
    access: { list: customer, get: customer, create: customer }
  wishes:
    owner: { field: customer, is: me.profile }
    key: [customer, stylist]
    fields:
      customer: { type: ref, to: customers }
      stylist: { type: ref, to: stylists }
    access: { list: customer, create: customer }
`

// A create of a key of several fields that is there answers that row only
// to someone who may see it: another person's is a key taken, never theirs.
func TestAKeyOfSeveralFieldsTakenIsRefusedNotAnswered(t *testing.T) {
	h := newHarness(t, slotsApp)
	asha := h.user("asha@test.in", "Asha", "")
	bob := h.user("bob@test.in", "Bob", "")
	mine := h.create(asha, "bookings", Record{"stylist": "riya", "at": "2026-11-29T09:30:00Z", "note": "asha's"})

	// The same key again, by the one who has it: their row, as a wishlist's.
	again := h.create(asha, "bookings", Record{"stylist": "riya", "at": "2026-11-29T09:30:00Z"})
	if again["id"] != mine["id"] {
		t.Fatalf("the same key by its holder: %v", again)
	}
	w1 := h.create(asha, "wishes", Record{"stylist": "riya"})
	if w2 := h.create(asha, "wishes", Record{"stylist": "riya"}); w2["id"] != w1["id"] {
		t.Fatal("a wish twice is two rows")
	}

	// By someone else: refused, and nothing of the other's row answered.
	got, err := h.e.Create(h.ctx, bob, "bookings", Record{"stylist": "riya", "at": "2026-11-29T09:30:00Z"})
	var r *Refusal
	if got != nil || !errors.As(err, &r) || r.Status != 409 || r.Message != "That stylist and at are taken." || r.Field != "stylist,at" {
		t.Fatalf("another's key: %v %v", got, err)
	}
	if n := len(h.rows("bookings")); n != 1 {
		t.Fatalf("%d bookings, want 1", n)
	}
	if bw := h.create(bob, "wishes", Record{"stylist": "riya"}); bw["id"] == w1["id"] {
		t.Fatal("Bob's wish is Asha's")
	}
}
