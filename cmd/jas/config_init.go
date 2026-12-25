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
// the answers set.
func askSafety(in *bufio.Reader, file settings.File) (settings.File, error) {
	var values map[string]string
	for ok := false; !ok; {
		fmt.Fprintln(os.Stderr, safetyMenu)
		answer, err := prompt(in, "Choice", "1")
		if err != nil {
			return file, err
		}
		values, ok = safetyChoice(answer)
	}
	for _, k := range []string{"approve", "sandbox"} {
		if v, set := values[k]; set {
			var err error
			if file, err = file.Set(k, v); err != nil {
				return file, usageErr("%v", err)
			}
		}
	}
	web, err := prompt(in, "Let the agent fetch web pages and search? [y/N]", "")
	if err != nil {
		return file, err
	}
	if w := strings.ToLower(web); w != "y" && w != "yes" {
		return file, nil
	}
	if file, err = file.Set("web_tools", "true"); err != nil {
		return file, usageErr("%v", err)
	}
	if file.Values["approve"] == "" && os.Getenv("JAS_APPROVE") == "" {
		fmt.Fprintln(os.Stderr, webToolsNotice)
	}
	return file, nil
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
