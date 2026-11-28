package conformance

import (
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"testing"
)

// C is one check: a subtest whose outcome the report records.
type C struct {
	*testing.T
	s   *server
	res *result
}

// result is a check's outcome, for the report.
type result struct {
	Test    string // the top-level test
	Backend string
	Area    string
	Name    string
	Outcome string // pass, skip, fail
	Detail  string // why it skipped or failed: the first message
}

var results struct {
	sync.Mutex
	list []*result
}

func record(r *result) {
	results.Lock()
	results.list = append(results.list, r)
	results.Unlock()
}

// recordBoot records a test whose server could not start.
func recordBoot(name, part, detail string) {
	test, backend, _ := strings.Cut(name, "/")
	record(&result{Test: test, Backend: backend, Area: "boot", Name: "(whole test)", Outcome: "skip",
		Detail: "not built: " + part + " (" + detail + ")"})
}

func (c *C) note(msg string) {
	if c.res.Detail == "" {
		c.res.Detail = msg
	}
}

// Errorf fails the check, going on.
func (c *C) Errorf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.note(msg)
	c.T.Error(msg)
}

// Fatalf fails the check, stopping it.
func (c *C) Fatalf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.note(msg)
	c.T.Fatal(msg)
}

// Skipf skips the check, saying why.
func (c *C) Skipf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.note(msg)
	c.T.Skip(msg)
}

// need skips the check where an earlier one did not leave what it needs.
func (c *C) need(ok bool, what string) {
	c.T.Helper()
	if !ok {
		c.Skipf("needs %s, which an earlier check did not leave", what)
	}
}

// want fails the check where ok is false.
func (c *C) want(ok bool, format string, args ...any) bool {
	c.T.Helper()
	if !ok {
		c.Errorf(format, args...)
	}
	return ok
}

// check runs fn as the subtest "<area>/<name>" and records its outcome. A
// panic in a check (an answer of an unexpected shape) fails that check only.
func check(t *testing.T, s *server, area, name string, fn func(c *C)) bool {
	t.Helper()
	test, backend, _ := strings.Cut(t.Name(), "/")
	if i := strings.Index(backend, "/"); i >= 0 {
		backend = backend[:i]
	}
	res := &result{Test: test, Backend: backend, Area: area, Name: name}
	ok := t.Run(area+"/"+name, func(t *testing.T) {
		c := &C{T: t, s: s, res: res}
		defer func() {
			if p := recover(); p != nil {
				c.Errorf("the check panicked (an answer of an unexpected shape?): %v\n%s", p, debug.Stack())
			}
			switch {
			case t.Failed():
				res.Outcome = "fail"
			case t.Skipped():
				res.Outcome = "skip"
			default:
				res.Outcome = "pass"
			}
			record(res)
		}()
		fn(c)
	})
	return ok && res.Outcome == "pass"
}

func TestMain(m *testing.M) {
	code := m.Run()
	if path := os.Getenv("CONFORMANCE_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(report()), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "conformance: report:", err)
		}
	}
	os.Exit(code)
}

// report is every check's outcome as Markdown: counts per test and backend,
// then each check that did not pass.
func report() string {
	results.Lock()
	defer results.Unlock()
	type key struct{ test, backend string }
	count := map[key]map[string]int{}
	var keys []key
	for _, r := range results.list {
		if r.Area == "setup" {
			continue // a setup step is not a check; it is listed below where it did not pass
		}
		k := key{r.Test, r.Backend}
		if count[k] == nil {
			count[k] = map[string]int{}
			keys = append(keys, k)
		}
		count[k][r.Outcome]++
	}
	rank := map[string]int{"TestSidhpura": 0, "TestShopkeeperIsolation": 1, "TestCustomerIsolation": 2, "TestCheckoutRace": 3, "TestRefusalShape": 4, "TestUnknownIs404": 5}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].backend != keys[j].backend {
			return keys[i].backend > keys[j].backend // mem before pg
		}
		return rank[keys[i].test] < rank[keys[j].test]
	})
	var b strings.Builder
	b.WriteString("| Test | Store | Pass | Skip | Fail |\n|---|---|---:|---:|---:|\n")
	tot := map[string]map[string]int{}
	for _, k := range keys {
		c := count[k]
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d |\n", k.test, k.backend, c["pass"], c["skip"], c["fail"])
		if tot[k.backend] == nil {
			tot[k.backend] = map[string]int{}
		}
		for o, n := range c {
			tot[k.backend][o] += n
		}
	}
	for _, be := range []string{"mem", "pg"} {
		if c := tot[be]; c != nil {
			fmt.Fprintf(&b, "| **all** | %s | %d | %d | %d |\n", be, c["pass"], c["skip"], c["fail"])
		}
	}
	for _, outcome := range []string{"fail", "skip"} {
		var rows []*result
		for _, r := range results.list {
			if r.Outcome == outcome {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n### %s (%d)\n\n| Store | Test | Check | Why |\n|---|---|---|---|\n", map[string]string{"fail": "Failing", "skip": "Skipped"}[outcome], len(rows))
		for _, r := range rows {
			fmt.Fprintf(&b, "| %s | %s | %s/%s | %s |\n", r.Backend, r.Test, r.Area, cell(r.Name), cell(r.Detail))
		}
	}
	return b.String()
}

// cell is text fit for one Markdown table cell.
func cell(s string) string {
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i] + " …"
	}
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400]) + " …"
	}
	return strings.ReplaceAll(s, "|", "\\|")
}
