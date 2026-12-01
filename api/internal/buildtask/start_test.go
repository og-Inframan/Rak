package buildtask

import (
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// A spec as the planner writes it: pages with their paths, data by entity.
var shopSpec = store.Spec{Markdown: "# Apni Dukaan\n\n## Overview\nA shop.\n\n## Rules for the whole app\n- Hours: 7 to 10.\n\n" +
	"## Pages\n### Home (`/`)\n- **Shows:** shops\n\n### Cart (`/cart`)\n- **Shows:** lines\n\n### Checkout (`/checkout`)\n- **Does:** orders\n\n" +
	"### Order (`/orders/:id`)\n- **Shows:** its status\n\n### Mere Orders (`/orders`)\n- **Shows:** each order\n\n### Profile (`/profile`)\n- addresses\n\n" +
	"## Data\n### Shop\n- `name`: text\n\n### Category (fixed 8)\n- `name`: text\n\n### Address\n- `area`: text\n\n### Order\n- `code`: text\n\n" +
	"### Order item\n- `qty`: number\n\n```markdown\n### Not (`/a-heading`)\n```\n\n## Admin\nNone.\n",
	Steps: []store.Step{
		{Title: "Browse shops and cart", Description: "Home (/), the category pages and Cart (/cart), kept in the browser."},
		{Title: "Sign in and saved addresses", Description: "Profile (/profile) with saved addresses; categories from the database."},
		{Title: "Checkout and Mere Orders", Description: "Checkout (/checkout); Order (/orders/:id) and Mere Orders (/orders). " +
			"Data: Order (code, status, total) and Order item (qty, price)."},
		{Title: "A heading in a block", Description: "Not (/a-heading)."},
		{Title: "Nothing of the spec's", Description: "Polish."},
		{Title: "The orders on /admin", Description: "Staff see each order on the admin page."},
	}}

// A step names its own sections of SPEC.md: a page by its path or its name,
// never /orders for /orders/:id alone, the home page only as "(/)"; an
// entity by its name, its plural or its -ies.
func TestAStepNamesItsSectionsOfTheSpec(t *testing.T) {
	for _, c := range []struct {
		n           int
		pages, data []string
		admin       bool
	}{
		{1, []string{"Home (/)", "Cart (/cart)"}, []string{"Shop", "Category"}, false},
		{2, []string{"Profile (/profile)"}, []string{"Category", "Address"}, false},
		{3, []string{"Checkout (/checkout)", "Order (/orders/:id)", "Mere Orders (/orders)"}, []string{"Order", "Order item"}, false},
		{4, nil, nil, false},
		{5, nil, nil, false},
		{6, nil, []string{"Order"}, true},
	} {
		pages, data, admin := StepSections(shopSpec, c.n)
		if !slices.Equal(pages, c.pages) || !slices.Equal(data, c.data) || admin != c.admin {
			t.Errorf("step %d names pages %q, data %q, admin %v; want %q, %q, %v", c.n, pages, data, admin, c.pages, c.data, c.admin)
		}
	}
	if p, d, a := StepSections(shopSpec, 9); p != nil || d != nil || a {
		t.Errorf("a step the spec lacks names %q %q %v", p, d, a)
	}
	if got := StepStart(shopSpec, 6); !strings.Contains(got, "this step's sections (Admin; Data Order)") {
		t.Errorf("the admin step's start: %s", got)
	}
	// /orders is named on its own, never as the start of /orders/:id.
	if p, _, _ := StepSections(store.Spec{Markdown: shopSpec.Markdown, Steps: []store.Step{{Title: "Track", Description: "Order (/orders/:id)."}}}, 1); slices.Contains(p, "Mere Orders (/orders)") {
		t.Errorf("/orders/:id names /orders: %q", p)
	}
}

// A step starts from the code map, reads SPEC.md's Overview, its rules and
// its own sections by the map's ranges, and the code the same way.
func TestAStepStartsFromTheCodeMap(t *testing.T) {
	got := StepStart(shopSpec, 3)
	for _, want := range []string{"`sh .rak/map.sh`", "Overview", "Rules for the whole app",
		"this step's sections (Pages Checkout (/checkout), Order (/orders/:id), Mere Orders (/orders); Data Order, Order item)",
		"by the line ranges the map gives", "never a whole file you do not change", "unless the harness compacted it"} {
		if !strings.Contains(got, want) {
			t.Errorf("step 3's start does not say %q: %s", want, got)
		}
	}
	if got := StepStart(shopSpec, 5); !strings.Contains(got, "the sections of this step's pages and data") {
		t.Errorf("a step naming none: %s", got)
	}
	if a := Step(shopSpec, 3); !strings.Contains(a.WhatToDo, StepStart(shopSpec, 3)) {
		t.Errorf("step 3's task does not start from the code map: %s", a.WhatToDo)
	}
	if a := Change(store.ChangeRequest{Description: "Show prices."}); !strings.Contains(a.WhatToDo, ChangeStart) {
		t.Errorf("a change does not start from the code map: %s", a.WhatToDo)
	}
}
