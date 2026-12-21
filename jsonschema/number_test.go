package jsonschema

import (
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// maxHugeNumberCost bounds a reply full of numbers with huge exponents: big.Rat
// alone takes ~18ms for each 1e999999, so an unbounded parse blows far past it.
const maxHugeNumberCost = 500 * time.Millisecond

func repeatJSON(item string, n int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

func TestValidate_HugeExponentsFailFast(t *testing.T) {
	start := time.Now()
	s := mustCompile(t, `{"type":"array","items":{"type":"number","minimum":0}}`)
	errs := validate(t, s, repeatJSON("1e999999", 200))
	assert.Eq(t, len(errs), 200)
	assert.Contains(t, errs[0].Message, "out of range")

	s = mustCompile(t, `{"uniqueItems":true,"items":{"enum":[1,2]}}`)
	if len(validate(t, s, repeatJSON("1e999999", 10))) == 0 {
		t.Fatal("huge numbers must not validate")
	}
	s = mustCompile(t, `{"const":1}`)
	assert.Eq(t, len(validate(t, s, `1e999999`)), 2) // not the const, and out of range
	if d := time.Since(start); d > maxHugeNumberCost {
		t.Fatalf("validation took %v, want under %v", d, maxHugeNumberCost)
	}
}

func TestValidate_ExponentBeyondRat(t *testing.T) {
	for _, schema := range []string{`{"type":"number"}`, `{"type":"integer"}`, `{"maximum":5}`} {
		s := mustCompile(t, schema)
		errs := validate(t, s, `1e999999999`)
		if len(errs) == 0 {
			t.Fatalf("%s: 1e999999999 must not validate", schema)
		}
	}
}

func TestValidate_HugeNumbersStillEqualThemselves(t *testing.T) {
	s := mustCompile(t, `{"uniqueItems":true}`)
	assert.Eq(t, len(validate(t, s, `[1e999999,1e999999]`)), 1)
}

func TestCompile_HugeExponentRejected(t *testing.T) {
	start := time.Now()
	for _, schema := range []string{`{"minimum":1e999999}`, `{"multipleOf":1e-999999}`, `{"maxItems":1e999999999}`} {
		if _, err := Compile([]byte(schema)); err == nil {
			t.Errorf("Compile(%s) should fail", schema)
		}
	}
	if d := time.Since(start); d > maxHugeNumberCost {
		t.Fatalf("compile took %v, want under %v", d, maxHugeNumberCost)
	}
}

func TestValidate_OrdinaryBigNumbersKept(t *testing.T) {
	s := mustCompile(t, `{"type":"number","minimum":-1e300,"maximum":1e300}`)
	assert.Eq(t, len(validate(t, s, `-2.5E-10`)), 0)
	assert.Eq(t, len(validate(t, s, `1e299`)), 0)
	assert.Eq(t, len(validate(t, s, `1e301`)), 1)
	s = mustCompile(t, `{"type":"integer"}`)
	assert.Eq(t, len(validate(t, s, strings.Repeat("7", 500))), 0)
}
