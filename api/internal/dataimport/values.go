package dataimport

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Schema is the app's collections as an import fills them: the engine's
// GET /api/_import/schema (rak-engine's core.ImportSchema).
type Schema struct {
	App         string       `json:"app"`
	Collections []Collection `json:"collections"`
}

// Collection is a collection as an import fills it.
type Collection struct {
	Name       string   `json:"name"`
	Key        []string `json:"key"`
	Profile    bool     `json:"profile,omitempty"`
	Singleton  bool     `json:"singleton,omitempty"`
	Fields     []Field  `json:"fields"`
	Flows      []Flow   `json:"flows"`
	Timestamps bool     `json:"timestamps,omitempty"`
}

// Field is a field as an import fills it.
type Field struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Default  bool     `json:"default,omitempty"`
	Unique   bool     `json:"unique,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Values   []string `json:"values,omitempty"`
	To       string   `json:"to,omitempty"`
	By       string   `json:"by,omitempty"`
	Prefix   string   `json:"prefix,omitempty"`
	Engine   bool     `json:"engine,omitempty"`
	Owner    bool     `json:"owner,omitempty"`
}

// Flow is a flow and its states.
type Flow struct {
	Name   string   `json:"name"`
	States []string `json:"states"`
}

// Collection is the collection of that name, nil for none.
func (s Schema) Collection(name string) *Collection {
	for i := range s.Collections {
		if s.Collections[i].Name == name {
			return &s.Collections[i]
		}
	}
	return nil
}

// Field is the field of that name, nil for none.
func (c *Collection) Field(name string) *Field {
	if c == nil {
		return nil
	}
	for i := range c.Fields {
		if c.Fields[i].Name == name {
			return &c.Fields[i]
		}
	}
	return nil
}

// Flow is the flow of that name, nil for none.
func (c *Collection) Flow(name string) *Flow {
	if c == nil {
		return nil
	}
	for i := range c.Flows {
		if c.Flows[i].Name == name {
			return &c.Flows[i]
		}
	}
	return nil
}

// What a column's values are, read from them.
const (
	kindEmpty  = "empty"
	kindPhone  = "phone"
	kindEmail  = "email"
	kindDate   = "date"
	kindMoney  = "money"
	kindInt    = "int"
	kindNumber = "number"
	kindBool   = "bool"
	kindID     = "id" // a uuid, or a database's id
	kindText   = "text"
)

var (
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	uuidRe  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// a date written as day, month and year in figures: 04/03/2025, 4-3-25
	dmyRe = regexp.MustCompile(`^(\d{1,2})[/.-](\d{1,2})[/.-](\d{2}|\d{4})(?:[ T,]+(.+))?$`)
	// money with its sign: ₹1,234.50, Rs. 1,23,456, INR 500
	moneySign = regexp.MustCompile(`(?i)^\s*(₹|rs\.?|inr)\s*`)
	moneyRe   = regexp.MustCompile(`^-?(\d{1,3}(,\d{2,3})*|\d+)(\.\d+)?$`)
)

// India is the zone a date and time with none is in.
var India = func() *time.Location {
	if l, err := time.LoadLocation("Asia/Kolkata"); err == nil {
		return l
	}
	return time.FixedZone("IST", 5*3600+1800)
}()

// phoneOf is a cell as an Indian mobile number, +91 and ten digits from
// 6-9: with spaces, dashes or brackets, and +91, 91 or 0 before it.
func phoneOf(s string) (string, bool) {
	var d strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			d.WriteRune(r)
		case r == '+' || r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return "", false
		}
	}
	n := d.String()
	switch {
	case len(n) == 12 && strings.HasPrefix(n, "91"):
		n = n[2:]
	case len(n) == 11 && strings.HasPrefix(n, "0"):
		n = n[1:]
	case len(n) == 13 && strings.HasPrefix(n, "091"):
		n = n[3:]
	}
	if len(n) != 10 || n[0] < '6' {
		return "", false
	}
	return "+91" + n, true
}

// moneyOf is a cell as rupees: "₹1,234.50", "Rs. 1,23,456", "1234.5".
func moneyOf(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	s = moneySign.ReplaceAllString(s, "")
	s = strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(s, "/-")), "₹")
	s = strings.TrimSpace(s)
	if !moneyRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return math.Round(f*100) / 100, true
}

// intOf is a cell as a whole number: "1,234", "12.0".
func intOf(s string) (int64, bool) {
	f, ok := moneyOf(s)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int64(f), true
}

// boolOf is a cell as yes or no.
func boolOf(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "t", "yes", "y", "1", "on", "haan", "ha":
		return true, true
	case "false", "f", "no", "n", "0", "off", "nahi":
		return false, true
	}
	return false, false
}

// dateLayouts are the dates and times read as they are written, beside
// day, month and year in figures (dmyRe).
var dateLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999Z07",
	"2006-01-02 15:04:05.999999999-07",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04",
	"2006-01-02",
	"2 Jan 2006",
	"02 Jan 2006",
	"2 January 2006",
	"Jan 2, 2006",
	"January 2, 2006",
	"2 Jan 2006 15:04",
	"2 Jan 2006, 3:04 PM",
	"Mon, 02 Jan 2006 15:04:05 MST",
	"Mon Jan 2 2006",
}

// dateOf is a cell as a moment, in India where it names no zone. dayFirst
// reads 04/03/2025 as the 4th of March (India's way), else as April 3rd.
func dateOf(s string, dayFirst bool) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && len(s) >= 10 && len(s) <= 13 {
		// seconds, or milliseconds, since 1970 (a Firebase or JavaScript timestamp)
		if len(s) == 13 {
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	if m := dmyRe.FindStringSubmatch(s); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		if len(m[3]) == 2 {
			y += 2000
			if y > time.Now().Year()+5 {
				y -= 100
			}
		}
		day, month := a, b
		if !dayFirst {
			day, month = b, a
		}
		if month < 1 || month > 12 || day < 1 || day > 31 {
			return time.Time{}, false
		}
		hh, mm, sec := 0, 0, 0
		if m[4] != "" {
			c, ok := clockOf(m[4])
			if !ok {
				return time.Time{}, false
			}
			hh, mm, sec = c.Hour(), c.Minute(), c.Second()
		}
		t := time.Date(y, time.Month(month), day, hh, mm, sec, 0, India)
		if t.Day() != day {
			return time.Time{}, false
		}
		return t, true
	}
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, s, India); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// clockOf is a time of day: "19:30", "7:30 PM", "19:30:00".
func clockOf(s string) (time.Time, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	for _, layout := range []string{"15:04", "15:04:05", "3:04 PM", "3:04PM", "3 PM", "3PM", "03:04 PM", "15:04:05.999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// kindOf is what one non-empty cell reads as.
func kindOf(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return kindEmpty
	case emailRe.MatchString(s):
		return kindEmail
	case uuidRe.MatchString(s):
		return kindID
	}
	if _, ok := boolOf(s); ok && !isDigits(s) {
		return kindBool
	}
	if _, ok := phoneOf(s); ok && len(digits(s)) >= 10 {
		return kindPhone
	}
	if moneySign.MatchString(s) {
		if _, ok := moneyOf(s); ok {
			return kindMoney
		}
	}
	if _, err := strconv.ParseInt(s, 10, 64); err == nil {
		return kindInt
	}
	if _, ok := moneyOf(s); ok {
		if strings.Contains(s, ".") && len(s)-strings.Index(s, ".") == 3 {
			return kindMoney
		}
		return kindNumber
	}
	if _, ok := dateOf(s, true); ok {
		return kindDate
	}
	return kindText
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ColumnInfo is what a column's values read as: its main kind, the share of
// its non-empty cells of that kind, and whether its dates put the day
// first.
type ColumnInfo struct {
	Kind     string   `json:"kind"`
	Share    float64  `json:"share"`
	Filled   int      `json:"filled"`
	Distinct int      `json:"distinct"`
	DayFirst bool     `json:"day_first"`
	Samples  []string `json:"samples"`
}

// sampleRows is how many rows a column's kind is read from.
const sampleRows = 2000

// columnInfo reads column i of t.
func columnInfo(t Table, i int) ColumnInfo {
	counts := map[string]int{}
	info := ColumnInfo{DayFirst: true, Samples: []string{}}
	seen := map[string]bool{}
	dayFirst, monthFirst := false, false
	for n, row := range t.Rows {
		if n >= sampleRows {
			break
		}
		if i >= len(row) {
			continue
		}
		v := strings.TrimSpace(row[i])
		if v == "" {
			continue
		}
		info.Filled++
		if !seen[v] {
			seen[v] = true
			if len(info.Samples) < 4 {
				info.Samples = append(info.Samples, short(v, 60))
			}
		}
		k := kindOf(v)
		counts[k]++
		if m := dmyRe.FindStringSubmatch(v); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			if a > 12 {
				dayFirst = true
			}
			if b > 12 {
				monthFirst = true
			}
		}
	}
	info.Distinct = len(seen)
	info.DayFirst = dayFirst || !monthFirst
	if info.Filled == 0 {
		info.Kind = kindEmpty
		return info
	}
	// Integers in a column of amounts are amounts; phones are only phones
	// where nearly all are.
	if counts[kindInt] > 0 && counts[kindMoney]+counts[kindNumber] > 0 {
		counts[kindNumber] += counts[kindInt]
		counts[kindInt] = 0
	}
	best, n := kindText, 0
	for _, k := range []string{kindEmail, kindPhone, kindID, kindDate, kindMoney, kindInt, kindNumber, kindBool, kindText} {
		if counts[k] > n {
			best, n = k, counts[k]
		}
	}
	if best == kindNumber && counts[kindMoney] > 0 {
		best = kindMoney
		n += counts[kindMoney]
	}
	info.Kind = best
	info.Share = float64(n) / float64(info.Filled)
	return info
}

func short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// convert is a cell as the engine takes it for a field of type typ (or a
// flow's state, a timestamp of the row's), and what is wrong with it where
// it does not read so. An empty cell is nil.
func convert(f target, s string, info ColumnInfo) (any, string) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "null") || s == `\N` {
		return nil, ""
	}
	switch f.Type {
	case "phone":
		if p, ok := phoneOf(s); ok {
			return p, ""
		}
		return nil, "does not read as a 10-digit mobile number"
	case "email":
		e := strings.ToLower(s)
		if emailRe.MatchString(e) {
			return e, ""
		}
		return nil, "does not read as an email"
	case "money":
		v, ok := moneyOf(s)
		if !ok {
			return nil, "does not read as an amount in rupees"
		}
		if f.Paise {
			v = math.Round(v) / 100
		}
		return v, ""
	case "int":
		if n, ok := intOf(s); ok {
			return n, ""
		}
		return nil, "does not read as a whole number"
	case "bool":
		if b, ok := boolOf(s); ok {
			return b, ""
		}
		return nil, "does not read as yes or no"
	case "timestamp":
		if t, ok := dateOf(s, info.DayFirst); ok {
			return t.Format(time.RFC3339), ""
		}
		return nil, "does not read as a date"
	case "time_of_day":
		if t, ok := clockOf(s); ok {
			return t.Format("15:04"), ""
		}
		if t, ok := dateOf(s, info.DayFirst); ok {
			return t.In(India).Format("15:04"), ""
		}
		return nil, "does not read as a time of day"
	case "enum", "state":
		if v, ok := oneOf(s, f.Values); ok {
			return v, ""
		}
		return nil, "is not one of " + strings.Join(nonEmpty(f.Values), ", ")
	case "slug":
		return slugify(s), ""
	}
	return s, ""
}

// oneOf is s as one of values, matched without case, spaces, hyphens or
// underscores ("Out for delivery" is out_for_delivery).
func oneOf(s string, values []string) (string, bool) {
	k := squash(s)
	for _, v := range values {
		if v == s {
			return v, true
		}
	}
	for _, v := range values {
		if squash(v) == k && v != "" {
			return v, true
		}
	}
	return "", false
}

func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func nonEmpty(vs []string) []string {
	var out []string
	for _, v := range vs {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// slugify is s as small letters, digits and hyphens.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}
