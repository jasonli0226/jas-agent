package jsonschema

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestValidate_AllOfAnyOfOneOfNot(t *testing.T) {
	tests := []struct {
		name    string
		schema  string
		valid   []string
		invalid []string
	}{
		{"allOf", `{"allOf":[{"type":"integer"},{"type":"number","minimum":3}]}`, []string{`3`, `10`}, []string{`2`, `"x"`}},
		{"anyOf", `{"anyOf":[{"type":"string"},{"type":"integer"}]}`, []string{`"a"`, `1`}, []string{`true`, `1.5`}},
		{"oneOf", `{"oneOf":[{"type":"integer"},{"type":"number","minimum":3}]}`, []string{`1`, `3.5`}, []string{`3`, `"x"`}},
		{"not", `{"not":{"type":"null"}}`, []string{`1`, `"a"`}, []string{`null`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := mustCompile(t, tt.schema)
			for _, in := range tt.valid {
				assert.Eq(t, len(validate(t, s, in)), 0)
			}
			for _, in := range tt.invalid {
				if len(validate(t, s, in)) == 0 {
					t.Errorf("%s: %s should be invalid", tt.name, in)
				}
			}
		})
	}
}

func TestValidate_OneOfMessageCountsMatches(t *testing.T) {
	s := mustCompile(t, `{"oneOf":[{"type":"integer"},{"type":"number","minimum":3}]}`)
	errs := validate(t, s, `3`)
	assert.Eq(t, len(errs), 1)
	if !strings.Contains(errs[0].Message, "2") {
		t.Errorf("message should say 2 matched: %q", errs[0].Message)
	}
	errs = validate(t, s, `"x"`)
	assert.Eq(t, len(errs), 1)
	if !strings.Contains(errs[0].Message, "0") {
		t.Errorf("message should say 0 matched: %q", errs[0].Message)
	}
}

func TestValidate_AllOfReportsInnerPaths(t *testing.T) {
	s := mustCompile(t, `{"allOf":[{"properties":{"a":{"type":"string"}}}]}`)
	errs := validate(t, s, `{"a":1}`)
	assert.Eq(t, len(errs), 1)
	assert.Eq(t, errs[0].Path, "/a")
}

func TestRef_Defs(t *testing.T) {
	for _, kw := range []string{"$defs", "definitions"} {
		s := mustCompile(t, fmt.Sprintf(`{%q:{"x":{"type":"string"}},"properties":{"a":{"$ref":"#/%s/x"}}}`, kw, kw))
		assert.Eq(t, len(validate(t, s, `{"a":"s"}`)), 0)
		errs := validate(t, s, `{"a":1}`)
		assert.Eq(t, len(errs), 1)
		assert.Eq(t, errs[0].Path, "/a")
	}
}

func TestRef_Recursive(t *testing.T) {
	s := mustCompile(t, `{"$defs":{"n":{"type":"object","properties":{"kids":{"type":"array","items":{"$ref":"#/$defs/n"}}}}},"$ref":"#/$defs/n"}`)
	deep := `{"kids":[%s]}`
	in := `{}`
	for i := 0; i < 50; i++ {
		in = fmt.Sprintf(deep, in)
	}
	assert.Eq(t, len(validate(t, s, in)), 0)
	bad := fmt.Sprintf(deep, `1`)
	assert.Eq(t, len(validate(t, s, bad)), 1)
}

func TestRef_Root(t *testing.T) {
	s := mustCompile(t, `{"type":"object","properties":{"next":{"$ref":"#"}}}`)
	assert.Eq(t, len(validate(t, s, `{"next":{"next":{}}}`)), 0)
	assert.Eq(t, len(validate(t, s, `{"next":{"next":1}}`)), 1)
}

func TestRef_SiblingsApply(t *testing.T) {
	s := mustCompile(t, `{"$defs":{"s":{"type":"string"}},"$ref":"#/$defs/s","minLength":2}`)
	assert.Eq(t, len(validate(t, s, `"ab"`)), 0)
	assert.Eq(t, len(validate(t, s, `"a"`)), 1)
	assert.Eq(t, len(validate(t, s, `1`)), 1)
}

func TestRef_PointerEscapes(t *testing.T) {
	s := mustCompile(t, `{"$defs":{"a/b":{"type":"string"},"c~d":{"type":"integer"}},"properties":{"x":{"$ref":"#/$defs/a~1b"},"y":{"$ref":"#/$defs/c~0d"}}}`)
	assert.Eq(t, len(validate(t, s, `{"x":"s","y":1}`)), 0)
	assert.Eq(t, len(validate(t, s, `{"x":1,"y":"s"}`)), 2)
}

func TestCompile_RefErrors(t *testing.T) {
	tests := []struct {
		name, schema string
		want         []string
	}{
		{"cycle", `{"$defs":{"a":{"$ref":"#/$defs/b"},"b":{"$ref":"#/$defs/a"}},"$ref":"#/$defs/a"}`, []string{"cycle"}},
		{"self cycle with sibling", `{"type":"object","$ref":"#"}`, []string{"cycle"}},
		{"cycle through allOf", `{"allOf":[{"$ref":"#"}]}`, []string{"cycle"}},
		{"cycle through if", `{"$defs":{"a":{"if":{"$ref":"#/$defs/a"}}},"$ref":"#/$defs/a"}`, []string{"cycle"}},
		{"cycle through then", `{"$defs":{"a":{"if":true,"then":{"$ref":"#/$defs/a"}}},"$ref":"#/$defs/a"}`, []string{"cycle"}},
		{"cycle through else", `{"if":false,"else":{"$ref":"#"}}`, []string{"cycle"}},
		{"then without if", `{"then":{}}`, []string{`#: "then" requires "if"`}},
		{"else without if", `{"properties":{"a":{"else":{}}}}`, []string{`#/properties/a: "else" requires "if"`}},
		{"remote", `{"$ref":"https://x/y.json"}`, []string{"$ref", "https://x/y.json"}},
		{"missing", `{"$ref":"#/$defs/nope"}`, []string{"#/$defs/nope"}},
		{"not a schema", `{"enum":[1],"$ref":"#/enum/0"}`, []string{"#/enum/0"}},
		{"not a string", `{"$ref":1}`, []string{"$ref"}},
		{"unsupported inside defs", `{"$defs":{"x":{"contains":{}}}}`, []string{"#/$defs/x", "contains"}},
		{"defs not object", `{"$defs":[]}`, []string{"$defs"}},
		{"allOf empty", `{"allOf":[]}`, []string{"allOf"}},
		{"anyOf not array", `{"anyOf":{}}`, []string{"anyOf"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile([]byte(tt.schema))
			if err == nil {
				t.Fatal("expected compile error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q should mention %q", err, w)
				}
			}
		})
	}
}

func TestCompile_PropertyErrorsDeterministic(t *testing.T) {
	const schema = `{"properties":{"z":{"if":{}},"a":{"then":{}},"m":{"else":{}}}}`
	for i := 0; i < 20; i++ {
		_, err := Compile([]byte(schema))
		if err == nil || !strings.Contains(err.Error(), "#/properties/a") {
			t.Fatalf("want error at /properties/a first, got %v", err)
		}
	}
}

func TestRef_BooleanDefs(t *testing.T) {
	s := mustCompile(t, `{"$defs":{"any":true},"$ref":"#/$defs/any"}`)
	assert.Eq(t, len(validate(t, s, `{"a":1}`)), 0)
	s = mustCompile(t, `{"$defs":{"never":false},"properties":{"x":{"$ref":"#/$defs/never"}}}`)
	assert.Eq(t, len(validate(t, s, `{}`)), 0)
	errs := validate(t, s, `{"x":1}`)
	assert.Eq(t, len(errs), 1)
	assert.Eq(t, errs[0].Path, "/x")
}
