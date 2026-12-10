package scenario

import (
	"reflect"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestMakeTargets(t *testing.T) {
	cases := []struct {
		name, src string
		want      map[string]int
	}{
		{"plain", "test:\n\tgo test ./...\n", map[string]int{"test": 1}},
		{"phony only", ".PHONY: test\n", map[string]int{}},
		{"conditional", "ifeq ($(X),1)\ntest:\n\techo\nendif\n", map[string]int{}},
		{"nested conditional", "ifdef A\nifndef B\nx:\nendif\ny:\nendif\nz:\n", map[string]int{"z": 7}},
		{"pattern", "%.o: %.c\n\tcc\n", map[string]int{}},
		{"assignments", "X := 1\nY ::= 2\nZ:=3\n", map[string]int{}},
		{"double colon", "test:: a\n", map[string]int{}},
		{"several names crlf", "lint test: deps\r\n", map[string]int{"lint": 1, "test": 1}},
		{"recipe line", "all:\n\tfoo:\n", map[string]int{"all": 1}},
		{"indented by spaces", "  test:\n", map[string]int{}},
		{"variable target", "$(BIN): main.go\n", map[string]int{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := makeTargets([]byte(c.src))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("makeTargets(%q) = %v, want %v", c.src, got, c.want)
			}
		})
	}
}

func TestScan_MakeFacts(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"Makefile": "\ncheck:\n\tgo vet\n"})
	assert.Eq(t, f.Source("make:check"), "Makefile:2")
}

func TestMakeTargets_DefineAndAssignments(t *testing.T) {
	cases := map[string]string{
		"define block":          "define T\ncheck: x\nendef\n",
		"assignment colon":      "test = foo:bar\n",
		"image tag":             "IMAGE = repo/name:tag\n",
		"append colon":          "X += a:b\n",
		"conditional assign":    "Y ?= c:d\n",
		"nested define in ifeq": "ifeq (1,1)\ndefine T\nendef\nendif\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := makeTargets([]byte(src)); len(got) != 0 {
				t.Errorf("makeTargets(%q) = %v, want none", src, got)
			}
		})
	}
	got := makeTargets([]byte("define T\nx:\nendef\ntest:\n"))
	assert.Eq(t, got["test"], 4)
	assert.Eq(t, len(got), 1)
}
