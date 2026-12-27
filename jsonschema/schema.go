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
	"net/url"
	"regexp"
	"sort"
	"strconv"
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

	props         []prop
	patternProps  []patternProp
	propertyNames *node
	required      []string
	dependentReq  []dependency
	addl          *node
	minProps      *int
	maxProps      *int

	allOf, anyOf, oneOf []*node
	not                 *node
	ref                 *node

	ifNode, thenNode, elseNode *node

	prefixItems []*node
	items       *node
	minItems    *int
	maxItems    *int
	unique      bool

	minLen  *int
	maxLen  *int
	pattern *regexp.Regexp

	format      string
	formatCheck func(string) bool

	min, max, exMin, exMax, multipleOf *big.Rat
}

type prop struct {
	name string
	node *node
}

type patternProp struct {
	re   *regexp.Regexp
	node *node
}

type dependency struct {
	name     string
	required []string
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
	c := &compiler{nodes: map[string]*node{}}
	n, err := c.compileNode(raw, "", true)
	if err != nil {
		return nil, err
	}
	if err := c.resolveRefs(); err != nil {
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

func (c *compiler) compileNode(raw any, ptr string, isRoot bool) (*node, error) {
	switch v := raw.(type) {
	case bool:
		n := &node{reject: !v}
		c.nodes[ptr] = n
		return n, nil
	case map[string]any:
		return c.compileObject(v, ptr, isRoot)
	}
	return nil, compileErr(ptr, "schema must be an object or boolean")
}

func (c *compiler) compileObject(m map[string]any, ptr string, isRoot bool) (*node, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	n := &node{}
	c.nodes[ptr] = n
	for _, k := range keys {
		if annotations[k] || (k == "$id" && isRoot) {
			continue
		}
		fn, ok := keywordCompilers[k]
		if !ok {
			return nil, compileErr(ptr, "unsupported keyword %q", k)
		}
		if err := fn(c, n, m[k], ptr); err != nil {
			return nil, err
		}
	}
	// 2020-12 makes then/else without if a no-op; jas rejects them so a
	// schema never validates less than it says.
	if n.ifNode == nil {
		for _, kw := range []string{"then", "else"} {
			if _, ok := m[kw]; ok {
				return nil, compileErr(ptr, "%q requires \"if\"", kw)
			}
		}
	}
	return n, nil
}

// compiler holds the state $ref needs: every compiled schema is registered
// under its JSON pointer so references resolve to the shared node, which is
// what lets a recursive schema terminate.
type compiler struct {
	nodes map[string]*node
	refs  []pendingRef
}

type pendingRef struct {
	n      *node
	target string
	ptr    string
}

type keywordCompiler func(c *compiler, n *node, raw any, ptr string) error

var keywordCompilers map[string]keywordCompiler

func init() {
	keywordCompilers = map[string]keywordCompiler{
		"type":       compileType,
		"enum":       compileEnum,
		"const":      func(c *compiler, n *node, raw any, _ string) error { n.hasConst, n.constVal = true, raw; return nil },
		"properties": compileProperties,
		"required":   compileRequired,
		"additionalProperties": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.addl, err = c.compileNode(raw, childPtr(ptr, "additionalProperties"), false)
			return
		},
		"minProperties": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.minProps, err = count(raw, ptr, "minProperties")
			return
		},
		"maxProperties": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.maxProps, err = count(raw, ptr, "maxProperties")
			return
		},
		"items": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.items, err = c.compileNode(raw, childPtr(ptr, "items"), false)
			return
		},
		"minItems": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.minItems, err = count(raw, ptr, "minItems")
			return
		},
		"maxItems": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.maxItems, err = count(raw, ptr, "maxItems")
			return
		},
		"prefixItems": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.prefixItems, err = c.compileList(raw, ptr, "prefixItems")
			return
		},
		"uniqueItems":       compileUnique,
		"patternProperties": compilePatternProperties,
		"propertyNames": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.propertyNames, err = c.compileNode(raw, childPtr(ptr, "propertyNames"), false)
			return
		},
		"dependentRequired": compileDependentRequired,
		"minLength": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.minLen, err = count(raw, ptr, "minLength")
			return
		},
		"maxLength": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.maxLen, err = count(raw, ptr, "maxLength")
			return
		},
		"pattern": compilePattern,
		"format":  compileFormat,
		"minimum": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.min, err = number(raw, ptr, "minimum")
			return
		},
		"maximum": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.max, err = number(raw, ptr, "maximum")
			return
		},
		"exclusiveMinimum": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.exMin, err = number(raw, ptr, "exclusiveMinimum")
			return
		},
		"exclusiveMaximum": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.exMax, err = number(raw, ptr, "exclusiveMaximum")
			return
		},
		"multipleOf": compileMultipleOf,
		"allOf": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.allOf, err = c.compileList(raw, ptr, "allOf")
			return
		},
		"anyOf": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.anyOf, err = c.compileList(raw, ptr, "anyOf")
			return
		},
		"oneOf": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.oneOf, err = c.compileList(raw, ptr, "oneOf")
			return
		},
		"not": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.not, err = c.compileNode(raw, childPtr(ptr, "not"), false)
			return
		},
		"if": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.ifNode, err = c.compileNode(raw, childPtr(ptr, "if"), false)
			return
		},
		"then": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.thenNode, err = c.compileNode(raw, childPtr(ptr, "then"), false)
			return
		},
		"else": func(c *compiler, n *node, raw any, ptr string) (err error) {
			n.elseNode, err = c.compileNode(raw, childPtr(ptr, "else"), false)
			return
		},
		"$ref":        compileRef,
		"$defs":       func(c *compiler, _ *node, raw any, ptr string) error { return c.compileDefs(raw, ptr, "$defs") },
		"definitions": func(c *compiler, _ *node, raw any, ptr string) error { return c.compileDefs(raw, ptr, "definitions") },
	}
}

func compileType(c *compiler, n *node, raw any, ptr string) error {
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

func compileEnum(c *compiler, n *node, raw any, ptr string) error {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return compileErr(ptr, `"enum" must be a non-empty array`)
	}
	n.enum = list
	return nil
}

func compileProperties(c *compiler, n *node, raw any, ptr string) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return compileErr(ptr, `"properties" must be an object`)
	}
	base := childPtr(ptr, "properties")
	for _, name := range sortedKeys(m) {
		c2, err := c.compileNode(m[name], childPtr(base, name), false)
		if err != nil {
			return err
		}
		n.props = append(n.props, prop{name, c2})
	}
	return nil
}

func compileRequired(c *compiler, n *node, raw any, ptr string) (err error) {
	n.required, err = stringList(raw, ptr, `"required"`)
	return
}

func stringList(raw any, ptr, what string) ([]string, error) {
	list, ok := raw.([]any)
	if !ok {
		return nil, compileErr(ptr, "%s must be an array of strings", what)
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return nil, compileErr(ptr, "%s must be an array of strings", what)
		}
		out = append(out, s)
	}
	return out, nil
}

func compilePatternProperties(c *compiler, n *node, raw any, ptr string) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return compileErr(ptr, `"patternProperties" must be an object`)
	}
	base := childPtr(ptr, "patternProperties")
	for _, src := range sortedKeys(m) {
		re, err := regexp.Compile(src)
		if err != nil {
			return compileErr(childPtr(base, src), "invalid patternProperties pattern (jas uses Go RE2 syntax): %v", err)
		}
		sub, err := c.compileNode(m[src], childPtr(base, src), false)
		if err != nil {
			return err
		}
		n.patternProps = append(n.patternProps, patternProp{re, sub})
	}
	return nil
}

func compileDependentRequired(c *compiler, n *node, raw any, ptr string) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return compileErr(ptr, `"dependentRequired" must be an object`)
	}
	for _, name := range sortedKeys(m) {
		req, err := stringList(m[name], ptr, fmt.Sprintf("dependentRequired %q", name))
		if err != nil {
			return err
		}
		n.dependentReq = append(n.dependentReq, dependency{name, req})
	}
	return nil
}

func compileUnique(c *compiler, n *node, raw any, ptr string) error {
	b, ok := raw.(bool)
	if !ok {
		return compileErr(ptr, `"uniqueItems" must be a boolean`)
	}
	n.unique = b
	return nil
}

func compilePattern(c *compiler, n *node, raw any, ptr string) error {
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

func compileMultipleOf(c *compiler, n *node, raw any, ptr string) error {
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

// Numbers past these bounds are out of range: big.Rat accepts exponents near
// 1e6 and parses them in tens of milliseconds each, so a reply full of them
// could stall the check far past --timeout.
const (
	maxNumberLen      = 1000
	maxNumberExponent = 1000
)

func toRat(n json.Number) (*big.Rat, bool) {
	s := n.String()
	if len(s) > maxNumberLen {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp, err := strconv.Atoi(s[i+1:])
		if err != nil || exp > maxNumberExponent || exp < -maxNumberExponent {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}

func (c *compiler) compileList(raw any, ptr, kw string) ([]*node, error) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, compileErr(ptr, "%q must be a non-empty array of schemas", kw)
	}
	base := childPtr(ptr, kw)
	out := make([]*node, 0, len(list))
	for i, e := range list {
		sub, err := c.compileNode(e, childPtr(base, fmt.Sprint(i)), false)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, nil
}

// compileDefs compiles every entry eagerly so an unsupported keyword in an
// unreferenced definition is still a compile error.
func (c *compiler) compileDefs(raw any, ptr, kw string) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return compileErr(ptr, "%q must be an object", kw)
	}
	base := childPtr(ptr, kw)
	for _, name := range sortedKeys(m) {
		if _, err := c.compileNode(m[name], childPtr(base, name), false); err != nil {
			return err
		}
	}
	return nil
}

func compileRef(c *compiler, n *node, raw any, ptr string) error {
	s, ok := raw.(string)
	if !ok {
		return compileErr(ptr, `"$ref" must be a string`)
	}
	c.refs = append(c.refs, pendingRef{n: n, target: s, ptr: ptr})
	return nil
}

// resolveRefs runs after the whole document is compiled so a reference may
// point forward.
func (c *compiler) resolveRefs() error {
	for _, r := range c.refs {
		ptr, err := refPointer(r.target)
		if err != nil {
			return compileErr(r.ptr, "%v", err)
		}
		target, ok := c.nodes[ptr]
		if !ok {
			return compileErr(r.ptr, "$ref %q does not resolve to a schema in this document", r.target)
		}
		r.n.ref = target
	}
	return c.checkCycles()
}

// refPointer converts a "#/a/b" fragment to the pointer form used as node
// keys. Remote documents and anchors are rejected: a schema must be
// self-contained.
func refPointer(ref string) (string, error) {
	frag, ok := strings.CutPrefix(ref, "#")
	if !ok || (frag != "" && !strings.HasPrefix(frag, "/")) {
		return "", fmt.Errorf("$ref %q is not supported: only local JSON pointers (\"#\" or \"#/...\") resolve", ref)
	}
	frag, err := url.PathUnescape(frag)
	if err != nil {
		return "", fmt.Errorf("$ref %q is not a valid URI fragment: %v", ref, err)
	}
	if frag == "" {
		return "", nil
	}
	ptr := ""
	for _, tok := range strings.Split(frag[1:], "/") {
		tok = strings.ReplaceAll(tok, "~1", "/")
		ptr = childPtr(ptr, strings.ReplaceAll(tok, "~0", "~"))
	}
	return ptr, nil
}

// sameInstanceEdges are the links that re-validate the same instance value, so
// a cycle through them never terminates. Descending keywords (properties,
// items, ...) consume input and are safe.
func (n *node) sameInstanceEdges() []*node {
	var out []*node
	if n.ref != nil {
		out = append(out, n.ref)
	}
	for _, sub := range []*node{n.not, n.ifNode, n.thenNode, n.elseNode} {
		if sub != nil {
			out = append(out, sub)
		}
	}
	out = append(out, n.allOf...)
	out = append(out, n.anyOf...)
	return append(out, n.oneOf...)
}

func (c *compiler) checkCycles() error {
	ptrs := make([]string, 0, len(c.nodes))
	for p := range c.nodes {
		ptrs = append(ptrs, p)
	}
	sort.Strings(ptrs)
	const (
		visiting = 1
		done     = 2
	)
	state := make(map[*node]int, len(c.nodes))
	var walk func(n *node) bool
	walk = func(n *node) bool {
		switch state[n] {
		case visiting:
			return true
		case done:
			return false
		}
		state[n] = visiting
		for _, next := range n.sameInstanceEdges() {
			if walk(next) {
				return true
			}
		}
		state[n] = done
		return false
	}
	for _, p := range ptrs {
		if walk(c.nodes[p]) {
			return compileErr(p, "$ref cycle: the schema refers back to itself without consuming any input")
		}
	}
	return nil
}
