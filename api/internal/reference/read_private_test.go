package reference

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A fine-grained token, as GitHub makes one, and an expired one.
var (
	customerToken = "github_pat_" + strings.Repeat("A", 22) + "_" + strings.Repeat("b", 59)
	expiredToken  = "github_pat_" + strings.Repeat("Z", 22) + "_" + strings.Repeat("y", 59)
)

func privateFake() *fakeGitHub {
	f := newFake()
	f.repo["private"] = true
	f.repo["visibility"] = "private"
	f.repo["license"] = nil
	f.customer, f.expired = customerToken, expiredToken
	return f
}

func TestAPrivateRepositoryIsReadWithTheCustomersTokenAlone(t *testing.T) {
	f := privateFake()
	r := readerOf(t, f)
	r.Token = func(context.Context) (string, error) { return "the-apps-token", nil }
	snap, err := r.Read(context.Background(), cafe, customerToken)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Private || snap.Repo != "Acme/cafe" || snap.Commit != commit || snap.License != "" {
		t.Fatalf("snapshot = %+v", snap)
	}
	for _, want := range []string{"## Pages and routes", "- /menu (src/App.jsx)", "### src/pages/Menu.jsx", "model Booking {"} {
		if !strings.Contains(snap.Digest, want) {
			t.Errorf("the digest does not say %q:\n%s", want, snap.Digest)
		}
	}
	// Every request went to the API with the customer's token, and with
	// nothing else: not the App's, and nothing raw.
	if len(f.auth) == 0 {
		t.Fatal("the API was asked nothing")
	}
	for i, a := range f.auth {
		if a != "token "+customerToken {
			t.Errorf("request %d (%s) carried %q", i, f.asked[i], a)
		}
	}
	for _, p := range f.asked {
		if strings.HasPrefix(p, "/raw/") {
			t.Errorf("a private file was asked raw: %s", p)
		}
	}
	if f.rawAuth {
		t.Error("the token went to raw files")
	}
}

func TestAPublicRepositoryReadsWithAToken(t *testing.T) {
	f := newFake()
	f.customer = customerToken
	snap, err := readerOf(t, f).Read(context.Background(), cafe, customerToken)
	if err != nil || snap.Private || !strings.Contains(snap.Digest, "## Excerpts") {
		t.Fatalf("%+v, %v", snap, err)
	}
}

func TestATokenThatCannotReadIsSaid(t *testing.T) {
	// Expired, or deleted: GitHub's 401.
	f := privateFake()
	if _, err := readerOf(t, f).Read(context.Background(), cafe, expiredToken); !errors.Is(err, ErrTokenRefused) {
		t.Errorf("expired: %v", err)
	}
	// Made for other repositories: GitHub's 404.
	f = privateFake()
	other := "github_pat_" + strings.Repeat("C", 22) + "_" + strings.Repeat("d", 59)
	if _, err := readerOf(t, f).Read(context.Background(), cafe, other); !errors.Is(err, ErrTokenCannotRead) {
		t.Errorf("another repository's: %v", err)
	}
	for _, p := range f.asked {
		if strings.Contains(p, "/commits/") || strings.Contains(p, "/contents/") {
			t.Errorf("asked %s with a token that cannot read the repository", p)
		}
	}
	// Not a token: refused before GitHub is asked anything.
	f = privateFake()
	for _, bad := range []string{"hunter2", "token " + customerToken, customerToken + "\r\nX-Evil: 1", "ghp_short"} {
		if _, err := readerOf(t, f).Read(context.Background(), cafe, bad); !errors.Is(err, ErrTokenRefused) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("GitHub was asked %v for a token that is not one", f.asked)
	}
}

func TestValidToken(t *testing.T) {
	for tok, want := range map[string]bool{
		customerToken:                          true,
		"ghp_" + strings.Repeat("a1B2", 9):     true,
		"":                                     false,
		"github_pat_":                          false,
		"gho_" + strings.Repeat("a", 36):       false,
		"ghp_" + strings.Repeat("a", 36) + " ": false,
		"github_pat_abc-def" + strings.Repeat("x", 30): false,
	} {
		if got := ValidToken(tok); got != want {
			t.Errorf("ValidToken(%q) = %v", tok, got)
		}
	}
}
