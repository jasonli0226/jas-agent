package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/sandbox"
)

// checkInProcess runs jas sandbox with args in this process, so
// backendsFor applies, and returns stdout, stderr and the exit code.
func checkInProcess(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out bytes.Buffer
	stderr = captureStderr(t, func() { code = sandboxCmd(context.Background(), args, &out) })
	return out.String(), stderr, code
}

func TestSandboxCmd_JSONShape(t *testing.T) {
	_, tmpParent := inProcessRun(t, "JAS_SANDBOX=auto")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	out, _, code := checkInProcess(t, "check", "--json")
	assert.Eq(t, code, core.ExitOK)
	assert.Eq(t, strings.Count(out, "\n"), 1) // one JSON object
	var got map[string]any
	assert.NoErr(t, json.Unmarshal([]byte(out), &got))
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	assert.Eq(t, strings.Join(keys, ","), "backend,cache_dir,hides,level,limits,missing,partial,strict_ok")
	assert.Eq(t, got["level"], "auto")
	assert.Eq(t, got["backend"], "fake")
	assert.Eq(t, got["strict_ok"], true)
	assert.Eq(t, got["partial"], false)
	assert.Eq(t, got["missing"] != nil, true) // [] rather than null
	assert.Contains(t, got["cache_dir"].(string), filepath.Join("jas", "sandbox"))
	assertNoTempDirs(t, tmpParent)
}

func TestSandboxCmd_ExitCodes(t *testing.T) {
	_, tmpParent := inProcessRun(t)
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	out, _, code := checkInProcess(t, "check")
	assert.Eq(t, code, core.ExitOK)
	assert.Contains(t, out, "level: off")
	assert.Contains(t, out, "backend: fake") // what auto would pick, even when off
	assert.Contains(t, out, "strict: ok")

	useBackends(t, &fakeSandbox{hides: sandbox.CoverHome})
	out, stderr, code := checkInProcess(t, "check")
	assert.Eq(t, code, core.ExitFailure)
	assert.Contains(t, out, "fake: hides home only")
	assert.Eq(t, stderr, "")
	assertNoTempDirs(t, tmpParent)

	for _, args := range [][]string{nil, {"bogus"}, {"check", "--bogus"}, {"check", "extra"}} {
		_, stderr, code := checkInProcess(t, args...)
		assert.Eq(t, code, core.ExitUsage)
		assert.Contains(t, stderr, "jas sandbox check")
	}
}

func TestSandboxCmd_InvalidWritableIsUsage(t *testing.T) {
	_, tmpParent := inProcessRun(t, "JAS_SANDBOX_WRITABLE=relative/path")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	out, stderr, code := checkInProcess(t, "check")
	assert.Eq(t, code, core.ExitUsage)
	assert.Eq(t, out, "")
	assert.Contains(t, stderr, "sandbox_writable: relative/path")
	assertNoTempDirs(t, tmpParent)
}

func TestSandboxCmd_WritableOverlappingDenyIsUsage(t *testing.T) {
	_, tmpParent := inProcessRun(t, "JAS_SANDBOX=strict", "JAS_SANDBOX_WRITABLE=~/.ssh")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	_, stderr, code := checkInProcess(t, "check")
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, stderr, "overlaps deny folder")
	assertNoTempDirs(t, tmpParent)
}

// The real binary: no model, no key and an unreadable auth file, which any
// session would trip over, and check still reports.
func TestSandboxCmd_NoAuthNeeded(t *testing.T) {
	home := testutil.TempHome(t)
	assert.NoErr(t, os.WriteFile(filepath.Join(home, authFile), []byte("{not json"), 0o600))
	out, stderr, code := runJasIn(t, t.TempDir(), []string{"JAS_HOME=" + home}, "sandbox", "check", "--json")
	if code != core.ExitOK && code != core.ExitFailure {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var got map[string]any
	assert.NoErr(t, json.Unmarshal([]byte(out), &got))
	assert.Eq(t, got["level"], "off")
	assert.Eq(t, got["strict_ok"], code == core.ExitOK)
}

// With no backend, check reports the missing backend rather than a spec
// error: sessions skip the spec there too.
func TestSandboxCmd_NoBackendSkipsSpec(t *testing.T) {
	_, tmpParent := inProcessRun(t, "JAS_SANDBOX=auto", "JAS_SANDBOX_WRITABLE=~/.ssh")
	useBackends(t)
	out, stderr, code := checkInProcess(t, "check")
	assert.Eq(t, code, core.ExitFailure)
	assert.Eq(t, stderr, "")
	assert.Contains(t, out, "backend: none")
	assert.Contains(t, out, "no sandbox backend for ")
	if _, err := os.Stat(tmpParent); !os.IsNotExist(err) {
		t.Fatalf("check without a backend made the temp parent (stat err %v)", err)
	}
}
