package jsonschema

import (
	"encoding/json"
	"fmt"
	"math/big"
	"unicode/utf8"
)

// Error is one validation failure.
type Error struct {
	// Path is the JSON pointer of the failing instance value; "" is the root.
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e Error) String() string {
	p := e.Path
	if p == "" {
		p = "(root)"
	}
	return p + ": " + e.Message
}

// Validate checks v, which must come from Decode, and returns nil when valid.
func (s *Schema) Validate(v any) []Error {
	return s.root.validate(v, "", nil)
}

func (n *node) validate(v any, path string, errs []Error) []Error {
	if n.reject {
		return append(errs, Error{path, "no value is allowed here"})
	}
	add := func(format string, args ...any) {
		errs = append(errs, Error{path, fmt.Sprintf(format, args...)})
	}
	if len(n.types) > 0 && !matchesAnyType(v, n.types) {
		add("expected type %s, got %s", joinTypes(n.types), typeOf(v))
	}
	if n.enum != nil && !containsValue(n.enum, v) {
		add("value is not one of the allowed enum values")
	}
	if n.hasConst && !equal(n.constVal, v) {
		add("value does not equal the required const")
	}
	errs = n.validateComposition(v, path, errs)
	switch x := v.(type) {
	case map[string]any:
		errs = n.validateObject(x, path, errs)
	case []any:
		errs = n.validateArray(x, path, errs)
	case string:
		errs = n.validateString(x, path, errs)
	case json.Number:
		errs = n.validateNumber(x, path, errs)
	}
	return errs
}

func (n *node) validateComposition(v any, path string, errs []Error) []Error {
	if n.ref != nil {
		errs = n.ref.validate(v, path, errs)
	}
	for _, sub := range n.allOf {
		errs = sub.validate(v, path, errs)
	}
	if len(n.anyOf) > 0 && countValid(n.anyOf, v, path) == 0 {
		errs = append(errs, Error{path, fmt.Sprintf("does not match any of the %d anyOf schemas", len(n.anyOf))})
	}
	if len(n.oneOf) > 0 {
		if k := countValid(n.oneOf, v, path); k != 1 {
			errs = append(errs, Error{path, fmt.Sprintf("matches %d of the %d oneOf schemas, expected exactly 1", k, len(n.oneOf))})
		}
	}
	if n.not != nil && len(n.not.validate(v, path, nil)) == 0 {
		errs = append(errs, Error{path, "matches a schema that is not allowed"})
	}
	if n.ifNode != nil {
		if len(n.ifNode.validate(v, path, nil)) == 0 {
			if n.thenNode != nil {
				errs = n.thenNode.validate(v, path, errs)
			}
		} else if n.elseNode != nil {
			errs = n.elseNode.validate(v, path, errs)
		}
	}
	return errs
}

func countValid(subs []*node, v any, path string) int {
	k := 0
	for _, sub := range subs {
		if len(sub.validate(v, path, nil)) == 0 {
			k++
		}
	}
	return k
}

func (n *node) validateObject(m map[string]any, path string, errs []Error) []Error {
	for _, name := range n.required {
		if _, ok := m[name]; !ok {
			errs = append(errs, Error{path, fmt.Sprintf("missing required property %q", name)})
		}
	}
	if n.minProps != nil && len(m) < *n.minProps {
		errs = append(errs, Error{path, fmt.Sprintf("has %d properties, fewer than minProperties %d", len(m), *n.minProps)})
	}
	if n.maxProps != nil && len(m) > *n.maxProps {
		errs = append(errs, Error{path, fmt.Sprintf("has %d properties, more than maxProperties %d", len(m), *n.maxProps)})
	}
	for _, d := range n.dependentReq {
		if _, ok := m[d.name]; !ok {
			continue
		}
		for _, r := range d.required {
			if _, ok := m[r]; !ok {
				errs = append(errs, Error{path, fmt.Sprintf("property %q requires property %q", d.name, r)})
			}
		}
	}
	known := make(map[string]bool, len(n.props))
	for _, p := range n.props {
		known[p.name] = true
		if val, ok := m[p.name]; ok {
			errs = p.node.validate(val, path+"/"+escapeToken(p.name), errs)
		}
	}
	keys := sortedKeys(m)
	if n.propertyNames != nil {
		for _, k := range keys {
			if sub := n.propertyNames.validate(k, path, nil); len(sub) > 0 {
				errs = append(errs, Error{path, fmt.Sprintf("property name %q is not allowed: %s", k, sub[0].Message)})
			}
		}
	}
	for _, pp := range n.patternProps {
		for _, k := range keys {
			if pp.re.MatchString(k) {
				known[k] = true
				errs = pp.node.validate(m[k], path+"/"+escapeToken(k), errs)
			}
		}
	}
	if n.addl == nil {
		return errs
	}
	for _, k := range keys {
		if known[k] {
			continue
		}
		if n.addl.reject {
			errs = append(errs, Error{path + "/" + escapeToken(k), "additional property is not allowed"})
			continue
		}
		errs = n.addl.validate(m[k], path+"/"+escapeToken(k), errs)
	}
	return errs
}

func (n *node) validateArray(a []any, path string, errs []Error) []Error {
	if n.minItems != nil && len(a) < *n.minItems {
		errs = append(errs, Error{path, fmt.Sprintf("has %d items, fewer than minItems %d", len(a), *n.minItems)})
	}
	if n.maxItems != nil && len(a) > *n.maxItems {
		errs = append(errs, Error{path, fmt.Sprintf("has %d items, more than maxItems %d", len(a), *n.maxItems)})
	}
	if n.unique {
		if i, j, dup := firstDuplicate(a); dup {
			errs = append(errs, Error{path, fmt.Sprintf("items %d and %d are equal, but uniqueItems is set", i, j)})
		}
	}
	for i, e := range a {
		var sub *node
		switch {
		case i < len(n.prefixItems):
			sub = n.prefixItems[i]
		case n.items != nil:
			sub = n.items
		default:
			continue
		}
		errs = sub.validate(e, fmt.Sprintf("%s/%d", path, i), errs)
	}
	return errs
}

func (n *node) validateString(s, path string, errs []Error) []Error {
	if n.minLen != nil || n.maxLen != nil {
		l := utf8.RuneCountInString(s)
		if n.minLen != nil && l < *n.minLen {
			errs = append(errs, Error{path, fmt.Sprintf("length %d is shorter than minLength %d", l, *n.minLen)})
		}
		if n.maxLen != nil && l > *n.maxLen {
			errs = append(errs, Error{path, fmt.Sprintf("length %d is longer than maxLength %d", l, *n.maxLen)})
		}
	}
	if n.pattern != nil && !n.pattern.MatchString(s) {
		errs = append(errs, Error{path, fmt.Sprintf("does not match pattern %q", n.pattern.String())})
	}
	if n.formatCheck != nil && !n.formatCheck(s) {
		errs = append(errs, Error{path, fmt.Sprintf("does not match format %q", n.format)})
	}
	return errs
}

func (n *node) validateNumber(num json.Number, path string, errs []Error) []Error {
	r, ok := toRat(num)
	if !ok {
		return append(errs, Error{path, fmt.Sprintf("number %s is out of range", num)})
	}
	add := func(format string, args ...any) {
		errs = append(errs, Error{path, fmt.Sprintf(format, args...)})
	}
	if n.min != nil && r.Cmp(n.min) < 0 {
		add("%s is less than minimum %s", num, ratString(n.min))
	}
	if n.max != nil && r.Cmp(n.max) > 0 {
		add("%s is greater than maximum %s", num, ratString(n.max))
	}
	if n.exMin != nil && r.Cmp(n.exMin) <= 0 {
		add("%s is not greater than exclusiveMinimum %s", num, ratString(n.exMin))
	}
	if n.exMax != nil && r.Cmp(n.exMax) >= 0 {
		add("%s is not less than exclusiveMaximum %s", num, ratString(n.exMax))
	}
	if n.multipleOf != nil && !new(big.Rat).Quo(r, n.multipleOf).IsInt() {
		add("%s is not a multiple of %s", num, ratString(n.multipleOf))
	}
	return errs
}
