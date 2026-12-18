package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

type limitedBackend struct {
	*probeBackend
	limits []string
}

func (b limitedBackend) Limits() []string { return b.limits }

func TestCheck_StrictOKOnlyWithFullCoverage(t *testing.T) {
	spec := Spec{Root: t.TempDir(), CacheDir: "/cache/x"}
	noIPC := &probeBackend{name: "full", hides: CoverHomeProject, err: nil}
	for _, tc := range []struct {
		name     string
		bs       func() []Backend
		backend  string
		hides    []string
		strictOK bool
		missing  []Missing
	}{
		{"full", func() []Backend { return []Backend{full(nil), homeOnly(nil)} }, "full", []string{"home", "project", "ipc"}, true, nil},
		{"home only", func() []Backend { return []Backend{full(errors.New("full not installed")), homeOnly(nil)} }, "homeonly",
			[]string{"home", "ipc"}, false, []Missing{
				{Backend: "full", Reason: "full not installed"},
				{Backend: "homeonly", Reason: "homeonly: hides home only"},
			}},
		{"full without ipc", func() []Backend { return []Backend{noIPC} }, "full", []string{"home", "project"}, false,
			[]Missing{{Backend: "full", Reason: "full: cannot contain IPC"}}},
		{"nothing", func() []Backend { return nil }, "none", []string{}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Check(LevelAuto, spec, tc.bs(), "")
			assert.Eq(t, r.Level, "auto")
			assert.Eq(t, r.Backend, tc.backend)
			assert.Eq(t, strings.Join(r.Hides, ","), strings.Join(tc.hides, ","))
			assert.Eq(t, r.CacheDir, "/cache/x")
			assert.Eq(t, r.StrictOK, tc.strictOK)
			if tc.backend == "none" {
				assert.Eq(t, len(r.Missing), 1)
				assert.Contains(t, r.Missing[0].Reason, "no sandbox backend for ")
				return
			}
			assert.Eq(t, len(r.Missing), len(tc.missing))
			for i, m := range tc.missing {
				assert.Eq(t, r.Missing[i], m)
			}
		})
	}
}

// The report agrees with Resolve(strict): the strict rule lives in one place.
func TestCheck_StrictOKMatchesResolve(t *testing.T) {
	spec := Spec{Root: t.TempDir()}
	for _, bs := range [][]Backend{
		{full(nil)},
		{homeOnly(nil)},
		{&probeBackend{name: "x", hides: CoverHomeProject}},
		{full(errors.New("gone")), homeOnly(nil)},
		{homeOnly(nil), full(nil)},
	} {
		_, err := Resolve(LevelStrict, spec, bs)
		assert.Eq(t, Check(LevelOff, spec, bs, "").StrictOK, err == nil)
	}
}

func TestCheck_LimitsFromAvailableBackends(t *testing.T) {
	a := limitedBackend{full(nil), []string{"system bus reachable"}}
	b := limitedBackend{homeOnly(errors.New("kernel lacks Landlock")), []string{"never shown"}}
	r := Check(LevelStrict, Spec{Root: t.TempDir()}, []Backend{a, b}, "")
	assert.Eq(t, strings.Join(r.Limits, "|"), "full: system bus reachable")
}

func TestCheck_FixForUnavailableBackend(t *testing.T) {
	bw := &probeBackend{name: "bwrap", hides: CoverHomeProject, ipc: true, err: errors.New(`bwrap not installed: exec: "bwrap": executable file not found in $PATH`)}
	r := Check(LevelAuto, Spec{Root: t.TempDir()}, []Backend{bw, homeOnly(nil)}, "fedora")
	assert.Eq(t, r.Missing[0].Backend, "bwrap")
	assert.Eq(t, r.Missing[0].Fix, "sudo dnf install bubblewrap")
	assert.Eq(t, r.Missing[1].Fix, "") // a strict gap has no install fix
}

func TestCheck_PartialWhenBwrapWalkHitsCap(t *testing.T) {
	root := t.TempDir()
	bw := &probeBackend{name: "bwrap", hides: CoverHomeProject, ipc: true}
	spec := Spec{Root: root, Patterns: []string{"**/.env"}}
	assert.Eq(t, Check(LevelAuto, spec, []Backend{bw}, "").Partial, false)

	pad := filepath.Join(root, "pad")
	assert.NoErr(t, os.MkdirAll(pad, 0o755))
	for i := range walkMaxEntries + 1 {
		f, err := os.Create(filepath.Join(pad, strconv.Itoa(i)))
		assert.NoErr(t, err)
		f.Close()
	}
	assert.Eq(t, Check(LevelAuto, spec, []Backend{bw}, "").Partial, true)
}

func TestFixFor_Distros(t *testing.T) {
	const notInstalled = `bwrap not installed: exec: "bwrap": executable file not found in $PATH`
	const probeFailed = "bwrap probe failed: exit status 1: bwrap: setting up uid map: Permission denied"
	const noLandlock = "landlock: kernel lacks Landlock: function not implemented"
	for _, tc := range []struct{ backend, reason, distro, want string }{
		{"bwrap", notInstalled, "ubuntu", "sudo apt install bubblewrap"},
		{"bwrap", notInstalled, "debian", "sudo apt install bubblewrap"},
		{"bwrap", notInstalled, "fedora", "sudo dnf install bubblewrap"},
		{"bwrap", notInstalled, "arch", "sudo pacman -S bubblewrap"},
		{"bwrap", notInstalled, "gentoo", "install bubblewrap from your package manager"},
		{"bwrap", notInstalled, "", "install bubblewrap from your package manager"},
		{"bwrap", probeFailed, "ubuntu", "Ubuntu restricts unprivileged user namespaces; see https://ubuntu.com/blog/ubuntu-23-10-restricted-unprivileged-user-namespaces"},
		{"bwrap", probeFailed, "fedora", ""},
		{"landlock", noLandlock, "ubuntu", "kernel lacks Landlock (needs Linux 5.13+ with landlock in the LSM list)"},
		{"landlock", "landlock probe failed: exit status 1: x", "ubuntu", ""},
		{"none", "no sandbox backend for windows", "", "no native sandbox on Windows; run jas inside WSL2"},
		{"none", "no sandbox backend for freebsd", "", ""},
	} {
		assert.Eq(t, fixFor(tc.backend, tc.reason, tc.distro), tc.want)
	}
}

func TestDistroFromOSRelease(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\n", "ubuntu"},
		{"ID=\"fedora\"\n", "fedora"},
		{"ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", "ubuntu"},
		{"ID=gentoo\n", "gentoo"},
		{"", ""},
	} {
		assert.Eq(t, distroFromOSRelease(tc.body), tc.want)
	}
}
