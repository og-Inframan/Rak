package expr

import (
	"math"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
)

// functions are the engine's functions beside CEL's own (package doc).
func (e *Env) functions() []cel.EnvOption {
	dyn := cel.DynType
	opts := []cel.EnvOption{
		cel.Function("sum",
			cel.MemberOverload("rak_list_sum", []*cel.Type{cel.ListType(dyn)}, dyn,
				cel.UnaryBinding(sum))),
		cel.Function("keyword_match",
			cel.Overload("rak_keyword_match", []*cel.Type{dyn, dyn, dyn}, dyn,
				cel.FunctionBinding(func(args ...ref.Val) ref.Val {
					return keywordMatch(args[0], args[1], args[2], e)
				}))),
		cel.Function("date",
			cel.Overload("rak_date", []*cel.Type{dyn}, cel.StringType,
				cel.UnaryBinding(func(v ref.Val) ref.Val { return e.dateOf(v, "2006-01-02") }))),
		cel.Function("time",
			cel.Overload("rak_time", []*cel.Type{dyn}, cel.StringType,
				cel.UnaryBinding(func(v ref.Val) ref.Val { return e.dateOf(v, "15:04") }))),
	}

	// The checker's half of mixing ints and doubles (the run's half is the
	// decorator): int op double and double op int are doubles. (Equality
	// across them needs no overload: CompileFor reads numbers as dyn.)
	num := []*cel.Type{cel.IntType, cel.DoubleType}
	for _, op := range []struct{ fn, id string }{
		{operators.Add, "add"}, {operators.Subtract, "subtract"},
		{operators.Multiply, "multiply"}, {operators.Divide, "divide"},
	} {
		opts = append(opts, cel.Function(op.fn,
			cel.Overload("rak_"+op.id+"_int_double", []*cel.Type{num[0], num[1]}, cel.DoubleType),
			cel.Overload("rak_"+op.id+"_double_int", []*cel.Type{num[1], num[0]}, cel.DoubleType)))
	}
	return opts
}

// sum is list.sum(): ints sum to an int, and where any is a double the
// answer is a double rounded to paise. An empty value counts nothing.
func sum(v ref.Val) ref.Val {
	if isEmpty(v) {
		return types.Int(0)
	}
	l, ok := v.(traits.Lister)
	if !ok {
		return types.NewErr("sum() is of a list of numbers, not a %s", v.Type().TypeName())
	}
	var is int64
	var fs float64
	double := false
	it := l.Iterator()
	for it.HasNext() == types.True {
		x := it.Next()
		switch n := x.(type) {
		case types.Int:
			is += int64(n)
		case types.Uint:
			is += int64(n)
		case types.Double:
			fs += float64(n)
			double = true
		default:
			if isEmpty(x) {
				continue
			}
			if types.IsUnknownOrError(x) {
				return x
			}
			return types.NewErr("sum() is of numbers, and one is a %s", x.Type().TypeName())
		}
	}
	if double {
		return types.Double(Paise(fs + float64(is)))
	}
	return types.Int(is)
}

// Paise rounds rupees to two places.
func Paise(f float64) float64 { return math.Round(f*100) / 100 }

// keywordMatch is keyword_match(text, table, fallback): the first key of
// table one of whose words is a whole word (or words) of text, lower-cased.
func keywordMatch(text, table, fallback ref.Val, e *Env) ref.Val {
	s, _ := stringOf(text, e.Zone).(types.String)
	padded := " " + words(string(s)) + " "
	if isEmpty(table) {
		return fallback
	}
	keys, ok := keysOf(table)
	if !ok {
		return types.NewErr("keyword_match()'s table is a map of key to words, not a %s", table.Type().TypeName())
	}
	m := table.(traits.Mapper)
	for _, k := range keys {
		ws, _ := m.Find(types.String(k))
		l, ok := ws.(traits.Lister)
		if !ok {
			continue
		}
		it := l.Iterator()
		for it.HasNext() == types.True {
			w, _ := stringOf(it.Next(), e.Zone).(types.String)
			if ww := words(string(w)); ww != "" && strings.Contains(padded, " "+ww+" ") {
				return types.String(k)
			}
		}
	}
	return fallback
}

// words is text lower-cased with everything but letters a-z and digits as
// one space between words.
func words(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}), " ")
}

// dateOf is date(ts) and time(ts): the timestamp in the app's zone.
func (e *Env) dateOf(v ref.Val, layout string) ref.Val {
	switch x := v.(type) {
	case nowVal:
		return types.String(x.at.In(e.Zone).Format(layout))
	case types.Timestamp:
		return types.String(x.Time.In(e.Zone).Format(layout))
	case types.String:
		return x
	}
	if isEmpty(v) {
		return types.String("")
	}
	return types.NewErr("date() and time() are of a timestamp, not a %s", v.Type().TypeName())
}
