package inframan

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// declared is a capability as the backend declares it.
type declared struct {
	method, path string
	in           map[string]string // param → path, query or body
	required     map[string]bool
}

// backendCapabilities reads the capability declarations from the backend's
// source, where this module sits in the monorepo beside it; ok is false
// elsewhere.
func backendCapabilities(t *testing.T) (map[string]declared, bool) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var src string
	for d := dir; ; d = filepath.Dir(d) {
		if c := filepath.Join(d, "inframan-backend", "internal", "capabilities"); isDir(c) {
			src = c
			break
		}
		if filepath.Dir(d) == d {
			return nil, false
		}
	}
	fset := token.NewFileSet()
	var files []*ast.File
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(src, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	// Params written once and named: x := capability.Param{…}, var x = ….
	named := map[string]*ast.CompositeLit{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range v.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && i < len(v.Rhs) {
						if cl, ok := v.Rhs[i].(*ast.CompositeLit); ok && isParam(cl) {
							named[id.Name] = cl
						}
					}
				}
			case *ast.ValueSpec:
				for i, id := range v.Names {
					if i < len(v.Values) {
						if cl, ok := v.Values[i].(*ast.CompositeLit); ok && isParam(cl) {
							named[id.Name] = cl
						}
					}
				}
			}
			return true
		})
	}
	out := map[string]declared{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			cl, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			name := stringField(cl, "Name")
			http := field(cl, "HTTP")
			if name == "" || http == nil {
				return true
			}
			b, ok := http.(*ast.CompositeLit)
			if !ok {
				return true
			}
			d := declared{method: stringField(b, "Method"), path: stringField(b, "Path"), in: map[string]string{}, required: map[string]bool{}}
			if ps, ok := field(cl, "Params").(*ast.CompositeLit); ok {
				for _, e := range ps.Elts {
					var p *ast.CompositeLit
					switch v := e.(type) {
					case *ast.CompositeLit:
						p = v
					case *ast.Ident:
						p = named[v.Name]
					}
					if p == nil {
						continue
					}
					in := stringField(p, "In")
					if in == "" {
						in = "query" // what argsFromFiber reads by default
					}
					pn := stringField(p, "Name")
					d.in[pn] = in
					if id, ok := field(p, "Required").(*ast.Ident); ok && id.Name == "true" {
						d.required[pn] = true
					}
				}
			}
			out[name] = d
			return true
		})
	}
	return out, true
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isParam(cl *ast.CompositeLit) bool {
	sel, ok := cl.Type.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Param"
}

func field(cl *ast.CompositeLit, key string) ast.Expr {
	for _, e := range cl.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
				return kv.Value
			}
		}
	}
	return nil
}

func stringField(cl *ast.CompositeLit, key string) string {
	if lit, ok := field(cl, key).(*ast.BasicLit); ok && lit.Kind == token.STRING {
		s, err := strconv.Unquote(lit.Value)
		if err == nil {
			return s
		}
	}
	return ""
}

// The routes the adapter registers are the spec's (sdk/go/spec/capabilities.json),
// where the spec is beside this module.
func TestTheRoutesAreTheSpecs(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	for d := dir; ; d = filepath.Dir(d) {
		if b, err := os.ReadFile(filepath.Join(d, "sdk", "go", "spec", "capabilities.json")); err == nil {
			raw = b
			break
		}
		if filepath.Dir(d) == d {
			t.Skip("sdk/go/spec/capabilities.json is not beside this module")
		}
	}
	var spec struct {
		Capabilities []struct {
			Name   string `json:"name"`
			Method string `json:"method"`
			Path   string `json:"path"`
			Params []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			} `json:"params"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range spec.Capabilities {
		r, ok := routes[c.Name]
		if !ok {
			continue
		}
		found[c.Name] = true
		if r.Method != c.Method || r.Path != c.Path {
			t.Errorf("%s: %s %s here, %s %s in the spec", c.Name, r.Method, r.Path, c.Method, c.Path)
		}
		declared := map[string]string{}
		for _, p := range c.Params {
			declared[p.Name] = p.In
			if _, ok := r.In[p.Name]; p.Required && !ok {
				t.Errorf("%s: its required param %s is not routed", c.Name, p.Name)
			}
		}
		for p, in := range r.In {
			if declared[p] != in {
				t.Errorf("%s: %s is in %q here and %q in the spec", c.Name, p, in, declared[p])
			}
		}
	}
	for name := range routes {
		if !found[name] {
			t.Errorf("%s is not in the spec", name)
		}
	}
}

// The routes the adapter registers are the backend's: each capability's
// method and path (under /v1, where the backend mounts them), every
// parameter where the HTTP adapter reads it, and every required one sent.
func TestTheRoutesAreTheBackendsDeclarations(t *testing.T) {
	caps, ok := backendCapabilities(t)
	if !ok {
		t.Skip("the backend's source is not beside this module")
	}
	for name, r := range routes {
		d, ok := caps[name]
		if !ok {
			t.Errorf("%s: the backend declares no such capability", name)
			continue
		}
		if d.method != r.Method || "/v1"+d.path != r.Path {
			t.Errorf("%s: %s %s here, %s /v1%s in the backend", name, r.Method, r.Path, d.method, d.path)
		}
		for p, in := range r.In {
			if got, ok := d.in[p]; !ok {
				t.Errorf("%s: the backend declares no param %s", name, p)
			} else if got != in {
				t.Errorf("%s: %s is in %s here and %s in the backend", name, p, in, got)
			}
		}
		for p := range d.required {
			if _, ok := r.In[p]; !ok {
				t.Errorf("%s: its required param %s is not routed", name, p)
			}
		}
	}
}
