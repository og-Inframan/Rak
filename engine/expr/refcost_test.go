package expr

import (
	"testing"
)

// A keyed ref's ID may cost a row read (crud loads the row to learn it), so
// nothing but .id reads it: not comparing by the key, not copying, not
// string(), not a filter's value, and not a field read through it.
func TestRefIDIsReadOnlyForID(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	cats := []*row{
		{key: "beverages", id: "c1", fields: map[string]any{"name": "Beverages"}},
		{key: "snacks-biscuits", id: "c4", fields: map[string]any{"name": "Snacks"}},
	}
	shop := &row{id: "s1", fields: map[string]any{"slug": "tanya-agency", "name": "Tanya Agency"}}
	catalog := []string{
		"category == 'beverages' ? 'bottle' : 'carton'", // products' pack
		"'beverages' == category",
		"category != 'other'",
		"category in ['beverages', 'dairy-bakery']",
		"category",
		"string(category)",
		"[category].join(',')",
		"category == category",
		"shop.slug", // the view's shop.slug as shop
		"is_active",
		"id",
		"name",
		"category.name",
	}
	for _, c := range cats {
		for _, src := range catalog {
			s := Map{"category": c, "shop": shop, "is_active": true, "id": "p1", "name": "Thums Up"}
			if _, err := e.Value(src, s); err != nil {
				t.Fatalf("%s: %v", src, err)
			}
		}
		if c.ids != 0 {
			t.Errorf("the catalog's expressions read %s's ID %d times, want 0", c.key, c.ids)
		}
	}
	if shop.ids != 0 {
		t.Errorf("shop.slug read the shop's ID %d times", shop.ids)
	}
	// Comparing reads no row either.
	cats[0].reads = 0
	value(t, e, "category == 'beverages'", Map{"category": cats[0]})
	if cats[0].reads != 0 {
		t.Errorf("comparing by the key read the row %d times", cats[0].reads)
	}
	// A filter's value is the key.
	products := app.Collection("products")
	f, err := e.Filter(products, "category == me.cat", Map{"me": map[string]any{"cat": cats[0]}})
	if err != nil || f.Value != "beverages" {
		t.Errorf("a filter on a keyed ref = %v, %v", f, err)
	}
	if cats[0].ids != 0 {
		t.Errorf("a filter read the ID %d times", cats[0].ids)
	}
	// .id reads it, once.
	if v := value(t, e, "category.id", Map{"category": cats[0]}); v != "c1" || cats[0].ids != 1 {
		t.Errorf("category.id = %v after %d ID calls", v, cats[0].ids)
	}
	// A ref to a collection with no single-field key compares by its id
	// (its Key), still without calling ID.
	if !cond(t, e, "shop == 's1' && 's1' == shop && shop in ['s1']", Map{"shop": shop}) || shop.ids != 0 {
		t.Errorf("an unkeyed ref by its id: %d ID calls", shop.ids)
	}
}
