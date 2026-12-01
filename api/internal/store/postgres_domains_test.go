package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// A project's own domains: added to its main app or another of its apps,
// one app's each across every project, at most so many an app; a domain the
// project took off its app but Inframan still holds is the project's to add
// again, and nobody else's.
func TestAppDomainsAreOneAppsEach(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	asha := newUser(t, st, "asha@example.com")
	ravi := newUser(t, st, "ravi@example.com")
	shop := newProject(t, st, asha, "Shop")
	giveApps(t, st, shop.ID, App{Name: "partner", Title: "Partner app", For: "Shopkeepers."})
	other := newProject(t, st, ravi, "Other")

	main := must(st.AddAppDomain(ctx, shop.ID, "", "Shop.Example.com", 3))
	if main.State != DomainDNS || main.App != "" || main.Domain != "shop.example.com" || main.ProjectID != shop.ID {
		t.Fatalf("added, the main app's domain is %+v", main)
	}
	partner := must(st.AddAppDomain(ctx, shop.ID, "partner", "partners.example.com", 3))
	if partner.App != "partner" {
		t.Fatalf("the partner app's domain is %+v", partner)
	}
	if _, err := st.AddAppDomain(ctx, shop.ID, "partner", "shop.example.com", 3); !errors.Is(err, ErrDomainAdded) {
		t.Fatalf("the project's own domain again: %v", err)
	}
	if _, err := st.AddAppDomain(ctx, other.ID, "", "shop.example.com", 3); !errors.Is(err, ErrDomainTaken) {
		t.Fatalf("another project's domain: %v", err)
	}
	if _, err := st.AddAppDomain(ctx, shop.ID, "rider", "riders.example.com", 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an app the project has not: %v", err)
	}
	must(st.AddAppDomain(ctx, shop.ID, "", "www.shop.example.com", 2))
	if _, err := st.AddAppDomain(ctx, shop.ID, "", "third.example.com", 2); !errors.Is(err, ErrTooManyDomains) {
		t.Fatalf("a third domain where two are the most: %v", err)
	}

	list := must(st.AppDomainsOf(ctx, shop.ID))
	if len(list) != 3 || list[0].ID != main.ID || list[1].ID != partner.ID {
		t.Fatalf("the project's domains are %+v", list)
	}
	if got := must(st.AppDomainsOf(ctx, other.ID)); len(got) != 0 || got == nil {
		t.Fatalf("a project with none has %#v", got)
	}

	// Taken off the app, still on Inframan.
	partner.State, partner.InframanID = DomainDetached, "dom-1"
	if _, ok, err := st.UpdateAppDomain(ctx, partner, DomainDNS); err != nil || !ok {
		t.Fatalf("detached: %v %v", ok, err)
	}
	if _, err := st.AddAppDomain(ctx, other.ID, "", "partners.example.com", 3); !errors.Is(err, ErrDomainTaken) {
		t.Fatalf("another project takes a domain still on Inframan: %v", err)
	}
	again := must(st.AddAppDomain(ctx, shop.ID, "", "partners.example.com", 3))
	if again.ID != partner.ID || again.App != "" || again.State != DomainIssuing || again.InframanID != "dom-1" {
		t.Fatalf("added again, the domain is %+v", again)
	}

	if err := st.DeleteAppDomain(ctx, again.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppDomain(ctx, again.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted, it reads %v", err)
	}
	if err := st.DeleteAppDomain(ctx, again.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	must(st.AddAppDomain(ctx, other.ID, "", "partners.example.com", 3))
}

// Two adds of one domain at once: one is kept, the other refused.
func TestOneDomainAddedTwiceAtOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	a := newProject(t, st, newUser(t, st, "a@example.com"), "A")
	b := newProject(t, st, newUser(t, st, "b@example.com"), "B")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, p := range []Project{a, b} {
		wg.Add(1)
		go func(i int, p Project) {
			defer wg.Done()
			_, errs[i] = st.AddAppDomain(ctx, p.ID, "", "race.example.com", 3)
		}(i, p)
	}
	wg.Wait()
	kept := 0
	for _, err := range errs {
		switch {
		case err == nil:
			kept++
		case !errors.Is(err, ErrDomainTaken):
			t.Fatalf("a refusal that is not ErrDomainTaken: %v", err)
		}
	}
	if kept != 1 {
		t.Fatalf("%d of two adds kept: %v", kept, errs)
	}
}

// A look at a domain is one replica's: claimed where it is due and in the
// state looked for, and an update is written only from the state it was read
// in, so a removal meanwhile is never undone.
func TestADomainIsLookedAtOnceAndUpdatedFromItsState(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	p := newProject(t, st, newUser(t, st, "look@example.com"), "Look")
	d := must(st.AddAppDomain(ctx, p.ID, "", "look.example.com", 3))
	now := time.Now().UTC().Truncate(time.Microsecond)

	due := must(st.DueAppDomains(ctx, []DomainState{DomainDNS}, now, 10))
	if len(due) != 1 || due[0].ID != d.ID {
		t.Fatalf("due: %+v", due)
	}
	if _, ok, err := st.ClaimAppDomain(ctx, d.ID, DomainIssuing, now, now); err != nil || ok {
		t.Fatalf("claimed in another state: %v %v", ok, err)
	}
	claimed, ok, err := st.ClaimAppDomain(ctx, d.ID, DomainDNS, now, now)
	if err != nil || !ok || claimed.CheckedAt == nil || !claimed.CheckedAt.Equal(now) {
		t.Fatalf("claimed: %+v %v %v", claimed, ok, err)
	}
	if _, ok, _ := st.ClaimAppDomain(ctx, d.ID, DomainDNS, now, now); ok {
		t.Fatal("claimed twice before it was due again")
	}
	if due := must(st.DueAppDomains(ctx, []DomainState{DomainDNS}, now, 10)); len(due) != 0 {
		t.Fatalf("due once looked at: %+v", due)
	}

	claimed.State, claimed.InframanID, claimed.Error = DomainIssuing, "dom-9", ""
	issuing, ok, err := st.UpdateAppDomain(ctx, claimed, DomainDNS)
	if err != nil || !ok || issuing.State != DomainIssuing || issuing.InframanID != "dom-9" {
		t.Fatalf("issuing: %+v %v %v", issuing, ok, err)
	}
	stale := claimed
	stale.State = DomainFailed
	if _, ok, err := st.UpdateAppDomain(ctx, stale, DomainDNS); err != nil || ok {
		t.Fatalf("written from a state it is no longer in: %v %v", ok, err)
	}

	issuing.State = DomainConnecting
	if _, ok, err := st.UpdateAppDomain(ctx, issuing, DomainIssuing); err != nil || !ok {
		t.Fatalf("connecting: %v %v", ok, err)
	}
	if err := st.SetAppDomainsCommit(ctx, p.ID, []DomainState{DomainConnecting, DomainLive}, "abc123", now); err != nil {
		t.Fatal(err)
	}
	got := must(st.AppDomain(ctx, d.ID))
	if got.CommitSHA != "abc123" || got.CommittedAt == nil || !got.CommittedAt.Equal(now) {
		t.Fatalf("committed: %+v", got)
	}
	if in := must(st.AppDomainsIn(ctx, []DomainState{DomainConnecting}, 10)); len(in) != 1 || in[0].ID != d.ID {
		t.Fatalf("in connecting: %+v", in)
	}

	long := got
	long.Error = strings.Repeat("é", 1500)
	cut, _, err := st.UpdateAppDomain(ctx, long, DomainConnecting)
	if err != nil || len([]rune(cut.Error)) != maxDomainError {
		t.Fatalf("a long error is cut, not refused: %d runes, %v", len([]rune(cut.Error)), err)
	}
}
