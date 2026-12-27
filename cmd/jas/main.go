// Command jas is a small coding-agent harness.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/settings"
)

// version is set with -ldflags "-X main.version=..." (release builds and
// make). Without it, init falls back to the version Go stamps into the
// build (see buildVersion).
var version = "dev"

func init() {
	info, _ := debug.ReadBuildInfo()
	version = buildVersion(version, info)
}

// buildVersion returns v when -ldflags set it. Otherwise it returns the
// main module version Go stamps into the build: the tag for
// `go install ...@v1.2.0`, or a pseudo-version with the commit (and
// "+dirty" for uncommitted changes) for a build in a git checkout. It
// stays "dev" when Go stamped nothing. A tag's leading "v" is dropped so
// every build reads like a release build (the banner adds its own "v").
func buildVersion(v string, info *debug.BuildInfo) string {
	if v == "dev" && info != nil {
		if mv := info.Main.Version; mv != "" && mv != "(devel)" {
			v = mv
		}
	}
	if len(v) > 1 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

const usage = `usage:
  jas [--continue] [--name T] [--model M] [--profile NAME] [--provider P] [--base-url U] [--approve L] [--max-turns N] [--max-output-tokens N] [--trust-project]
  jas run [--json] [--name T] [--model M] [--profile NAME] [--provider P] [--base-url U] [--approve L] [--max-turns N] [--max-output-tokens N]
          [--max-tokens N] [--timeout D] [--compact] [--trust-project] "task"
  jas config set|get|unset|list|init
  jas profile list [--json] | use <name> | new <name> | show [name]
  jas auth add|list|rm|rotate
  jas skill install|remove|list
  jas sessions [--prune]
  jas receipt [verify] [--json|--md] <session-id|latest|path>
  jas export [--content] <session-id|latest|path>
  jas memory [--path]
  jas bootstrap [--json] [--dry-run] | --check [--json]
  jas sandbox check [--json]
  jas dream [--since D] [--sessions N] [--max-tokens N] [--timeout D] [--json] [--profile NAME]
  jas --version

full reference: docs/manual.md in the jas repo

example: jas config set model z-ai/glm-5.3`

func main() {
	sandbox.MaybeRunHelper()
	warnRetiredEnv(os.Getenv, os.Stderr)
	ctx, stop := signalContext()
	// After the first signal, restore default handling so a second Ctrl-C
	// kills the process even if shutdown is stuck.
	go func() { <-ctx.Done(); stop() }()
	code := dispatch(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

// signalContext is cancelled by a shutdown signal (SIGHUP: the terminal
// closed), so the session in progress can write session_ended before jas
// exits.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

func dispatch(ctx context.Context, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-version", "version":
			fmt.Println("jas " + version)
			return core.ExitOK
		}
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return report(chatCmd(ctx, args))
	}
	switch args[0] {
	case "run":
		return report(runCmd(ctx, args[1:]))
	case "config":
		return report(configCmd(args[1:]))
	case "profile":
		return report(profileCmd(args[1:]))
	case "auth":
		return report(authCmd(args[1:]))
	case "skill":
		return report(skillCmd(args[1:]))
	case "memory":
		return report(memoryCmd(args[1:]))
	case "sessions":
		return report(sessionsCmd(args[1:]))
	case "receipt":
		return report(receiptCmd(args[1:], os.Stdout))
	case "export":
		return report(exportCmd(ctx, args[1:], os.Stdout, os.Stderr))
	case "dream":
		return report(dreamCmd(ctx, args[1:]))
	case "bootstrap":
		return report(bootstrapCmd(ctx, args[1:]))
	case "sandbox":
		return sandboxCmd(ctx, args[1:], os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "jas: unknown command %q\n%s\n", args[0], usage)
		return core.ExitUsage
	}
}

// report maps an error to an exit code, printing it to stderr.
func report(err error) int {
	if err == nil {
		return core.ExitOK
	}
	redact := errorRedactor().Redact
	var ee *core.ExitError
	if errors.As(err, &ee) {
		if ee.Code != core.ExitInterrupted {
			fmt.Fprintln(os.Stderr, redact("jas: "+err.Error()))
		}
		return ee.Code
	}
	fmt.Fprintln(os.Stderr, redact("jas: "+err.Error()))
	return core.ExitFailure
}

func usageErr(format string, a ...any) error {
	return &core.ExitError{Code: core.ExitUsage, Reason: fmt.Sprintf(format, a...)}
}

// errorRedactor is the session's redactor, or before setup built one, a
// redactor over the environment's secrets, the variables userRedactEnv names
// and the keys stored in auth.json, so an error that quotes one is masked
// too. An unreadable auth.json is skipped: the error being reported matters
// more than a complete key list.
func errorRedactor() *core.Redactor {
	if reportRedactor != nil {
		return reportRedactor
	}
	var auth map[string]settings.AuthEntry
	var redactEnv []string
	if home, err := settingsHome(); err == nil {
		auth, _ = settings.LoadAuth(filepath.Join(home, authFile))
		redactEnv = userRedactEnv(home)
	}
	return sessionRedactor("", auth, redactEnv)
}

// userRedactEnv is redact_env from JAS_REDACT_ENV, the global file and the
// profile chain they select. Project files are left out: they need a trust
// decision, which a command outside a session does not make. A file that does
// not load is skipped, as in errorRedactor.
func userRedactEnv(home string) []string {
	global, _ := settings.LoadFile(settings.GlobalConfigPath(home))
	layers := settings.Layers{Global: global}
	name, src := settings.ResolveProfile(nil, os.Getenv, layers)
	if prof, _, err := loadProfile(home, name, src); err == nil {
		layers = layers.WithProfileChain(prof.name, prof.layer, prof.parentFiles())
	}
	return settings.Resolve(nil, os.Getenv, layers).RedactEnv()
}
