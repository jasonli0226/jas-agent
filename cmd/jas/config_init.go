package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/settings"
)

const safetyMenu = `How careful should jas be?
  1) fast     runs commands and edits without asking        (approve=never, sandbox=off)
  2) guarded  asks before each shell command; sandbox if available  (approve=shell, sandbox=auto)
  3) careful  asks before shell commands and edits; sandbox if available  (approve=mutating, sandbox=auto)`

const webToolsNotice = "web tools on: jas asks before shell commands while approve is at its default (untrusted pages). Never ask: jas config set approve never"

// safetyChoice maps a safety answer to the values init writes. Fast writes
// nothing, so pressing Enter keeps the built-in defaults.
func safetyChoice(answer string) (map[string]string, bool) {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "", "1", "fast":
		return map[string]string{}, true
	case "2", "guarded":
		return map[string]string{"approve": "shell", "sandbox": "auto"}, true
	case "3", "careful":
		return map[string]string{"approve": "mutating", "sandbox": "auto"}, true
	}
	return nil, false
}

// askSafety asks for the safety level and web tools and returns file with
// the answers set. web is the web_tools value a session here runs with,
// which a layer other than file can set.
func askSafety(in *bufio.Reader, file settings.File, web settings.Value) (settings.File, error) {
	var values map[string]string
	for ok := false; !ok; {
		fmt.Fprintln(os.Stderr, safetyMenu)
		answer, err := prompt(in, "Choice", "1")
		if err != nil {
			return file, err
		}
		values, ok = safetyChoice(answer)
	}
	// Guarded and careful mean "sandbox if available": a stricter level the
	// user already chose (required, strict) is never lowered to auto.
	if cur := file.Values["sandbox"]; values["sandbox"] != "" && (cur == "required" || cur == "strict") {
		delete(values, "sandbox")
		fmt.Fprintf(os.Stderr, "keeping sandbox=%s\n", cur)
	}
	if cur := file.Values["approve"]; values["approve"] == "shell" && cur == "mutating" {
		delete(values, "approve")
		fmt.Fprintf(os.Stderr, "keeping approve=%s\n", cur)
	}
	for _, k := range []string{"approve", "sandbox"} {
		if v, set := values[k]; set {
			var err error
			if file, err = file.Set(k, v); err != nil {
				return file, usageErr("%v", err)
			}
		}
	}
	on := web.Raw == "true"
	label, def := "Let the agent fetch web pages and search? [y/N]", "n"
	if on {
		label, def = "Let the agent fetch web pages and search? [Y/n]", "y"
	}
	answer, err := prompt(in, label, def)
	if err != nil {
		return file, err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		file, err = file.Set("web_tools", "true")
	case "n", "no":
		file, err = file.Unset("web_tools")
		if on && web.Source != settings.SourceFile {
			fmt.Fprintf(os.Stderr, "web_tools stays on: %s sets it\n", web.Source)
		}
	}
	if err != nil {
		return file, usageErr("%v", err)
	}
	return file, nil
}

// resolvedHere is what a session started here would resolve: the saved
// files under the stored trust decision, the active profile and the env.
// It is nil when the files cannot be loaded.
func resolvedHere(home, root, cwd string) settings.Effective {
	layers, err := settings.LoadLayers(home, root)
	if err != nil {
		return nil
	}
	trusted := root != "" && storedProjectTrust(root, cwd, home)
	if layers, err = withActiveProfile(home, layers, false, trusted); err != nil {
		return nil
	}
	view, _ := layers.ForProject(trusted)
	return settings.Resolve(nil, os.Getenv, view)
}

// approveAtDefault reports whether a session started here would leave
// approve at its built-in default, the case where web tools raise it to
// shell.
func approveAtDefault(home, root, cwd string) bool {
	eff := resolvedHere(home, root, cwd)
	return eff != nil && eff["approve"].Source == settings.SourceDefault
}

// initCheck prints doctor's report after init saved. A failing check does
// not fail init: the answers are saved and the report says what to fix.
func initCheck(ctx context.Context, home, root, cwd string) error {
	fmt.Fprintln(os.Stderr)
	err := configDoctor(ctx, home, root, cwd, false, os.Stderr)
	var exit *core.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.Code == core.ExitUsage) {
		return err
	}
	fmt.Fprintln(os.Stderr, "Change any of this with /settings in the chat or jas config set <key> <value>.")
	return nil
}
