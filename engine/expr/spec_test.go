package expr

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

// spec.Validate, given Check, finds nothing wrong with Sidhpura's
// expressions: each compiles in the context its path names.
func TestValidateWithCheck(t *testing.T) {
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(app)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	check := func(where, src string) error {
		paths = append(paths, where+"\t"+src)
		return e.Check(where, src)
	}
	for _, p := range spec.Validate(app, check) {
		t.Errorf("%s: %s", p.Path, p.Message)
	}
	if len(paths) < 80 {
		t.Errorf("Validate checked %d expressions", len(paths))
	}
	if testing.Verbose() {
		t.Log(strings.Join(paths, "\n"))
	}
	// A wrong field is found where it is.
	bad, _ := spec.Load("../testdata/sidhpura.app.yaml")
	bad.Collection("products").Computed[0].Expr = "category == 'beverages' && shop.open_nw"
	e2, _ := New(bad)
	found := false
	for _, p := range spec.Validate(bad, e2.Check) {
		if strings.Contains(p.Message, "open_nw") {
			found = true
		}
	}
	if !found {
		t.Errorf("Validate with Check does not find shop.open_nw")
	}

	// A bad {piece} of a message is found: Validate hands it to Check on
	// its own, and Check compiles it as it is.
	bad, _ = spec.Load("../testdata/sidhpura.app.yaml")
	fl := bad.Collection("orders").Flow("status")
	for _, tr := range fl.Transitions {
		if tr.Name == "cancel" {
			for _, terms := range tr.Terms {
				terms.Refused = "{shop.nam} is closed"
			}
		}
	}
	bad.Collection("orders").Checkout.Require[1].Message = "{shop.name} is closed. Orders open again at {shop.opens_att}."
	e3, _ := New(bad)
	var nam, att bool
	for _, p := range spec.Validate(bad, e3.Check) {
		nam = nam || strings.Contains(p.Message, "shop.nam") && strings.Contains(p.Path, "refused")
		att = att || strings.Contains(p.Message, "opens_att")
	}
	if !nam || !att {
		t.Errorf("Validate with Check: a bad piece in refused found %v, in a require message %v", nam, att)
	}
}

// keyword_match reads the file's lookups in the file's order (LookupKeys).
func TestLookupsInFileOrder(t *testing.T) {
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, app)
	for name, want := range map[string]string{
		"Amul Butter Ghee":   "groceries-staples", // groceries comes before dairy in the file
		"Parachute Hair Oil": "groceries-staples",
		"Thums Up":           "beverages",
		"Lux Sabun":          "personal-care",
		"Mobile cover":       "other",
	} {
		v := value(t, e, "keyword_match(name, lookups.category_keywords, 'other')", Map{"name": name})
		if v != want {
			t.Errorf("keyword_match(%q) = %v, want %v", name, v, want)
		}
		// A scope that passes the app's lookups itself reads them in order too.
		v = value(t, e, "keyword_match(name, lookups.category_keywords, 'other')", Map{"name": name, "lookups": app.Lookups})
		if v != want {
			t.Errorf("keyword_match(%q) with the scope's lookups = %v, want %v", name, v, want)
		}
	}
}
