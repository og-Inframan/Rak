package client

import (
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

// A choice's type is its branches': words as themselves, values as theirs,
// and unknown where a branch cannot be typed.
func TestAChoicesTypeIsItsBranches(t *testing.T) {
	app, err := spec.Load("../testdata/partners.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	g := &gen{app: app, rows: map[string]string{}}
	if err := g.names(); err != nil {
		t.Fatal(err)
	}
	accounts := app.Collection("partner_accounts")
	for _, tc := range []struct{ src, want string }{
		{"a ? 'x' : 'y'", "'x' | 'y'"},
		{"a ? 'x' : b ? 'y' : 'x'", "'x' | 'y'"},
		{"a ? 'z' : b ? 'y' : 'x'", "'z' | 'y' | 'x'"},
		{"a ? ('x') : (b ? 'y' : 'z')", "'x' | 'y' | 'z'"},
		{"a ? 'x' : name", "'x' | string"},
		{"a ? 'x' : online", "'x' | boolean"},
		{"a ? 'x' : partner_accounts[0].status", "'x' | PartnerAccountStatus"},
		{"a ? 'x' : something_else.size", "unknown"},
		{"a ? 'it: is' : 'y'", "'it: is' | 'y'"},
	} {
		if got := g.exprType(accounts, tc.src, 0); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.src, got, tc.want)
		}
	}
}
