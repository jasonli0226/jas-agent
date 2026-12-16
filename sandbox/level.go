package sandbox

import "fmt"

// Level is the sandbox setting: how hard jas insists on confining the
// shell commands the model runs.
type Level string

const (
	LevelOff      Level = "off"
	LevelAuto     Level = "auto"
	LevelRequired Level = "required"
	LevelStrict   Level = "strict"
)

// ParseLevel reads a sandbox setting value.
func ParseLevel(s string) (Level, error) {
	switch l := Level(s); l {
	case LevelOff, LevelAuto, LevelRequired, LevelStrict:
		return l, nil
	}
	return "", fmt.Errorf("sandbox: %q: want off|auto|required|strict", s)
}

// Coverage is what a backend hides from sandboxed commands. strict needs
// CoverHomeProject.
type Coverage int

const (
	CoverNone Coverage = iota
	CoverHome
	CoverHomeProject
)
