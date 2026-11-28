package expr

import (
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
)

// row is a Ref for tests: a row of fields with its key and id. Key is the
// key, or the id where it has none, as the contract says. It counts the
// calls of ID and Field, which a real ref may pay a row read for.
type row struct {
	key, id string
	fields  map[string]any
	ids     int
	reads   int
}

func (r *row) Key() string {
	if r.key == "" {
		return r.id
	}
	return r.key
}
func (r *row) ID() string { r.ids++; return r.id }
func (r *row) Field(name string) (any, bool) {
	r.reads++
	if name == "id" {
		return r.id, true
	}
	v, ok := r.fields[name]
	return v, ok
}

func newEnv(t *testing.T, app *spec.App) *Env {
	t.Helper()
	if app == nil {
		app = &spec.App{Timezone: "Asia/Kolkata"}
	}
	e, err := New(app)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func kolkata(t *testing.T, s string) time.Time {
	t.Helper()
	z, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	v, err := time.ParseInLocation("2006-01-02 15:04", s, z)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func value(t *testing.T, e *Env, src string, s Scope) any {
	t.Helper()
	v, err := e.Value(src, s)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return v
}

func cond(t *testing.T, e *Env, src string, s Scope) bool {
	t.Helper()
	v, err := e.Bool(src, s)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return v
}
