package core

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

var updateGolden = flag.Bool("update", false, "write the golden files")

func readsApp(t *testing.T) *spec.App {
	t.Helper()
	app, err := spec.Load(filepath.Join("..", "testdata", "sidhpura.app.yaml"))
	if err != nil {
		t.Fatalf("load sidhpura: %v", err)
	}
	return app
}

// The people Sidhpura's tests sign in as.
var (
	asOwner = Me{
		User:    User{ID: "u-owner", Name: "Owner", Email: "owner@test.in", Phone: "+918171516616"},
		Roles:   []string{"owner", "customer", "anyone"},
		Scope:   map[string]string{},
		Profile: "p-owner",
	}
	asKeeper = Me{
		User:    User{ID: "u-keeper", Name: "Tanya Keeper", Email: "keeper@test.in", Phone: "+919876543210"},
		Roles:   []string{"shopkeeper", "customer", "anyone"},
		Scope:   map[string]string{"shop": "shop-tanya"},
		Profile: "p-keeper",
	}
	asCustomer = Me{
		User:    User{ID: "u-cust", Name: "Ramesh", Email: "cust@test.in", Phone: "+919811111111"},
		Roles:   []string{"customer", "anyone"},
		Scope:   map[string]string{},
		Profile: "p-cust",
	}
	asAnyone = Me{Roles: []string{"anyone"}, Scope: map[string]string{}}
)

func TestSchemaGolden(t *testing.T) {
	e := &Engine{App: readsApp(t)}
	for name, me := range map[string]Me{"owner": asOwner, "shopkeeper": asKeeper, "customer": asCustomer, "anyone": asAnyone} {
		t.Run(name, func(t *testing.T) {
			got, err := json.MarshalIndent(e.Schema(me), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", "schema_"+name+".json")
			if *updateGolden {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (go test ./core -run TestSchemaGolden -update writes it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s's schema doc differs from %s (-update rewrites it):\n%s", name, path, goldenDiff(string(want), string(got)))
			}
		})
	}
}

// firstDiff is a few lines around where two texts first differ.
func goldenDiff(a, b string) string {
	al, bl := bytes.Split([]byte(a), []byte("\n")), bytes.Split([]byte(b), []byte("\n"))
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y []byte
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if !bytes.Equal(x, y) {
			return "line " + goldenItoa(i+1) + ":\n  want " + string(x) + "\n  got  " + string(y)
		}
	}
	return ""
}

func goldenItoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestSchemaIsStable(t *testing.T) {
	e := &Engine{App: readsApp(t)}
	a, _ := json.Marshal(e.Schema(asOwner))
	for i := 0; i < 20; i++ {
		b, _ := json.Marshal(e.Schema(asOwner))
		if !bytes.Equal(a, b) {
			t.Fatal("two calls answered different bytes")
		}
	}
}
func TestHumanize(t *testing.T) {
	for in, want := range map[string]string{
		"stock_count":           "Stock count",
		"delivery_areas":        "Delivery areas",
		"upi_id":                "UPI ID",
		"is_open":               "Open",
		"is":                    "Is",
		"mrp":                   "MRP",
		"whatsapp_bill_sent_at": "WhatsApp bill sent at",
		"mark_paid":             "Mark paid",
		"name_hindi":            "Name Hindi",
		"order-code":            "Order code",
	} {
		if got := Humanize(in); got != want {
			t.Errorf("Humanize(%q) = %q, want %q", in, got, want)
		}
	}
}

// The staff are the roles from staff and those that manage data that is
// not their own: a role whose writes are all of its own rows is not.
func TestStaffRoles(t *testing.T) {
	app := readsApp(t)
	got := staffRoles(app)
	if !got["owner"] || !got["shopkeeper"] || got["customer"] || got["anyone"] {
		t.Errorf("Sidhpura's staff: %v; want the owner (from staff) and the shopkeeper (shops, products)", got)
	}
	for who, c := range map[string]struct {
		me   Me
		want bool
	}{
		"the owner":       {asOwner, true},
		"a shopkeeper":    {asKeeper, true},
		"a customer":      {asCustomer, false},
		"no one":          {asAnyone, false},
		"the PIN's staff": {Me{Roles: []string{"owner", "anyone"}}, true},
	} {
		if StaffOf(app, c.me) != c.want {
			t.Errorf("StaffOf(%s) = %v", who, !c.want)
		}
	}
}

// A report list's key is the item field that names its row.
func TestReportListKey(t *testing.T) {
	app := readsApp(t)
	keys := map[string]string{}
	for _, l := range app.Reports[0].Lists {
		keys[l.Name] = listKey(app, l)
	}
	if keys["low_stock"] != "id" || keys["shops"] != "shop_id" {
		t.Errorf("keys %v; want low_stock's id and shops' shop_id", keys)
	}
	if k := listKey(app, &spec.ReportList{From: "categories", Fields: []*spec.Projection{{Name: "cat", Expr: "slug"}, {Name: "name", Expr: "name"}}}); k != "cat" {
		t.Errorf("a list of categories names each by its slug: %q", k)
	}
	if k := listKey(app, &spec.ReportList{From: "products", Fields: []*spec.Projection{{Name: "name", Expr: "name"}}}); k != "" {
		t.Errorf("a list that projects no id has no key: %q", k)
	}
}
