package sandbox

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// probeBackend is a backend whose availability the test picks and whose
// probes it counts.
type probeBackend struct {
	name   string
	hides  Coverage
	ipc    bool
	err    error
	probes int
}

func (b *probeBackend) Name() string             { return b.name }
func (b *probeBackend) Hides() Coverage          { return b.hides }
func (*probeBackend) Surfaces() []string         { return nil }
func (b *probeBackend) Available() error         { b.probes++; return b.err }
func (*probeBackend) Wrap(*exec.Cmd, Spec) error { return nil }
func (b *probeBackend) ContainsIPC() bool        { return b.ipc }
func (*probeBackend) Limits() []string           { return nil }

func full(err error) *probeBackend {
	return &probeBackend{name: "full", hides: CoverHomeProject, ipc: true, err: err}
}

func homeOnly(err error) *probeBackend {
	return &probeBackend{name: "homeonly", hides: CoverHome, ipc: true, err: err}
}

func TestResolve_Table(t *testing.T) {
	missing := errors.New("full not installed")
	noLL := errors.New("kernel lacks it")
	spec := Spec{Root: "/proj", Writable: []string{"/proj"}}
	for _, tc := range []struct {
		name     string
		level    Level
		bs       func() []Backend
		backend  string // "" when an error is wanted
		notice   string // substring of the notice; "" for none
		errWant  string
		noteWant string
	}{
		{"auto first", LevelAuto, func() []Backend { return []Backend{full(nil), homeOnly(nil)} }, "full", "", "", ""},
		{"auto weaker", LevelAuto, func() []Backend { return []Backend{full(missing), homeOnly(nil)} }, "homeonly", "", "", "full not installed"},
		{"auto none", LevelAuto, func() []Backend { return []Backend{full(missing), homeOnly(noLL)} }, "none",
			"sandbox: no backend available (full not installed; homeonly: kernel lacks it); commands run unsandboxed", "", "full not installed"},
		{"auto no backends", LevelAuto, func() []Backend { return nil }, "none", "no backend available", "", ""},
		{"required weaker", LevelRequired, func() []Backend { return []Backend{full(missing), homeOnly(nil)} }, "homeonly", "", "", ""},
		{"required none", LevelRequired, func() []Backend { return []Backend{full(missing), homeOnly(noLL)} }, "", "",
			"sandbox required unavailable: full not installed; homeonly: kernel lacks it", ""},
		{"strict full", LevelStrict, func() []Backend { return []Backend{full(nil), homeOnly(nil)} }, "full", "", "", ""},
		{"strict home only", LevelStrict, func() []Backend { return []Backend{full(missing), homeOnly(nil)} }, "", "",
			"sandbox strict unavailable: full not installed; homeonly: hides home only", ""},
		{"strict no ipc", LevelStrict, func() []Backend {
			b := full(nil)
			b.ipc = false
			return []Backend{b}
		}, "", "", "sandbox strict unavailable: full: cannot contain IPC", ""},
		{"strict none", LevelStrict, func() []Backend { return nil }, "", "", "sandbox strict unavailable: no sandbox backend for ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs := tc.bs()
			res, err := Resolve(tc.level, spec, bs)
			if tc.errWant != "" {
				if err == nil {
					t.Fatalf("want error %q, got session %v", tc.errWant, res.Session.Record())
				}
				assert.Contains(t, err.Error(), tc.errWant)
				assert.Eq(t, len(res.Tried), len(bs))
				return
			}
			assert.NoErr(t, err)
			rec := res.Session.Record()
			assert.Eq(t, rec["level"], any(string(tc.level)))
			assert.Eq(t, rec["backend"], any(tc.backend))
			if tc.notice == "" {
				assert.Eq(t, res.Notice, "")
			} else {
				assert.Contains(t, res.Notice, tc.notice)
			}
			if tc.noteWant != "" {
				assert.Contains(t, rec["note"].(string), tc.noteWant)
			}
			if tc.backend == "none" {
				eqList(t, rec["writable"].([]string))
			}
		})
	}
}

// Resolve stops at the first backend that fits, so a weaker one is never
// probed when a stronger one works.
func TestResolve_StopsAtFirstFit(t *testing.T) {
	f, h := full(nil), homeOnly(nil)
	res, err := Resolve(LevelAuto, Spec{}, []Backend{f, h})
	assert.NoErr(t, err)
	assert.Eq(t, h.probes, 0)
	assert.Eq(t, len(res.Tried), 1)
	assert.Eq(t, res.Tried[0].Name, "full")
	if res.Tried[0].Err != nil {
		t.Fatalf("chosen backend carries error %v", res.Tried[0].Err)
	}
}

func TestResolve_OffProbesNothing(t *testing.T) {
	f := full(nil)
	res, err := Resolve(LevelOff, Spec{Root: "/proj", Writable: []string{"/proj"}}, []Backend{f})
	assert.NoErr(t, err)
	assert.Eq(t, f.probes, 0)
	assert.Eq(t, res.Notice, "")
	rec := res.Session.Record()
	assert.Eq(t, rec["level"], any("off"))
	assert.Eq(t, rec["backend"], any("none"))
	eqList(t, rec["writable"].([]string))
}

func TestResolve_UnknownLevel(t *testing.T) {
	f := full(nil)
	_, err := Resolve(Level("bogus"), Spec{}, []Backend{f})
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("want an unknown-level error, got %v", err)
	}
	assert.Eq(t, f.probes, 0)
}

func TestSession_Summary(t *testing.T) {
	assert.Eq(t, NewSession(LevelAuto, Spec{}, full(nil), "").Summary(), "sandbox: full (home + project secrets hidden)")
	assert.Eq(t, NewSession(LevelAuto, Spec{}, homeOnly(nil), "").Summary(), "sandbox: homeonly (home secrets hidden)")
	assert.Eq(t, NewSession(LevelAuto, Spec{}, nil, "").Summary(), "")
}

// With no backend nothing is writable by the sandbox's grant: the record
// must not list the spec's paths as if they were confined to.
func TestSessionRecord_NoBackendListsNothingWritable(t *testing.T) {
	rec := NewSession(LevelAuto, Spec{Writable: []string{"/proj", "/tmp/x"}}, nil, "why").Record()
	eqList(t, rec["writable"].([]string))
}
