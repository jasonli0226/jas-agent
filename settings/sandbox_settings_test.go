package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func sandboxEnv(extra map[string]string) func(string) string {
	m := map[string]string{"JAS_MODEL": "m", "JAS_BASE_URL": "http://x/v1"}
	for k, v := range extra {
		m[k] = v
	}
	return envOf(m)
}

func TestSandboxKey_DefaultsOff(t *testing.T) {
	r, err := Resolve(nil, sandboxEnv(nil), Layers{}).Build()
	assert.NoErr(t, err)
	assert.Eq(t, r.Sandbox, "off")
}

func TestSandboxKey_RejectsUnknown(t *testing.T) {
	_, err := Resolve(nil, sandboxEnv(map[string]string{"JAS_SANDBOX": "on"}), Layers{}).Build()
	if err == nil || !strings.Contains(err.Error(), "off|auto|required|strict") {
		t.Fatalf("err = %v", err)
	}
}

func TestSandboxKey_IsFlag(t *testing.T) {
	k, ok := LookupKey("sandbox")
	if !ok || !k.Flag {
		t.Fatalf("sandbox key = %+v, ok=%v", k, ok)
	}
}

func TestSandboxWritable_SplitsPathList(t *testing.T) {
	sep := string(os.PathListSeparator)
	a := filepath.Join(t.TempDir(), "a")
	v := a + sep + "~/b" + sep
	r, err := Resolve(nil, sandboxEnv(map[string]string{"JAS_SANDBOX_WRITABLE": v}), Layers{}).Build()
	assert.NoErr(t, err)
	if want := []string{a, "~/b"}; !reflect.DeepEqual(r.SandboxWritable, want) {
		t.Fatalf("got %v want %v", r.SandboxWritable, want)
	}
}

func TestSandboxWritable_RejectsRelative(t *testing.T) {
	_, err := Resolve(nil, sandboxEnv(map[string]string{"JAS_SANDBOX_WRITABLE": "build/out"}), Layers{}).Build()
	if err == nil || !strings.Contains(err.Error(), "sandbox_writable: build/out: must be absolute or start with ~/") {
		t.Fatalf("err = %v", err)
	}
}

// SandboxRun needs no model: jas sandbox check runs before any is set.
func TestSandboxRun_NoModelNeeded(t *testing.T) {
	a := filepath.Join(t.TempDir(), "a")
	r, err := Resolve(nil, envOf(map[string]string{"JAS_SANDBOX": "strict", "JAS_SANDBOX_WRITABLE": a}), Layers{}).SandboxRun()
	assert.NoErr(t, err)
	assert.Eq(t, r.Sandbox, "strict")
	assert.Eq(t, strings.Join(r.SandboxWritable, ","), a)

	r, err = Resolve(nil, envOf(nil), Layers{}).SandboxRun()
	assert.NoErr(t, err)
	assert.Eq(t, r.Sandbox, "off")

	for _, bad := range []map[string]string{{"JAS_SANDBOX": "on"}, {"JAS_SANDBOX_WRITABLE": "build/out"}} {
		if _, err := Resolve(nil, envOf(bad), Layers{}).SandboxRun(); err == nil {
			t.Fatalf("%v: no error", bad)
		}
	}
}
