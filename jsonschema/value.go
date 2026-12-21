package jsonschema

import (
	"encoding/json"
	"math/big"
	"sort"
	"strings"
)

func typeOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case json.Number:
		if r, ok := toRat(x); ok && r.IsInt() {
			return "integer"
		}
		return "number"
	}
	return "unknown"
}

// matchesAnyType treats integer as a subtype of number, so 1.0 satisfies both.
func matchesAnyType(v any, types []string) bool {
	t := typeOf(v)
	for _, want := range types {
		if want == t || (want == "number" && t == "integer") {
			return true
		}
	}
	return false
}

func joinTypes(types []string) string {
	return strings.Join(types, " or ")
}

func containsValue(list []any, v any) bool {
	for _, e := range list {
		if equal(e, v) {
			return true
		}
	}
	return false
}

// equal compares decoded JSON values, with numbers compared by value so 1 and
// 1.0 are the same.
func equal(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		rx, okx := toRat(x)
		ry, oky := toRat(y)
		if !okx || !oky {
			// an out-of-range number still equals its own spelling, so uniqueItems sees repeats
			return x == y
		}
		return rx.Cmp(ry) == 0
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !equal(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// firstDuplicate keys each item by canonicalKey instead of comparing pairs:
// a pairwise scan of a large array runs for minutes and ignores --timeout.
func firstDuplicate(a []any) (int, int, bool) {
	seen := make(map[string]int, len(a))
	var b strings.Builder
	for j, v := range a {
		b.Reset()
		canonicalKey(&b, v)
		k := b.String()
		if i, ok := seen[k]; ok {
			return i, j, true
		}
		seen[k] = j
	}
	return 0, 0, false
}

// canonicalKey writes a key that is equal for two values exactly when equal
// reports them equal: numbers by exact value, object keys sorted.
func canonicalKey(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		b.WriteByte('s')
		writeQuoted(b, x)
	case json.Number:
		if r, ok := toRat(x); ok {
			b.WriteByte('n')
			b.WriteString(r.RatString())
		} else {
			b.WriteByte('N') // an out-of-range number equals only its own spelling
			b.WriteString(string(x))
		}
	case []any:
		b.WriteByte('[')
		for _, e := range x {
			canonicalKey(b, e)
			b.WriteByte(',')
		}
		b.WriteByte(']')
	case map[string]any:
		b.WriteByte('{')
		for _, k := range sortedKeys(x) {
			writeQuoted(b, k)
			b.WriteByte(':')
			canonicalKey(b, x[k])
			b.WriteByte(',')
		}
		b.WriteByte('}')
	}
}

func writeQuoted(b *strings.Builder, s string) {
	q, _ := json.Marshal(s) // a Go string always marshals
	b.Write(q)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func ratString(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	return strings.TrimRight(strings.TrimRight(r.FloatString(10), "0"), ".")
}
