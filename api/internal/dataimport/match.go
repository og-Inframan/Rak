package dataimport

import (
	"sort"
	"strings"
	"unicode"
)

// Plan is how an import's files map to the app: the app's schema as it was
// read, and each file's collection and columns.
type Plan struct {
	Schema Schema     `json:"schema"`
	Files  []FilePlan `json:"files"`
}

// FilePlan is one file's: the collection its rows go to ("" for none, or
// People: read only to find the people other files name), the field rows
// are matched by (an upsert; "" for the collection's own key, or none), and
// where each column goes.
type FilePlan struct {
	File       string       `json:"file"`
	Collection string       `json:"collection"`
	Key        string       `json:"key,omitempty"`
	Columns    []ColumnPlan `json:"columns"`
}

// ColumnPlan is where one column goes: a field, a flow's state, created_at
// or updated_at, Source (the row's id in the app it came from), the person
// (PersonEmail, PersonPhone, PersonName), or "" for nowhere. RefBy is how a
// ref's values name their rows: RefBySource (an id the import brings,
// from the file of that collection), a field of its collection (a customer
// by phone), or "" (its key or id in the app). Paise says a money column
// holds paise.
type ColumnPlan struct {
	Column string `json:"column"`
	To     string `json:"to"`
	RefBy  string `json:"ref_by,omitempty"`
	Paise  bool   `json:"paise,omitempty"`
}

// The special targets of a column, and People, a file read only to find
// the people other files name.
const (
	Source      = "_source"
	PersonEmail = "_email"
	PersonPhone = "_phone"
	PersonName  = "_name"
	People      = "_people"
	RefBySource = "source"
)

// target is what a column may go to: its name and type as convert reads it.
type target struct {
	Name   string   `json:"name"`
	Label  string   `json:"label"`
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	To     string   `json:"to,omitempty"`
	// Required says a row needs it (and the engine gives it no default).
	Required bool `json:"required,omitempty"`
	Unique   bool `json:"unique,omitempty"`
	Paise    bool `json:"-"`
}

// Targets are what a column of a file going to c may go to, in the order
// shown.
func Targets(s Schema, c *Collection) []target {
	var out []target
	if c == nil {
		return out
	}
	for _, f := range c.Fields {
		t := target{Name: f.Name, Label: words(f.Name), Type: f.Type, Values: f.Values, To: f.To, Unique: f.Unique,
			Required: f.Required && !f.Default && !f.Engine}
		if f.Type == "ref" && f.Owner && c.Field(f.Name) != nil {
			t.Required = f.Required
		}
		out = append(out, t)
	}
	for _, fl := range c.Flows {
		out = append(out, target{Name: fl.Name, Label: words(fl.Name), Type: "state", Values: fl.States})
	}
	out = append(out, target{Name: "created_at", Label: "Created at", Type: "timestamp"})
	if c.Timestamps {
		out = append(out, target{Name: "updated_at", Label: "Updated at", Type: "timestamp"})
	}
	out = append(out, target{Name: Source, Label: "Its id in the old app", Type: "source"})
	if c.Profile {
		if c.Field("email") == nil || c.Field("email").Type != "email" {
			out = append(out, target{Name: PersonEmail, Label: "Their email (to sign in)", Type: "email"})
		}
		if c.Field("phone") == nil || c.Field("phone").Type != "phone" {
			out = append(out, target{Name: PersonPhone, Label: "Their mobile number (to sign in)", Type: "phone"})
		}
		if c.Field("name") == nil {
			out = append(out, target{Name: PersonName, Label: "Their name", Type: "text"})
		}
	}
	return out
}

// peopleTargets are what a column of a People file may go to.
func peopleTargets() []target {
	return []target{
		{Name: Source, Label: "Their id in the old app", Type: "source"},
		{Name: PersonEmail, Label: "Email", Type: "email"},
		{Name: PersonPhone, Label: "Mobile number", Type: "phone"},
		{Name: PersonName, Label: "Name", Type: "text"},
	}
}

func targetOf(s Schema, fp FilePlan, name string) (target, bool) {
	var ts []target
	if fp.Collection == People {
		ts = peopleTargets()
	} else {
		ts = Targets(s, s.Collection(fp.Collection))
	}
	for _, t := range ts {
		if t.Name == name {
			return t, true
		}
	}
	return target{}, false
}

// words is a name as words: order_items is "Order items".
func words(name string) string {
	s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(name, "_", " "), "-", " "))
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// norm is a name as compared: lower case, its words joined by "_", camelCase
// split ("customerPhone" is customer_phone).
func norm(name string) string {
	var b strings.Builder
	prevLower := false
	for _, r := range name {
		switch {
		case unicode.IsUpper(r):
			if prevLower {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			prevLower = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
		default:
			b.WriteByte('_')
			prevLower = false
		}
	}
	parts := strings.FieldsFunc(b.String(), func(r rune) bool { return r == '_' })
	return strings.Join(parts, "_")
}

// singular is a word without its plural: categories → category, orders →
// order, statuses → status, addresses → address.
func singular(w string) string {
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "uses"), strings.HasSuffix(w, "xes"), strings.HasSuffix(w, "ches"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && len(w) > 3:
		return w[:len(w)-1]
	}
	return w
}

// stem is a name as matched: normalized, each word singular, "_id" and
// "_uuid" taken off the end, and the currency a money column names ("Price
// (Rs)", "amount_inr", "Total in rupees").
func stem(name string) string {
	n := norm(name)
	for _, suf := range []string{"_in_rs", "_in_inr", "_in_rupees", "_rs", "_inr", "_rupees", "_rupee"} {
		if strings.HasSuffix(n, suf) && len(n) > len(suf) {
			n = strings.TrimSuffix(n, suf)
			break
		}
	}
	for _, suf := range []string{"_uuid", "_id", "_fk", "_ref"} {
		if strings.HasSuffix(n, suf) && len(n) > len(suf) {
			n = strings.TrimSuffix(n, suf)
			break
		}
	}
	parts := strings.Split(n, "_")
	for i, p := range parts {
		parts[i] = singular(p)
	}
	return strings.Join(parts, "_")
}

// synonyms are names of one thing; each group's first is what the others
// are compared as.
var synonyms = [][]string{
	{"phone", "mobile", "mobile_number", "phone_number", "phone_no", "mobile_no", "contact", "contact_number", "contact_no",
		"whatsapp", "whatsapp_number", "whatsapp_no", "whats_app", "whats_app_number", "whats_app_no", "cell", "cell_phone",
		"tel", "telephone", "mob", "mobile_phone", "number"},
	{"email", "email_address", "mail", "e_mail", "email_id", "mail_id"},
	{"name", "full_name", "fullname", "display_name", "customer_name", "client_name", "user_name", "username", "person_name",
		"title", "product_name", "item_name"},
	{"created_at", "created", "created_on", "inserted_at", "date_created", "creation_date", "created_date", "added_on", "timestamp", "createdat"},
	{"updated_at", "updated", "modified_at", "updated_on", "last_modified", "modified"},
	{"price", "amount", "total", "cost", "rate", "mrp", "selling_price", "total_amount", "grand_total", "fee", "charge"},
	{"quantity", "qty", "count", "units"},
	{"description", "desc", "details", "about", "summary"},
	{"address", "addr", "address_line", "street", "address_line_1", "full_address"},
	{"pincode", "pin", "pin_code", "zip", "zipcode", "zip_code", "postal_code", "postcode"},
	{"photo", "image", "image_url", "photo_url", "picture", "picture_url", "avatar", "avatar_url", "thumbnail", "img", "image_link"},
	{"note", "notes", "remark", "remarks", "comment", "comments"},
	{"status", "state", "stage"},
	{"customer", "client", "user", "buyer", "member", "patient", "guest", "profile", "owner"},
	{"product", "item", "dish", "menu_item", "service"},
	{"category", "categorie", "type", "group"},
	{"starts_at", "start", "start_time", "starts", "slot", "slot_time", "appointment_time", "booking_time", "scheduled_at", "date_time", "datetime", "time"},
	{"date", "day", "booking_date", "appointment_date"},
	{"booking", "appointment", "reservation", "visit", "session"},
	{"order", "purchase", "sale"},
	{"city", "town", "district"},
	{"is_active", "active", "enabled", "available", "is_available", "in_stock"},
}

var synonymOf = func() map[string]string {
	m := map[string]string{}
	for _, g := range synonyms {
		for _, w := range g {
			if _, ok := m[w]; !ok {
				m[w] = g[0]
			}
		}
	}
	return m
}()

// canonical is a stemmed name as its synonym group names it.
func canonical(stemmed string) string {
	if c, ok := synonymOf[stemmed]; ok {
		return c
	}
	if c, ok := synonymOf[norm(stemmed)]; ok {
		return c
	}
	return stemmed
}

// nameScore is how well a column's name matches a target's, 0 to 100.
func nameScore(col, field string) int {
	if norm(col) == norm(field) {
		return 100
	}
	sc, sf := stem(col), stem(field)
	if sc == sf {
		return 92
	}
	for _, a := range []string{canonical(norm(col)), canonical(sc)} {
		for _, b := range []string{canonical(norm(field)), canonical(sf)} {
			if a == b {
				return 80
			}
		}
	}
	// The field's words end the column's: customer_phone for phone.
	if strings.HasSuffix(sc, "_"+sf) || strings.HasPrefix(sc, sf+"_") {
		return 62
	}
	cw := strings.Split(sc, "_")
	last := canonical(cw[len(cw)-1])
	if last == canonical(sf) && len(cw) > 1 {
		return 58
	}
	return 0
}

// kindFits is how a column's values fit a target's type: a bonus where they
// say it is one (a column of phones for a phone), a penalty where they
// cannot be one.
func kindFits(info ColumnInfo, t target) int {
	if info.Kind == kindEmpty {
		return 0
	}
	k := info.Kind
	switch t.Type {
	case "phone":
		if k == kindPhone {
			return 20
		}
		if k == kindText || k == kindEmail || k == kindDate || k == kindID {
			return -60
		}
	case "email":
		if k == kindEmail {
			return 20
		}
		return -60
	case "timestamp":
		if k == kindDate {
			return 15
		}
		if k == kindInt && info.Samples != nil && len(info.Samples) > 0 && len(info.Samples[0]) >= 10 {
			return 0
		}
		return -50
	case "time_of_day":
		if k == kindText || k == kindDate {
			return 5
		}
		return -40
	case "money":
		if k == kindMoney {
			return 15
		}
		if k == kindInt || k == kindNumber {
			return 5
		}
		return -50
	case "int":
		if k == kindInt {
			return 10
		}
		if k == kindNumber || k == kindMoney {
			return -10
		}
		return -50
	case "bool":
		if k == kindBool || k == kindInt && info.Distinct <= 2 {
			return 10
		}
		return -50
	case "ref", "user", "source":
		if k == kindID || k == kindInt {
			return 5
		}
	case "enum", "state":
		if info.Distinct > 0 && info.Distinct <= len(t.Values)+2 {
			return 5
		}
		return -15
	case "text", "slug":
		if k == kindText {
			return 3
		}
	}
	return 0
}

// isIDColumn says a column is a table's own id: "id", "uuid", "_id", or
// "<table>_id" first among them.
func isIDColumn(col, table string, i int) bool {
	n := norm(col)
	switch n {
	case "id", "uuid", "key", "pk", "object_id", "doc_id":
		return true
	}
	if strings.TrimPrefix(col, "_") == "id" {
		return true
	}
	return i == 0 && stem(col) == stem(table)
}

// Propose is the plan RAK proposes for tables, from the schema alone: each
// table's collection (by its name and its columns), each column's target,
// and how refs name their rows. The customer changes what they like of it.
func Propose(s Schema, tables []Table) Plan {
	p := Plan{Schema: s}
	infos := make([][]ColumnInfo, len(tables))
	for i, t := range tables {
		infos[i] = make([]ColumnInfo, len(t.Columns))
		for j := range t.Columns {
			infos[i][j] = columnInfo(t, j)
		}
	}
	// Each table's collection: the best of the collections, each taken by
	// one table, the best pairs first.
	type pair struct {
		t     int
		coll  string
		score int
	}
	var pairs []pair
	for i, t := range tables {
		for _, c := range s.Collections {
			pairs = append(pairs, pair{i, c.Name, collectionScore(s, &c, t, infos[i])})
		}
		if looksLikePeople(t, infos[i]) {
			pairs = append(pairs, pair{i, People, 55})
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool { return pairs[a].score > pairs[b].score })
	chosen := map[int]string{}
	taken := map[string]bool{}
	for _, pr := range pairs {
		if pr.score < 45 {
			break
		}
		if _, ok := chosen[pr.t]; ok || (taken[pr.coll] && pr.coll != People) {
			continue
		}
		chosen[pr.t] = pr.coll
		taken[pr.coll] = true
	}
	for i, t := range tables {
		fp := FilePlan{File: t.Name, Collection: chosen[i]}
		fp.Columns = proposeColumns(s, fp.Collection, t, infos[i])
		p.Files = append(p.Files, fp)
	}
	proposeRefs(&p, tables, infos)
	for i := range p.Files {
		p.Files[i].Key = proposeKey(s, p.Files[i])
	}
	return p
}

// looksLikePeople says a table is a list of people (Supabase's auth.users
// exported): an id, and an email or a phone.
func looksLikePeople(t Table, infos []ColumnInfo) bool {
	hasID, hasContact := false, false
	for j, c := range t.Columns {
		if isIDColumn(c, t.Name, j) {
			hasID = true
		}
		if infos[j].Kind == kindEmail || infos[j].Kind == kindPhone {
			hasContact = true
		}
	}
	n := stem(t.Name)
	return hasID && hasContact && (strings.Contains(n, "user") || strings.Contains(n, "auth") || strings.Contains(n, "account"))
}

// collectionScore is how well a table fits a collection: its name, and how
// many of its columns find a field.
func collectionScore(s Schema, c *Collection, t Table, infos []ColumnInfo) int {
	score := 0
	tn, cn := stem(tableStem(t.Name)), stem(c.Name)
	switch {
	case tn == cn:
		score = 60
	case canonical(tn) == canonical(cn):
		score = 45
	case strings.Contains(tn, cn) || strings.Contains(cn, tn):
		score = 30
	}
	if c.Profile && (strings.Contains(tn, "user") || strings.Contains(tn, "profile") || strings.Contains(tn, "account")) {
		score = max(score, 45)
	}
	targets := Targets(s, c)
	matched, required, requiredMet := 0, 0, 0
	for _, tg := range targets {
		if tg.Required {
			required++
		}
	}
	for j, col := range t.Columns {
		best := 0
		var bestT target
		for _, tg := range targets {
			if tg.Name == Source || tg.Name == "created_at" || tg.Name == "updated_at" {
				continue
			}
			sc := nameScore(col, tg.Name)
			if sc > 0 {
				sc += kindFits(infos[j], tg)
			}
			if sc > best {
				best, bestT = sc, tg
			}
		}
		if best >= 55 {
			matched++
			if bestT.Required {
				requiredMet++
			}
		}
	}
	if len(t.Columns) > 0 {
		score += 40 * matched / len(t.Columns)
	}
	if required > 0 {
		score += 15 * requiredMet / required
	}
	if matched == 0 && score < 60 {
		score /= 2
	}
	return score
}

// tableStem is a table's name as compared: its last part ("public.orders"
// is orders), without what an export puts after it ("orders_rows" is
// Supabase's export of orders; "orders (2)" a second file of them).
func tableStem(name string) string {
	n := lastPart(name)
	if i := strings.Index(n, " ("); i > 0 {
		n = n[:i]
	}
	n = norm(n)
	for _, suf := range []string{"_rows", "_export", "_data", "_table", "_list", "_backup"} {
		n = strings.TrimSuffix(n, suf)
	}
	return n
}

func lastPart(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 && !strings.Contains(name[i:], " ") {
		return name[i+1:]
	}
	return name
}

// proposeColumns is each column's target in a file going to coll: the best
// target for each, each target taken once, the best pairs first.
func proposeColumns(s Schema, coll string, t Table, infos []ColumnInfo) []ColumnPlan {
	out := make([]ColumnPlan, len(t.Columns))
	for j, col := range t.Columns {
		out[j] = ColumnPlan{Column: col, Paise: strings.Contains(norm(col), "paise")}
	}
	if coll == "" {
		return out
	}
	var targets []target
	if coll == People {
		targets = peopleTargets()
	} else {
		targets = Targets(s, s.Collection(coll))
	}
	type pair struct {
		col, score int
		to         string
	}
	var pairs []pair
	for j, col := range t.Columns {
		if isIDColumn(col, t.Name, j) {
			pairs = append(pairs, pair{j, 95, Source})
		}
		for _, tg := range targets {
			if tg.Name == Source {
				continue
			}
			name := strings.TrimPrefix(tg.Name, "_")
			sc := nameScore(col, name)
			if tg.Name == PersonName && sc == 0 {
				sc = nameScore(col, "name")
			}
			if sc == 0 {
				continue
			}
			sc += kindFits(infos[j], tg)
			pairs = append(pairs, pair{j, sc, tg.Name})
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool { return pairs[a].score > pairs[b].score })
	colDone := map[int]bool{}
	tgDone := map[string]bool{}
	for _, pr := range pairs {
		if pr.score < 50 || colDone[pr.col] || tgDone[pr.to] {
			continue
		}
		out[pr.col].To = pr.to
		colDone[pr.col], tgDone[pr.to] = true, true
	}
	return out
}

// proposeRefs says how each ref column names its rows: by the ids another
// file of its collection brings where its values are among them, by a
// field of its collection its values look like (a phone, an email), else
// as the app names rows.
func proposeRefs(p *Plan, tables []Table, infos [][]ColumnInfo) {
	// The ids each collection's file brings.
	ids := map[string]map[string]bool{}
	for i, fp := range p.Files {
		for j, cp := range fp.Columns {
			if cp.To != Source || fp.Collection == "" {
				continue
			}
			set := ids[fp.Collection]
			if set == nil {
				set = map[string]bool{}
				ids[fp.Collection] = set
			}
			for _, row := range tables[i].Rows {
				if j < len(row) && strings.TrimSpace(row[j]) != "" {
					set[strings.TrimSpace(row[j])] = true
				}
			}
		}
	}
	for i := range p.Files {
		fp := &p.Files[i]
		c := p.Schema.Collection(fp.Collection)
		if c == nil {
			continue
		}
		for j := range fp.Columns {
			cp := &fp.Columns[j]
			f := c.Field(cp.To)
			if f == nil || f.Type != "ref" {
				continue
			}
			found, total := 0, 0
			for n, row := range tables[i].Rows {
				if n >= sampleRows {
					break
				}
				if j >= len(row) || strings.TrimSpace(row[j]) == "" {
					continue
				}
				total++
				if ids[f.To][strings.TrimSpace(row[j])] {
					found++
				}
			}
			to := p.Schema.Collection(f.To)
			switch {
			case total > 0 && found*2 >= total:
				cp.RefBy = RefBySource
			case infos[i][j].Kind == kindPhone && to.Field("phone") != nil:
				cp.RefBy = "phone"
			case infos[i][j].Kind == kindEmail && to.Field("email") != nil:
				cp.RefBy = "email"
			case infos[i][j].Kind == kindID && len(ids[f.To]) > 0:
				cp.RefBy = RefBySource
			}
		}
	}
}

// proposeKey is the field a file's rows are matched by: none where the
// collection has a key of its own (the engine matches by it) or is a
// profile (matched by the person), else a unique field the file gives (a
// phone, an email), else none.
func proposeKey(s Schema, fp FilePlan) string {
	c := s.Collection(fp.Collection)
	if c == nil || c.Profile || len(c.Key) > 0 {
		return ""
	}
	for _, pref := range []string{"phone", "email"} {
		for _, cp := range fp.Columns {
			if f := c.Field(cp.To); f != nil && f.Unique && f.Type == pref {
				return f.Name
			}
		}
	}
	for _, cp := range fp.Columns {
		if f := c.Field(cp.To); f != nil && f.Unique && f.Type != "bool" && f.Type != "user" {
			return f.Name
		}
	}
	return ""
}
