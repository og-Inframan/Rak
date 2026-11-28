package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// J is a JSON object.
type J = map[string]any

// person is someone the suite signs in as (X-Test-User), or nobody.
type person struct {
	label string // for messages: "the owner", "Tanya's shopkeeper"
	email string
	phone string // +91XXXXXXXXXX, as RAK Kit gives it
	name  string
}

// anyone is nobody signed in.
var anyone = &person{label: "anyone"}

// The people of the 87 checks. The prototype registered PocketBase users
// with a 10-digit phone ("9000000001"); RAK Kit gives the engine a phone as
// +91XXXXXXXXXX, so that is what X-Test-User sends.
var (
	owner   = &person{label: "the owner", email: "owner@test.in", name: "Owner", phone: "+919000000001"}
	keeper  = &person{label: "Tanya's shopkeeper", email: "keeper@test.in", name: "Tanya Keeper", phone: "+919876543210"}
	keeper2 = &person{label: "Gupta's shopkeeper", email: "keeper2@test.in", name: "Gupta Keeper", phone: "+919876500000"}
	cust    = &person{label: "Ramesh", email: "cust@test.in", name: "Ramesh", phone: "+919811111111"}
	cust2   = &person{label: "Suresh", email: "cust2@test.in", name: "Suresh", phone: "+919822222222"}
)

func (p *person) header() string {
	if p == nil || (p.email == "" && p.phone == "") {
		return ""
	}
	b, _ := json.Marshal(map[string]string{"email": p.email, "phone": p.phone, "name": p.name})
	return string(b)
}

// resp is an answer.
type resp struct {
	method, path string
	status       int
	header       http.Header
	body         []byte
	json         any // the body decoded, nil where it is not JSON
}

func (r *resp) String() string {
	b := string(r.body)
	if rs := []rune(b); len(rs) > 600 {
		b = string(rs[:600]) + "…"
	}
	return fmt.Sprintf("%s %s → %d %s", r.method, r.path, r.status, b)
}

// obj is the answer as an object (empty where it is not one).
func (r *resp) obj() J {
	if m, ok := r.json.(map[string]any); ok {
		return m
	}
	return J{}
}

// msg is a refusal's sentence: its "error". (PocketBase's was "message".)
func (r *resp) msg() string { return str(r.obj(), "error") }

// ok is a success: 2xx.
func (r *resp) ok() bool { return r.status >= 200 && r.status < 300 }

// created is a create's success. PocketBase answered a create 200; the Go
// code answers 201; the engine's README names no status for a create (it
// does for checkout, 201), so either passes.
func (r *resp) created() bool { return r.status == 200 || r.status == 201 }

// refused is a refusal of the person's request: 4xx.
func (r *resp) refused() bool { return r.status >= 400 && r.status < 500 }

// send makes a request, with no judgement: safe from any goroutine.
func (s *server) send(p *person, method, path string, body any) (*resp, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.url+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if h := p.header(); h != "" {
		req.Header.Set("X-Test-User", h)
	}
	hr, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer hr.Body.Close()
	b, err := io.ReadAll(hr.Body)
	if err != nil {
		return nil, err
	}
	r := &resp{method: method, path: path, status: hr.StatusCode, header: hr.Header, body: b}
	if len(bytes.TrimSpace(b)) > 0 {
		var v any
		if json.Unmarshal(b, &v) == nil {
			r.json = v
		}
	}
	return r, nil
}

// do makes a request in a check: a route answering 501 not_built skips the
// check, naming the part that owns the route.
func (c *C) do(p *person, method, path string, body any) *resp {
	c.T.Helper()
	r, err := c.s.send(p, method, path, body)
	if err != nil {
		c.Fatalf("%s %s as %s: %v", method, path, p.label, err)
	}
	if r.status == http.StatusNotImplemented {
		c.Skipf("not built: %s (%s %s answers 501 %s)", partOfRoute(path), method, path, strings.TrimSpace(string(r.body)))
	}
	if r.status >= 500 {
		c.Logf("%s answered %d: %s", p.label, r.status, r)
	}
	return r
}

// partOfRoute is the part of the engine that answers a route (README's
// table of owners).
func partOfRoute(path string) string {
	p, _, _ := strings.Cut(path, "?")
	switch {
	case strings.HasSuffix(p, "/checkout"), strings.Contains(p, "/flows/"), strings.Contains(p, "/actions/"), strings.HasPrefix(p, "/api/_timers"):
		return "flows"
	case strings.HasPrefix(p, "/api/views/"), strings.HasPrefix(p, "/api/reports/"), strings.HasPrefix(p, "/api/exports/"), strings.HasPrefix(p, "/api/_schema"):
		return "reads"
	case strings.HasPrefix(p, "/api/c/"), p == "/api/me":
		return "crud"
	}
	return "api"
}

func (c *C) get(p *person, path string, q ...string) *resp {
	c.T.Helper()
	return c.do(p, "GET", path+query(q...), nil)
}

func (c *C) post(p *person, path string, body any) *resp {
	c.T.Helper()
	if body == nil {
		body = J{}
	}
	return c.do(p, "POST", path, body)
}

func (c *C) patch(p *person, path string, body any) *resp {
	c.T.Helper()
	return c.do(p, "PATCH", path, body)
}

func (c *C) del(p *person, path string) *resp {
	c.T.Helper()
	return c.do(p, "DELETE", path, nil)
}

// query is "?k=v&…" of pairs.
func query(kv ...string) string {
	if len(kv) == 0 {
		return ""
	}
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Add(kv[i], kv[i+1])
	}
	return "?" + q.Encode()
}

// The engine's routes (README). PocketBase's were
// /api/collections/<coll>/records[/<id>] and /api/engine/<coll>/<id>/….
func pColl(coll string) string    { return "/api/c/" + url.PathEscape(coll) }
func pRow(coll, id string) string { return pColl(coll) + "/" + url.PathEscape(id) }
func pFlow(coll, id, flow, t string) string {
	return pRow(coll, id) + "/flows/" + url.PathEscape(flow) + "/" + url.PathEscape(t)
}
func pAction(coll, id, a string) string { return pRow(coll, id) + "/actions/" + url.PathEscape(a) }

// list is a collection's rows as p may list them, where field=value for each
// pair given, at most 200 (the prototype's perPage=200). As the prototype's
// list did, a refusal to list (403, or 401 for nobody signed in) is no rows;
// any other refusal fails the check, so a broken list is never read as an
// empty one.
func (c *C) list(p *person, coll string, eq ...string) []J {
	c.T.Helper()
	r := c.get(p, pColl(coll), append([]string{"limit", "200"}, eq...)...)
	if r.status == http.StatusForbidden || r.status == http.StatusUnauthorized {
		return nil
	}
	if r.status != http.StatusOK {
		c.Errorf("listing %s as %s: %s", coll, p.label, r)
		return nil
	}
	return objs(r.obj()["items"])
}

// seen is the rows of a list p may read, where a refusal of any kind (4xx)
// is that none are seen: for checks that a row is hidden, where any refusal
// hides it. A 5xx fails the check.
func (c *C) seen(p *person, coll string, eq ...string) []J {
	c.T.Helper()
	r := c.get(p, pColl(coll), append([]string{"limit", "200"}, eq...)...)
	switch {
	case r.status == http.StatusOK:
		return objs(r.obj()["items"])
	case r.refused():
		c.Logf("listing %s as %s is refused, so nothing is seen: %s", coll, p.label, r)
		return nil
	}
	c.Errorf("listing %s as %s: %s", coll, p.label, r)
	return nil
}

// one is the first row a list answers, nil for none.
func (c *C) one(p *person, coll string, eq ...string) J {
	c.T.Helper()
	rows := c.list(p, coll, eq...)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

// --- reading JSON without panicking ---

func objs(v any) []J {
	l, _ := v.([]any)
	out := make([]J, 0, len(l))
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func str(m J, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case nil:
		return ""
	case float64:
		return fmt.Sprint(v)
	default:
		return fmt.Sprint(v)
	}
}

func num(m J, k string) (float64, bool) {
	v, ok := m[k].(float64)
	return v, ok
}

func boolOf(m J, k string) (bool, bool) {
	v, ok := m[k].(bool)
	return v, ok
}

// is says whether m[k] is the number n.
func isNum(m J, k string, n float64) bool {
	v, ok := num(m, k)
	return ok && v == n
}

// expanded is what a read expanded under name: at the top level, beside the
// fields, as the prototype answered order_events (or under "expand", as
// PocketBase does).
func expanded(m J, name string) []J {
	if l, ok := m[name].([]any); ok {
		return objs(l)
	}
	if e, ok := m["expand"].(map[string]any); ok {
		return objs(e[name])
	}
	return nil
}

// statuses is the `status` of each row.
func statuses(rows []J) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, str(r, "status"))
	}
	return out
}

func byName(rows []J, name string) J {
	for _, r := range rows {
		if str(r, "name") == name {
			return r
		}
	}
	return nil
}

func ids(rows []J) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, str(r, "id"))
	}
	return out
}
