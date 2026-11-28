package expr

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
)

// The values an expression sees, beside CEL's own.
//
//   - empty is what nil reads as (a field left empty, an empty ref, a key
//     input was not sent): it equals null, '' and every other empty value,
//     and selecting a field of it is empty again (address.area.name of an
//     order with no address is empty, never an error).
//   - refVal is a Ref: it equals its Key as a string (the target's key, or
//     its id where the target has no single-field key) and reads the row
//     it points to on selection. ID is read only for .id: a keyed ref's ID
//     may cost a row read, and comparing by the key never needs it.
//   - nowVal is `now`: a timestamp that also has fields (now.day, now.time).

var (
	emptyType = types.NewOpaqueType("rak.empty")
	refType   = types.NewOpaqueType("rak.ref")
	nowType   = types.NewOpaqueType("rak.now")
)

// emptyVal is the empty value.
type emptyVal struct{}

var empty ref.Val = emptyVal{}

func (emptyVal) ConvertToNative(t reflect.Type) (any, error) {
	if t.Kind() == reflect.String {
		return "", nil
	}
	return reflect.Zero(t).Interface(), nil
}

func (emptyVal) ConvertToType(t ref.Type) ref.Val {
	switch t {
	case types.StringType:
		return types.String("")
	case types.NullType:
		return types.NullValue
	case types.TypeType:
		return emptyType
	}
	return types.NewErr("an empty value is not a %s", t.TypeName())
}

func (emptyVal) Equal(o ref.Val) ref.Val { return types.Bool(isEmpty(o)) }
func (emptyVal) Type() ref.Type          { return emptyType }
func (emptyVal) Value() any              { return nil }

// Get is a field of the empty value: empty.
func (emptyVal) Get(ref.Val) ref.Val { return empty }

// isEmpty says v reads as empty: null, the empty string, an empty ref.
func isEmpty(v ref.Val) bool {
	switch x := v.(type) {
	case emptyVal:
		return true
	case types.Null:
		return true
	case types.String:
		return x == ""
	case refVal:
		return x.key == ""
	}
	return v == nil
}

// refVal is a ref field's value.
type refVal struct {
	r   Ref
	key string
	a   *adapter
}

// newRef is a Ref as a value. Only its Key is read: ID is read where .id
// is (and where the Key is "", to tell an empty ref from a degenerate one).
func newRef(r Ref, a *adapter) ref.Val {
	k := r.Key()
	if k == "" {
		if k = r.ID(); k == "" {
			return empty
		}
	}
	return refVal{r: r, key: k, a: a}
}

func (r refVal) ConvertToNative(t reflect.Type) (any, error) {
	if t.Kind() == reflect.String {
		return r.key, nil
	}
	if reflect.TypeOf(r.r).AssignableTo(t) {
		return r.r, nil
	}
	return nil, fmt.Errorf("a ref is not a %s", t)
}

func (r refVal) ConvertToType(t ref.Type) ref.Val {
	switch t {
	case types.StringType:
		return types.String(r.key)
	case types.TypeType:
		return refType
	}
	return types.NewErr("a ref is not a %s", t.TypeName())
}

func (r refVal) Equal(o ref.Val) ref.Val { return types.Bool(equal(r, o)) }
func (r refVal) Type() ref.Type          { return refType }
func (r refVal) Value() any              { return r.r }

// Get reads a field of the row the ref points to.
func (r refVal) Get(idx ref.Val) ref.Val {
	name, ok := idx.(types.String)
	if !ok {
		return types.NewErr("a ref's field is named by a string, not %s", idx.Type().TypeName())
	}
	if name == "id" {
		return types.String(r.r.ID())
	}
	v, found := r.r.Field(string(name))
	if !found {
		return types.NewErr("no such field '%s'", name)
	}
	return r.a.NativeToValue(v)
}

// matches says the ref names s: by its Key (the target's key, or its id).
func (r refVal) matches(s string) bool { return s != "" && s == r.key }

// nowVal is `now`.
type nowVal struct {
	at   time.Time
	zone *time.Location
}

func (n nowVal) ts() types.Timestamp { return types.Timestamp{Time: n.at.UTC()} }

func (n nowVal) ConvertToNative(t reflect.Type) (any, error) {
	if t == reflect.TypeOf(time.Time{}) {
		return n.at, nil
	}
	return n.ts().ConvertToNative(t)
}

func (n nowVal) ConvertToType(t ref.Type) ref.Val {
	switch t {
	case types.TypeType:
		return nowType
	case types.TimestampType:
		return n.ts()
	case types.StringType:
		return types.String(n.at.In(n.zone).Format(time.RFC3339))
	}
	return n.ts().ConvertToType(t)
}

func (n nowVal) Equal(o ref.Val) ref.Val { return types.Bool(equal(n, o)) }
func (n nowVal) Type() ref.Type          { return nowType }
func (n nowVal) Value() any              { return n.at }

func (n nowVal) Compare(o ref.Val) ref.Val { return n.ts().Compare(normTime(o)) }

// Get is one of now's fields (package doc).
func (n nowVal) Get(idx ref.Val) ref.Val {
	name, _ := idx.(types.String)
	l := n.at.In(n.zone)
	switch name {
	case "at":
		return n.ts()
	case "time":
		return types.String(l.Format("15:04"))
	case "date":
		return types.String(l.Format("2006-01-02"))
	case "day":
		return types.Timestamp{Time: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, n.zone).UTC()}
	case "month":
		return types.Timestamp{Time: time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, n.zone).UTC()}
	case "hour":
		return types.Int(l.Hour())
	case "minute":
		return types.Int(l.Minute())
	}
	return types.NewErr("now has no field '%s' (it has at, time, date, day, month, hour, minute)", name)
}

// Ordered is a map that keeps its keys in order: a lookups table as the
// file wrote it, so keyword_match takes the first key that matches. A
// plain map's keys are read sorted.
type Ordered interface {
	Keys() []string
	Lookup(key string) (any, bool)
}

// orderedMap is an Ordered as a CEL map.
type orderedMap struct {
	o Ordered
	a *adapter
}

func (m orderedMap) ConvertToNative(t reflect.Type) (any, error) {
	out := map[string]any{}
	for _, k := range m.o.Keys() {
		v, _ := m.o.Lookup(k)
		out[k] = v
	}
	return types.NewStringInterfaceMap(m.a, out).ConvertToNative(t)
}

func (m orderedMap) ConvertToType(t ref.Type) ref.Val {
	switch t {
	case types.MapType:
		return m
	case types.TypeType:
		return types.MapType
	}
	return types.NewErr("a map is not a %s", t.TypeName())
}

func (m orderedMap) Equal(o ref.Val) ref.Val { return types.False }
func (m orderedMap) Type() ref.Type          { return types.MapType }
func (m orderedMap) Value() any              { return m.o }
func (m orderedMap) Size() ref.Val           { return types.Int(len(m.o.Keys())) }

func (m orderedMap) Contains(k ref.Val) ref.Val {
	_, ok := m.Find(k)
	return types.Bool(ok)
}

func (m orderedMap) Find(k ref.Val) (ref.Val, bool) {
	s, ok := k.(types.String)
	if !ok {
		return nil, false
	}
	v, found := m.o.Lookup(string(s))
	if !found {
		return nil, false
	}
	return m.a.NativeToValue(v), true
}

func (m orderedMap) Get(k ref.Val) ref.Val {
	v, ok := m.Find(k)
	if !ok {
		return types.NewErr("no such key: %v", k.Value())
	}
	return v
}

func (m orderedMap) Iterator() traits.Iterator {
	return types.NewStringList(m.a, m.o.Keys()).Iterator()
}

// keysOf is a map's keys: an Ordered's in order, any other's sorted.
func keysOf(v ref.Val) ([]string, bool) {
	switch m := v.(type) {
	case orderedMap:
		return m.o.Keys(), true
	case traits.Mapper:
		var ks []string
		it := m.Iterator()
		for it.HasNext() == types.True {
			ks = append(ks, fmt.Sprint(it.Next().Value()))
		}
		sort.Strings(ks)
		return ks, true
	}
	return nil, false
}

// looseMap is a map whose missing keys read as empty: `input`, where a key
// not sent is empty (input.shop == null), never an error.
type looseMap struct{ traits.Mapper }

func (m looseMap) Find(k ref.Val) (ref.Val, bool) {
	v, ok := m.Mapper.Find(k)
	if !ok {
		if v != nil && types.IsError(v) {
			return v, false
		}
		return empty, true
	}
	return loose(v), true
}

func (m looseMap) Get(k ref.Val) ref.Val {
	v, _ := m.Find(k)
	return v
}

func loose(v ref.Val) ref.Val {
	switch m := v.(type) {
	case looseMap:
		return m
	case traits.Mapper:
		return looseMap{m}
	}
	return v
}

// scopeMap is a Scope as a value (a row's scope a list holds).
type scopeMap struct {
	s Scope
	a *adapter
}

func (m scopeMap) ConvertToNative(t reflect.Type) (any, error) {
	return nil, fmt.Errorf("a scope is not a %s", t)
}
func (m scopeMap) ConvertToType(t ref.Type) ref.Val {
	if t == types.TypeType {
		return types.MapType
	}
	return types.NewErr("a scope is not a %s", t.TypeName())
}
func (m scopeMap) Equal(o ref.Val) ref.Val { return types.False }
func (m scopeMap) Type() ref.Type          { return types.MapType }
func (m scopeMap) Value() any              { return m.s }
func (m scopeMap) Size() ref.Val           { return types.Int(0) }
func (m scopeMap) Contains(k ref.Val) ref.Val {
	_, ok := m.Find(k)
	return types.Bool(ok)
}
func (m scopeMap) Find(k ref.Val) (ref.Val, bool) {
	s, ok := k.(types.String)
	if !ok {
		return nil, false
	}
	v, found := m.s.Lookup(string(s))
	if !found {
		return nil, false
	}
	return m.a.NativeToValue(v), true
}
func (m scopeMap) Get(k ref.Val) ref.Val {
	v, ok := m.Find(k)
	if !ok {
		return types.NewErr("no such key: %v", k.Value())
	}
	return v
}
func (m scopeMap) Iterator() traits.Iterator {
	return types.NewStringList(m.a, nil).Iterator()
}

// adapter turns the engine's Go values into CEL values.
type adapter struct {
	base types.Adapter
	zone *time.Location
}

var (
	refIface     = reflect.TypeOf((*Ref)(nil)).Elem()
	stringAnyMap = reflect.TypeOf(map[string]any{})
	anySlice     = reflect.TypeOf([]any{})
)

// NativeToValue implements types.Adapter.
func (a *adapter) NativeToValue(v any) ref.Val {
	switch x := v.(type) {
	case nil:
		return empty
	case types.Null:
		return empty
	case ref.Val:
		return x
	case string:
		return types.String(x)
	case bool:
		return types.Bool(x)
	case int64:
		return types.Int(x)
	case int:
		return types.Int(x)
	case float64:
		return types.Double(x)
	case time.Time:
		return types.Timestamp{Time: x}
	case map[string]any:
		return types.NewStringInterfaceMap(a, x)
	case Map:
		return types.NewStringInterfaceMap(a, x)
	case []any:
		return types.NewDynamicList(a, x)
	case []string:
		return types.NewStringList(a, x)
	}
	rv := reflect.ValueOf(v)
	if (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) && rv.IsNil() {
		return empty
	}
	if r, ok := v.(Ref); ok {
		return newRef(r, a)
	}
	if o, ok := v.(Ordered); ok {
		return orderedMap{o: o, a: a}
	}
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().ConvertibleTo(stringAnyMap) {
			return types.NewStringInterfaceMap(a, rv.Convert(stringAnyMap).Interface().(map[string]any))
		}
		return types.NewDynamicMap(a, v)
	case reflect.Slice:
		if rv.Type().ConvertibleTo(anySlice) {
			return types.NewDynamicList(a, rv.Convert(anySlice).Interface())
		}
		if rv.Type().Elem().Kind() != reflect.Uint8 {
			return types.NewDynamicList(a, v)
		}
	case reflect.Array:
		return types.NewDynamicList(a, v)
	}
	if s, ok := v.(Scope); ok {
		return scopeMap{s: s, a: a}
	}
	return a.base.NativeToValue(v)
}

// toGo is a CEL value as the engine's Go value.
func toGo(v ref.Val) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case *types.Err:
		return nil, x
	case *types.Unknown:
		return nil, fmt.Errorf("unknown value")
	case emptyVal, types.Null:
		return nil, nil
	case refVal:
		return x.r, nil
	case nowVal:
		return x.at.UTC(), nil
	case types.String:
		return string(x), nil
	case types.Bool:
		return bool(x), nil
	case types.Int:
		return int64(x), nil
	case types.Uint:
		return int64(x), nil
	case types.Double:
		return float64(x), nil
	case types.Timestamp:
		return x.Time.UTC(), nil
	case types.Duration:
		return x.Duration, nil
	case types.Bytes:
		return []byte(x), nil
	case scopeMap:
		return x.s, nil
	case orderedMap:
		return x.o, nil
	case looseMap:
		return toGo(x.Mapper)
	case traits.Mapper:
		out := map[string]any{}
		it := x.Iterator()
		for it.HasNext() == types.True {
			k := it.Next()
			gv, err := toGo(x.Get(k))
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(k.Value())] = gv
		}
		return out, nil
	case traits.Lister:
		out := []any{}
		it := x.Iterator()
		for it.HasNext() == types.True {
			gv, err := toGo(it.Next())
			if err != nil {
				return nil, err
			}
			out = append(out, gv)
		}
		return out, nil
	}
	return v.Value(), nil
}

// normTime reads now as a plain timestamp.
func normTime(v ref.Val) ref.Val {
	if n, ok := v.(nowVal); ok {
		return n.ts()
	}
	return v
}

// formatNumber prints a double as people write it: 40, 40.5, 1234567.89,
// never 40.000000 or 1.234e+06.
func formatNumber(f float64) string {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	r := math.Round(f*1e6) / 1e6
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

// stringOf is a value as text: what string(x) and a template's {piece} give.
func stringOf(v ref.Val, zone *time.Location) ref.Val {
	switch x := v.(type) {
	case emptyVal, types.Null:
		return types.String("")
	case types.String:
		return x
	case refVal:
		return types.String(x.key)
	case types.Int:
		return types.String(strconv.FormatInt(int64(x), 10))
	case types.Uint:
		return types.String(strconv.FormatUint(uint64(x), 10))
	case types.Double:
		return types.String(formatNumber(float64(x)))
	case types.Bool:
		if x {
			return types.String("true")
		}
		return types.String("false")
	case nowVal:
		return types.String(x.at.In(zone).Format(time.RFC3339))
	case types.Timestamp:
		return types.String(x.Time.In(zone).Format(time.RFC3339))
	case traits.Lister:
		var parts []string
		it := x.Iterator()
		for it.HasNext() == types.True {
			s := stringOf(it.Next(), zone)
			if types.IsError(s) {
				return s
			}
			parts = append(parts, string(s.(types.String)))
		}
		return types.String(strings.Join(parts, ", "))
	}
	if types.IsError(v) {
		return v
	}
	return v.ConvertToType(types.StringType)
}
