package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tasks"
	"github.com/jasonli0226/jas-agent/tools"
)

const (
	sessionsDir    = "sessions"
	eventsFile     = "events.jsonl"
	configFile     = "config.json"
	authFile       = "auth.json"
	sseIdleTimeout = 60 * time.Second
)

type runArgs struct {
	json   bool
	trust  bool   // --trust-project: load the project context file without asking
	name   string // --name: session title, logged on session_started
	prompt string
	flags  map[string]string // setting key -> value, only flags that were passed

	maxTokens int           // --max-tokens: total token cap; 0 = none
	timeout   time.Duration // --timeout: wall-clock cap; 0 = none
	compact   bool          // --compact: auto-compaction as in the chat
	wrapUp    bool          // --wrap-up: ask for a final answer at the turn or token cap
	noCheck   bool          // --no-check: skip the scenario's end-of-run check
	readOnly  bool          // --read-only: no write, edit, shell or project tool
	subagents bool          // --subagents: enable foreground subagent tool (off by default)

	outputSchema string // --output-schema: JSON Schema file the final reply must match
	output       string // -o/--output: file that receives the validated JSON, or the final message without a schema

	resume     string // --resume: session id, "latest" or log path to continue
	allowDrift bool   // --allow-drift: resume although the profile or scenario changed
	allowRerun bool   // --allow-rerun: a command cut off before the resume may run again unasked
}

const readOnlyNote = "This run is read-only: you have no tools that write files or run commands. Report findings and proposed changes instead of making them."

// reportRedactor masks the resolved API key in top-level error messages.
var reportRedactor *core.Redactor

func runCmd(ctx context.Context, args []string) error {
	ra, err := parseRun(args)
	if err != nil {
		return err
	}
	e, err := prepare(ctx, ra.flags, ra.trust)
	if err != nil {
		return err
	}
	if err := e.invalidScenario(); err != nil { // before the log opens: an invalid file is a usage error
		return err
	}
	outSpec, err := loadOutputSpec(ra.outputSchema, ra.output)
	if err != nil { // before the log opens: a bad schema or -o is a usage error
		return err
	}
	var tee io.Writer
	var ui core.UI = core.NewPrinter(os.Stdout, isTerminal(int(os.Stdout.Fd())))
	if ra.json {
		tee, ui = os.Stdout, core.NewQuietUI()
	}
	ui = core.NewRedactingUI(ui, e.red.Redact)
	var rawLog core.EventLog
	defer func() {
		if rawLog != nil {
			rawLog.Close()
		}
	}()
	prompt := resumeNudge
	if ra.resume == "" || ra.prompt != "" {
		if prompt, err = e.runPrompt(ra.prompt); err != nil { // before the log opens: an unknown skill is a usage error
			return err
		}
	}
	var res *resumed
	if ra.resume != "" {
		if res, err = e.openResume(ra, tee); err != nil {
			return err
		}
		rawLog = res.log
		e.cfg.Model = e.resumeModel(ra, res.st)
	}
	if err := e.resolveSandbox(); err != nil { // before anything is logged: an unmet level is a usage error
		return err
	}
	defer func() {
		if err := removeSandboxTemp(e.sandboxTemp); err != nil {
			e.warn(err.Error())
		}
	}()
	if e.sandboxNotice != "" {
		e.warn(e.sandboxNotice)
	}
	if err := e.checkModel(ctx, e.provider); err != nil { // before anything is logged: a refused model is a usage error
		return err
	}
	if ra.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ra.timeout)
		defer cancel()
	}
	red := e.red

	path := filepath.Join(e.home, sessionsDir, core.NewSessionID(time.Now()), eventsFile)
	title := ra.name
	if title == "" {
		title = ra.prompt
	}
	var replayed *core.ReplayState
	if res != nil {
		path, title, replayed = res.path, resumeTitle(res.st, ra.prompt), &res.st
	} else {
		// Open the log only once the session can start, so a setup failure
		// leaves no log without session_started/session_ended.
		if rawLog, err = core.OpenEventLog(path, tee, red.Redact); err != nil {
			return err
		}
	}
	log := core.NewUILog(rawLog, ui)
	rec, recErr := registerRecord(ctx, e.root, "run", path, title, red.Redact)
	if recErr != nil {
		fmt.Fprintln(os.Stderr, core.Sanitize(red.Redact("jas: session record: "+recErr.Error())))
	}
	defer rec.Close()

	policy := e.sessionPolicy()
	approver := &core.Approver{
		Level: e.level, In: e.stdin, Out: os.Stderr, Interactive: e.interactive, Redact: red.Redact,
	}
	pool := ra.tokenPool(e.cfg)
	toolset := ra.tools(e)
	var (
		tk   *tasks.Manager
		exec *core.Executor
	)
	if ra.subagents {
		tk = newRunSubagents(e, ra, path, log, policy, approver, pool, replayed, func() *core.Executor { return exec })
		defer tk.StopAll()
		if st := tasks.SubagentTool(tk); st != nil {
			toolset = append(toolset, st)
		}
	}
	exec = &core.Executor{
		Reg:    core.NewRegistry(toolset...),
		Policy: policy,
		Gate:   approver,
		Log:    log, Filter: red.Filter, Redact: red.Redact, Guard: e.sessionGuard(), GuardActions: e.guardActionsOn(),
		AllowRerun: ra.allowRerun,
	}
	if tk != nil {
		tk.Taint = func(h core.UntrustedHead, carried bool) {
			if carried {
				exec.TaintDelivered(h)
				return
			}
			exec.Taint(h)
		}
	}
	if replayed != nil && (tk != nil || len(replayed.ReportTaintTasks) > 0 || len(replayed.PendingTaintTasks) > 0) {
		rtk := tk
		if rtk == nil {
			rtk = tasks.New(tasks.Config{Dir: filepath.Join(filepath.Dir(path), tasksDir), Known: replayed.TaskEvents, Redact: red.Redact})
		}
		restoreReportTaint(exec, rtk, *replayed)
	}
	guardMemory(exec, e.mem, !e.interactive, red.Redact)
	e.wireScenario(exec, log)
	if rec != nil {
		exec.Touched = touchHook(rec, e.root)
	}
	var check func(context.Context, int, string) core.CheckOutcome
	// Under --read-only the check is skipped: it may write, and a fix round
	// would have no tools to fix with.
	if e.scenario != nil && e.scenario.Check != "" && !ra.noCheck && !ra.readOnly {
		check = runCheckHook(e, log, trackChanges(exec, e.root))
	}
	if outSpec != nil {
		hook := plainOutputHook(outSpec, red.Redact)
		if outSpec.schema != nil {
			hook = outputCheckHook(outSpec, log, red.Redact, os.Stderr)
		}
		check = composeChecks(check, hook, outSpec, scenarioCheck(e), red.Redact)
	}
	e.warnUnknownWindow(e.cfg.Model)
	meta := e.sessionMeta(e.cfg.Model)
	meta["kind"] = runKind
	withSessionID(meta, path)
	if res != nil && res.drift != nil {
		meta["drift"] = res.drift
	}
	if ra.name != "" {
		meta["title"] = ra.name
	}
	if rec != nil {
		meta["record_path"] = rec.Path()
	}
	if sc := e.scenarioMeta(); sc != nil {
		meta["scenario"] = sc
	}
	system := e.pc.system
	if ra.readOnly {
		meta["read_only"] = true
		system = core.BuildSystem(system, readOnlyNote)
	}
	if ra.subagents {
		meta["subagents"] = true
	}
	if outSpec != nil {
		system = core.BuildSystem(system, outSpec.systemNote())
	}
	system = core.BuildSystem(system, e.today)
	_, err = coreRun(ctx, core.RunConfig{
		Provider: e.provider,
		Model:    e.cfg.Model, Prompt: prompt, System: system,
		Exec: exec, Log: log, UI: ui, MaxTurns: e.cfg.MaxTurns,
		Budget:      e.budget(e.cfg.Model),
		SessionMeta: meta, MaxOutput: e.cfg.MaxOutputTokens, ReasoningEffort: e.cfg.ReasoningEffort, Tokens: pool,
		Compact: ra.compactConfig(e.cfg), WrapUp: ra.wrapUp, Timeout: ra.timeout, LoopStop: true, TaintSticky: true,
		Check: check, CheckCmd: scenarioCheck(e), Resume: replayed,
	})
	if !ra.json {
		if err == nil {
			fmt.Println()
		}
		// stderr, so stdout stays the answer alone; --json carries it on the first event.
		if id, ok := meta["session_id"].(string); ok {
			fmt.Fprintln(os.Stderr, "jas: session "+id)
		}
	}
	return err
}

// coreRun is core.Run; a test swaps it to see the RunConfig jas run builds.
var coreRun = core.Run

// runOnlyFlags are jas run flags that are not stored settings.
var runOnlyFlags = map[string]bool{"json": true, "trust-project": true, "name": true, "max-tokens": true, "timeout": true, "compact": true, "wrap-up": true, "no-check": true, "read-only": true, "subagents": true, "output-schema": true, "output": true, "o": true, "resume": true, "allow-drift": true, "allow-rerun": true}

// tools is the run's toolset: the scenario toolset, or with --read-only only
// the read-only and opted-in web tools.
func (ra runArgs) tools(e *env) []core.Tool {
	if !ra.readOnly {
		return e.scenarioTools(e.interactive)
	}
	if e.projectTool(false) != nil {
		e.warn("--read-only: the scenario's project tools are not registered")
	}
	return tools.ReadOnlySessionTools(e.cfg.WebTools, e.cfg.SearchBaseURL)
}

// tokenPool is the --max-tokens cap, or nil when none was given.
func (ra runArgs) tokenPool(cfg settings.Run) *core.TokenPool {
	if ra.maxTokens <= 0 {
		return nil
	}
	return rootPool("run", ra.maxTokens)
}

// Token caps charge a cached prompt token at a tenth (its usual price) and a
// cache-write prompt token at Anthropic's 1.25 write premium.
const (
	cachedTokenWeight = 0.1
	cacheWriteWeight  = 1.25
)

// rootPool is a token pool with no parent that charges cached prompt
// tokens at cachedTokenWeight and cache writes at cacheWriteWeight.
func rootPool(name string, limit int) *core.TokenPool {
	p := core.NewTokenPool(name, limit, nil)
	p.SetCachedWeight(cachedTokenWeight)
	p.SetCacheWriteWeight(cacheWriteWeight)
	return p
}

// compactConfig is the chat's compaction config when --compact was given.
func (ra runArgs) compactConfig(cfg settings.Run) *core.CompactConfig {
	if !ra.compact {
		return nil
	}
	return &core.CompactConfig{Reserve: cfg.CompactReserve, Keep: cfg.CompactKeep, Model: cfg.CompactModel}
}

// homeDenyPattern denies file tools access to jas's own state (keys, config,
// trust) wherever JAS_HOME puts it; the deny floor covers only ~/.jas.
func homeDenyPattern(home string) string {
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	return filepath.ToSlash(home) + "/**"
}

// redactorFor builds a secret redactor: keys, the secret values in environ,
// the variables named in redactEnv, plus the built-in patterns.
//
// Exact values go longest first so a value containing another is replaced
// whole.
func redactorFor(environ, redactEnv []string, keys ...string) *core.Redactor {
	exact := append(slices.Clone(keys), core.EnvSecrets(environ, redactEnv)...)
	exact = slices.DeleteFunc(exact, func(s string) bool { return s == "" })
	slices.SortFunc(exact, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	r := &core.Redactor{URLMasks: core.EnvURLMasks(environ, redactEnv)}
	if len(exact) > 0 {
		r.Exact = slices.Compact(exact)
	}
	return r
}

// parseRun reads the run flags. Only flags that were passed are recorded, so
// they override env and stored config.
func parseRun(args []string) (runArgs, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var ra runArgs
	fs.BoolVar(&ra.json, "json", false, "emit the event stream as JSONL on stdout")
	fs.BoolVar(&ra.trust, "trust-project", false, "load the project context file without asking")
	fs.StringVar(&ra.name, "name", "", "title for the session")
	maxTokens := fs.String("max-tokens", "", "stop with exit 7 before a request that would cross this many total tokens")
	timeout := fs.String("timeout", "", "stop with exit 7 after this wall-clock duration (e.g. 30m)")
	fs.BoolVar(&ra.compact, "compact", false, "summarize older history when the context fills up, as the chat does")
	fs.BoolVar(&ra.wrapUp, "wrap-up", false, "at the turn or token cap, ask for a final answer instead of stopping without one")
	fs.BoolVar(&ra.noCheck, "no-check", false, "skip the end-of-run check from .jas/scenario.yaml")
	fs.BoolVar(&ra.readOnly, "read-only", false, "register only read, ls and grep (plus web tools when on): no write, edit, shell or project tool")
	fs.BoolVar(&ra.subagents, "subagents", false, "enable the foreground subagent tool (off by default)")
	fs.StringVar(&ra.outputSchema, "output-schema", "", "JSON Schema file the final reply must match (one repair turn, else exit 6)")
	fs.StringVar(&ra.output, "output", "", "write the validated JSON (or, without --output-schema, the final message) to this file")
	fs.StringVar(&ra.output, "o", "", "shorthand for --output")
	fs.StringVar(&ra.resume, "resume", "", "continue a saved jas run session: its id, latest, or its events.jsonl path")
	fs.BoolVar(&ra.allowDrift, "allow-drift", false, "with --resume, continue although the profile or scenario changed since the session was recorded")
	fs.BoolVar(&ra.allowRerun, "allow-rerun", false, "with --resume, let a shell command that was cut off run again under the normal approval level")
	for _, k := range settings.Keys {
		if k.Flag {
			fs.String(strings.ReplaceAll(k.Name, "_", "-"), "", k.Name+" (overrides "+k.EnvName()+" and stored config)")
		}
	}
	if err := fs.Parse(args); err != nil {
		return ra, usageErr("%v", err)
	}
	if err := checkRunArgs(fs, ra); err != nil {
		return ra, err
	}
	ra.prompt = fs.Arg(0)
	var err error
	if *maxTokens != "" {
		if ra.maxTokens, err = strconv.Atoi(*maxTokens); err != nil || ra.maxTokens <= 0 {
			return ra, usageErr("--max-tokens must be a positive integer, got %q", *maxTokens)
		}
	}
	if *timeout != "" {
		if ra.timeout, err = time.ParseDuration(*timeout); err != nil || ra.timeout <= 0 {
			return ra, usageErr("--timeout must be a positive duration such as 30m, got %q", *timeout)
		}
	}
	if ra.name, err = parseName(fs, ra.name); err != nil {
		return ra, err
	}
	ra.flags = map[string]string{}
	fs.Visit(func(f *flag.Flag) {
		if !runOnlyFlags[f.Name] {
			ra.flags[strings.ReplaceAll(f.Name, "-", "_")] = f.Value.String()
		}
	})
	return ra, nil
}

// checkRunArgs checks the task argument count and the --resume combinations.
func checkRunArgs(fs *flag.FlagSet, ra runArgs) error {
	if ra.resume == "" {
		if ra.allowDrift {
			return usageErr("--allow-drift needs --resume")
		}
		if ra.allowRerun {
			return usageErr("--allow-rerun needs --resume")
		}
		if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
			return usageErr(`expected exactly one task argument: jas run [flags] "task"`)
		}
		return nil
	}
	if fs.NArg() > 1 || (fs.NArg() == 1 && strings.TrimSpace(fs.Arg(0)) == "") {
		return usageErr(`expected at most one task argument with --resume: jas run --resume <id> ["task"]`)
	}
	if ra.name != "" {
		return usageErr("--name cannot be used with --resume")
	}
	return nil
}

// withSessionID names the session in an opening event's payload, so a
// caller reading only the --json stream can find its receipt.
func withSessionID(meta map[string]any, logPath string) {
	if filepath.Base(logPath) == eventsFile {
		meta["session_id"] = filepath.Base(filepath.Dir(logPath))
	}
}

// settingsHome returns the jas home dir ($JAS_HOME or ~/.jas).
func settingsHome() (string, error) {
	h := settings.Home()
	if h == "" {
		return "", errors.New("cannot locate home directory: set JAS_HOME")
	}
	return h, nil
}

// loadAuthForRun loads auth.json, even with JAS_API_KEY set: a stored key
// outranks it. An unreadable file is a warning rather than a failure when
// the provider may run keyless or JAS_API_KEY can still serve the run.
func loadAuthForRun(path, provider string) (map[string]settings.AuthEntry, error) {
	auth, err := settings.LoadAuth(path)
	if err != nil && (!settings.KeyRequired(provider) || os.Getenv(settings.EnvAPIKey) != "") {
		fmt.Fprintf(os.Stderr, "jas: warning: ignoring stored keys: %v\n", err)
		return nil, nil
	}
	return auth, err
}
