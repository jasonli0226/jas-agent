package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/memory"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tasks"
	"github.com/jasonli0226/jas-agent/tools"
	"github.com/jasonli0226/jas-agent/tui"
)

// subagentGater is the chat's gate (*tui.Gate): it hands out foreground (live
// inline) and background (parked) subagent gates with a monotonic level floor.
type subagentGater interface {
	ForSubagent(id int, minLevel core.Level, parked bool, waiting func(bool)) core.Gate
	Level() core.Level
}

// parentSnapshot captures the live parent env state under envMu so profile
// checks and subagent construction never race with /reload, /profile, or
// /settings.
func (b *chatBackend) parentSnapshot(provName, baseURL, model string, gate core.Gate) subagentParent {
	b.envMu.Lock()
	e := b.e
	snap := subagentParent{
		home:          e.home,
		root:          e.root,
		today:         e.today,
		activeProfile: e.activeProfile(),
		prof:          e.prof,
		provName:      provName,
		baseURL:       baseURL,
		model:         model,
		api:           e.layers.Merged().ProviderAPI(provName),
		cfg:           e.cfg,
		files:         e.files,
		layers:        e.layers,
		trusted:       e.settingsTrusted,
		interactive:   true,
		level:         e.level,
		policy:        e.policy,
		pc:            e.pc,
		scenario:      e.scenario,
		guard:         e.sessionGuard(),
		guardActions:  e.guardActionsOn(),
		key:           e.key,
		auth:          e.auth,
		red:           e.red,
		memDirs:       e.mem.dirs,
	}
	b.envMu.Unlock()
	if sg, ok := gate.(subagentGater); ok {
		snap.level = sg.Level()
	}
	return snap
}

// makeSubagentPolicy builds the preflight validation, spawn-time profile
// gating, and profile listing hooks shared by chat and jas run --subagents.
func makeSubagentPolicy(snapshot func() subagentParent, home func() string, noBackground bool) tasks.SubagentPolicy {
	return tasks.SubagentPolicy{
		NoBackground: noBackground,
		Check: func(mode string, background bool, profile string) string {
			if _, err := resolveSubagentProfile(snapshot(), mode, background, profile); err != nil {
				return err.Error()
			}
			return ""
		},
		ProfileAsk: func(mode string, profile string) (core.ProfileAsk, bool) {
			if strings.TrimSpace(profile) == "" {
				return core.ProfileAsk{}, false
			}
			res, err := resolveSubagentProfile(snapshot(), mode, false, profile)
			if err != nil || res.sameProfile {
				return core.ProfileAsk{}, false
			}
			return core.ProfileAsk{
				Profile:       res.name,
				Summary:       fmt.Sprintf("%s/%s, %s", res.provider, res.model, mode),
				CrossProvider: res.crossProvider,
			}, true
		},
		Profiles: func() []tasks.ProfileSummary {
			return listSubagentProfiles(home())
		},
	}
}

// subagentPolicy builds the preflight validation, spawn-time profile gating,
// and profile listing hooks for a chat session's subagent tool.
func (b *chatBackend) subagentPolicy(provName, baseURL string, model func() string, gate core.Gate) tasks.SubagentPolicy {
	return makeSubagentPolicy(
		func() subagentParent { return b.parentSnapshot(provName, baseURL, model(), gate) },
		func() string {
			b.envMu.Lock()
			home := b.e.home
			b.envMu.Unlock()
			return home
		},
		false,
	)
}

// subagentBuildOpts parameterizes buildSubagentSession for chat and jas run.
type subagentBuildOpts struct {
	snap       func() subagentParent
	prov       providers.Provider
	gateFor    func(spec tasks.SubagentSpec, level core.Level, redact func(string) string) core.Gate
	tokensFor  func() *core.TokenPool
	warn       func(string)
	parentExec func() *core.Executor
}

// subagentFactory builds foreground (read_only or edit) and background
// (read_only) subagent sessions in chat under monotonic attenuation of the
// parent's policy, sandbox, approval floor, guard, and taint. Returns nil when
// gate does not implement subagentGater (no chat to handle subagent prompts).
func (b *chatBackend) subagentFactory(
	prov providers.Provider,
	provName, baseURL string,
	model func() string,
	gate core.Gate,
	ui core.UI,
	parentExec func() *core.Executor,
) func(tasks.SubagentSpec) (tasks.Subagent, error) {
	sg, ok := gate.(subagentGater)
	if !ok {
		return nil
	}
	return buildSubagentFactory(subagentBuildOpts{
		snap: func() subagentParent { return b.parentSnapshot(provName, baseURL, model(), gate) },
		prov: prov,
		gateFor: func(spec tasks.SubagentSpec, level core.Level, _ func(string) string) core.Gate {
			return sg.ForSubagent(spec.ID, level, spec.Background, spec.Waiting)
		},
		tokensFor: subagentPool,
		warn: func(s string) {
			if ui != nil {
				ui.Event(tui.EvNotice, map[string]any{"text": s})
			}
		},
		parentExec: parentExec,
	})
}

// subagentRedactor is the parent's redactor, or a wider one when the
// subagent's profile names more variables to redact. The wider one keeps the
// parent's values: a key replaced mid-chat is no longer in auth.json.
func subagentRedactor(snap subagentParent, redactEnv []string) *core.Redactor {
	if len(redactEnv) <= len(snap.cfg.RedactEnv) {
		return snap.red
	}
	red := sessionRedactor(snap.key, snap.auth, redactEnv)
	red.Add(snap.red.Secrets()...)
	return red
}

func buildSubagentFactory(opts subagentBuildOpts) func(tasks.SubagentSpec) (tasks.Subagent, error) {
	return func(spec tasks.SubagentSpec) (tasks.Subagent, error) {
		snap := opts.snap()
		res, err := resolveSubagentProfile(snap, spec.Mode, spec.Background, spec.Profile)
		if err != nil {
			return tasks.Subagent{}, err
		}
		red := subagentRedactor(snap, res.redactEnv)

		childProv := opts.prov
		if res.crossProvider {
			key, _, kerr := settings.ResolveKey(res.provider, os.Getenv, snap.auth)
			if kerr != nil {
				return tasks.Subagent{}, fmt.Errorf("profile %q (%s): %w", res.name, res.provider, kerr)
			}
			childProv, err = newProvider(snap.home, res.api, res.baseURL, key, providers.CacheMode(snap.cfg.PromptCache), red.Redact, opts.warn)
			if err != nil {
				return tasks.Subagent{}, fmt.Errorf("profile %q (%s): %w", res.name, res.provider, err)
			}
		}

		system, childPolicy := buildSubagentContext(snap, res, spec.Mode, spec.Background, red.Redact)
		var sandboxTemp string
		if res.tighterSandbox {
			sb, tmp, sbErr := resolveTighterSandbox(snap, childPolicy, res.sandboxLevel)
			if sbErr != nil {
				return tasks.Subagent{}, fmt.Errorf("profile %q: %w", res.name, sbErr)
			}
			if tmp != "" {
				childPolicy.Sandbox = sb
				sandboxTemp = tmp
			}
		}

		rawLog, err := core.OpenEventLog(spec.EventsPath, nil, red.Redact)
		if err != nil {
			_ = removeSandboxTemp(sandboxTemp)
			return tasks.Subagent{}, err
		}
		var log core.EventLog = rawLog
		if spec.Activity != nil {
			log = spec.Activity.WrapEventLog(rawLog)
		}

		childGuard := snap.guard
		if childGuard == nil && res.webTools && res.guardCfg.GuardModel != "" {
			childGuard, err = buildGuard(snap.home, res.guardCfg, res.merged, snap.auth, red)
			if err != nil {
				return tasks.Subagent{}, errors.Join(fmt.Errorf("profile %q: %w", res.name, err), rawLog.Close(), removeSandboxTemp(sandboxTemp))
			}
		}

		toolset := buildSubagentTools(snap, res, spec.Mode)
		childGate := opts.gateFor(spec, res.approve, red.Redact)
		exec := &core.Executor{
			Reg:          core.NewRegistry(toolset...),
			Policy:       childPolicy,
			Gate:         childGate,
			Log:          log,
			Filter:       red.Filter,
			Redact:       red.Redact,
			Guard:        childGuard,
			GuardActions: res.guardActions && childGuard != nil,
		}
		if spec.Mode == tasks.ModeEdit {
			exec.WritePrecheck = subagentWritePrecheck(childPolicy, snap.memDirs)
			wireSubagentScenario(exec, log, snap.scenario, childPolicy.Env, red.Redact)
			if opts.parentExec != nil {
				exec.Touched = func(tool, path string) {
					if pe := opts.parentExec(); pe != nil && pe.Touched != nil {
						pe.Touched(tool, path)
					}
				}
			}
		}
		if opts.parentExec != nil {
			if pe := opts.parentExec(); pe != nil {
				tainted, heads, _ := pe.TaintSnapshot()
				exec.SeedTaint(tainted, heads)
			}
		}

		reportedProfile := ""
		if !res.sameProfile {
			reportedProfile = res.name
		}
		meta := map[string]any{
			"task_id":    spec.ID,
			"kind":       core.TaskKindSubagent,
			"mode":       spec.Mode,
			"profile":    res.name,
			"background": spec.Background,
		}
		s, err := core.NewSession(core.SessionConfig{
			Provider:        childProv,
			Model:           res.model,
			System:          system,
			Exec:            exec,
			Log:             log,
			UI:              core.NewQuietUI(),
			MaxTurns:        res.maxTurns,
			Meta:            meta,
			MaxOutput:       res.maxOutputTokens,
			ReasoningEffort: res.reasoningEffort,
			Tokens:          opts.tokensFor(),
			WrapUp:          true,
			// Nobody vouches for a subagent's later prompts, and its
			// executor's taint is read when it ends.
			TaintSticky: true,
		})
		if err != nil {
			return tasks.Subagent{}, errors.Join(err, rawLog.Close(), removeSandboxTemp(sandboxTemp))
		}
		return tasks.Subagent{
			Session: s,
			Profile: reportedProfile,
			Model:   res.model,
			Close: func(status string, code int) error {
				return errors.Join(s.Close(status, code), rawLog.Close(), removeSandboxTemp(sandboxTemp))
			},
		}, nil
	}
}

func buildSubagentTools(snap subagentParent, res resolvedSubagentProfile, mode string) []core.Tool {
	toolset := tools.ReadOnly()
	if !snap.readOnly {
		toolset = append(toolset, tools.Shell{})
	}
	if res.webTools {
		toolset = append(toolset, tools.Web(snap.cfg.SearchBaseURL)...)
	}
	if mode == tasks.ModeEdit && !snap.readOnly {
		toolset = append(toolset, tools.Write{}, tools.Edit{})
		if snap.scenario != nil {
			if pt := scenario.NewTool(snap.scenario.Tools, snap.interactive); pt != nil {
				toolset = append(toolset, pt)
			}
		}
	}
	return toolset
}

func subagentWritePrecheck(policy core.ExecPolicy, memDirs memory.Dirs) func(tool, resolved string) error {
	return func(_, resolved string) error {
		if policy.InProfileHome(resolved) {
			return errors.New("subagents cannot write to profile skills or memory")
		}
		if memDirs.Profile != "" && (memory.Within(memDirs.Profile, resolved) || memory.Within(memory.EvalDir(memDirs.Profile), resolved)) {
			return errors.New("subagents cannot write to memory")
		}
		if memDirs.Project != "" && (memory.Within(memDirs.Project, resolved) || memory.Within(memory.EvalDir(memDirs.Project), resolved)) {
			return errors.New("subagents cannot write to memory")
		}
		return nil
	}
}

func wireSubagentScenario(x *core.Executor, log core.EventLog, sc *scenario.Scenario, env []string, redact func(string) string) {
	if sc == nil {
		return
	}
	c := &scenario.EditChecker{
		Checks: sc.EditCheck, Env: tools.ShellEnv(env), Log: log,
		Redact: redact, Run: tools.RunShell, Windows: runtime.GOOS == "windows",
		FoldCase: core.FoldsCase(runtime.GOOS),
	}
	if h := c.Hook(); h != nil {
		x.PostWrite, x.PostWriteMatch = h, c.Matches
	}
}

func resolveTighterSandbox(snap subagentParent, policy core.ExecPolicy, level sandbox.Level) (*sandbox.Session, string, error) {
	if noBackends() {
		res, err := sandbox.Resolve(level, sandbox.Spec{}, nil)
		if err != nil {
			return nil, "", err
		}
		return res.Session, "", nil
	}
	cacheBase, _ := os.UserCacheDir()
	tmp, err := sandbox.PrivateTempDir(cacheBase)
	if err != nil {
		why := strings.TrimPrefix(err.Error(), "sandbox: ")
		if level != sandbox.LevelAuto {
			return nil, "", fmt.Errorf("sandbox %s unavailable: %s", level, why)
		}
		return sandbox.NewSession(level, sandbox.Spec{}, nil, why), "", nil
	}
	userHome, _ := os.UserHomeDir()
	spec, err := sandbox.BuildSpec(sandbox.SpecInput{
		Root: snap.root, Home: userHome, JasHome: snap.home, TempDir: tmp,
		Deny: policy.Deny, Writable: snap.cfg.SandboxWritable, CacheBase: cacheBase,
	})
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, "", fmt.Errorf("sandbox %s unavailable: %w", level, err)
	}
	res, err := sandbox.Resolve(level, spec, backendsFor(spec))
	if err != nil || res.Notice != "" {
		_ = os.RemoveAll(tmp)
		tmp = ""
	}
	if err != nil {
		return nil, "", err
	}
	return res.Session, tmp, nil
}

// subagentPool is a chat subagent's own token budget, tasks.SubagentTokens,
// charging cached and cache-write prompt tokens like jas run's.
func subagentPool() *core.TokenPool {
	return rootPool("subagent", tasks.SubagentTokens)
}
