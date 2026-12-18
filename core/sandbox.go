package core

import "os/exec"

// Sandboxer confines the shell commands the model runs (the shell, project
// and task_shell tools). It is an interface so core need not import the
// sandbox package, which imports core.
type Sandboxer interface {
	// Wrap rewrites cmd in place before Start. It must keep cmd's
	// SysProcAttr process-group / job-object setup and its Cancel, so the
	// whole tree is still killed when the call ends.
	Wrap(cmd *exec.Cmd) error
	// Env adds the sandbox's cache variables that env does not already set.
	Env(env []string) []string
	// WallNote is the note for a failed command whose output shows it hit
	// the sandbox's wall, "" otherwise.
	WallNote(output string) string
	// ScanNote is a once-per-session note that the sandbox could not hide
	// every deny match, "" otherwise. Call it after any finished command.
	ScanNote() string
}
