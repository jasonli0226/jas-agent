// Package jsonschema validates JSON values against a subset of JSON Schema
// draft 2020-12 using only the standard library. Unsupported keywords are
// rejected at compile time so a schema never silently validates less than it
// says.
package jsonschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"sort"
	"strings"
)

// Schema is a compiled schema.
type Schema struct {
	root *node
}

// node is one compiled schema object. A nil pointer field means the keyword
// is absent.
type node struct {
	reject bool // the false schema

	types    []string
	enum     []any
	hasConst bool
	constVal any

	props    []prop
	required []string
	addl     *node
	minProps *int
	maxProps *int

	items    *node
	minItems *int
	maxItems *int
	unique   bool

	minLen  *int
	maxLen  *int
	pattern *regexp.Regexp

	min, max, exMin, exMax, multipleOf *big.Rat
}

type prop struct {
	name string
	node *node
}

var annotations = map[string]bool{
	"$schema": true, "$comment": true, "title": true, "description": true,
	"default": true, "examples": true, "deprecated": true, "readOnly": true,
	"writeOnly": true,
}

var typeNames = map[string]bool{
	"null": true, "boolean": true, "object": true, "array": true,
	"number": true, "string": true, "integer": true,
}

// Decode parses one JSON document, keeping numbers as json.Number so integer
// and multipleOf checks stay exact.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after JSON value")
	}
	return v, nil
}

// Compile parses and compiles a schema document.
func Compile(data []byte) (*Schema, error) {
	raw, err := Decode(data)
	if err != nil {
		return nil, fmt.Errorf("schema is not valid JSON: %w", err)
	}
	n, err := compileNode(raw, "", true)
	if err != nil {
		return nil, err
	}
	return &Schema{root: n}, nil
}

func compileErr(ptr, format string, args ...any) error {
	return fmt.Errorf("#%s: %s", ptr, fmt.Sprintf(format, args...))
}

func childPtr(ptr, tok string) string {
	return ptr + "/" + escapeToken(tok)
}

func escapeToken(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	return strings.ReplaceAll(s, "/", "~1")
}

func compileNode(raw any, ptr string, isRoot bool) (*node, error) {
	switch v := raw.(type) {
	case bool:
		return &node{reject: !v}, nil
	case map[string]any:
		return compileObject(v, ptr, isRoot)
	}
	return nil, compileErr(ptr, "schema must be an object or boolean")
}

func compileObject(m map[string]any, ptr string, isRoot bool) (*node, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	n := &node{}
	for _, k := range keys {
		if annotations[k] || (k == "$id" && isRoot) {
			continue
		}
		fn, ok := keywordCompilers[k]
		if !ok {
			return nil, compileErr(ptr, "unsupported keyword %q", k)
		}
		if err := fn(n, m[k], ptr); err != nil {
			return nil, err
		}
	}
	return n, nil
}

type keywordCompiler func(n *node, raw any, ptr string) error

var keywordCompilers map[string]keywordCompiler

func init() {
	keywordCompilers = map[string]keywordCompiler{
		"type":       compileType,
		"enum":       compileEnum,
		"const":      func(n *node, raw any, _ string) error { n.hasConst, n.constVal = true, raw; return nil },
		"properties": compileProperties,
		"required":   compileRequired,
		"additionalProperties": func(n *node, raw any, ptr string) (err error) {
			n.addl, err = compileNode(raw, childPtr(ptr, "additionalProperties"), false)
			return
		},
		"minProperties": func(n *node, raw any, ptr string) (err error) {
			n.minProps, err = count(raw, ptr, "minProperties")
			return
		},
		"maxProperties": func(n *node, raw any, ptr string) (err error) {
			n.maxProps, err = count(raw, ptr, "maxProperties")
			return
		},
		"items": func(n *node, raw any, ptr string) (err error) {
			n.items, err = compileNode(raw, childPtr(ptr, "items"), false)
			return
		},
		"minItems":    func(n *node, raw any, ptr string) (err error) { n.minItems, err = count(raw, ptr, "minItems"); return },
		"maxItems":    func(n *node, raw any, ptr string) (err error) { n.maxItems, err = count(raw, ptr, "maxItems"); return },
		"uniqueItems": compileUnique,
		"minLength":   func(n *node, raw any, ptr string) (err error) { n.minLen, err = count(raw, ptr, "minLength"); return },
		"maxLength":   func(n *node, raw any, ptr string) (err error) { n.maxLen, err = count(raw, ptr, "maxLength"); return },
		"pattern":     compilePattern,
		"minimum":     func(n *node, raw any, ptr string) (err error) { n.min, err = number(raw, ptr, "minimum"); return },
		"maximum":     func(n *node, raw any, ptr string) (err error) { n.max, err = number(raw, ptr, "maximum"); return },
		"exclusiveMinimum": func(n *node, raw any, ptr string) (err error) {
			n.exMin, err = number(raw, ptr, "exclusiveMinimum")
			return
		},
		"exclusiveMaximum": func(n *node, raw any, ptr string) (err error) {
			n.exMax, err = number(raw, ptr, "exclusiveMaximum")
			return
		},
		"multipleOf": compileMultipleOf,
	}
}

func compileType(n *node, raw any, ptr string) error {
	var names []any
	switch v := raw.(type) {
	case string:
		names = []any{v}
	case []any:
		names = v
	default:
		return compileErr(ptr, `"type" must be a string or an array of strings`)
	}
	if len(names) == 0 {
		return compileErr(ptr, `"type" must not be empty`)
	}
	for _, e := range names {
		s, ok := e.(string)
		if !ok || !typeNames[s] {
			return compileErr(ptr, `"type" has unknown type %v`, e)
		}
		n.types = append(n.types, s)
	}
	return nil
}

func compileEnum(n *node, raw any, ptr string) error {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return compileErr(ptr, `"enum" must be a non-empty array`)
	}
	n.enum = list
	return nil
}

func compileProperties(n *node, raw any, ptr string) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return compileErr(ptr, `"properties" must be an object`)
	}
	base := childPtr(ptr, "properties")
	for name, sub := range m {
		c, err := compileNode(sub, childPtr(base, name), false)
		if err != nil {
			return err
		}
		n.props = append(n.props, prop{name, c})
	}
	sort.Slice(n.props, func(i, j int) bool { return n.props[i].name < n.props[j].name })
	return nil
}

func compileRequired(n *node, raw any, ptr string) error {
	list, ok := raw.([]any)
	if !ok {
		return compileErr(ptr, `"required" must be an array of strings`)
	}
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return compileErr(ptr, `"required" must be an array of strings`)
		}
		n.required = append(n.required, s)
	}
	return nil
}

func compileUnique(n *node, raw any, ptr string) error {
	b, ok := raw.(bool)
	if !ok {
		return compileErr(ptr, `"uniqueItems" must be a boolean`)
	}
	n.unique = b
	return nil
}

func compilePattern(n *node, raw any, ptr string) error {
	s, ok := raw.(string)
	if !ok {
		return compileErr(ptr, `"pattern" must be a string`)
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return compileErr(ptr, "invalid pattern (jas uses Go RE2 syntax): %v", err)
	}
	n.pattern = re
	return nil
}

func compileMultipleOf(n *node, raw any, ptr string) error {
	r, err := number(raw, ptr, "multipleOf")
	if err != nil {
		return err
	}
	if r.Sign() <= 0 {
		return compileErr(ptr, `"multipleOf" must be greater than 0`)
	}
	n.multipleOf = r
	return nil
}

func number(raw any, ptr, kw string) (*big.Rat, error) {
	num, ok := raw.(json.Number)
	if !ok {
		return nil, compileErr(ptr, "%q must be a number", kw)
	}
	r, ok := toRat(num)
	if !ok {
		return nil, compileErr(ptr, "%q is not a usable number", kw)
	}
	return r, nil
}

func count(raw any, ptr, kw string) (*int, error) {
	r, err := number(raw, ptr, kw)
	if err != nil {
		return nil, err
	}
	if !r.IsInt() || r.Sign() < 0 || !r.Num().IsInt64() {
		return nil, compileErr(ptr, "%q must be a non-negative integer", kw)
	}
	n := int(r.Num().Int64())
	return &n, nil
}

func toRat(n json.Number) (*big.Rat, bool) {
	return new(big.Rat).SetString(n.String())
}
