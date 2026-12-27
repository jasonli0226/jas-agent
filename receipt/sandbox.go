package receipt

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/jasonli0226/jas-agent/sandbox"
)

// Sandbox is the shell sandbox one open recorded on its session_started or
// session_resumed. Both fields are empty when the event has no sandbox
// object (logs from before it existed, jas bootstrap).
type Sandbox struct {
	Level   string `json:"level"`
	Backend string `json:"backend"`
}

// Protected reports whether the open's shell commands ran under a backend,
// which hides the jas home that holds the live log.
func (s Sandbox) Protected() bool { return s.Backend != "" && s.Backend != sandbox.BackendNone }

func (s Sandbox) text() string {
	if s.Backend == "" {
		return "unknown"
	}
	return s.Backend + " (" + s.Level + ")"
}

type sandboxPayload struct {
	Sandbox *Sandbox `json:"sandbox"`
}

// sandboxOf reads an opening event's sandbox; a missing or malformed object
// reads as unknown.
func sandboxOf(raw []byte) Sandbox {
	var p sandboxPayload
	if json.Unmarshal(raw, &p) != nil || p.Sandbox == nil {
		return Sandbox{}
	}
	return *p.Sandbox
}

// allProtected reports whether a log had at least one open and every open
// ran under a backend.
func allProtected(opens []Sandbox) bool {
	return len(opens) > 0 && !slices.ContainsFunc(opens, func(s Sandbox) bool { return !s.Protected() })
}

// SandboxText renders the opens' sandboxes in order, each distinct one once:
// "bwrap (required); none (off)". Empty when the log has no open.
func SandboxText(opens []Sandbox) string {
	var parts []string
	for _, s := range opens {
		if t := s.text(); !slices.Contains(parts, t) {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "; ")
}
