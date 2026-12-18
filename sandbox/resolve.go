package sandbox

import (
	"fmt"
	"runtime"
	"strings"
)

// Tried is one backend Resolve probed: Err says why it was not used, nil
// for the one chosen.
type Tried struct {
	Name string
	Err  error
}

// Resolution is a level resolved against this machine's backends.
type Resolution struct {
	Session *Session
	// Notice is auto's one-line warning when no backend fits; "" otherwise.
	Notice string
	Tried  []Tried
}

// Resolve picks the session's backend from bs, strongest first: the first
// available one, and for strict the first that also hides project files
// and contains IPC. Off probes nothing. When none fits, auto runs
// unconfined with a notice and required and strict are an error; the
// level is never met silently with less.
func Resolve(level Level, spec Spec, bs []Backend) (Resolution, error) {
	if _, err := ParseLevel(string(level)); err != nil {
		return Resolution{}, err
	}
	if level == LevelOff {
		return Resolution{Session: NewSession(level, Spec{}, nil, "")}, nil
	}
	var tried []Tried
	for _, b := range bs {
		err := b.Available()
		if err == nil && level == LevelStrict {
			err = strictGap(b)
		}
		tried = append(tried, Tried{Name: b.Name(), Err: err})
		if err == nil {
			return Resolution{Session: NewSession(level, spec, b, reasons(tried[:len(tried)-1])), Tried: tried}, nil
		}
	}
	why := reasons(tried)
	if why == "" {
		why = noBackendReason()
	}
	if level == LevelAuto {
		return Resolution{
			Session: NewSession(level, Spec{}, nil, why),
			Notice:  FallbackNotice(why),
			Tried:   tried,
		}, nil
	}
	return Resolution{Tried: tried}, fmt.Errorf("sandbox %s unavailable: %s", level, why)
}

// strictGap says why an available backend falls short of strict.
func strictGap(b Backend) error {
	switch {
	case b.Hides() == CoverHome:
		return fmt.Errorf("%s: hides home only", b.Name())
	case b.Hides() != CoverHomeProject:
		return fmt.Errorf("%s: hides nothing", b.Name())
	case !b.ContainsIPC():
		return fmt.Errorf("%s: cannot contain IPC", b.Name())
	}
	return nil
}

// reasons joins why each tried backend was refused, each named once.
func reasons(tried []Tried) string {
	var parts []string
	for _, t := range tried {
		if t.Err == nil {
			continue
		}
		msg := t.Err.Error()
		if !strings.HasPrefix(msg, t.Name) {
			msg = t.Name + ": " + msg
		}
		parts = append(parts, msg)
	}
	return strings.Join(parts, "; ")
}

// FallbackNotice is auto's warning that commands run unconfined, and why.
func FallbackNotice(why string) string {
	return fmt.Sprintf("sandbox: no backend available (%s); commands run unsandboxed", why)
}

// noBackendReason is why nothing confines commands on an OS with no
// backend at all.
func noBackendReason() string { return noBackendReasonFor(runtime.GOOS) }

func noBackendReasonFor(goos string) string { return "no sandbox backend for " + goos }
