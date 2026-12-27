package jsonschema

import (
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func mustCompile(t *testing.T, schema string) *Schema {
	t.Helper()
	s, err := Compile([]byte(schema))
	assert.NoErr(t, err)
	return s
}

func validate(t *testing.T, s *Schema, instance string) []Error {
	t.Helper()
	v, err := Decode([]byte(instance))
	assert.NoErr(t, err)
	return s.Validate(v)
}

func TestValidate_Keywords(t *testing.T) {
	tests := []struct {
		name    string
		schema  string
		valid   []string
		invalid []string
	}{
		{"type string", `{"type":"string"}`, []string{`"a"`}, []string{`1`, `null`}},
		{"type array form", `{"type":["string","null"]}`, []string{`"a"`, `null`}, []string{`1`, `true`}},
		{"type integer", `{"type":"integer"}`, []string{`1`, `1.0`, `-3`}, []string{`1.5`, `"1"`}},
		{"type number", `{"type":"number"}`, []string{`1`, `1.5`}, []string{`"1"`}},
		{"type boolean object array", `{"type":"object"}`, []string{`{}`}, []string{`[]`, `true`}},
		{"type array", `{"type":"array"}`, []string{`[]`}, []string{`{}`}},
		{"enum", `{"enum":["a",1,null,{"x":[1]}]}`, []string{`"a"`, `1.0`, `null`, `{"x":[1]}`}, []string{`"b"`, `2`, `{"x":[2]}`}},
		{"const", `{"const":{"a":1}}`, []string{`{"a":1}`, `{"a":1.0}`}, []string{`{"a":2}`, `{}`}},
		{"properties", `{"properties":{"a":{"type":"string"}}}`, []string{`{}`, `{"a":"x"}`, `{"b":1}`, `5`}, []string{`{"a":1}`}},
		{"required", `{"required":["a","b"]}`, []string{`{"a":1,"b":2}`, `5`}, []string{`{"a":1}`, `{}`}},
		{"additionalProperties false", `{"properties":{"a":{}},"additionalProperties":false}`, []string{`{"a":1}`, `{}`}, []string{`{"a":1,"b":2}`}},
		{"additionalProperties schema", `{"properties":{"a":{}},"additionalProperties":{"type":"integer"}}`, []string{`{"a":"x","b":2}`}, []string{`{"b":"x"}`}},
		{"minProperties", `{"minProperties":1}`, []string{`{"a":1}`}, []string{`{}`}},
		{"maxProperties", `{"maxProperties":1}`, []string{`{"a":1}`}, []string{`{"a":1,"b":2}`}},
		{"items", `{"items":{"type":"integer"}}`, []string{`[]`, `[1,2]`}, []string{`[1,"a"]`}},
		{"minItems", `{"minItems":2}`, []string{`[1,2]`}, []string{`[1]`}},
		{"maxItems", `{"maxItems":1}`, []string{`[1]`}, []string{`[1,2]`}},
		{"uniqueItems", `{"uniqueItems":true}`, []string{`[1,2]`, `[{"a":1},{"a":2}]`}, []string{`[1,1.0]`, `[{"a":1},{"a":1}]`, `["a","a"]`}},
		{"uniqueItems false", `{"uniqueItems":false}`, []string{`[1,1]`}, nil},
		{"minLength", `{"minLength":2}`, []string{`"ab"`, `1`}, []string{`"a"`, `"é"`}},
		{"maxLength", `{"maxLength":1}`, []string{`"é"`, `"😀"`}, []string{`"ab"`}},
		{"pattern", `{"pattern":"^a+$"}`, []string{`"aaa"`, `1`}, []string{`"b"`, `"aab"`}},
		{"minimum", `{"minimum":2}`, []string{`2`, `3`, `"x"`}, []string{`1`, `1.9`}},
		{"maximum", `{"maximum":2}`, []string{`2`, `1`}, []string{`3`}},
		{"exclusiveMinimum", `{"exclusiveMinimum":2}`, []string{`3`}, []string{`2`, `1`}},
		{"exclusiveMaximum", `{"exclusiveMaximum":2}`, []string{`1`}, []string{`2`, `3`}},
		{"multipleOf", `{"multipleOf":0.1}`, []string{`0.3`, `0.7`, `1`}, []string{`0.35`}},
		{"multipleOf int", `{"multipleOf":3}`, []string{`9`, `0`}, []string{`10`}},
		{"true schema", `true`, []string{`1`, `null`}, nil},
		{"false schema", `false`, nil, []string{`1`, `null`}},
		{"nested true false", `{"properties":{"a":true,"b":false}}`, []string{`{"a":1}`}, []string{`{"b":1}`}},
		{"empty schema", `{}`, []string{`1`, `[]`}, nil},
		{"prefixItems", `{"prefixItems":[{"type":"string"},{"type":"integer"}]}`, []string{`[]`, `["a"]`, `["a",1]`, `["a",1,null]`}, []string{`[1]`, `["a","b"]`}},
		{"prefixItems with items", `{"prefixItems":[{"type":"string"}],"items":{"type":"integer"}}`, []string{`["a",1,2]`, `["a"]`}, []string{`["a","b"]`, `[1]`}},
		{"patternProperties", `{"patternProperties":{"^x_":{"type":"integer"}}}`, []string{`{"x_a":1,"y":"s"}`}, []string{`{"x_a":"s"}`}},
		{"patternProperties union", `{"properties":{"x_a":{"minimum":5}},"patternProperties":{"^x_":{"type":"integer"},"a$":{"maximum":9}}}`, []string{`{"x_a":7}`}, []string{`{"x_a":3}`, `{"x_a":10}`, `{"x_a":"s"}`}},
		{"patternProperties exempts additionalProperties", `{"patternProperties":{"^x_":{}},"additionalProperties":false}`, []string{`{"x_a":1}`}, []string{`{"y":1}`}},
		{"propertyNames", `{"propertyNames":{"maxLength":2}}`, []string{`{"ab":1}`, `{}`}, []string{`{"abc":1}`}},
		{"dependentRequired", `{"dependentRequired":{"a":["b"]}}`, []string{`{}`, `{"b":1}`, `{"a":1,"b":2}`}, []string{`{"a":1}`}},
		{"if then else", `{"if":{"properties":{"k":{"const":"a"}}},"then":{"required":["x"]},"else":{"required":["y"]}}`, []string{`{"k":"a","x":1}`, `{"k":"b","y":1}`}, []string{`{"k":"a","y":1}`, `{"k":"b","x":1}`}},
		{"if alone", `{"if":{"type":"string"}}`, []string{`1`, `"a"`}, nil},
		{"if then", `{"if":{"type":"string"},"then":{"minLength":2}}`, []string{`1`, `"ab"`}, []string{`"a"`}},
		{"format", `{"format":"email"}`, []string{`"a@b.co"`, `5`, `null`}, []string{`"nope"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := mustCompile(t, tc.schema)
			for _, in := range tc.valid {
				if errs := validate(t, s, in); len(errs) != 0 {
					t.Errorf("%s should be valid, got %v", in, errs)
				}
			}
			for _, in := range tc.invalid {
				if errs := validate(t, s, in); len(errs) == 0 {
					t.Errorf("%s should be invalid", in)
				}
			}
		})
	}
}

func TestValidate_ErrorPath(t *testing.T) {
	s := mustCompile(t, `{"properties":{"a":{"items":{"properties":{"b":{"type":"string"}}}}}}`)
	errs := validate(t, s, `{"a":[{"b":1}]}`)
	assert.Eq(t, len(errs), 1)
	assert.Eq(t, errs[0].Path, "/a/0/b")
	assert.Eq(t, errs[0].String(), "/a/0/b: "+errs[0].Message)

	root := validate(t, mustCompile(t, `{"type":"string"}`), `1`)
	assert.Eq(t, root[0].Path, "")
	assert.Contains(t, root[0].String(), "(root): ")
}

func TestValidate_ErrorPathEscapes(t *testing.T) {
	s := mustCompile(t, `{"properties":{"a/b":{"type":"string"},"c~d":{"type":"string"}}}`)
	errs := validate(t, s, `{"a/b":1,"c~d":1}`)
	assert.Eq(t, len(errs), 2)
	assert.Eq(t, errs[0].Path, "/a~1b")
	assert.Eq(t, errs[1].Path, "/c~0d")
}

func TestValidate_PropertyNamesError(t *testing.T) {
	s := mustCompile(t, `{"type":"object","properties":{"o":{"propertyNames":{"pattern":"^a"}}}}`)
	errs := validate(t, s, `{"o":{"bad":1}}`)
	assert.Eq(t, len(errs), 1)
	assert.Eq(t, errs[0].Path, "/o")
	assert.Contains(t, errs[0].Message, `"bad"`)
}

func TestValidate_PrefixItemsPath(t *testing.T) {
	s := mustCompile(t, `{"prefixItems":[{"type":"string"}],"items":{"type":"integer"}}`)
	errs := validate(t, s, `[1,"b"]`)
	assert.Eq(t, len(errs), 2)
	assert.Eq(t, errs[0].Path, "/0")
	assert.Eq(t, errs[1].Path, "/1")
}

func TestCompile_RefIntoPrefixItems(t *testing.T) {
	s := mustCompile(t, `{"prefixItems":[{"type":"string"}],"properties":{"a":{"$ref":"#/prefixItems/0"}}}`)
	assert.Eq(t, len(validate(t, s, `{"a":"x"}`)), 0)
	assert.Eq(t, len(validate(t, s, `{"a":1}`)), 1)
}

func TestValidate_RequiredPath(t *testing.T) {
	s := mustCompile(t, `{"properties":{"o":{"required":["x"]}}}`)
	errs := validate(t, s, `{"o":{}}`)
	assert.Eq(t, len(errs), 1)
	assert.Eq(t, errs[0].Path, "/o")
	assert.Contains(t, errs[0].Message, `"x"`)
}

func TestCompile_Unsupported(t *testing.T) {
	tests := []struct{ name, schema, pointer, keyword string }{
		{"nested in then", `{"if":true,"then":{"contains":{}}}`, "#/then", "contains"},
		{"nested in prefixItems", `{"prefixItems":[{"contains":{}}]}`, "#/prefixItems/0", "contains"},
		{"nested in patternProperties", `{"patternProperties":{"^a/b":{"additionalItems":{}}}}`, "#/patternProperties/^a~1b", "additionalItems"},
		{"unevaluatedProperties", `{"unevaluatedProperties":false}`, "#", "unevaluatedProperties"},
		{"nested additionalProperties", `{"additionalProperties":{"unevaluatedProperties":false}}`, "#/additionalProperties", "unevaluatedProperties"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile([]byte(tc.schema))
			if err == nil {
				t.Fatal("expected error")
			}
			assert.Contains(t, err.Error(), tc.pointer+": unsupported keyword")
			assert.Contains(t, err.Error(), `"`+tc.keyword+`"`)
		})
	}
}

func TestCompile_AnnotationsAccepted(t *testing.T) {
	mustCompile(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"x","title":"t",
		"description":"d","default":1,"examples":[1],"$comment":"c","deprecated":true,
		"readOnly":true,"writeOnly":false,"type":"integer"}`)
}

func TestCompile_IDOnlyOnRoot(t *testing.T) {
	_, err := Compile([]byte(`{"properties":{"a":{"$id":"x"}}}`))
	if err == nil {
		t.Fatal("expected error")
	}
	assert.Contains(t, err.Error(), `"$id"`)
}

func TestCompile_BadPattern(t *testing.T) {
	_, err := Compile([]byte(`{"pattern":"(?=x)"}`))
	if err == nil {
		t.Fatal("expected error")
	}
	assert.Contains(t, err.Error(), "RE2")
	assert.Contains(t, err.Error(), "#: invalid pattern")
}

func TestCompile_BadPatternPropertiesPatternPointsAtItsKey(t *testing.T) {
	_, err := Compile([]byte(`{"properties":{"a":{"patternProperties":{"x/(":{}}}}}`))
	if err == nil {
		t.Fatal("expected error")
	}
	assert.Contains(t, err.Error(), "#/properties/a/patternProperties/x~1(: invalid patternProperties pattern")
}

func TestCompile_InvalidKeywordValues(t *testing.T) {
	for _, schema := range []string{
		`[]`, `1`, `{"type":"strng"}`, `{"type":5}`, `{"type":[]}`, `{"required":"a"}`,
		`{"properties":[]}`, `{"minItems":-1}`, `{"minItems":1.5}`, `{"multipleOf":0}`,
		`{"minimum":"1"}`, `{"enum":{}}`, `{"uniqueItems":1}`, `{"additionalProperties":1}`,
		`{"items":[{}]}`, `{"pattern":1}`, `{`, `{"format":1}`,
		`{"prefixItems":{}}`, `{"patternProperties":{"(":{}}}`, `{"patternProperties":[]}`, `{"propertyNames":1}`,
		`{"dependentRequired":{"a":"b"}}`, `{"dependentRequired":{"a":[1]}}`, `{"dependentRequired":[]}`,
	} {
		if _, err := Compile([]byte(schema)); err == nil {
			t.Errorf("Compile(%s) should fail", schema)
		}
	}
}

func TestValidate_BigInteger(t *testing.T) {
	s := mustCompile(t, `{"type":"integer","multipleOf":10}`)
	assert.Eq(t, len(validate(t, s, `12345678901234567890`)), 0)
	assert.Eq(t, len(validate(t, s, `12345678901234567891`)), 1)
}

func TestDecode_TrailingData(t *testing.T) {
	_, err := Decode([]byte(`{"a":1} {"b":2}`))
	if err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("want trailing data error, got %v", err)
	}
	_, err = Decode([]byte(`{"a":1}  `))
	assert.NoErr(t, err)
}
