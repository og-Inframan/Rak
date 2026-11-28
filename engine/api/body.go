package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
)

func invalid(msg string) error { return core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, msg) }

// readBody is the request's JSON object; {} for an empty body.
func readBody(c fiber.Ctx) (core.Record, error) {
	body := bytes.TrimSpace(c.Body())
	if len(body) == 0 {
		return core.Record{}, nil
	}
	if err := checkJSONType(c); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, invalid("The request is not valid JSON.")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("The request must be one JSON value.")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, invalid("The request must be a JSON object.")
	}
	return core.Record(numbers(m).(map[string]any)), nil
}

// readInto reads the request's JSON object into v, refusing a field v
// does not have; an empty body leaves v as it is.
func readInto(c fiber.Ctx, v any) error {
	body := bytes.TrimSpace(c.Body())
	if len(body) == 0 {
		return nil
	}
	if err := checkJSONType(c); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if s, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return invalid("The request has a field this call does not take: " + s + ".")
		}
		return invalid("The request is not the JSON this call takes.")
	}
	return nil
}

func checkJSONType(c fiber.Ctx) error {
	if ct := c.Get(fiber.HeaderContentType); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return invalid("The request must be JSON.")
	}
	return nil
}

// numbers is v with its JSON numbers as the engine's values: int64 where
// whole (and in range), float64 otherwise.
func numbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := x.Int64(); err == nil {
				return i
			}
		}
		f, err := x.Float64()
		if err != nil {
			return s
		}
		return f
	case map[string]any:
		for k, e := range x {
			x[k] = numbers(e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = numbers(e)
		}
		return x
	}
	return v
}

// The names a list's query keeps for itself; every other is a field
// (order too: order_items?order=<id>).
var listParams = map[string]bool{"filter": true, "q": true, "sort": true, "limit": true, "after": true}

// listQuery is a list's query: ?filter=&q=&sort=-created_at,name&limit=&after=
// and ?<field>=<value>, each value read as its field's type.
func listQuery(e backend, coll string, query map[string]string) (core.ListQuery, error) {
	q := core.ListQuery{
		Filter: query["filter"],
		Search: query["q"],
		After:  query["after"],
	}
	if o := query["sort"]; o != "" {
		for _, part := range strings.Split(o, ",") {
			if part = strings.TrimSpace(part); part != "" {
				q.Order = append(q.Order, part)
			}
		}
	}
	if l := query["limit"]; l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			r := core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, "limit is a number of rows, 1 or more.")
			r.Field = "limit"
			return q, r
		}
		q.Limit = n
	}
	var c *spec.Collection
	if app := e.Spec(); app != nil {
		c = app.Collection(coll)
	}
	for k, v := range query {
		if listParams[k] {
			continue
		}
		val, err := valueOf(c, k, v)
		if err != nil {
			return q, err
		}
		if q.Eq == nil {
			q.Eq = map[string]any{}
		}
		q.Eq[k] = val
	}
	return q, nil
}

// valueOf is a query's value of field k of c, as its type: an int, money,
// a bool; "" is an empty number, bool or ref (nil). Anything else, and any
// name that is no field (id, a flow), is the text as it came.
func valueOf(c *spec.Collection, k, v string) (any, error) {
	var f *spec.Field
	if c != nil {
		f = c.Field(k)
	}
	if f == nil {
		return v, nil
	}
	refuse := func(msg string) error {
		r := core.Refuse(fiber.StatusBadRequest, core.CodeInvalid, msg)
		r.Field = k
		return r
	}
	switch f.Type {
	case spec.TypeInt:
		if v == "" {
			return nil, nil
		}
		i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return nil, refuse(fmt.Sprintf("%s is a whole number.", k))
		}
		return i, nil
	case spec.TypeMoney:
		if v == "" {
			return nil, nil
		}
		x, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, refuse(fmt.Sprintf("%s is an amount.", k))
		}
		return x, nil
	case spec.TypeBool:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "":
			return nil, nil
		case "true", "1", "yes":
			return true, nil
		case "false", "0", "no":
			return false, nil
		}
		return nil, refuse(fmt.Sprintf("%s is true or false.", k))
	case spec.TypeRef:
		if v == "" {
			return nil, nil
		}
	}
	return v, nil
}

// queryInput is a report's or an export's query as its input: each value
// as a string, an empty one left out.
func queryInput(query map[string]string) core.Record {
	in := core.Record{}
	for k, v := range query {
		if v != "" {
			in[k] = v
		}
	}
	return in
}

// frontendFS is the built frontend at dir; nil for none.
func frontendFS(dir string) (fs.FS, error) {
	if dir == "" {
		return nil, nil
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("api: the frontend at %s: %w", dir, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("api: the frontend at %s is not a directory", dir)
	}
	return os.DirFS(dir), nil
}
