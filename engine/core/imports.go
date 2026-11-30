package core

// Bringing an app's records in from elsewhere (RAK's data import): a
// customer's existing customers, orders and bookings, already mapped by RAK
// to the collections' fields, written in batches by the engine itself.
//
// A row is checked as a create checks it (each field's type and bounds,
// what is required, refs, rules, unique values), and written with nothing a
// create or a step does besides: no flow history, no step's creates or
// effects, no limit per owner. It may carry what a request never may: a
// sequence's number (the order's old code: the sequence moves on past it),
// a flow's state (an order already delivered), created_at and updated_at.
// A flow's timer counts from the import: <flow>_since is when the row came.
// A person a row names (a profile's, or a user field's) is RAK Kit's user
// of their email or phone, made where there is none, with no password: they
// sign in as the app's sign-in has them do, by a phone's code or Google.
//
// Every row written is kept under the import's id (store.Importing), with
// the id it had where it came from, so a later batch's refs may name it so,
// a batch sent twice writes each row once, and UndoImport takes it all
// back. A row the import changed rather than made keeps its fields as they
// were before.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// ImportBatch is rows of one collection an import brings in.
type ImportBatch struct {
	// Import is the import's id: every row the batch writes is kept under
	// it, so the import can be undone, and a ref may name a row by the id
	// it had where it came from among the import's rows.
	Import     string
	Collection string
	// Key is a field: a row whose value of it a row already holds changes
	// that row (an upsert). "" upserts by the collection's own key where it
	// has one, else makes every row anew.
	Key string
	// Refs says how each ref field's values name their rows: RefBySource
	// (the id the row had where it came from, among the import's rows), a
	// field of the collection it points to (a customer by phone), or ""
	// as a request names one (its id, its key, or the field's by).
	Refs map[string]string
	Rows []ImportRow
}

// RefBySource is a ref named by the id its row had where it came from.
const RefBySource = "source"

// ImportRow is one row of a batch.
type ImportRow struct {
	// N is the row's number in its file, which its errors name.
	N int
	// Source is the row's id where it came from ("" for none): the import
	// writes one row for it, however often it is sent.
	Source string
	// Values are the row's fields by name, a flow's state by its flow's
	// name, created_at and updated_at. A user field's value is the person
	// ({"email", "phone", "name"}, or an email or a phone alone).
	Values Record
	// Person is whose profile the row is, in a profile collection: their
	// email and phone, which they sign in with. Where it is nil the row's
	// own email, phone and name fields are read.
	Person *ImportPerson
}

// ImportPerson is someone a row names, who may not have signed in yet.
type ImportPerson struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

// People is RAK Kit's users, as an import finds and makes them.
type People interface {
	// ImportUser is the user with email, else with phone, made where there
	// is none (with no password); made says it was made now.
	ImportUser(ctx context.Context, name, email, phone string) (id string, made bool, err error)
}

// ImportResult is what a batch did.
type ImportResult struct {
	Made      int              `json:"made"`
	Changed   int              `json:"changed"`
	UsersMade int              `json:"users_made"`
	Errors    []ImportRowError `json:"errors"`
}

// ImportRowError is a row of a batch that was not written, and why.
type ImportRowError struct {
	N      int    `json:"n"`
	Source string `json:"source,omitempty"`
	Field  string `json:"field,omitempty"`
	Error  string `json:"error"`
}

// MaxImportRows is the most rows one batch may hold.
const MaxImportRows = 1000

// ImportRows writes a batch, in one transaction: each row it can, the rest
// answered as errors with their row numbers. A refusal (the batch as a
// whole: no import id, no such collection) is a *Refusal; a store that
// keeps no imports, or fails, is an error.
func (e *Engine) ImportRows(ctx context.Context, b ImportBatch, people People) (ImportResult, error) {
	var res ImportResult
	b.Import = strings.TrimSpace(b.Import)
	if b.Import == "" || utf8.RuneCountInString(b.Import) > 100 {
		return res, Refuse(400, CodeInvalid, "Name the import (its id, 100 characters at most).")
	}
	c := e.App.Collection(b.Collection)
	if c == nil {
		return res, Refuse(404, CodeNotFound, "There is no "+lower(b.Collection)+".")
	}
	if len(b.Rows) > MaxImportRows {
		return res, Refuse(400, CodeInvalid, fmt.Sprintf("Send at most %d rows at a time.", MaxImportRows))
	}
	keys, err := importKey(c, b.Key)
	if err != nil {
		return res, err
	}
	for name, how := range b.Refs {
		f := c.Field(name)
		if f == nil || f.Type != spec.TypeRef {
			return res, Refuse(400, CodeInvalid, lower(c.Name)+" has no ref "+name+".")
		}
		if how != "" && how != RefBySource && e.App.Collection(f.To).Field(how) == nil && how != "id" {
			return res, Refuse(400, CodeInvalid, lower(f.To)+" has no field "+how+" to find a "+lower(name)+" by.")
		}
	}

	// The people the rows name, found or made first: RAK Kit's users are
	// kept apart from the app's rows, and a batch tried again (a
	// transaction Postgres could not serialize) finds them made.
	users := map[string]string{}       // a person's key -> user id
	failed := map[int]ImportRowError{} // row index -> why it is not written
	for i, r := range b.Rows {
		for _, p := range importPeople(c, r) {
			key, email, phone, perr := personKey(p)
			if perr != nil {
				failed[i] = ImportRowError{N: r.N, Source: r.Source, Field: p.field, Error: perr.Error()}
				break
			}
			if _, ok := users[key]; ok {
				continue
			}
			if people == nil {
				return res, Refuse(501, "not_built", "This engine cannot make the people an import names: it has no RAK Kit store.")
			}
			id, made, uerr := people.ImportUser(ctx, strings.TrimSpace(p.Name), email, phone)
			if uerr != nil {
				return res, fmt.Errorf("core: import: finding the people the rows name: %w", uerr)
			}
			users[key] = id
			if made {
				res.UsersMade++
			}
		}
	}

	var out ImportResult
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		im, ok := importingOf(tx)
		if !ok {
			return errors.New("core: this store keeps no imports")
		}
		out = ImportResult{UsersMade: res.UsersMade}
		w := importWriter{e: e, tx: tx, im: im, c: c, b: b, keys: keys, users: users, seqs: map[string]int64{}}
		for i, r := range b.Rows {
			if why, bad := failed[i]; bad {
				out.Errors = append(out.Errors, why)
				continue
			}
			made, err := w.row(ctx, r)
			if err != nil {
				var ref *Refusal
				if errors.As(err, &ref) && ref.Status < 500 {
					out.Errors = append(out.Errors, ImportRowError{N: r.N, Source: r.Source, Field: ref.Field, Error: ref.Message})
					continue
				}
				return err
			}
			if made {
				out.Made++
			} else {
				out.Changed++
			}
		}
		for _, name := range sortedKeys(w.seqs) {
			if err := im.AdvanceSequence(ctx, name, w.seqs[name]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var ref *Refusal
		if errors.As(err, &ref) {
			return res, ref
		}
		return res, err
	}
	if out.Errors == nil {
		out.Errors = []ImportRowError{}
	}
	e.logf(slog.LevelInfo, "rak-engine: imported rows", "import", b.Import, "collection", c.Name,
		"made", out.Made, "changed", out.Changed, "users_made", out.UsersMade, "refused", len(out.Errors))
	return out, nil
}

// importingOf is the store.Importing of tx, through the engine's cache.
func importingOf(tx store.Tx) (store.Importing, bool) {
	if ct, ok := tx.(*cachedTx); ok {
		tx = ct.Tx
	}
	im, ok := tx.(store.Importing)
	return im, ok
}

// importKey is the fields a batch upserts by: the field it names, else the
// collection's key, else none.
func importKey(c *spec.Collection, key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		if len(c.Key) == 1 && c.Key[0] == "id" {
			return nil, nil
		}
		return c.Key, nil
	}
	f := c.Field(key)
	if f == nil {
		return nil, Refuse(400, CodeInvalid, lower(c.Name)+" has no field "+key+" to match rows by.")
	}
	switch f.Type {
	case spec.TypeBool, spec.TypeUser:
		return nil, Refuse(400, CodeInvalid, "Rows cannot be matched by "+lower(key)+".")
	}
	return []string{key}, nil
}

// personAt is a person a row names, and the field it is about.
type personAt struct {
	ImportPerson
	field string
}

// importPeople are the people row names: the profile's person, and each
// user field's.
func importPeople(c *spec.Collection, r ImportRow) []personAt {
	var out []personAt
	if c.ProfileOf != "" {
		p := r.Person
		if p == nil {
			p = &ImportPerson{}
			for _, name := range []string{"email", "phone", "name"} {
				f := c.Field(name)
				if f == nil {
					continue
				}
				s, _ := toString(r.Values[name])
				switch name {
				case "email":
					p.Email = s
				case "phone":
					p.Phone = s
				case "name":
					p.Name = s
				}
			}
		}
		out = append(out, personAt{ImportPerson: *p, field: "user"})
	}
	for _, f := range c.Fields {
		if f.Type != spec.TypeUser {
			continue
		}
		v, ok := r.Values[f.Name]
		if !ok || v == nil {
			continue
		}
		p := personAt{field: f.Name}
		switch x := v.(type) {
		case map[string]any:
			p.Name, _ = toString(x["name"])
			p.Email, _ = toString(x["email"])
			p.Phone, _ = toString(x["phone"])
		default:
			s, _ := toString(x)
			if strings.Contains(s, "@") {
				p.Email = s
			} else {
				p.Phone = s
			}
		}
		if strings.TrimSpace(p.Email) == "" && strings.TrimSpace(p.Phone) == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// personKey is the key a person is found by in a batch (their email, else
// their phone, as kept), with their email and phone checked and as kept.
func personKey(p personAt) (key, email, phone string, err error) {
	email = strings.ToLower(strings.TrimSpace(p.Email))
	phone = strings.TrimSpace(p.Phone)
	if email != "" && !emailRe.MatchString(email) {
		return "", "", "", errors.New("That email does not look right.")
	}
	if phone != "" {
		n, ok := normPhone(phone)
		if !ok {
			return "", "", "", errors.New("Enter a 10-digit mobile number.")
		}
		phone = n
	}
	if email == "" && phone == "" {
		return "", "", "", errors.New("Give an email or a mobile number, which they sign in with.")
	}
	if email != "" {
		return "email:" + email, email, phone, nil
	}
	return "phone:" + phone, email, phone, nil
}

// importWriter writes a batch's rows in one transaction.
type importWriter struct {
	e     *Engine
	tx    store.Tx
	im    store.Importing
	c     *spec.Collection
	b     ImportBatch
	keys  []string
	users map[string]string
	seqs  map[string]int64 // a sequence's name -> the largest number the rows gave it
}

// row writes one row: made, or changed where a row with its source or its
// key is there. A refusal is the row's error.
func (w *importWriter) row(ctx context.Context, r ImportRow) (made bool, err error) {
	e, c, tx := w.e, w.c, w.tx
	in := Record{}
	given := map[string]bool{}
	var flows = map[string]string{}
	var times = map[string]any{}
	for name, v := range r.Values {
		switch {
		case c.Field(name) != nil:
			in[name] = v
			given[name] = true
		case c.Flow(name) != nil:
			s, _ := toString(v)
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if !hasValue(c.Flow(name).States, s) {
				return false, &Refusal{Status: 400, Code: CodeInvalid, Field: name,
					Message: label(name) + " must be one of: " + strings.Join(c.Flow(name).States, ", ") + "."}
			}
			flows[name] = s
		case name == "created_at" || (name == "updated_at" && c.Timestamps):
			if empty(v) {
				continue
			}
			t, ok := toTime(v)
			if !ok {
				return false, &Refusal{Status: 400, Code: CodeInvalid, Field: name, Message: label(name) + " must be a date and time."}
			}
			times[name] = t
		default:
			return false, &Refusal{Status: 400, Code: CodeInvalid, Field: name, Message: lower(c.Name) + " has no field " + name + "."}
		}
	}

	// People: a user field holds RAK Kit's user, found or made before.
	userOf := func(p personAt) string {
		k, _, _, err := personKey(p)
		if err != nil {
			return ""
		}
		return w.users[k]
	}
	var profileUser string
	for _, p := range importPeople(c, r) {
		id := userOf(p)
		if p.field == "user" && c.ProfileOf != "" && c.Field("user") == nil {
			profileUser = id
			continue
		}
		in[p.field] = id
	}
	if c.ProfileOf != "" && profileUser == "" {
		return false, &Refusal{Status: 400, Code: CodeInvalid, Field: "email",
			Message: "Give an email or a mobile number, which they sign in with."}
	}

	// Refs named another way than a request names them.
	for name, how := range w.b.Refs {
		v, ok := in[name]
		if !ok || how == "" {
			continue
		}
		s, _ := toString(v)
		s = strings.TrimSpace(s)
		if s == "" {
			in[name] = nil
			continue
		}
		f := c.Field(name)
		to := e.App.Collection(f.To)
		var row store.Row
		if how == RefBySource {
			id, err := w.im.SourceRow(ctx, w.b.Import, to.Name, s)
			if err != nil {
				return false, err
			}
			if id != "" {
				row, err = tx.Get(ctx, to.Name, id)
				if err != nil && err != store.ErrNotFound {
					return false, err
				}
			}
		} else {
			var err error
			if how == "id" {
				row, err = tx.Get(ctx, to.Name, s)
			} else {
				row, err = tx.GetBy(ctx, to.Name, how, keyValue(to, how, s))
			}
			if err != nil && err != store.ErrNotFound {
				return false, err
			}
		}
		if row == nil {
			return false, &Refusal{Status: 400, Code: CodeInvalid, Field: name,
				Message: "No " + lower(f.To) + " " + s + " was found for " + lower(name) + "."}
		}
		in[name] = fmt.Sprint(storedKey(to, row))
	}

	// The row there already: the one written for its source, the
	// person's profile, or the one with its key.
	var have store.Row
	if r.Source != "" {
		id, err := w.im.SourceRow(ctx, w.b.Import, c.Name, r.Source)
		if err != nil {
			return false, err
		}
		if id != "" {
			if have, err = tx.Get(ctx, c.Name, id); err != nil && err != store.ErrNotFound {
				return false, err
			}
		}
	}
	if have == nil && profileUser != "" {
		var err error
		if have, err = tx.GetBy(ctx, c.Name, "user", profileUser); err != nil && err != store.ErrNotFound {
			return false, err
		}
	}

	fields := importFields(c, given)
	if have == nil && len(w.keys) > 0 {
		// Each key field as the row would store it.
		key, err := e.checkInput(ctx, tx, System, c, keyFields(fields, w.keys), in, false)
		if err != nil {
			return false, e.Refused(err)
		}
		var fs []*filter.Filter
		complete := true
		for _, k := range w.keys {
			v, ok := key[k]
			if !ok || empty(v) {
				complete = false
				break
			}
			fs = append(fs, filter.EqOf(k, v))
		}
		if complete {
			same, err := tx.Find(ctx, c.Name, store.Query{Where: filter.AndOf(fs...), Limit: 1})
			if err != nil {
				return false, err
			}
			if len(same) > 0 {
				have = same[0]
			}
		}
	}

	var stored store.Row
	if have == nil {
		row, err := e.checkInput(ctx, tx, System, c, fields, in, true)
		if err != nil {
			return false, e.Refused(e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, System, c, rowOver(c, nil, in), in)))
		}
		if c.ProfileOf != "" && c.Field("user") == nil {
			row["user"] = profileUser
		}
		for name, v := range in {
			if f := c.Field(name); f != nil && f.Type == spec.TypeUser {
				row[name] = v
			}
		}
		for name, s := range flows {
			row[name] = s
		}
		if err := e.initialStates(ctx, tx, System, c, row); err != nil {
			return false, err
		}
		for name, t := range times {
			row[name] = t
		}
		// A flow's <flow>_since is the import's moment (initialStates), never
		// the row's created_at: a timer counts from when the row came, so an
		// old order still pending in the app it came from is not taken by a
		// timer, its steps and effects with it, the minute it lands.
		if _, err := e.keepWhen(ctx, tx, System, c, row); err != nil {
			return false, err
		}
		if err := e.rules(ctx, tx, System, c, row); err != nil {
			return false, err
		}
		if err := e.checkUnique(ctx, tx, c, row, "", nil); err != nil {
			return false, e.Refused(e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, System, c, row, in)))
		}
		if err := e.flagBefore(ctx, tx, c, row); err != nil {
			return false, err
		}
		stored, err = tx.Insert(ctx, c.Name, row)
		if err != nil {
			return false, e.Refused(err)
		}
		if err := e.flagAfter(ctx, tx, c, stored, nil); err != nil {
			return false, err
		}
		made = true
	} else {
		id, _ := have["id"].(string)
		set, err := e.checkInput(ctx, tx, System, c, fields, in, false)
		if err != nil {
			return false, e.Refused(e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, System, c, rowOver(c, have, in), in)))
		}
		for name, v := range in {
			if c.Field(name) != nil && c.Field(name).Type == spec.TypeUser {
				set[name] = v
			}
		}
		for name, s := range flows {
			set[name] = s
			set[name+"_since"] = e.Clock().UTC()
		}
		for name, t := range times {
			set[name] = t
		}
		next := cloneRow(have)
		for k, v := range set {
			next[k] = v
		}
		if _, err := e.keepWhen(ctx, tx, System, c, next); err != nil {
			return false, err
		}
		if err := e.rules(ctx, tx, System, c, next); err != nil {
			return false, err
		}
		if err := e.checkUnique(ctx, tx, c, next, id, nil); err != nil {
			return false, e.Refused(e.fieldSentence(err, c.Fields, e.sentenceScope(ctx, tx, System, c, next, in)))
		}
		before := store.Row{}
		for k := range set {
			before[k] = have[k]
		}
		if len(set) > 0 {
			stored, err = tx.Update(ctx, c.Name, id, set)
			if err != nil {
				return false, e.Refused(err)
			}
			if err := e.flagAfter(ctx, tx, c, stored, set); err != nil {
				return false, err
			}
		} else {
			stored = have
		}
		if err := w.im.LogImported(ctx, store.ImportedRow{Import: w.b.Import, Collection: c.Name, ID: id, Made: false, Before: before}); err != nil {
			return false, err
		}
	}
	id, _ := stored["id"].(string)
	if made {
		if err := w.im.LogImported(ctx, store.ImportedRow{Import: w.b.Import, Collection: c.Name, ID: id, Made: true}); err != nil {
			return false, err
		}
	}
	if r.Source != "" {
		if err := w.im.LogImported(ctx, store.ImportedRow{Import: w.b.Import, Collection: c.Name, ID: id, Source: r.Source, Made: made}); err != nil {
			return false, err
		}
	}
	// A sequence's number the row brought: the sequence moves on past it.
	for _, f := range c.Fields {
		if f.Type != spec.TypeSequence || !given[f.Name] {
			continue
		}
		s, _ := stored[f.Name].(string)
		if !strings.HasPrefix(s, f.Prefix) {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(s, f.Prefix), 10, 64); err == nil {
			name := c.Name + "." + f.Name
			if n > w.seqs[name] {
				w.seqs[name] = n
			}
		}
	}
	return made, nil
}

// importFields are c's fields as an import checks the ones a row gives:
// what the engine sets for a request (a sequence's number, random digits,
// a snapshot, the owner) taken as sent, and a readonly field written. The
// user fields are the people's, set apart. A field the row does not give
// is c's own, which the engine fills as a create does.
func importFields(c *spec.Collection, given map[string]bool) []*spec.Field {
	out := make([]*spec.Field, 0, len(c.Fields))
	for _, f := range c.Fields {
		if !given[f.Name] || f.Type == spec.TypeUser {
			if f.Type == spec.TypeUser && given[f.Name] {
				continue
			}
			out = append(out, f)
			continue
		}
		cp := *f
		cp.Readonly, cp.Snapshot, cp.Owned = false, "", false
		switch cp.Type {
		case spec.TypeSequence, spec.TypeRandomDigits:
			cp.Type = spec.TypeText
		}
		out = append(out, &cp)
	}
	return out
}

// keyFields are the fields of fields named in keys.
func keyFields(fields []*spec.Field, keys []string) []*spec.Field {
	var out []*spec.Field
	for _, f := range fields {
		for _, k := range keys {
			if f.Name == k {
				out = append(out, f)
			}
		}
	}
	return out
}

// UndoResult is what undoing an import did.
type UndoResult struct {
	Deleted  int `json:"deleted"`
	Restored int `json:"restored"`
}

// UndoImport takes an import back, in one transaction: the rows it made
// deleted, the rows it changed put back as they were. It is refused (409)
// where rows made since the import name rows it made: deleting those would
// delete or change them too. An import with nothing kept is nothing to do.
func (e *Engine) UndoImport(ctx context.Context, importID string) (UndoResult, error) {
	var res UndoResult
	importID = strings.TrimSpace(importID)
	if importID == "" {
		return res, Refuse(400, CodeInvalid, "Name the import to undo.")
	}
	tables, err := store.Tables(e.App)
	if err != nil {
		return res, err
	}
	kinds := map[string]map[string]string{}
	for _, t := range tables {
		m := map[string]string{}
		for _, col := range t.Columns {
			m[col.Name] = col.Kind
		}
		kinds[t.Name] = m
	}
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		res = UndoResult{}
		im, ok := importingOf(tx)
		if !ok {
			return errors.New("core: this store keeps no imports")
		}
		rows, err := im.ImportedRows(ctx, importID)
		if err != nil {
			return err
		}
		// The first record of each row says what the import did to it.
		type at struct{ coll, id string }
		first := map[at]store.ImportedRow{}
		var order []at
		for _, r := range rows {
			k := at{r.Collection, r.ID}
			if _, ok := first[k]; ok {
				continue
			}
			first[k] = r
			order = append(order, k)
		}
		// The rows it changed, put back, the last first.
		for i := len(order) - 1; i >= 0; i-- {
			r := first[order[i]]
			if r.Made || e.App.Collection(r.Collection) == nil {
				continue
			}
			set := store.Row{}
			for name, v := range r.Before {
				kind, ok := kinds[r.Collection][name]
				if !ok {
					continue
				}
				set[name] = asKind(kind, v)
			}
			if len(set) == 0 {
				continue
			}
			if _, err := tx.Update(ctx, r.Collection, r.ID, set); err != nil {
				if err == store.ErrNotFound {
					continue
				}
				return e.Refused(err)
			}
			res.Restored++
		}
		// The rows it made: none may be named by a row made since.
		made := map[string]map[string]bool{} // collection -> ids
		var madeRows []store.ImportedRow
		for _, k := range order {
			r := first[k]
			if !r.Made || e.App.Collection(r.Collection) == nil {
				continue
			}
			if made[r.Collection] == nil {
				made[r.Collection] = map[string]bool{}
			}
			made[r.Collection][r.ID] = true
			madeRows = append(madeRows, r)
		}
		if err := e.namedSince(ctx, tx, made); err != nil {
			return err
		}
		for i := len(madeRows) - 1; i >= 0; i-- {
			r := madeRows[i]
			c := e.App.Collection(r.Collection)
			row, err := tx.Get(ctx, c.Name, r.ID)
			if err == store.ErrNotFound {
				continue
			}
			if err != nil {
				return err
			}
			if err := e.deleteRow(ctx, tx, c, row, 0); err != nil {
				return e.Refused(err)
			}
			res.Deleted++
		}
		return im.ForgetImport(ctx, importID)
	})
	if err != nil {
		var ref *Refusal
		if errors.As(err, &ref) {
			return UndoResult{}, ref
		}
		return UndoResult{}, err
	}
	e.logf(slog.LevelInfo, "rak-engine: undid an import", "import", importID, "deleted", res.Deleted, "restored", res.Restored)
	return res, nil
}

// namedSince refuses an undo where a row the import did not make names a
// row it made: deleting those would delete or empty it too.
func (e *Engine) namedSince(ctx context.Context, tx store.Tx, made map[string]map[string]bool) error {
	var problems []string
	for _, cname := range sortedKeys(made) {
		c := e.App.Collection(cname)
		var keys []any
		for id := range made[cname] {
			row, err := tx.Get(ctx, cname, id)
			if err == store.ErrNotFound {
				continue
			}
			if err != nil {
				return err
			}
			keys = append(keys, storedKey(c, row))
		}
		if len(keys) == 0 {
			continue
		}
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
		for _, other := range e.App.Collections {
			for _, f := range other.Fields {
				if f.Type != spec.TypeRef || f.To != cname {
					continue
				}
				rows, err := tx.Find(ctx, other.Name, store.Query{Where: inOf(f.Name, keys)})
				if err != nil {
					return err
				}
				n := 0
				for _, r := range rows {
					if id, _ := r["id"].(string); !made[other.Name][id] {
						n++
					}
				}
				if n > 0 {
					problems = append(problems, fmt.Sprintf("%d %s made since name %s it brought in", n, plural(n, lower(other.Name)), lower(cname)))
				}
			}
		}
	}
	if len(problems) > 0 {
		return Refuse(409, CodeConflict, "This import cannot be undone: "+strings.Join(problems, "; ")+
			". Undoing it would delete or change them too.")
	}
	return nil
}

// plural is name for one row, as it is (a collection's name is plural) for
// more.
func plural(n int, name string) string {
	if n == 1 {
		return strings.TrimSuffix(name, "s")
	}
	return name
}

// asKind is a value kept in an import's record (JSON's, from pg; Go's,
// from mem) as the store keeps a column of kind.
func asKind(kind string, v any) any {
	if v == nil {
		return nil
	}
	switch kind {
	case store.KindInt:
		if n, ok := toInt(v); ok {
			return n
		}
	case store.KindMoney:
		if x, ok := toFloat(v); ok {
			return round2(x)
		}
	case store.KindBool:
		if b, ok := toBool(v); ok {
			return b
		}
	case store.KindTime:
		if t, ok := toTime(v); ok {
			return t
		}
	case store.KindText:
		if s, ok := toString(v); ok {
			return s
		}
	}
	return v
}
