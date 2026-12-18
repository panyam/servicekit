package trpc

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SuperJSON matches a client built with `transformer: superjson`.
//
// On output, every time.Time becomes a superjson Date, and everything else
// encodes as encoding/json would, honouring json tags and json.Marshaler.
// On input, Date values arrive as ISO strings, which decode into time.Time
// fields (or stay strings in an `any`). An undefined value arrives as null.
// Any other superjson type in the input, such as Map, Set or bigint, fails
// the call with BAD_REQUEST naming the type and its path.
var SuperJSON Transformer = superJSON{}

type superJSON struct{}

// superjson's Date format: Date.prototype.toISOString.
const isoMillis = "2006-01-02T15:04:05.000Z"

func (superJSON) Serialize(v any) (json.RawMessage, error) {
	w := sjWriter{values: map[string]string{}}
	tree, err := w.walk(reflect.ValueOf(v), nil)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"json": tree}
	switch {
	case w.root != "":
		out["meta"] = map[string]any{"values": []string{w.root}, "v": 1}
	case len(w.values) > 0:
		values := make(map[string][]string, len(w.values))
		for p, t := range w.values {
			values[p] = []string{t}
		}
		out["meta"] = map[string]any{"values": values, "v": 1}
	}
	return json.Marshal(out)
}

func (superJSON) Deserialize(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var env struct {
		JSON json.RawMessage `json:"json"`
		Meta *struct {
			Values json.RawMessage `json:"values"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, Errorf(BadRequest, "superjson: input is not a superjson envelope: %v", err)
	}
	if env.Meta != nil && len(env.Meta.Values) > 0 {
		if err := checkAnnotations(env.Meta.Values); err != nil {
			return nil, err
		}
	}
	if bytes.Equal(bytes.TrimSpace(env.JSON), []byte("null")) {
		return nil, nil
	}
	return env.JSON, nil
}

// checkAnnotations accepts only the superjson types that need no work to
// decode: Date (an ISO string time.Time parses) and undefined (null).
// values is an array for a root value and a path map otherwise. An
// annotation is [type] or, for a value whose children are annotated too,
// [type, {childPath: annotation}].
func checkAnnotations(values json.RawMessage) error {
	if values[0] == '[' {
		return checkAnnotation("", values)
	}
	var byPath map[string]json.RawMessage
	if err := json.Unmarshal(values, &byPath); err != nil {
		return Errorf(BadRequest, "superjson: malformed meta.values: %v", err)
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := checkAnnotation(p, byPath[p]); err != nil {
			return err
		}
	}
	return nil
}

func checkAnnotation(path string, ann json.RawMessage) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(ann, &parts); err != nil || len(parts) == 0 {
		return Errorf(BadRequest, "superjson: malformed annotation at %q", path)
	}
	var typ string
	if err := json.Unmarshal(parts[0], &typ); err != nil {
		return Errorf(BadRequest, "superjson: malformed annotation at %q", path)
	}
	if typ != "Date" && typ != "undefined" {
		where := path
		if where == "" {
			where = "the root"
		}
		return Errorf(BadRequest, "superjson: input at %s has type %q; this server decodes only Date and undefined", where, typ)
	}
	if len(parts) > 1 {
		var children map[string]json.RawMessage
		if err := json.Unmarshal(parts[1], &children); err != nil {
			return Errorf(BadRequest, "superjson: malformed annotation at %q", path)
		}
		for k, c := range children {
			if err := checkAnnotation(joinPath(path, k), c); err != nil {
				return err
			}
		}
	}
	return nil
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	return a + "." + b
}

// sjWriter turns a Go value into a JSON tree, noting the path of every
// time.Time. It mirrors encoding/json's rules for the cases servers use:
// json tags with omitempty and omitzero, embedded structs, json.Marshaler
// and encoding.TextMarshaler, []byte as base64, and maps with string,
// integer or TextMarshaler keys.
type sjWriter struct {
	values map[string]string // escaped path -> superjson type
	root   string            // set when the root value itself is annotated
}

var (
	timeType          = reflect.TypeFor[time.Time]()
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

func (w *sjWriter) note(path []string, typ string) {
	if len(path) == 0 {
		w.root = typ
		return
	}
	esc := make([]string, len(path))
	for i, p := range path {
		esc[i] = escapeKey(p)
	}
	w.values[strings.Join(esc, ".")] = typ
}

// escapeKey is superjson's escapeKey (pathstringifier.js).
func escapeKey(k string) string {
	if !strings.ContainsAny(k, `.\`) {
		return k
	}
	return strings.ReplaceAll(strings.ReplaceAll(k, `\`, `\\`), ".", `\.`)
}

func (w *sjWriter) walk(v reflect.Value, path []string) (any, error) {
	if !v.IsValid() {
		return nil, nil
	}
	t := v.Type()
	if t == timeType {
		w.note(path, "Date")
		return v.Interface().(time.Time).UTC().Format(isoMillis), nil
	}
	if t.Kind() == reflect.Pointer && t.Elem() == timeType {
		if v.IsNil() {
			return nil, nil
		}
		return w.walk(v.Elem(), path)
	}
	if out, ok, err := marshalerValue(v); ok {
		return out, err
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil, nil
		}
		return w.walk(v.Elem(), path)
	case reflect.Struct:
		return w.walkStruct(v, path)
	case reflect.Map:
		if v.IsNil() {
			return nil, nil
		}
		out := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			k, err := mapKey(iter.Key())
			if err != nil {
				return nil, err
			}
			child, err := w.walk(iter.Value(), append(path, k))
			if err != nil {
				return nil, err
			}
			out[k] = child
		}
		return out, nil
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		if t.Elem().Kind() == reflect.Uint8 && !reflect.PointerTo(t.Elem()).Implements(textMarshalerType) {
			return base64.StdEncoding.EncodeToString(v.Bytes()), nil
		}
		fallthrough
	case reflect.Array:
		out := make([]any, v.Len())
		for i := range out {
			child, err := w.walk(v.Index(i), append(path, strconv.Itoa(i)))
			if err != nil {
				return nil, err
			}
			out[i] = child
		}
		return out, nil
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("superjson: %v at %q has no JSON form", f, strings.Join(path, "."))
		}
		return f, nil
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint(), nil
	}
	return nil, fmt.Errorf("superjson: cannot encode %s at %q", t, strings.Join(path, "."))
}

// marshalerValue encodes a value with its own MarshalJSON or MarshalText,
// as encoding/json would, and parses the result back into a tree.
func marshalerValue(v reflect.Value) (any, bool, error) {
	t := v.Type()
	var m any
	switch {
	case t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType):
		if (t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface) && v.IsNil() {
			return nil, true, nil
		}
		m = v.Interface()
	case t.Kind() != reflect.Pointer && v.CanAddr() &&
		(reflect.PointerTo(t).Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType)):
		m = v.Addr().Interface()
	default:
		return nil, false, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, true, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, true, err
	}
	return out, true, nil
}

func mapKey(k reflect.Value) (string, error) {
	if k.Kind() == reflect.String {
		return k.String(), nil
	}
	if tm, ok := k.Interface().(encoding.TextMarshaler); ok {
		b, err := tm.MarshalText()
		return string(b), err
	}
	switch k.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10), nil
	}
	return "", fmt.Errorf("superjson: unsupported map key type %s", k.Type())
}

func (w *sjWriter) walkStruct(v reflect.Value, path []string) (any, error) {
	out := map[string]any{}
	for _, f := range cachedFields(v.Type()) {
		fv, ok := fieldByIndex(v, f.index)
		if !ok {
			continue
		}
		if f.omitEmpty && isEmptyValue(fv) || f.omitZero && isZero(fv) {
			continue
		}
		child, err := w.walk(fv, append(path, f.name))
		if err != nil {
			return nil, err
		}
		if f.quoted {
			child = quoteScalar(child)
		}
		out[f.name] = child
	}
	return out, nil
}

// quoteScalar applies the ",string" tag option to a scalar.
func quoteScalar(v any) any {
	switch x := v.(type) {
	case string:
		b, _ := json.Marshal(x)
		return string(b)
	case bool, int64, uint64, float64, json.Number:
		return fmt.Sprint(x)
	}
	return v
}

// fieldByIndex walks an embedded path, stopping at a nil embedded pointer,
// whose promoted fields encoding/json leaves out.
func fieldByIndex(v reflect.Value, index []int) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}

type sjField struct {
	name                        string
	index                       []int
	omitEmpty, omitZero, quoted bool
	tagged                      bool
}

var fieldCache sync.Map // reflect.Type -> []sjField

// cachedFields lists a struct's JSON fields with encoding/json's rules for
// names, embedding and conflicts: the shallowest field wins, a tagged field
// beats an untagged one at the same depth, and other ties drop the name.
func cachedFields(t reflect.Type) []sjField {
	if f, ok := fieldCache.Load(t); ok {
		return f.([]sjField)
	}
	type candidate struct {
		sjField
		depth int
	}
	var all []candidate
	var visit func(t reflect.Type, index []int, depth int, seen map[reflect.Type]bool)
	visit = func(t reflect.Type, index []int, depth int, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			tag := sf.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			ft := sf.Type
			if sf.Anonymous && name == "" {
				et := ft
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct && et != timeType {
					visit(et, append(append([]int{}, index...), i), depth+1, seen)
					continue
				}
			}
			if !sf.IsExported() {
				continue
			}
			c := candidate{depth: depth}
			c.name = name
			c.tagged = name != ""
			if name == "" {
				c.name = sf.Name
			}
			c.index = append(append([]int{}, index...), i)
			for _, o := range strings.Split(opts, ",") {
				switch o {
				case "omitempty":
					c.omitEmpty = true
				case "omitzero":
					c.omitZero = true
				case "string":
					c.quoted = true
				}
			}
			all = append(all, c)
		}
		delete(seen, t)
	}
	visit(t, nil, 0, map[reflect.Type]bool{})

	byName := map[string][]candidate{}
	var order []string
	for _, c := range all {
		if _, ok := byName[c.name]; !ok {
			order = append(order, c.name)
		}
		byName[c.name] = append(byName[c.name], c)
	}
	var fields []sjField
	for _, name := range order {
		cs := byName[name]
		best := cs[0].depth
		for _, c := range cs {
			best = min(best, c.depth)
		}
		var top []candidate
		for _, c := range cs {
			if c.depth == best {
				top = append(top, c)
			}
		}
		if len(top) > 1 {
			var tagged []candidate
			for _, c := range top {
				if c.tagged {
					tagged = append(tagged, c)
				}
			}
			if len(tagged) != 1 {
				continue
			}
			top = tagged
		}
		fields = append(fields, top[0].sjField)
	}
	fieldCache.Store(t, fields)
	return fields
}

// isZero is the omitzero test: an IsZero method if the type has one, else
// the zero value.
func isZero(v reflect.Value) bool {
	if z, ok := v.Interface().(interface{ IsZero() bool }); ok {
		if (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && v.IsNil() {
			return true
		}
		return z.IsZero()
	}
	return v.IsZero()
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}
