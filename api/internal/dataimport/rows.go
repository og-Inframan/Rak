package dataimport

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// person is someone a row names, as the engine takes them.
type person struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	Phone string `json:"phone,omitempty"`
}

func (p person) empty() bool { return p.Email == "" && p.Phone == "" }

// engineRow and engineBatch are a batch as the engine's
// POST /api/_import/rows takes it.
type engineRow struct {
	N      int            `json:"n"`
	Source string         `json:"source,omitempty"`
	Values map[string]any `json:"values"`
	Person *person        `json:"person,omitempty"`
}

type engineBatch struct {
	Import     string            `json:"import"`
	Collection string            `json:"collection"`
	Key        string            `json:"key,omitempty"`
	Refs       map[string]string `json:"refs,omitempty"`
	Rows       []engineRow       `json:"rows"`
}

// RowError is a row that was not brought, and why: its file, its number
// there (the header is row 1), the column it is about, and its cells.
type RowError struct {
	File   string            `json:"file"`
	Row    int               `json:"row"`
	Column string            `json:"column,omitempty"`
	Error  string            `json:"error"`
	Cells  map[string]string `json:"cells,omitempty"`
}

// rowsOf turns a file's rows into the engine's, by its plan.
type rowsOf struct {
	plan   FilePlan
	table  Table
	coll   *Collection
	conv   []colConv
	people map[string]person
}

type colConv struct {
	col    int
	to     target
	info   ColumnInfo
	refBy  string
	column string
}

// newRows is a file's converter; people are the people every file of the
// import names, by their id in the old app.
func newRows(s Schema, fp FilePlan, t Table, people map[string]person) *rowsOf {
	r := &rowsOf{plan: fp, table: t, coll: s.Collection(fp.Collection), people: people}
	index := map[string]int{}
	for j, c := range t.Columns {
		index[c] = j
	}
	for _, cp := range fp.Columns {
		j, ok := index[cp.Column]
		if !ok || cp.To == "" {
			continue
		}
		tg, ok := targetOf(s, fp, cp.To)
		if !ok {
			continue
		}
		tg.Paise = cp.Paise
		r.conv = append(r.conv, colConv{col: j, to: tg, info: columnInfo(t, j), refBy: cp.RefBy, column: cp.Column})
	}
	return r
}

// cells is a row's cells by column.
func (r *rowsOf) cells(i int) map[string]string {
	out := map[string]string{}
	row := r.table.Rows[i]
	for j, c := range r.table.Columns {
		if j < len(row) && row[j] != "" {
			out[c] = row[j]
		}
	}
	return out
}

// row is row i (its number in its file is i+2) as the engine takes it, or
// why it cannot be sent.
func (r *rowsOf) row(i int) (engineRow, *RowError) {
	cells := r.table.Rows[i]
	n := i + 2
	out := engineRow{N: n, Values: map[string]any{}}
	var who person
	fail := func(column, msg string) (engineRow, *RowError) {
		return engineRow{}, &RowError{File: r.plan.File, Row: n, Column: column, Error: msg, Cells: r.cells(i)}
	}
	for _, c := range r.conv {
		raw := ""
		if c.col < len(cells) {
			raw = strings.TrimSpace(cells[c.col])
		}
		switch c.to.Name {
		case Source:
			out.Source = raw
			continue
		case PersonEmail, PersonPhone, PersonName:
			v, why := convert(c.to, raw, c.info)
			if why != "" {
				return fail(c.column, fmt.Sprintf("%s %q %s.", words(c.column), short(raw, 40), why))
			}
			s, _ := v.(string)
			switch c.to.Name {
			case PersonEmail:
				who.Email = s
			case PersonPhone:
				who.Phone = s
			case PersonName:
				who.Name = s
			}
			continue
		}
		if raw == "" {
			continue
		}
		switch c.to.Type {
		case "ref":
			out.Values[c.to.Name] = raw
		case "user":
			if p, ok := r.personOf(raw); ok {
				out.Values[c.to.Name] = map[string]any{"email": p.Email, "phone": p.Phone, "name": p.Name}
			} else {
				return fail(c.column, fmt.Sprintf("No person with the id %s is in the files: upload the file of your users too, or leave %s out.", short(raw, 40), words(c.column)))
			}
		default:
			v, why := convert(c.to, raw, c.info)
			if why != "" {
				return fail(c.column, fmt.Sprintf("%s %q %s.", words(c.column), short(raw, 40), why))
			}
			if v != nil {
				out.Values[c.to.Name] = v
			}
		}
	}
	if out.Source == "" {
		out.Source = r.plan.File + "#" + strconv.Itoa(n)
	}
	if !who.empty() || who.Name != "" {
		out.Person = &who
	}
	if r.coll != nil && r.coll.Profile {
		p := who
		if p.Email == "" {
			p.Email, _ = out.Values["email"].(string)
		}
		if p.Phone == "" {
			p.Phone, _ = out.Values["phone"].(string)
		}
		if p.empty() {
			return fail("", "It has no email or mobile number, which a person signs in with.")
		}
		if out.Person != nil {
			if out.Person.Email == "" {
				out.Person.Email = p.Email
			}
			if out.Person.Phone == "" {
				out.Person.Phone = p.Phone
			}
			if out.Person.Name == "" {
				out.Person.Name, _ = out.Values["name"].(string)
			}
		}
	}
	return out, nil
}

// personOf is the person a user field's value names: an email or a phone
// as it is, else the person of that id in the files.
func (r *rowsOf) personOf(raw string) (person, bool) {
	if emailRe.MatchString(strings.ToLower(raw)) {
		return person{Email: strings.ToLower(raw)}, true
	}
	if p, ok := phoneOf(raw); ok && len(digits(raw)) >= 10 {
		return person{Phone: p}, true
	}
	p, ok := r.people[raw]
	return p, ok && !p.empty()
}

// refs are the batch's refs and how each names its rows.
func (r *rowsOf) refs() map[string]string {
	out := map[string]string{}
	for _, c := range r.conv {
		if c.to.Type == "ref" && c.refBy != "" {
			out[c.to.Name] = c.refBy
		}
	}
	return out
}

// peopleOf are the people the files name, by their id in the old app: the
// rows of a People file and of a profile collection's file.
func peopleOf(s Schema, plan Plan, tables map[string]Table) map[string]person {
	out := map[string]person{}
	for _, fp := range plan.Files {
		c := s.Collection(fp.Collection)
		if fp.Collection != People && (c == nil || !c.Profile) {
			continue
		}
		t, ok := tables[fp.File]
		if !ok {
			continue
		}
		cols := map[string]int{}
		index := map[string]int{}
		for j, col := range t.Columns {
			index[col] = j
		}
		for _, cp := range fp.Columns {
			j, ok := index[cp.Column]
			if !ok {
				continue
			}
			switch cp.To {
			case Source:
				cols["id"] = j
			case PersonEmail, "email":
				cols["email"] = j
			case PersonPhone, "phone":
				cols["phone"] = j
			case PersonName, "name":
				cols["name"] = j
			}
		}
		idCol, ok := cols["id"]
		if !ok {
			continue
		}
		get := func(row []string, k string) string {
			j, ok := cols[k]
			if !ok || j >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[j])
		}
		for _, row := range t.Rows {
			if idCol >= len(row) || strings.TrimSpace(row[idCol]) == "" {
				continue
			}
			p := person{Name: get(row, "name")}
			if e := strings.ToLower(get(row, "email")); emailRe.MatchString(e) {
				p.Email = e
			}
			if ph, ok := phoneOf(get(row, "phone")); ok {
				p.Phone = ph
			}
			out[strings.TrimSpace(row[idCol])] = p
		}
	}
	return out
}

// sendOrder is the files whose rows are sent, in the order they are: the
// people's profiles first, then each file after the files whose ids its
// refs name.
func sendOrder(s Schema, plan Plan) []FilePlan {
	var rest []FilePlan
	var out []FilePlan
	for _, fp := range plan.Files {
		c := s.Collection(fp.Collection)
		if c == nil {
			continue
		}
		if c.Profile {
			out = append(out, fp)
		} else {
			rest = append(rest, fp)
		}
	}
	placed := map[string]bool{}
	for _, fp := range out {
		placed[fp.Collection] = true
	}
	needs := func(fp FilePlan) []string {
		var ns []string
		c := s.Collection(fp.Collection)
		for _, cp := range fp.Columns {
			if f := c.Field(cp.To); f != nil && f.Type == "ref" && f.To != fp.Collection {
				ns = append(ns, f.To)
			}
		}
		return ns
	}
	waiting := map[string]bool{}
	for _, fp := range rest {
		waiting[fp.Collection] = true
	}
	for len(rest) > 0 {
		progress := false
		var next []FilePlan
		for _, fp := range rest {
			ready := true
			for _, n := range needs(fp) {
				if waiting[n] && !placed[n] && n != fp.Collection {
					ready = false
				}
			}
			if ready {
				out = append(out, fp)
				placed[fp.Collection] = true
				progress = true
			} else {
				next = append(next, fp)
			}
		}
		if !progress { // refs that name each other: as the files are listed
			out = append(out, next...)
			break
		}
		rest = next
	}
	return out
}

// Problem is something about a file the customer should know before the
// import runs: an "error" holds it back, a "warning" is rows that will not
// come (or not as they are), "info" is said.
type Problem struct {
	Level   string `json:"level"`
	Column  string `json:"column,omitempty"`
	Text    string `json:"text"`
	Count   int    `json:"count,omitempty"`
	Example string `json:"example,omitempty"`
}

// FilePreview is one file as it would be brought.
type FilePreview struct {
	File       string              `json:"file"`
	Collection string              `json:"collection"`
	Key        string              `json:"key,omitempty"`
	Rows       int                 `json:"rows"`
	Columns    []ColumnView        `json:"columns"`
	Targets    []target            `json:"targets"`
	Sample     []map[string]string `json:"sample"`
	Problems   []Problem           `json:"problems"`
	// Brought is how many of its rows read as the app takes them (the app
	// may refuse more: a rule, a unique value taken).
	Brought int `json:"brought"`
}

// ColumnView is a column and where it goes.
type ColumnView struct {
	Column  string   `json:"column"`
	Kind    string   `json:"kind"`
	Samples []string `json:"samples"`
	To      string   `json:"to"`
	RefBy   string   `json:"ref_by,omitempty"`
	Paise   bool     `json:"paise,omitempty"`
}

// Preview is every file as it would be brought; Ready says none has an
// error and one at least brings rows.
type Preview struct {
	Files []FilePreview `json:"files"`
	Ready bool          `json:"ready"`
	// Order is the files sent, in the order they are.
	Order []string `json:"order"`
}

// previewRows is how many rows a preview shows.
const previewRows = 5

// MakePreview is plan's preview over tables.
func MakePreview(plan Plan, tables []Table) Preview {
	byName := map[string]Table{}
	for _, t := range tables {
		byName[t.Name] = t
	}
	s := plan.Schema
	people := peopleOf(s, plan, byName)
	brings := map[string]map[string]bool{} // collection -> source ids its files bring
	for _, fp := range plan.Files {
		t, ok := byName[fp.File]
		if !ok || fp.Collection == "" {
			continue
		}
		for _, cp := range fp.Columns {
			if cp.To != Source {
				continue
			}
			j := indexOf(t.Columns, cp.Column)
			set := brings[fp.Collection]
			if set == nil {
				set = map[string]bool{}
				brings[fp.Collection] = set
			}
			for _, row := range t.Rows {
				if j >= 0 && j < len(row) && strings.TrimSpace(row[j]) != "" {
					set[strings.TrimSpace(row[j])] = true
				}
			}
		}
	}
	out := Preview{Ready: true, Order: []string{}}
	any := false
	for _, fp := range plan.Files {
		t, ok := byName[fp.File]
		if !ok {
			continue
		}
		fv := previewFile(s, fp, t, people, brings)
		for _, p := range fv.Problems {
			if p.Level == "error" {
				out.Ready = false
			}
		}
		if s.Collection(fp.Collection) != nil && fv.Rows > 0 {
			any = true
		}
		out.Files = append(out.Files, fv)
	}
	if !any {
		out.Ready = false
	}
	for _, fp := range sendOrder(s, plan) {
		out.Order = append(out.Order, fp.File)
	}
	return out
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

func previewFile(s Schema, fp FilePlan, t Table, people map[string]person, brings map[string]map[string]bool) FilePreview {
	fv := FilePreview{File: fp.File, Collection: fp.Collection, Key: fp.Key, Rows: len(t.Rows),
		Columns: []ColumnView{}, Targets: []target{}, Sample: []map[string]string{}, Problems: []Problem{}}
	plans := map[string]ColumnPlan{}
	for _, cp := range fp.Columns {
		plans[cp.Column] = cp
	}
	for j, col := range t.Columns {
		info := columnInfo(t, j)
		cp := plans[col]
		fv.Columns = append(fv.Columns, ColumnView{Column: col, Kind: info.Kind, Samples: info.Samples, To: cp.To, RefBy: cp.RefBy, Paise: cp.Paise})
	}
	add := func(level, column, text string, count int, example string) {
		fv.Problems = append(fv.Problems, Problem{Level: level, Column: column, Text: text, Count: count, Example: example})
	}
	switch fp.Collection {
	case "":
		add("info", "", "Not brought: choose where its rows go to bring them.", 0, "")
		return fv
	case People:
		fv.Targets = peopleTargets()
		add("info", "", "Read to find the people your other files name; its rows are not brought by themselves.", 0, "")
		if !hasTo(fp, Source) {
			add("error", "", "Choose the column of each person's id in the old app, which your other files name them by.", 0, "")
		}
		return fv
	}
	c := s.Collection(fp.Collection)
	if c == nil {
		add("error", "", "Your app has no "+words(fp.Collection)+" any more: choose another.", 0, "")
		return fv
	}
	fv.Targets = Targets(s, c)
	// Each target once, each required one given.
	seen := map[string]string{}
	for _, cp := range fp.Columns {
		if cp.To == "" {
			continue
		}
		if _, ok := targetOf(s, fp, cp.To); !ok {
			add("error", cp.Column, fmt.Sprintf("%s goes to %s, which %s does not have.", words(cp.Column), cp.To, words(c.Name)), 0, "")
			continue
		}
		if other, ok := seen[cp.To]; ok {
			add("error", cp.Column, fmt.Sprintf("%s and %s both go to %s: choose one.", words(other), words(cp.Column), labelOf(fv.Targets, cp.To)), 0, "")
		}
		seen[cp.To] = cp.Column
	}
	for _, tg := range fv.Targets {
		if tg.Required {
			if _, ok := seen[tg.Name]; !ok {
				add("error", "", fmt.Sprintf("Every %s needs %s: choose the column it comes from.", singularWords(c.Name), strings.ToLower(tg.Label)), 0, "")
			}
		}
	}
	if fp.Key != "" {
		if f := c.Field(fp.Key); f == nil {
			add("error", "", "Rows are matched by "+fp.Key+", which "+words(c.Name)+" does not have.", 0, "")
		} else if _, ok := seen[fp.Key]; !ok {
			add("error", "", "Rows are matched by "+strings.ToLower(words(fp.Key))+", which no column gives.", 0, "")
		}
	}
	if c.Profile && seen[PersonEmail] == "" && seen[PersonPhone] == "" && !hasField(seen, c, "email") && !hasField(seen, c, "phone") {
		add("error", "", "Choose the column of each person's email or mobile number: they sign in with it.", 0, "")
	}
	for _, cp := range fp.Columns {
		f := c.Field(cp.To)
		if f == nil || f.Type != "ref" {
			continue
		}
		switch cp.RefBy {
		case RefBySource:
			if len(brings[f.To]) == 0 {
				add("error", cp.Column, fmt.Sprintf("%s names %s by their ids in the old app, and no file of %s gives their ids: choose that file's id column as “%s”.",
					words(cp.Column), strings.ToLower(words(f.To)), strings.ToLower(words(f.To)), "Its id in the old app"), 0, "")
			}
		case "":
		default:
			if to := s.Collection(f.To); to == nil || to.Field(cp.RefBy) == nil {
				add("error", cp.Column, fmt.Sprintf("%s names %s by %s, which they do not have.", words(cp.Column), words(f.To), cp.RefBy), 0, "")
			}
		}
	}
	// Every row, read as it would be sent.
	rows := newRows(s, fp, t, people)
	bad := map[string]*Problem{}
	var badOrder []string
	missingRefs := map[string]*Problem{}
	var refOrder []string
	for i := range t.Rows {
		er, rerr := rows.row(i)
		if rerr != nil {
			k := rerr.Column + "\x00" + firstWords(rerr.Error)
			p := bad[k]
			if p == nil {
				p = &Problem{Level: "warning", Column: rerr.Column, Text: rerr.Error}
				bad[k] = p
				badOrder = append(badOrder, k)
			}
			p.Count++
			continue
		}
		fv.Brought++
		for _, cv := range rows.conv {
			if cv.to.Type != "ref" || cv.refBy != RefBySource {
				continue
			}
			v, _ := er.Values[cv.to.Name].(string)
			if v == "" || brings[cv.to.To][v] {
				continue
			}
			p := missingRefs[cv.column]
			if p == nil {
				p = &Problem{Level: "warning", Column: cv.column, Example: short(v, 40)}
				missingRefs[cv.column] = p
				refOrder = append(refOrder, cv.column)
			}
			p.Count++
		}
		if len(fv.Sample) < previewRows {
			fv.Sample = append(fv.Sample, shown(er, rows.conv))
		}
	}
	for _, k := range badOrder {
		p := bad[k]
		if p.Count > 1 {
			p.Text = fmt.Sprintf("%d rows are left out: %s", p.Count, lowerFirst(p.Text))
		} else {
			p.Text = "1 row is left out: " + lowerFirst(p.Text)
		}
		fv.Problems = append(fv.Problems, *p)
	}
	for _, col := range refOrder {
		p := missingRefs[col]
		f := c.Field(plans[col].To)
		p.Text = fmt.Sprintf("%d %s name %s not in your files (like %s): the app leaves those rows out.",
			p.Count, rowsWord(p.Count), singularWords(f.To), p.Example)
		fv.Problems = append(fv.Problems, *p)
	}
	var skipped []string
	for _, cp := range fp.Columns {
		if cp.To == "" {
			skipped = append(skipped, cp.Column)
		}
	}
	if len(skipped) > 0 {
		add("info", "", "Not brought: "+strings.Join(skipped, ", ")+".", 0, "")
	}
	return fv
}

func hasTo(fp FilePlan, to string) bool {
	for _, cp := range fp.Columns {
		if cp.To == to {
			return true
		}
	}
	return false
}

func hasField(seen map[string]string, c *Collection, name string) bool {
	f := c.Field(name)
	if f == nil {
		return false
	}
	_, ok := seen[name]
	return ok
}

func labelOf(ts []target, name string) string {
	for _, t := range ts {
		if t.Name == name {
			return strings.ToLower(t.Label)
		}
	}
	return name
}

func singularWords(coll string) string {
	parts := strings.Split(coll, "_")
	parts[len(parts)-1] = singular(parts[len(parts)-1])
	return strings.Join(parts, " ")
}

func rowsWord(n int) string {
	if n == 1 {
		return "row"
	}
	return "rows"
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// firstWords is a row error without its value, so rows wrong alike are
// counted together.
func firstWords(s string) string {
	if i := strings.Index(s, `"`); i >= 0 {
		if j := strings.LastIndex(s, `"`); j > i {
			return s[:i] + s[j+1:]
		}
	}
	return s
}

// shown is a row as the preview shows it: each field's value as a person
// reads it.
func shown(er engineRow, conv []colConv) map[string]string {
	out := map[string]string{}
	for _, c := range conv {
		if c.to.Name == Source || strings.HasPrefix(c.to.Name, "_") {
			continue
		}
		v, ok := er.Values[c.to.Name]
		if !ok || v == nil {
			out[c.to.Name] = "—"
			continue
		}
		switch c.to.Type {
		case "money":
			if f, ok := v.(float64); ok {
				out[c.to.Name] = "₹" + strconv.FormatFloat(f, 'f', 2, 64)
				continue
			}
		case "bool":
			if b, ok := v.(bool); ok {
				out[c.to.Name] = map[bool]string{true: "Yes", false: "No"}[b]
				continue
			}
		case "timestamp":
			if s, ok := v.(string); ok {
				if t, err := time.Parse(time.RFC3339, s); err == nil {
					out[c.to.Name] = t.In(India).Format("2 Jan 2006, 3:04 PM")
					continue
				}
			}
		case "user":
			if m, ok := v.(map[string]any); ok {
				for _, k := range []string{"email", "phone"} {
					if s, _ := m[k].(string); s != "" {
						out[c.to.Name] = s
						break
					}
				}
				continue
			}
		}
		out[c.to.Name] = short(fmt.Sprint(v), 80)
	}
	if er.Person != nil {
		for k, v := range map[string]string{PersonEmail: er.Person.Email, PersonPhone: er.Person.Phone, PersonName: er.Person.Name} {
			for _, c := range conv {
				if c.to.Name == k {
					out[k] = v
				}
			}
		}
	}
	return out
}

// Check is the plan's error-level problems over tables, in sentences:
// none, and it may run.
func Check(plan Plan, tables []Table) []string {
	var out []string
	pv := MakePreview(plan, tables)
	for _, f := range pv.Files {
		for _, p := range f.Problems {
			if p.Level == "error" {
				out = append(out, f.File+": "+p.Text)
			}
		}
	}
	if len(out) == 0 && !pv.Ready {
		out = append(out, "Choose where the rows of one file at least go.")
	}
	sort.Strings(out)
	return out
}
