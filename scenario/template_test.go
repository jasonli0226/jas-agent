package scenario

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// templatePart is the commented template Render appends, "" without one.
func templatePart(t *testing.T, d Draft) string {
	t.Helper()
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	_, tmpl, _ := strings.Cut(string(b), templateHeader)
	return tmpl
}

func TestTemplate_CoversEveryKey(t *testing.T) {
	tmpl := templatePart(t, Draft{Types: []Pick{{Name: "other"}}})
	typ := reflect.TypeFor[fileScenario]()
	for i := range typ.NumField() {
		key := typ.Field(i).Tag.Get("yaml")
		if key == "types" {
			continue // always drafted
		}
		if !strings.Contains("\n"+tmpl, "\n# "+key+":") {
			t.Errorf("template has no commented %s example:\n%s", key, tmpl)
		}
	}
}

func TestTemplate_UncommentsToValidScenario(t *testing.T) {
	b, err := Render(Draft{Types: []Pick{{Name: "other"}}}, goldenDate)
	assert.NoErr(t, err)
	body, tmpl, ok := strings.Cut(string(b), templateHeader)
	if !ok {
		t.Fatalf("no template:\n%s", b)
	}
	var live strings.Builder
	live.WriteString(body)
	for line := range strings.Lines(tmpl) {
		live.WriteString(strings.TrimPrefix(line, "# "))
	}
	s, err := Parse([]byte(live.String()))
	assert.NoErr(t, err)
	if s.Check == "" || len(s.EditCheck) == 0 || len(s.Protect) == 0 || len(s.Generated) == 0 || len(s.Tools) == 0 || len(s.Stacks) == 0 {
		t.Errorf("uncommented template left a key empty: %+v\n%s", s, live.String())
	}
}

func TestTemplate_SkipsDraftedKeys(t *testing.T) {
	tmpl := templatePart(t, modelDraft())
	for _, key := range []string{"stacks", "check", "tools"} {
		if strings.Contains(tmpl, "# "+key+":") {
			t.Errorf("template repeats drafted key %s:\n%s", key, tmpl)
		}
	}
	for _, key := range []string{"edit_check", "protect", "generated"} {
		if !strings.Contains(tmpl, "# "+key+":") {
			t.Errorf("template misses undrafted key %s:\n%s", key, tmpl)
		}
	}
}

func TestTemplate_NoneWhenEveryKeyDrafted(t *testing.T) {
	d := modelDraft()
	d.EditCheck = []sourced[EditCheck]{{Value: EditCheck{Glob: "**/*.go", Run: "go vet ./..."}}}
	d.Protect = []sourced[string]{{Value: "vendor/**"}}
	d.Generated = []sourced[Generated]{{Value: Generated{Path: "go.sum", Regenerate: "go mod tidy"}}}
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	if strings.Contains(string(b), templateHeader) {
		t.Errorf("template header with nothing to show:\n%s", b)
	}
}
