package inframan

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A domain is added on the infrastructure as the backend takes it, and read
// back by its ID; the infrastructure's ingress is where its record points.
func TestTheDomainCapabilities(t *testing.T) {
	f, c := newFakeInstance(t)
	p := NewDomains(c)
	ctx := context.Background()
	f.answer("GET", "/v1/capabilities/domains", 200, map[string]any{
		"domains":          []map[string]any{{"id": "dom-1", "domain": "shop.example.com", "status": "active", "created_at": "2026-11-30T10:00:00Z"}},
		"load_balancer_ip": "34.100.1.2",
	})
	f.answer("POST", "/v1/capabilities/infrastructures/infra-1/domains", 200, map[string]any{
		"domain": map[string]any{"id": "dom-2", "domain": "new.example.com", "status": "pending"},
		"note":   "Certificate issuance started.",
	})
	f.answer("GET", "/v1/capabilities/infrastructures/infra-1/domains/dom-2/status", 200,
		map[string]any{"id": "dom-2", "domain": "new.example.com", "status": "failed", "error_message": "the challenge timed out"})
	f.answer("POST", "/v1/capabilities/infrastructures/infra-1/domains/dom-2/retry", 200,
		map[string]any{"domain": map[string]any{"id": "dom-2", "domain": "new.example.com", "status": "pending"}})

	tgt, err := p.DomainTarget(ctx, "infra-1")
	if err != nil || len(tgt.Addresses) != 1 || tgt.Addresses[0] != "34.100.1.2" || tgt.Host != "" {
		t.Fatalf("the target: %+v %v", tgt, err)
	}
	found, ok, err := p.FindDomain(ctx, "infra-1", "SHOP.example.com")
	if err != nil || !ok || found.ID != "dom-1" || found.Status != DomainActive || found.CreatedAt.IsZero() {
		t.Fatalf("found: %+v %v %v", found, ok, err)
	}
	if _, ok, _ := p.FindDomain(ctx, "infra-1", "other.example.com"); ok {
		t.Fatal("a domain the infrastructure has not was found")
	}
	added, err := p.AddDomain(ctx, "infra-1", "new.example.com")
	if err != nil || added.ID != "dom-2" || added.Status != DomainPending {
		t.Fatalf("added: %+v %v", added, err)
	}
	st, err := p.DomainStatus(ctx, "infra-1", "dom-2")
	if err != nil || st.Status != DomainFailed || st.Error != "the challenge timed out" {
		t.Fatalf("status: %+v %v", st, err)
	}
	again, err := p.RetryDomain(ctx, "infra-1", "dom-2")
	if err != nil || again.Status != DomainPending {
		t.Fatalf("retried: %+v %v", again, err)
	}
	var add request
	for _, r := range f.requests {
		if r.Method == "POST" && strings.HasSuffix(r.Path, "/domains") {
			add = r
		}
		if r.Query.Get("infrastructure_id") != "" && r.Query.Get("infrastructure_id") != "infra-1" {
			t.Errorf("%s %s: the infrastructure is %s", r.Method, r.Path, r.Query.Get("infrastructure_id"))
		}
	}
	if add.Body["domain"] != "new.example.com" {
		t.Fatalf("the add's body: %v", add.Body)
	}
}

// Inframan's refusals of a domain are read as what they say: its DNS not
// pointed yet, a domain registered already, one Inframan has none of, and a
// delete Inframan lets a person alone make.
func TestTheDomainRefusals(t *testing.T) {
	f, c := newFakeInstance(t)
	p := NewDomains(c)
	ctx := context.Background()
	f.answer("POST", "/v1/capabilities/infrastructures/infra-1/domains", 500, map[string]any{
		"error": `DNS verification failed: domain "shop.example.com" resolves to 1.2.3.4, but expected 34.100.1.2 — update your DNS A record to point to the load balancer IP`,
	})
	f.answer("GET", "/v1/capabilities/infrastructures/infra-1/domains/dom-9/status", 404, map[string]any{"error": "domain not found"})
	f.answer("POST", "/v1/capabilities/infrastructures/infra-1/domains/dom-1/retry", 400, map[string]any{"error": "only failed domains can be retried"})
	f.answer("DELETE", "/v1/capabilities/infrastructures/infra-1/domains/dom-1", http.StatusForbidden,
		map[string]any{"error": "service accounts may call agent capabilities alone", "code": "service_account_scope"})

	_, err := p.AddDomain(ctx, "infra-1", "shop.example.com")
	if !errors.Is(err, ErrDomainDNS) {
		t.Fatalf("DNS not pointed: %v", err)
	}
	if got := DNSDetail(err); !strings.HasPrefix(got, `domain "shop.example.com" resolves to 1.2.3.4, but expected 34.100.1.2`) {
		t.Fatalf("its detail: %q", got)
	}
	if _, err := p.DomainStatus(ctx, "infra-1", "dom-9"); !errors.Is(err, ErrDomainNotFound) {
		t.Fatalf("no such domain: %v", err)
	}
	if _, err := p.RetryDomain(ctx, "infra-1", "dom-1"); !errors.Is(err, ErrDomainNotFailed) {
		t.Fatalf("not failed: %v", err)
	}
	if err := p.DeleteDomain(ctx, "infra-1", "dom-1"); !errors.Is(err, ErrDomainHumanOnly) {
		t.Fatalf("a person's alone: %v", err)
	}
	if DNSDetail(errors.New("other")) != "" {
		t.Fatal("a detail of an error of no DNS")
	}

	f2, c2 := newFakeInstance(t)
	f2.answer("POST", "/v1/capabilities/infrastructures/infra-1/domains", 500, map[string]any{"error": "domain is already registered"})
	if _, err := NewDomains(c2).AddDomain(ctx, "infra-1", "shop.example.com"); !errors.Is(err, ErrDomainRegistered) {
		t.Fatalf("registered already: %v", err)
	}
	f2.answer("GET", "/v1/capabilities/domains", 500, map[string]any{"error": "failed to list domains"})
	if _, err := NewDomains(c2).DomainTarget(ctx, "infra-1"); err == nil || errors.Is(err, ErrDomainDNS) {
		t.Fatalf("Inframan failing is no refusal of the domain: %v", err)
	}
}

// The load balancer as Inframan records it: one address, one a zone
// (comma-separated, on AWS), or a host name for a CNAME.
func TestADomainsTarget(t *testing.T) {
	for in, want := range map[string]DomainTarget{
		"34.100.1.2":                  {Addresses: []string{"34.100.1.2"}},
		"3.1.1.1, 3.1.1.2,3.1.1.3":    {Addresses: []string{"3.1.1.1", "3.1.1.2", "3.1.1.3"}},
		"edge-123.elb.amazonaws.com.": {Host: "edge-123.elb.amazonaws.com"},
		"":                            {},
	} {
		got := targetOf(in)
		if strings.Join(got.Addresses, ",") != strings.Join(want.Addresses, ",") || got.Host != want.Host {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
}
