package sandbox

import (
	"os"
	"slices"
	"strings"
)

// CheckReport is what jas sandbox check prints: the configured level, the
// backend auto would pick on this machine, and what stands between this
// machine and strict.
type CheckReport struct {
	Level    string    `json:"level"`
	Backend  string    `json:"backend"`
	Hides    []string  `json:"hides"`
	CacheDir string    `json:"cache_dir"`
	Missing  []Missing `json:"missing"`
	StrictOK bool      `json:"strict_ok"`
	// Limits is every available backend's Limits, each prefixed with the
	// backend's name.
	Limits []string `json:"limits"`
	// Partial is set when bwrap's project walk hits its cap on this root,
	// so deny entries past it may go unhidden.
	Partial bool `json:"partial"`
}

// Missing is a backend that is unavailable or falls short of strict; Fix is
// the command or note for the owner, "" when there is none.
type Missing struct {
	Backend string `json:"backend"`
	Reason  string `json:"reason"`
	Fix     string `json:"fix"`
}

// Error prefixes fixFor recognizes in a backend's Available error.
const (
	bwrapNotInstalled = "bwrap not installed"
	bwrapProbeFailed  = "bwrap probe failed"
	noLandlock        = "kernel lacks Landlock"
)

// Check reports level against bs. Missing is what Resolve(strict) refused
// on its way to the first backend that fits, so StrictOK holds exactly
// when strict would resolve.
func Check(level Level, spec Spec, bs []Backend, distro string) CheckReport {
	r := CheckReport{
		Level: string(level), Backend: backendNone, Hides: []string{}, CacheDir: spec.CacheDir,
		Missing: []Missing{}, Limits: []string{},
	}
	var chosen Backend
	for _, b := range bs {
		if b.Available() != nil {
			continue
		}
		if chosen == nil {
			chosen = b
		}
		for _, l := range b.Limits() {
			r.Limits = append(r.Limits, b.Name()+": "+l)
		}
	}
	if chosen != nil {
		r.Backend = chosen.Name()
		r.Hides = coverageNames(chosen.Hides())
		if chosen.ContainsIPC() {
			r.Hides = append(r.Hides, "ipc")
		}
		if chosen.Name() == "bwrap" {
			_, r.Partial = walkDeny(spec.Root, spec.Patterns, walkMaxEntries, walkMaxTime)
		}
	}
	res, err := Resolve(LevelStrict, spec, bs)
	r.StrictOK = err == nil
	for _, t := range res.Tried {
		if t.Err != nil {
			reason := t.Err.Error()
			r.Missing = append(r.Missing, Missing{Backend: t.Name, Reason: reason, Fix: fixFor(t.Name, reason, distro)})
		}
	}
	if len(bs) == 0 {
		reason := noBackendReason()
		r.Missing = append(r.Missing, Missing{Backend: backendNone, Reason: reason, Fix: fixFor(backendNone, reason, distro)})
	}
	return r
}

// fixFor is the owner's fix for a backend's Available error on distro. jas
// never installs anything itself; it prints this for the owner to run.
func fixFor(backend, reason, distro string) string {
	switch {
	case backend == "bwrap" && strings.HasPrefix(reason, bwrapNotInstalled):
		switch distro {
		case "ubuntu", "debian":
			return "sudo apt install bubblewrap"
		case "fedora":
			return "sudo dnf install bubblewrap"
		case "arch":
			return "sudo pacman -S bubblewrap"
		}
		return "install bubblewrap from your package manager"
	case backend == "bwrap" && strings.HasPrefix(reason, bwrapProbeFailed) && distro == "ubuntu":
		return "Ubuntu restricts unprivileged user namespaces; see https://ubuntu.com/blog/ubuntu-23-10-restricted-unprivileged-user-namespaces"
	case backend == "landlock" && strings.Contains(reason, noLandlock):
		return "kernel lacks Landlock (needs Linux 5.13+ with landlock in the LSM list)"
	case backend == backendNone && reason == noBackendReasonFor("windows"):
		return "no native sandbox on Windows; run jas inside WSL2"
	}
	return ""
}

// knownDistros must hold every distro fixFor names: a derivative's ID_LIKE
// maps to the first of them so it gets that distro's fix.
var knownDistros = []string{"ubuntu", "debian", "fedora", "arch"}

// DetectDistro is the ID from /etc/os-release, or the first known ID_LIKE
// entry for a derivative (Mint reads as ubuntu); "" without the file.
func DetectDistro() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	return distroFromOSRelease(string(b))
}

func distroFromOSRelease(body string) string {
	var id string
	var like []string
	for _, line := range strings.Split(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			id = v
		case "ID_LIKE":
			like = strings.Fields(v)
		}
	}
	if slices.Contains(knownDistros, id) {
		return id
	}
	for _, l := range like {
		if slices.Contains(knownDistros, l) {
			return l
		}
	}
	return id
}
