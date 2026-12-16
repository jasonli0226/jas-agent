//go:build !linux

package sandbox

import (
	"fmt"
	"os"
)

// MaybeRunHelper refuses the __sandbox helper outside Linux: Landlock is
// Linux-only, and running the command anyway would run it unconfined.
func MaybeRunHelper() {
	if len(os.Args) < 2 || os.Args[1] != helperArg {
		return
	}
	fmt.Fprintln(os.Stderr, "jas: sandbox helper: Landlock is only available on Linux")
	os.Exit(helperFailExit)
}
