package settings

import (
	"os"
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
	v := "/a" + sep + "~/b" + sep
	r, err := Resolve(nil, sandboxEnv(map[string]string{"JAS_SANDBOX_WRITABLE": v}), Layers{}).Build()
	assert.NoErr(t, err)
	if want := []string{"/a", "~/b"}; !reflect.DeepEqual(r.SandboxWritable, want) {
		t.Fatalf("got %v want %v", r.SandboxWritable, want)
	}
}

func TestSandboxWritable_RejectsRelative(t *testing.T) {
	_, err := Resolve(nil, sandboxEnv(map[string]string{"JAS_SANDBOX_WRITABLE": "build/out"}), Layers{}).Build()
	if err == nil || !strings.Contains(err.Error(), "sandbox_writable: build/out: must be absolute or start with ~/") {
		t.Fatalf("err = %v", err)
	}
}
