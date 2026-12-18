package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/settings"
)

const sandboxUsage = "usage: jas sandbox check [--json]"

// sandboxCmd runs jas sandbox check [--json]: exit 0 when strict would
// resolve here, 1 when not, 2 for a usage or settings error.
func sandboxCmd(ctx context.Context, args []string, stdout io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		return report(usageErr("%s", sandboxUsage))
	}
	fs := flag.NewFlagSet("sandbox check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "print one JSON object")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return report(usageErr("%s", sandboxUsage))
	}
	r, err := sandboxCheck(ctx)
	if err != nil {
		return report(err)
	}
	if *jsonOut {
		b, err := json.Marshal(r)
		if err != nil {
			return report(err)
		}
		fmt.Fprintln(stdout, string(b))
	} else {
		writeCheckReport(stdout, r)
	}
	if r.StrictOK {
		return core.ExitOK
	}
	return core.ExitFailure
}

// sandboxCheck builds the spec a session started here would get and
// checks it against this machine's backends. It reads settings only: no
// auth, no provider, no session. Stored project trust decides whether
// project config applies, without asking.
func sandboxCheck(ctx context.Context) (sandbox.CheckReport, error) {
	home, err := settingsHome()
	if err != nil {
		return sandbox.CheckReport{}, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return sandbox.CheckReport{}, fmt.Errorf("getwd: %w", err)
	}
	root := core.FindRoot(cwd)
	files, err := settings.LoadLayers(home, root)
	if err != nil {
		return sandbox.CheckReport{}, err
	}
	in := setupInput{home: home, root: root, files: files, trusted: storedProjectTrust(root, cwd, home),
		staleDenies: staleWorktreeDenies(ctx, root)}
	sl, err := loadSessionLayers(nil, in)
	if err != nil {
		return sandbox.CheckReport{}, err
	}
	run, err := settings.Resolve(nil, os.Getenv, sl.layers).SandboxRun()
	if err != nil {
		return sandbox.CheckReport{}, usageErr("%v", err)
	}
	level := sandbox.Level(run.Sandbox) // validated by SandboxRun
	if noBackends() {
		return sandbox.Check(level, sandbox.Spec{}, nil, sandbox.DetectDistro()), nil
	}
	cacheBase, _ := os.UserCacheDir() // "" makes PrivateTempDir fail with the reason
	tmp, err := sandbox.PrivateTempDir(cacheBase)
	if err != nil {
		return sandbox.CheckReport{}, err
	}
	defer os.RemoveAll(tmp)
	e := &env{cfg: run, root: root, home: home, policy: sl.policy}
	spec, err := e.sandboxSpec(tmp, cacheBase)
	if err != nil {
		return sandbox.CheckReport{}, usageErr("%v", err)
	}
	return sandbox.Check(level, spec, backendsFor(spec), sandbox.DetectDistro()), nil
}

// writeCheckReport prints r for a person. Reasons carry backend stderr, so
// every value is sanitized.
func writeCheckReport(w io.Writer, r sandbox.CheckReport) {
	line := func(prefix, value string) { fmt.Fprintln(w, prefix+core.Sanitize(value)) }
	line("level: ", r.Level)
	line("backend: ", r.Backend)
	hides := "nothing"
	if len(r.Hides) > 0 {
		hides = strings.Join(r.Hides, ", ")
	}
	line("hides: ", hides)
	if r.CacheDir != "" {
		line("cache dir: ", r.CacheDir+" (safe to delete)")
	}
	if r.Partial {
		line("project walk: ", "partial; deny entries past the walk cap may stay readable")
	}
	if len(r.Limits) > 0 {
		fmt.Fprintln(w, "limits:")
		for _, l := range r.Limits {
			line("  - ", l)
		}
	}
	if len(r.Missing) > 0 {
		fmt.Fprintln(w, "missing:")
		for _, m := range r.Missing {
			reason := m.Reason
			if !strings.HasPrefix(reason, m.Backend) {
				reason = m.Backend + ": " + reason
			}
			line("  - ", reason)
			if m.Fix != "" {
				line("    fix: ", m.Fix)
			}
		}
	}
	if r.StrictOK {
		fmt.Fprintln(w, "strict: ok")
	} else {
		fmt.Fprintln(w, "strict: unavailable")
	}
}
