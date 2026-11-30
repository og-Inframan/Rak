package dataimport

import (
	"strings"
	"testing"
	"time"
)

func TestPhonesAsIndiansWriteThem(t *testing.T) {
	for in, want := range map[string]string{
		"9876543210":        "+919876543210",
		"+91 98765 43210":   "+919876543210",
		"+91-98765-43210":   "+919876543210",
		"919876543210":      "+919876543210",
		"09876543210":       "+919876543210",
		"(+91) 98765 43210": "+919876543210",
		"98765.43210":       "+919876543210",
	} {
		if got, ok := phoneOf(in); !ok || got != want {
			t.Errorf("phoneOf(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"12345", "5876543210", "080-2345-6789x", "asha@example.in", "+1 415 555 0100"} {
		if got, ok := phoneOf(in); ok {
			t.Errorf("phoneOf(%q) = %q, want none", in, got)
		}
	}
}

func TestRupeesAsTheyAreWritten(t *testing.T) {
	for in, want := range map[string]float64{
		"₹1,250.00":    1250,
		"Rs. 1,23,456": 123456,
		"rs 500":       500,
		"INR 99.5":     99.5,
		"1234.567":     1234.57,
		"₹ 450 /-":     450,
		"1,23,456.50":  123456.5,
		"-20":          -20,
	} {
		if got, ok := moneyOf(in); !ok || got != want {
			t.Errorf("moneyOf(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"abc", "12,34,5", "₹", "1.2.3"} {
		if got, ok := moneyOf(in); ok {
			t.Errorf("moneyOf(%q) = %v, want none", in, got)
		}
	}
}

func TestDatesDayFirstAsIndiaWritesThem(t *testing.T) {
	ist := func(y int, m time.Month, d, hh, mm int) time.Time { return time.Date(y, m, d, hh, mm, 0, 0, India) }
	for _, c := range []struct {
		in       string
		dayFirst bool
		want     time.Time
	}{
		{"04/03/2025", true, ist(2025, 3, 4, 0, 0)},
		{"04/03/2025", false, ist(2025, 4, 3, 0, 0)},
		{"4-3-25", true, ist(2025, 3, 4, 0, 0)},
		{"15/01/2025 10:30", true, ist(2025, 1, 15, 10, 30)},
		{"15/01/2025 7:30 PM", true, ist(2025, 1, 15, 19, 30)},
		{"2025-01-15", true, ist(2025, 1, 15, 0, 0)},
		{"12 Jan 2026", true, ist(2026, 1, 12, 0, 0)},
		{"Jan 12, 2026", true, ist(2026, 1, 12, 0, 0)},
		{"2025-01-15 10:23:45.123456+00", true, time.Date(2025, 1, 15, 10, 23, 45, 123456000, time.UTC)},
		{"2025-01-15T10:23:45Z", true, time.Date(2025, 1, 15, 10, 23, 45, 0, time.UTC)},
		{"1736936625", true, time.Unix(1736936625, 0)},
	} {
		got, ok := dateOf(c.in, c.dayFirst)
		if !ok || !got.Equal(c.want) {
			t.Errorf("dateOf(%q, %v) = %v %v, want %v", c.in, c.dayFirst, got, ok, c.want)
		}
	}
	for _, in := range []string{"31/02/2025", "13/13/2025", "tomorrow", "2025-13-01"} {
		if got, ok := dateOf(in, true); ok {
			t.Errorf("dateOf(%q) = %v, want none", in, got)
		}
	}
	// A column says which way it writes its dates: a 13th or later first is
	// day first, a 13th or later second is month first.
	us := Table{Columns: []string{"d"}, Rows: [][]string{{"01/02/2025"}, {"12/31/2025"}}}
	if columnInfo(us, 0).DayFirst {
		t.Fatal("12/31/2025 is month first")
	}
	in := Table{Columns: []string{"d"}, Rows: [][]string{{"01/02/2025"}, {"31/12/2025"}}}
	if !columnInfo(in, 0).DayFirst {
		t.Fatal("31/12/2025 is day first")
	}
}

func TestConvertNamesStatesAsTheAppDoes(t *testing.T) {
	tg := target{Name: "status", Type: "state", Values: []string{"pending", "out_for_delivery", "delivered"}}
	for in, want := range map[string]string{"Out for delivery": "out_for_delivery", "DELIVERED": "delivered", "out-for-delivery": "out_for_delivery"} {
		if v, why := convert(tg, in, ColumnInfo{}); v != want || why != "" {
			t.Errorf("%q: %v %q", in, v, why)
		}
	}
	if _, why := convert(tg, "lost", ColumnInfo{}); !strings.Contains(why, "is not one of pending, out_for_delivery, delivered") {
		t.Fatalf("lost: %q", why)
	}
	if v, _ := convert(target{Type: "money", Paise: true}, "45050", ColumnInfo{}); v != 450.5 {
		t.Fatalf("paise: %v", v)
	}
	if v, _ := convert(target{Type: "time_of_day"}, "7:30 PM", ColumnInfo{}); v != "19:30" {
		t.Fatalf("time: %v", v)
	}
	if v, _ := convert(target{Type: "slug"}, "Sweet Shop!", ColumnInfo{}); v != "sweet-shop" {
		t.Fatalf("slug: %v", v)
	}
}

// shopSchema is a RAK shop on the engine, as its _import/schema says it.
var shopSchema = Schema{App: "shop", Collections: []Collection{
	{Name: "categories", Key: []string{"slug"}, Fields: []Field{
		{Name: "slug", Type: "slug"}, {Name: "name", Type: "text", Required: true}}},
	{Name: "customers", Key: []string{}, Profile: true, Fields: []Field{
		{Name: "name", Type: "text"}, {Name: "phone", Type: "phone", Unique: true}, {Name: "email", Type: "email"},
		{Name: "city", Type: "text"}}},
	{Name: "products", Key: []string{}, Fields: []Field{
		{Name: "name", Type: "text", Required: true}, {Name: "price", Type: "money", Required: true},
		{Name: "category", Type: "ref", To: "categories"}, {Name: "photo", Type: "photo"},
		{Name: "is_active", Type: "bool", Default: true}}},
	{Name: "orders", Key: []string{"order_code"}, Fields: []Field{
		{Name: "order_code", Type: "sequence", Engine: true, Prefix: "AD-"},
		{Name: "customer", Type: "ref", To: "customers", Required: true, Owner: true, Engine: true},
		{Name: "total", Type: "money"}, {Name: "address", Type: "text"}, {Name: "placed_at", Type: "timestamp"}},
		Flows: []Flow{{Name: "status", States: []string{"pending", "confirmed", "delivered", "cancelled"}}}},
	{Name: "bookings", Key: []string{}, Fields: []Field{
		{Name: "user", Type: "user", Engine: true, Owner: true}, {Name: "service", Type: "text", Required: true},
		{Name: "starts_at", Type: "timestamp"}}},
}}

// A Rocket app's Supabase project, its tables exported as CSV from the
// table editor (and auth.users from the SQL editor).
func supabaseExport() []Table {
	return []Table{
		{Name: "profiles_rows", Columns: []string{"id", "full_name", "mobile_number", "email", "city", "created_at", "avatar_url"},
			Rows: [][]string{
				{"3f1c2b9e-1d2a-4c5e-9f00-0a1b2c3d4e5f", "Asha Rao", "+91 98765 43210", "asha@example.in", "Pune", "2025-01-15 10:23:45.123456+00", ""},
				{"7a2b9c10-2222-4c5e-9f00-0a1b2c3d4e5f", "Ravi Kumar", "9123456789", "", "Indore", "2025-02-01 08:00:00+00", ""},
				{"8c3d0e21-3333-4c5e-9f00-0a1b2c3d4e5f", "No Contact", "", "", "Goa", "2025-02-02 08:00:00+00", ""},
			}},
		{Name: "categories", Columns: []string{"id", "name", "slug"},
			Rows: [][]string{{"1", "Sweets", "sweets"}, {"2", "Namkeen", "namkeen"}}},
		{Name: "products", Columns: []string{"id", "title", "price", "category_id", "image_url", "is_available"},
			Rows: [][]string{{"101", "Kaju Katli", "₹850.00", "1", "https://x.example/k.jpg", "true"}, {"102", "Bhujia", "120", "2", "", "false"}}},
		{Name: "orders_rows", Columns: []string{"id", "user_id", "total_amount", "status", "delivery_address", "created_at"},
			Rows: [][]string{
				{"5001", "3f1c2b9e-1d2a-4c5e-9f00-0a1b2c3d4e5f", "₹1,250.00", "Delivered", "12 MG Road, Pune", "15/01/2025 18:30"},
				{"5002", "7a2b9c10-2222-4c5e-9f00-0a1b2c3d4e5f", "abc", "Pending", "", "31/01/2025 09:00"},
				{"5003", "deadbeef-0000-4c5e-9f00-0a1b2c3d4e5f", "99", "lost", "", "01/02/2025 09:00"},
			}},
		{Name: "appointments", Columns: []string{"id", "user_id", "service_name", "slot_time"},
			Rows: [][]string{{"a1", "3f1c2b9e-1d2a-4c5e-9f00-0a1b2c3d4e5f", "Facial", "2026-12-01T10:00:00+05:30"}}},
	}
}

func colTo(fp FilePlan, column string) ColumnPlan {
	for _, cp := range fp.Columns {
		if cp.Column == column {
			return cp
		}
	}
	return ColumnPlan{}
}

func fileOf(p Plan, name string) FilePlan {
	for _, fp := range p.Files {
		if fp.File == name {
			return fp
		}
	}
	return FilePlan{}
}

func TestProposeMatchesASupabaseExport(t *testing.T) {
	p := Propose(shopSchema, supabaseExport())
	for file, coll := range map[string]string{
		"profiles_rows": "customers", "categories": "categories", "products": "products",
		"orders_rows": "orders", "appointments": "bookings",
	} {
		if got := fileOf(p, file).Collection; got != coll {
			t.Errorf("%s goes to %q, want %q", file, got, coll)
		}
	}
	want := map[string]map[string]ColumnPlan{
		"profiles_rows": {
			"id": {To: Source}, "full_name": {To: "name"}, "mobile_number": {To: "phone"}, "email": {To: "email"},
			"city": {To: "city"}, "created_at": {To: "created_at"},
		},
		"categories": {"id": {To: Source}, "name": {To: "name"}, "slug": {To: "slug"}},
		"products": {
			"id": {To: Source}, "title": {To: "name"}, "price": {To: "price"},
			"category_id": {To: "category", RefBy: RefBySource}, "image_url": {To: "photo"}, "is_available": {To: "is_active"},
		},
		"orders_rows": {
			"id": {To: Source}, "user_id": {To: "customer", RefBy: RefBySource}, "total_amount": {To: "total"},
			"status": {To: "status"}, "delivery_address": {To: "address"}, "created_at": {To: "created_at"},
		},
		"appointments": {"id": {To: Source}, "user_id": {To: "user"}, "service_name": {To: "service"}, "slot_time": {To: "starts_at"}},
	}
	for file, cols := range want {
		fp := fileOf(p, file)
		for col, w := range cols {
			got := colTo(fp, col)
			if got.To != w.To || got.RefBy != w.RefBy {
				t.Errorf("%s.%s goes to %q (by %q), want %q (by %q)", file, col, got.To, got.RefBy, w.To, w.RefBy)
			}
		}
	}
	if fp := fileOf(p, "profiles_rows"); colTo(fp, "avatar_url").To != "" {
		t.Errorf("avatar_url goes to %q: customers have no photo", colTo(fp, "avatar_url").To)
	}
	if fileOf(p, "products").Key != "" || fileOf(p, "customers").Key != "" {
		t.Errorf("keys %q %q", fileOf(p, "products").Key, fileOf(p, "customers").Key)
	}
}

func TestPreviewSaysWhatWillNotCome(t *testing.T) {
	tables := supabaseExport()
	p := Propose(shopSchema, tables)
	pv := MakePreview(p, tables)
	if !pv.Ready {
		t.Fatalf("not ready: %+v", pv)
	}
	if strings.Join(pv.Order, ",") != "profiles_rows,categories,products,orders_rows,appointments" {
		t.Fatalf("order %v", pv.Order)
	}
	var orders, profiles FilePreview
	for _, f := range pv.Files {
		switch f.File {
		case "orders_rows":
			orders = f
		case "profiles_rows":
			profiles = f
		}
	}
	if orders.Rows != 3 || orders.Brought != 1 {
		t.Fatalf("orders brought %d of %d: %+v", orders.Brought, orders.Rows, orders.Problems)
	}
	text := ""
	for _, pr := range orders.Problems {
		text += pr.Level + ": " + pr.Text + "\n"
	}
	for _, want := range []string{
		`warning: 1 row is left out: total amount "abc" does not read as an amount in rupees.`,
		`warning: 1 row is left out: status "lost" is not one of pending, confirmed, delivered, cancelled.`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("orders' problems %s, want %q", text, want)
		}
	}
	s := orders.Sample[0]
	if s["total"] != "₹1250.00" || s["status"] != "delivered" || s["created_at"] != "15 Jan 2025, 6:30 PM" {
		t.Fatalf("sample %v", s)
	}
	if profiles.Brought != 2 || !strings.Contains(problemText(profiles), "no email or mobile number") {
		t.Fatalf("profiles %d: %s", profiles.Brought, problemText(profiles))
	}
	// A customer that no file brings is said, and the app leaves it out.
	p2 := p
	p2.Files = append([]FilePlan(nil), p.Files...)
	tables[3].Rows[1][1] = "11111111-0000-4c5e-9f00-0a1b2c3d4e5f"
	tables[3].Rows[1][2] = "10"
	tables[3].Rows[1][3] = "Pending"
	pv = MakePreview(p2, tables)
	for _, f := range pv.Files {
		if f.File == "orders_rows" && !strings.Contains(problemText(f), "1 row name customer not in your files") {
			t.Fatalf("missing customer: %s", problemText(f))
		}
	}
}

func problemText(f FilePreview) string {
	var b strings.Builder
	for _, p := range f.Problems {
		b.WriteString(p.Level + ": " + p.Text + "\n")
	}
	return b.String()
}

func TestCheckHoldsBackAPlanThatCannotWork(t *testing.T) {
	tables := supabaseExport()
	p := Propose(shopSchema, tables)
	for i := range p.Files {
		if p.Files[i].File == "products" {
			for j := range p.Files[i].Columns {
				if p.Files[i].Columns[j].Column == "price" {
					p.Files[i].Columns[j].To = "" // every product needs a price
				}
			}
		}
		if p.Files[i].File == "categories" {
			p.Files[i].Collection = "" // so no file brings the categories' ids
		}
	}
	problems := Check(p, tables)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"products: Every product needs price", "products: Category id names categories by their ids in the old app"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems %s\nwant %q", joined, want)
		}
	}
}

func TestPeopleAreFoundByTheirIdsForUserFields(t *testing.T) {
	tables := supabaseExport()
	p := Propose(shopSchema, tables)
	byName := map[string]Table{}
	for _, tb := range tables {
		byName[tb.Name] = tb
	}
	people := peopleOf(shopSchema, p, byName)
	rows := newRows(shopSchema, fileOf(p, "appointments"), byName["appointments"], people)
	er, rerr := rows.row(0)
	if rerr != nil {
		t.Fatal(rerr.Error)
	}
	u, _ := er.Values["user"].(map[string]any)
	if u["email"] != "asha@example.in" || u["phone"] != "+919876543210" || er.Source != "a1" || er.Values["starts_at"] != "2026-12-01T10:00:00+05:30" {
		t.Fatalf("row %+v", er)
	}
	// A profile's person is the row's own email and phone.
	rows = newRows(shopSchema, fileOf(p, "profiles_rows"), byName["profiles_rows"], people)
	er, rerr = rows.row(1)
	if rerr != nil || er.Values["phone"] != "+919123456789" || er.Values["name"] != "Ravi Kumar" {
		t.Fatalf("Ravi %+v %v", er, rerr)
	}
	if _, rerr = rows.row(2); rerr == nil || rerr.Row != 4 {
		t.Fatalf("a profile with no contact: %+v", rerr)
	}
}

// TestColumnNamesAsPeopleWriteThem: the headers of a spreadsheet an Indian
// business keeps, or of a Supabase table, each matched to the field it
// means by its name and what it holds: no model is asked.
func TestColumnNamesAsPeopleWriteThem(t *testing.T) {
	schema := Schema{Collections: []Collection{{Name: "orders", Fields: []Field{
		{Name: "name", Type: "text"}, {Name: "phone", Type: "phone"}, {Name: "email", Type: "email"},
		{Name: "pincode", Type: "text"}, {Name: "total", Type: "money"}, {Name: "address", Type: "text"},
		{Name: "city", Type: "text"}, {Name: "notes", Type: "text"}, {Name: "quantity", Type: "int"},
		{Name: "customer", Type: "ref", To: "customers"}},
		Flows: []Flow{{Name: "status", States: []string{"pending", "delivered"}}}}}}
	for _, c := range []struct{ header, value, want string }{
		{"Customer Name", "Asha K", "name"},
		{"Mobile No.", "98200 00001", "phone"},
		{"WhatsApp No", "+91 90000 00002", "phone"},
		{"Phone (+91)", "9000000004", "phone"},
		{"Contact No", "090000 00005", "phone"},
		{"E-mail ID", "asha@example.in", "email"},
		{"Email Address", "asha@example.in", "email"},
		{"Pin Code", "411001", "pincode"},
		{"Amount (₹)", "₹1,250", "total"},
		{"Total Amount", "1250.00", "total"},
		{"Price (Rs)", "Rs. 450", "total"},
		{"amount_inr", "450", "total"},
		{"Address Line 1", "12 MG Road", "address"},
		{"City/Town", "Pune", "city"},
		{"Remarks", "Call before coming", "notes"},
		{"Qty", "2", "quantity"},
		{"Order Status", "Delivered", "status"},
		{"customerId", "c-1", "customer"},
		{"created_at", "2025-01-15 10:23:45.123456+00", "created_at"},
		{"createdAt", "15/01/2025 18:30", "created_at"},
		// What holds none of the app's fields is left out, never forced.
		{"Order Date", "15/01/2025", ""},
		{"avatar_url", "https://x.example/a.jpg", ""},
		// A name that fits but values that cannot be one: no phone of emails.
		{"Mobile", "asha@example.in", ""},
	} {
		tb := Table{Name: "orders", Columns: []string{c.header}, Rows: [][]string{{c.value}, {c.value}}}
		got := proposeColumns(schema, "orders", tb, []ColumnInfo{columnInfo(tb, 0)})[0].To
		if got != c.want {
			t.Errorf("%q (%s) goes to %q, want %q", c.header, c.value, got, c.want)
		}
	}
}
