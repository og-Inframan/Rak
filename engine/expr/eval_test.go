package expr

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
)

// shop is Tanya Agency as a row scope gives it.
func shopRow(open bool) *row {
	return &row{id: "s1", fields: map[string]any{
		"name": "Tanya Agency", "slug": "tanya-agency", "opens_at": "07:00", "closes_at": "22:00",
		"is_open": open, "pickup_available": true, "delivery_available": false, "upi_id": "",
	}}
}

func TestOpenNowInKolkata(t *testing.T) {
	e := newEnv(t, nil)
	const openNow = "is_open && now.time >= opens_at && now.time < closes_at"
	for _, c := range []struct {
		at   string
		open bool
		want bool
	}{
		{"2026-11-28 06:59", true, false},
		{"2026-11-28 07:00", true, true},
		{"2026-11-28 13:30", true, true},
		{"2026-11-28 21:59", true, true},
		{"2026-11-28 22:00", true, false},
		{"2026-11-28 23:30", true, false},
		{"2026-11-28 13:30", false, false},
	} {
		at := kolkata(t, c.at)
		for _, now := range []any{e.Now(at), at, at.UTC()} {
			s := Map{"is_open": c.open, "opens_at": "07:00", "closes_at": "22:00", "now": now}
			if got := cond(t, e, openNow, s); got != c.want {
				t.Errorf("open_now at %s (open %v, now as %T) = %v, want %v", c.at, c.open, now, got, c.want)
			}
		}
	}
	// 01:30 UTC is 07:00 in Kolkata.
	utc := time.Date(2026, 11, 28, 1, 30, 0, 0, time.UTC)
	if v := value(t, e, "now.time", Map{"now": utc}); v != "07:00" {
		t.Errorf("now.time at 01:30 UTC = %v, want 07:00", v)
	}
}

func TestNow(t *testing.T) {
	e := newEnv(t, nil)
	at := kolkata(t, "2026-11-28 13:45")
	s := Map{"now": at}
	if v := value(t, e, "now", s); !v.(time.Time).Equal(at) {
		t.Errorf("now = %v, want %v", v, at)
	}
	if v := value(t, e, "now.day", s); !v.(time.Time).Equal(kolkata(t, "2026-11-28 00:00")) {
		t.Errorf("now.day = %v", v)
	}
	if v := value(t, e, "now.month", s); !v.(time.Time).Equal(kolkata(t, "2026-11-01 00:00")) {
		t.Errorf("now.month = %v", v)
	}
	for src, want := range map[string]any{
		"now.time": "13:45", "now.date": "2026-11-28", "now.hour": int64(13), "now.minute": int64(45),
		"date(now)": "2026-11-28", "time(now)": "13:45",
		"now.at == now": true, "now > now.day": true, "now.day < now": true, "now == now.at": true,
	} {
		if v := value(t, e, src, s); v != want {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
	// A timestamp an hour before compares with now either side.
	s["created_at"] = at.Add(-time.Hour)
	for _, src := range []string{"created_at < now", "now > created_at", "created_at >= now.day", "created_at >= now.month"} {
		if !cond(t, e, src, s) {
			t.Errorf("%s is false", src)
		}
	}
	// 23:30 IST on the 27th is before today's start.
	s["created_at"] = kolkata(t, "2026-11-27 23:30")
	if cond(t, e, "created_at >= now.day", s) {
		t.Errorf("yesterday 23:30 is counted as today")
	}
	if !cond(t, e, "created_at >= now.month", s) {
		t.Errorf("the 27th is not counted in the month")
	}
}

func TestRefs(t *testing.T) {
	e := newEnv(t, nil)
	cat := &row{key: "beverages", id: "c1", fields: map[string]any{"name": "Beverages"}}
	shop := shopRow(true)
	area := &row{id: "a1", fields: map[string]any{"name": "Sidhpura — Main Bazaar", "kind": "village"}}
	addr := &row{id: "ad1", fields: map[string]any{"house_street": "12 Gali", "landmark": "", "village": "Rampur", "area": area, "pincode": "207246"}}
	s := Map{
		"category": cat, "shop": shop, "address": addr, "none": nil, "empty_ref": &row{},
		"me":     map[string]any{"scope": map[string]any{"shop": "s1"}, "profile": "cu1"},
		"record": map[string]any{"id": "s1"},
	}
	for src, want := range map[string]any{
		"category == 'beverages'":                       true,
		"'beverages' == category":                       true,
		"category != 'beverages'":                       false,
		"category == 'c1'":                              false, // a keyed ref compares by its key alone
		"category == 'other'":                           false,
		"category in ['groceries', 'beverages']":        true,
		"category == 'beverages' ? 'bottle' : 'carton'": "bottle",
		"shop == me.scope.shop":                         true,
		"me.scope.shop == shop":                         true,
		"shop == record.id":                             true,
		"shop == shop":                                  true,
		"shop.name":                                     "Tanya Agency",
		"shop.id":                                       "s1",
		"string(category)":                              "beverages",
		"string(shop)":                                  "s1",
		"address.area.kind":                             "village",
		"address.area.kind != 'village' || address.village != ''": true,
		"address != null":     true,
		"none == null":        true,
		"none == ''":          true,
		"empty_ref == null":   true,
		"empty_ref != null":   false,
		"none.area.name":      nil,
		"empty_ref.area.name": nil,
		"none.house_street + ', ' + address.pincode": ", 207246",
		"shop.upi_id != ''":                          false,
		"shop.upi_id == null":                        true,
		"'Sorry, ' + shop.name":                      "Sorry, Tanya Agency",
	} {
		if v := value(t, e, src, s); !reflect.DeepEqual(v, want) {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
	// Copying a ref answers the ref; an empty one answers nil.
	if v := value(t, e, "address", s); v != addr {
		t.Errorf("copying a ref = %#v", v)
	}
	if v := value(t, e, "empty_ref", s); v != nil {
		t.Errorf("copying an empty ref = %#v", v)
	}
	if _, err := e.Value("shop.no_such_field", s); err == nil {
		t.Errorf("a field the row does not have is not an error")
	}
}

func TestSnapshotAddress(t *testing.T) {
	e := newEnv(t, nil)
	const snap = "[address.house_street, address.landmark, address.village != '' ? address.village : address.area.name, address.pincode].filter(s, s != '').join(', ')"
	area := &row{id: "a1", fields: map[string]any{"name": "Sidhpura — Main Bazaar", "kind": "town"}}
	for _, c := range []struct {
		addr any
		want string
	}{
		{&row{id: "1", fields: map[string]any{"house_street": "12 Gali", "landmark": "Near the temple", "village": "", "area": area, "pincode": "207246"}},
			"12 Gali, Near the temple, Sidhpura — Main Bazaar, 207246"},
		{&row{id: "2", fields: map[string]any{"house_street": "Ghar 4", "landmark": nil, "village": "Rampur", "area": area, "pincode": "207246"}},
			"Ghar 4, Rampur, 207246"},
		{nil, ""},
		{&row{}, ""},
	} {
		if v := value(t, e, snap, Map{"address": c.addr}); v != c.want {
			t.Errorf("address_text = %q, want %q", v, c.want)
		}
	}
}

func TestNumbers(t *testing.T) {
	e := newEnv(t, nil)
	s := Map{"price": 40.0, "qty": int64(3), "stock_count": int64(4), "mrp": nil, "items_total": 95.5,
		"delta": int64(-10), "big": 1234567.0, "fulfilment": "delivery", "input": map[string]any{"delta": int64(7)}}
	for src, want := range map[string]any{
		"price * qty":                           120.0,
		"qty * price":                           120.0,
		"qty * 2":                               int64(6),
		"qty + 1.5":                             4.5,
		"items_total + 20":                      115.5,
		"20 + items_total":                      115.5,
		"items_total - 0.5":                     95.0,
		"price / qty > 13":                      true,
		"stock_count < 5":                       true,
		"stock_count < 4.5":                     true,
		"stock_count == 4.0":                    true,
		"price == 40":                           true,
		"price != 40":                           false,
		"40 == price":                           true,
		"items_total >= 100":                    false,
		"mrp == null || mrp >= price":           true,
		"math.greatest(0, stock_count + delta)": int64(0),
		"math.greatest(0, stock_count + input.delta)": int64(11),
		"string(qty)":       "3",
		"string(price)":     "40",
		"string(95.5)":      "95.5",
		"string(big)":       "1234567",
		"string(0.1 + 0.2)": "0.3",
		"fulfilment == 'pickup' || items_total >= 100 ? 0 : 20":                 int64(20),
		"items_total + (fulfilment == 'pickup' || items_total >= 100 ? 0 : 20)": 115.5,
		"[1, 2, 3].sum()":          int64(6),
		"[1, 2.5].sum()":           3.5,
		"[0.1, 0.2].sum()":         0.3,
		"[].sum()":                 int64(0),
		"[40.0, 40.0, 95.0].sum()": 175.0,
	} {
		if v := value(t, e, src, s); !reflect.DeepEqual(v, want) {
			t.Errorf("%s = %#v (%T), want %#v (%T)", src, v, v, want, want)
		}
	}
	if _, err := e.Value("stock_count + mrp", s); err == nil {
		t.Errorf("a number plus empty is not an error")
	}
}

// The checkout's lines, totals, its stock sentence's item, and its set.
func TestCheckout(t *testing.T) {
	e := newEnv(t, nil)
	lines := []any{
		map[string]any{"name": "Thums Up", "unit": "750 ml", "price": 40.0, "qty": int64(2)},
		map[string]any{"name": "Pepsi", "unit": "2.25 L", "price": 95.0, "qty": int64(1)},
	}
	s := Map{"lines": lines, "items": lines, "fulfilment": "delivery"}
	total := value(t, e, "lines.map(l, l.price * l.qty).sum()", s)
	if total != 175.0 {
		t.Fatalf("items_total = %#v", total)
	}
	s["items_total"] = total
	fee := value(t, e, "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20", s)
	if fee != int64(0) {
		t.Errorf("delivery_fee over 100 = %#v", fee)
	}
	s["delivery_fee"] = fee
	if v := value(t, e, "items_total + delivery_fee", s); v != 175.0 {
		t.Errorf("grand_total = %#v", v)
	}
	small := Map{"items_total": 60.0, "fulfilment": "delivery"}
	if v := value(t, e, "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20", small); v != int64(20) {
		t.Errorf("delivery_fee under 100 = %#v", v)
	}
	small["fulfilment"] = "pickup"
	if v := value(t, e, "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20", small); v != int64(0) {
		t.Errorf("pickup's fee = %#v", v)
	}
	if !cond(t, e, "items.size() > 0", s) || cond(t, e, "items.size() > 0", Map{"items": []any{}}) {
		t.Errorf("items.size()")
	}

	const short = "{qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'}"
	for _, c := range []struct {
		left int64
		want string
	}{{0, "Thums Up is out of stock"}, {3, "only 3 of Thums Up left"}} {
		got, err := e.Template(short, Map{"name": "Thums Up", "qty": int64(5), "qty_left": c.left})
		if err != nil || got != c.want {
			t.Errorf("short_item(%d) = %q, %v; want %q", c.left, got, err, c.want)
		}
	}
	got, err := e.Template("Sorry, {list}. Please update your cart.", Map{"list": "only 3 of Thums Up left"})
	if err != nil || got != "Sorry, only 3 of Thums Up left. Please update your cart." {
		t.Errorf("short = %q, %v", got, err)
	}

	area := &row{id: "a1", fields: map[string]any{"name": "Rampur", "kind": "village"}}
	const pmin = "fulfilment == 'pickup' ? 10 : (address.area.kind == 'village' ? 30 : 15)"
	for _, c := range []struct {
		ful  string
		addr any
		want int64
	}{
		{"pickup", nil, 10},
		{"delivery", &row{id: "1", fields: map[string]any{"area": area}}, 30},
		{"delivery", &row{id: "1", fields: map[string]any{"area": &row{id: "t", fields: map[string]any{"kind": "town"}}}}, 15},
	} {
		if v := value(t, e, pmin, Map{"fulfilment": c.ful, "address": c.addr}); v != c.want {
			t.Errorf("promise_min(%s) = %#v, want %d", c.ful, v, c.want)
		}
	}

	shop := shopRow(false)
	sc := Map{"shop": shop, "fulfilment": "pickup", "payment_method": "upi", "address": nil}
	for src, want := range map[string]bool{
		"shop.is_open": false,
		"fulfilment != 'pickup' || shop.pickup_available":     true,
		"fulfilment != 'delivery' || shop.delivery_available": true,
		"fulfilment != 'delivery' || address != null":         true,
		"payment_method != 'upi' || shop.upi_id != ''":        false,
	} {
		if got := cond(t, e, src, sc); got != want {
			t.Errorf("%s = %v, want %v", src, got, want)
		}
	}
	msg, err := e.Template("{shop.name} is closed right now. Orders open again at {shop.opens_at}.", sc)
	if err != nil || msg != "Tanya Agency is closed right now. Orders open again at 07:00." {
		t.Errorf("closed message = %q, %v", msg, err)
	}
}

// The dashboard's values over lists of orders.
func TestReport(t *testing.T) {
	e := newEnv(t, nil)
	now := kolkata(t, "2026-11-28 18:00")
	shop1 := &row{id: "s1", fields: map[string]any{"name": "Tanya Agency"}}
	shop2 := &row{id: "s2", fields: map[string]any{"name": "Other"}}
	order := func(shop *row, at, status, method, payment string, total float64) map[string]any {
		return map[string]any{"shop": shop, "created_at": kolkata(t, at), "status": status,
			"payment_method": method, "payment_status": payment, "grand_total": total}
	}
	orders := []any{
		order(shop1, "2026-11-28 09:00", "delivered", "cod", "cod_due", 120),
		order(shop1, "2026-11-28 10:00", "pending", "upi", "upi_pending", 60.5),
		order(shop1, "2026-11-28 11:00", "cancelled", "cod", "cod_due", 40),
		order(shop2, "2026-11-28 12:00", "delivered", "upi", "paid", 215.25),
		order(shop1, "2026-11-28 13:00", "confirmed", "cod", "cod_due", 80),
		order(shop1, "2026-11-27 23:59", "delivered", "cod", "cod_due", 999),
		order(shop1, "2026-11-02 10:00", "delivered", "cod", "cod_due", 50),
		order(shop1, "2026-10-31 10:00", "delivered", "cod", "cod_due", 7),
	}
	s := Map{"orders": orders, "now": now}
	for src, want := range map[string]any{
		"orders.filter(o, o.created_at >= now.day && o.status != 'cancelled').size()":                                                                     int64(4),
		"orders.filter(o, o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum()":                                                335.25,
		"orders.filter(o, o.created_at >= now.day && o.payment_method == 'cod' && !(o.status in ['delivered', 'cancelled'])).map(o, o.grand_total).sum()": 80.0,
		"orders.filter(o, o.created_at >= now.day && o.payment_status == 'paid').map(o, o.grand_total).sum()":                                             215.25,
		"orders.filter(o, o.status == 'pending').size()":                                                                                                  int64(1),
		"orders.filter(o, o.created_at >= now.day && o.status == 'refunded').map(o, o.grand_total).sum()":                                                 int64(0),
	} {
		if v := value(t, e, src, s); !reflect.DeepEqual(v, want) {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
	s["record"] = map[string]any{"id": "s1"}
	for src, want := range map[string]any{
		"orders.filter(o, o.shop == record.id && o.created_at >= now.day && o.status != 'cancelled').size()":                        int64(3),
		"orders.filter(o, o.shop == record.id && o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum()":   120.0,
		"orders.filter(o, o.shop == record.id && o.created_at >= now.month && o.status != 'cancelled').size()":                      int64(5),
		"orders.filter(o, o.shop == record.id && o.created_at >= now.month && o.status == 'delivered').map(o, o.grand_total).sum()": 1169.0,
	} {
		if v := value(t, e, src, s); !reflect.DeepEqual(v, want) {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
}

func TestExportColumns(t *testing.T) {
	e := newEnv(t, nil)
	at := kolkata(t, "2026-11-28 09:05")
	s := Map{
		"created_at": at.UTC(),
		"shop":       shopRow(true),
		"order_items": []any{
			map[string]any{"quantity": int64(2), "name": "Thums Up", "unit": "750 ml"},
			map[string]any{"quantity": int64(1), "name": "Pepsi", "unit": "2.25 L"},
		},
	}
	for src, want := range map[string]any{
		"date(created_at)": "2026-11-28",
		"time(created_at)": "09:05",
		"shop.name":        "Tanya Agency",
		"order_items.map(i, string(i.quantity) + ' x ' + i.name + ' (' + i.unit + ')').join('; ')": "2 x Thums Up (750 ml); 1 x Pepsi (2.25 L)",
	} {
		if v := value(t, e, src, s); v != want {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
	got, err := e.Template("orders-{from}-to-{to}.csv", Map{"from": "2026-11-01", "to": "2026-11-28"})
	if err != nil || got != "orders-2026-11-01-to-2026-11-28.csv" {
		t.Errorf("file = %q, %v", got, err)
	}
}

func TestInput(t *testing.T) {
	e := newEnv(t, nil)
	s := Map{"input": map[string]any{"reason": "Out of stock", "utr": ""}, "shop": "s1", "stock_count": int64(3)}
	for src, want := range map[string]any{
		"input.reason":       "Out of stock",
		"input.shop == null": true,
		"input.shop == null || shop == input.shop": true,
		"input.utr":            "",
		"input.missing.deeper": nil,
		"'shop' in input":      false,
		"'reason' in input":    true,
	} {
		if v := value(t, e, src, s); !reflect.DeepEqual(v, want) {
			t.Errorf("%s = %#v, want %#v", src, v, want)
		}
	}
	s["input"] = map[string]any{"shop": "s2"}
	if cond(t, e, "input.shop == null || shop == input.shop", s) {
		t.Errorf("another shop is kept")
	}
	s["input"] = map[string]any{"delta": int64(-5)}
	if v := value(t, e, "math.greatest(0, stock_count + input.delta)", s); v != int64(0) {
		t.Errorf("adjust_stock below 0 = %#v", v)
	}
}

func TestKeywordMatch(t *testing.T) {
	e := newEnv(t, nil)
	table := map[string]any{
		"beverages":         []any{"cold drink", "thums up", "real", "water", "tea"},
		"groceries-staples": []any{"atta", "oil", "ghee"},
		"personal-care":     []any{"hair oil", "soap"},
		"dairy-bakery":      []any{"butter", "milk"},
	}
	s := Map{"lookups": map[string]any{"category_keywords": table}}
	for name, want := range map[string]string{
		"Thums Up":             "beverages",
		"THUMS-UP 750ml":       "beverages",
		"Bisleri Water":        "beverages",
		"Aashirvaad Atta 5 kg": "groceries-staples",
		"Parachute Hair Oil":   "groceries-staples", // sorted: groceries before personal-care
		"Lux Soap":             "personal-care",
		"Teapot":               "other",
		"Realme phone":         "other",
		"":                     "other",
		"Amul Butter Ghee":     "dairy-bakery", // sorted keys: dairy before groceries
	} {
		s["name"] = name
		if v := value(t, e, "keyword_match(name, lookups.category_keywords, 'other')", s); v != want {
			t.Errorf("keyword_match(%q) = %v, want %v", name, v, want)
		}
	}
	// An Ordered table is read in its own order.
	ordered := orderedTable{keys: []string{"groceries-staples", "dairy-bakery"}, m: table}
	s["lookups"] = map[string]any{"category_keywords": ordered}
	s["name"] = "Amul Butter Ghee"
	if v := value(t, e, "keyword_match(name, lookups.category_keywords, 'other')", s); v != "groceries-staples" {
		t.Errorf("an ordered table's first match = %v", v)
	}
	// The app's own lookups where the scope gives none.
	e = newEnv(t, &spec.App{Timezone: "Asia/Kolkata", Lookups: map[string]any{"category_keywords": table}})
	if v := value(t, e, "keyword_match(name, lookups.category_keywords, 'other')", Map{"name": "Lux Soap"}); v != "personal-care" {
		t.Errorf("the app's lookups = %v", v)
	}
}

type orderedTable struct {
	keys []string
	m    map[string]any
}

func (o orderedTable) Keys() []string              { return o.keys }
func (o orderedTable) Lookup(k string) (any, bool) { v, ok := o.m[k]; return v, ok }

func TestTemplates(t *testing.T) {
	e := newEnv(t, nil)
	s := Map{"n": int64(3), "price": 40.5, "none": nil, "m": map[string]any{"a": "b"}}
	for msg, want := range map[string]string{
		"plain":               "plain",
		"{n} items":           "3 items",
		"₹{price}":            "₹40.5",
		"[{none}]":            "[]",
		"a } b":               "a } b",
		"{ {'k': 'v'}['k'] }": "v",
		"{'}' + 'x'}":         "}x",
		"{m.a}{n}":            "b3",
	} {
		got, err := e.Template(msg, s)
		if err != nil || got != want {
			t.Errorf("Template(%q) = %q, %v; want %q", msg, got, err, want)
		}
	}
	if _, err := e.Template("{unclosed", s); err == nil {
		t.Errorf("an unclosed piece is not an error")
	}
	if _, err := e.Template("{ }", s); err == nil {
		t.Errorf("an empty piece is not an error")
	}
	if _, err := e.Template("{nosuch}", s); err == nil {
		t.Errorf("an unknown name is not an error")
	}
}

func TestCompileErrors(t *testing.T) {
	e := newEnv(t, nil)
	for _, src := range []string{"a +", "nosuchfn(1)", "x.nosuchmethod()", "math.nosuch(1)"} {
		if _, err := e.Compile(src); err == nil {
			t.Errorf("Compile(%q) is not an error", src)
		}
	}
	for _, src := range []string{"a + b", "[1].sum()", "math.greatest(1, 2)", "keyword_match(a, b, c)", "date(x) + time(x)", "'a,b'.split(',')", "x.lowerAscii()"} {
		if _, err := e.Compile(src); err != nil {
			t.Errorf("Compile(%q): %v", src, err)
		}
	}
	p1, _ := e.Compile("a + b")
	p2, _ := e.Compile("a + b")
	if p1 != p2 {
		t.Errorf("a program is not reused")
	}
	if _, err := e.Value("nosuchname", Map{}); err == nil {
		t.Errorf("an unknown name is not an error when it runs")
	}
	if _, err := e.Bool("1 + 1", Map{}); err == nil {
		t.Errorf("a number is a condition")
	}
	if v, err := e.Bool("x", Map{"x": nil}); err != nil || v {
		t.Errorf("an empty condition = %v, %v", v, err)
	}
}

func TestConcurrent(t *testing.T) {
	e := newEnv(t, nil)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				v, err := e.Value("lines.map(l, l.price * l.qty).sum()", Map{"lines": []any{
					map[string]any{"price": 40.0, "qty": int64(i)},
				}})
				if err != nil || v != float64(40*i) {
					t.Errorf("concurrent eval = %v, %v", v, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}
