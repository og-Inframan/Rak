package expr

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/engine/spec"
)

// The tests read testdata/sidhpura.app.yaml twice: spec.Load for the app,
// and a reader of their own for every expression with the context it is
// in, written out here (Check, by contrast, reads the context from the path
// spec.Validate gives).

type expression struct {
	where string // a path, as spec.Validate names one
	src   string
	ctx   exprCtx
	msg   bool // a message: its {pieces} are the expressions
}

type exprCtx struct {
	coll   string   // the row it is about
	names  []string // what else it may read
	record string   // a report list's projection: record is a row of this
}

var sidhpuraApp *spec.App
var sidhpuraExprs []expression

func sidhpura(t *testing.T) *spec.App {
	t.Helper()
	if sidhpuraApp == nil {
		_, exprs, err := loadSidhpura()
		if err != nil {
			t.Fatal(err)
		}
		app, err := spec.Load("../testdata/sidhpura.app.yaml")
		if err != nil {
			t.Fatal(err)
		}
		sidhpuraApp, sidhpuraExprs = app, exprs
	}
	return sidhpuraApp
}

// orderedLookups is a lookups table in the file's order.
type orderedLookups struct {
	keys []string
	m    map[string]any
}

func (o *orderedLookups) Keys() []string              { return o.keys }
func (o *orderedLookups) Lookup(k string) (any, bool) { v, ok := o.m[k]; return v, ok }

func loadSidhpura() (*spec.App, []expression, error) {
	data, err := os.ReadFile("../testdata/sidhpura.app.yaml")
	if err != nil {
		return nil, nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, err
	}
	root := doc.Content[0]
	app := &spec.App{Lookups: map[string]any{}}
	var exprs []expression
	add := func(where, src string, ctx exprCtx) {
		exprs = append(exprs, expression{where: where, src: src, ctx: ctx})
	}
	addMsg := func(where, src string, ctx exprCtx) {
		if strings.Contains(src, "{") {
			exprs = append(exprs, expression{where: where, src: src, ctx: ctx, msg: true})
		}
	}
	addValue := func(where string, n *yaml.Node, ctx exprCtx) {
		if n.Kind == yaml.ScalarNode && strings.HasPrefix(n.Value, "=") {
			add(where, n.Value[1:], ctx)
		}
	}
	rowCtx := func(c string) exprCtx { return exprCtx{coll: c, names: []string{"me", "now", "input", "lookups"}} }

	app.Name = get(root, "app").Value
	app.Timezone = get(root, "timezone").Value
	if lk := get(root, "lookups"); lk != nil {
		eachPair(lk, func(k string, v *yaml.Node) {
			o := &orderedLookups{m: map[string]any{}}
			eachPair(v, func(kk string, vv *yaml.Node) {
				o.keys = append(o.keys, kk)
				var words []any
				for _, w := range vv.Content {
					words = append(words, w.Value)
				}
				o.m[kk] = words
			})
			app.Lookups[k] = o
		})
	}

	// The collections, then their expressions (a check reads every one).
	cnodes := map[string]*yaml.Node{}
	eachPair(get(root, "collections"), func(name string, cn *yaml.Node) {
		cnodes[name] = cn
		c := &spec.Collection{Name: name}
		if k := get(cn, "key"); k != nil {
			if k.Kind == yaml.ScalarNode {
				c.Key = []string{k.Value}
			} else {
				for _, x := range k.Content {
					c.Key = append(c.Key, x.Value)
				}
			}
		}
		c.ProfileOf = scalar(get(cn, "profile_of"))
		c.Timestamps = scalar(get(cn, "timestamps")) == "true"
		eachPair(get(cn, "fields"), func(fname string, fn *yaml.Node) {
			f := &spec.Field{Name: fname, Type: scalar(get(fn, "type")), To: scalar(get(fn, "to"))}
			if r := get(fn, "required"); r != nil && r.Value != "false" {
				f.Required = true
			}
			if f.Type == "" && get(fn, "field") != nil {
				f.Type = spec.TypeText
			}
			c.Fields = append(c.Fields, f)
		})
		eachPair(get(cn, "computed"), func(n string, v *yaml.Node) {
			c.Computed = append(c.Computed, &spec.NamedExpr{Name: n, Expr: v.Value})
		})
		eachPair(get(cn, "flows"), func(n string, v *yaml.Node) {
			c.Flows = append(c.Flows, &spec.Flow{Name: n})
		})
		if co := get(cn, "checkout"); co != nil {
			c.Checkout = &spec.Checkout{}
			eachPair(get(co, "totals"), func(n string, v *yaml.Node) {
				c.Checkout.Totals = append(c.Checkout.Totals, &spec.NamedExpr{Name: n, Expr: v.Value})
			})
		}
		app.Collections = append(app.Collections, c)
	})

	for name, cn := range cnodes {
		base := "collections." + name
		rc := rowCtx(name)
		eachPair(get(cn, "fields"), func(fname string, fn *yaml.Node) {
			if d := get(fn, "default"); d != nil {
				addValue(base+".fields."+fname+".default", d, rc)
			}
			if k := get(fn, "keep_when"); k != nil {
				add(base+".fields."+fname+".keep_when", k.Value, rc)
			}
			if s := get(fn, "snapshot"); s != nil {
				add(base+".fields."+fname+".snapshot", s.Value, rc)
			}
		})
		eachPair(get(cn, "computed"), func(n string, v *yaml.Node) {
			add(base+".computed."+n, v.Value, exprCtx{coll: name, names: []string{"now", "lookups"}})
		})
		for i, r := range seq(get(cn, "rules")) {
			w := base + ".rules[" + itoa(i) + "]"
			add(w+".check", get(r, "check").Value, rc)
			addMsg(w+".message", get(r, "message").Value, rc)
		}
		eachPair(get(cn, "filters"), func(n string, v *yaml.Node) {
			add(base+".filters."+n, v.Value, rc)
		})
		if ac := get(cn, "access"); ac != nil {
			eachPair(ac, func(op string, on *yaml.Node) {
				if on.Kind != yaml.MappingNode {
					return
				}
				eachPair(on, func(role string, g *yaml.Node) {
					if g.Kind == yaml.MappingNode {
						if w := get(g, "where"); w != nil {
							add(base+".access."+op+"."+role+".where", w.Value, rc)
						}
					}
				})
			})
		}
		eachPair(get(cn, "actions"), func(an string, a *yaml.Node) {
			eachPair(get(a, "set"), func(f string, v *yaml.Node) {
				addValue(base+".actions."+an+".set."+f, v, rc)
			})
		})
		eachPair(get(cn, "flows"), func(fl string, f *yaml.Node) {
			fw := base + ".flows." + fl
			if in := get(f, "initial"); in != nil {
				addValue(fw+".initial", in, rc)
			}
			eachPair(get(f, "transitions"), func(tn string, tr *yaml.Node) {
				tw := fw + ".transitions." + tn
				terms := func(w string, n *yaml.Node) {
					if x := get(n, "when"); x != nil {
						add(w+".when", x.Value, rc)
					}
					eachPair(get(n, "set"), func(f string, v *yaml.Node) {
						addValue(w+".set."+f, v, rc)
					})
				}
				terms(tw, tr)
				if by := get(tr, "by"); by != nil && by.Kind == yaml.MappingNode {
					eachPair(by, func(role string, n *yaml.Node) { terms(tw+".by."+role, n) })
				}
			})
			eachPair(get(f, "on_enter"), func(state string, effs *yaml.Node) {
				for i, ef := range seq(effs) {
					if tr := get(ef, "transition"); tr != nil {
						if w := get(tr, "when"); w != nil {
							add(fw+".on_enter."+state+"["+itoa(i)+"].transition.when", w.Value, rc)
						}
					}
				}
			})
		})
		if co := get(cn, "checkout"); co != nil {
			cw := base + ".checkout"
			cc := exprCtx{coll: name, names: []string{"me", "now", "input", "lookups", "items", "lines"}}
			for i, r := range seq(get(co, "require")) {
				w := cw + ".require[" + itoa(i) + "]"
				add(w+".check", get(r, "check").Value, cc)
				addMsg(w+".message", get(r, "message").Value, cc)
			}
			eachPair(get(co, "totals"), func(n string, v *yaml.Node) {
				add(cw+".totals."+n, v.Value, cc)
			})
			eachPair(get(co, "set"), func(f string, v *yaml.Node) {
				addValue(cw+".set."+f, v, cc)
			})
			if st := get(co, "stock"); st != nil {
				addMsg(cw+".stock.short", get(st, "short").Value, exprCtx{names: []string{"list"}})
				addMsg(cw+".stock.short_item", get(st, "short_item").Value, exprCtx{names: []string{"name", "qty", "qty_left"}})
			}
		}
	}
	eachPair(get(root, "views"), func(vn string, v *yaml.Node) {
		eachPair(get(v, "include"), func(cn string, inc *yaml.Node) {
			w := "views." + vn + ".include." + cn
			ctx := rowCtx(cn)
			if x := get(inc, "where"); x != nil {
				add(w+".where", x.Value, ctx)
			}
			for i, f := range seq(get(inc, "fields")) {
				src := f.Value
				if j := strings.Index(src, " as "); j >= 0 {
					src = src[:j]
				}
				add(w+".fields["+itoa(i)+"]", src, ctx)
			}
		})
	})
	var collNames []string
	for _, c := range app.Collections {
		collNames = append(collNames, c.Name)
	}
	eachPair(get(root, "reports"), func(rn string, r *yaml.Node) {
		w := "reports." + rn
		rep := &spec.Report{Name: rn}
		eachPair(get(r, "lists"), func(ln string, l *yaml.Node) {
			rep.Lists = append(rep.Lists, &spec.ReportList{Name: ln, From: scalar(get(l, "from"))})
		})
		app.Reports = append(app.Reports, rep)
		eachPair(get(r, "scope"), func(role string, v *yaml.Node) {
			add(w+".scope."+role, v.Value, exprCtx{coll: "orders", names: []string{"me", "now", "input", "lookups"}})
		})
		reportCtx := exprCtx{names: append([]string{"me", "now", "input", "lookups"}, collNames...)}
		eachPair(get(r, "values"), func(n string, v *yaml.Node) { add(w+".values."+n, v.Value, reportCtx) })
		eachPair(get(r, "lists"), func(ln string, l *yaml.Node) {
			lw := w + ".lists." + ln
			from := scalar(get(l, "from"))
			if x := get(l, "where"); x != nil {
				add(lw+".where", x.Value, rowCtx(from))
			}
			fctx := exprCtx{coll: from, record: from, names: append([]string{"me", "now", "input", "lookups"}, collNames...)}
			fs := get(l, "fields")
			if fs == nil {
				return
			}
			if fs.Kind == yaml.SequenceNode {
				for i, f := range fs.Content {
					src := f.Value
					if j := strings.Index(src, " as "); j >= 0 {
						src = src[:j]
					}
					add(lw+".fields["+itoa(i)+"]", src, fctx)
				}
			} else {
				eachPair(fs, func(n string, v *yaml.Node) { add(lw+".fields."+n, v.Value, fctx) })
			}
		})
	})
	eachPair(get(root, "exports"), func(xn string, x *yaml.Node) {
		w := "exports." + xn
		from := scalar(get(x, "from"))
		app.Exports = append(app.Exports, &spec.Export{Name: xn, From: from})
		eachPair(get(x, "scope"), func(role string, v *yaml.Node) { add(w+".scope."+role, v.Value, rowCtx(from)) })
		addMsg(w+".file", scalar(get(x, "file")), exprCtx{names: []string{"from", "to"}})
		eachPair(get(x, "columns"), func(n string, v *yaml.Node) { add(w+".columns."+n, v.Value, rowCtx(from)) })
	})
	return app, exprs, nil
}

func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func eachPair(n *yaml.Node, fn func(string, *yaml.Node)) {
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		for _, k := range strings.Split(n.Content[i].Value, ",") {
			fn(strings.TrimSpace(k), n.Content[i+1])
		}
	}
}

func seq(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

func scalar(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.Value
}

func itoa(i int) string { return strconv.Itoa(i) }
