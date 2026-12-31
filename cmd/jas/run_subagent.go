package main

import (
	"path/filepath"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tasks"
)

// runParentSnapshot captures the immutable parent state of a jas run session
// for subagent validation and construction.
func runParentSnapshot(e *env, ra runArgs) subagentParent {
	return subagentParent{
		home:          e.home,
		root:          e.root,
		today:         e.today,
		activeProfile: e.activeProfile(),
		prof:          e.prof,
		provName:      e.cfg.Provider,
		baseURL:       e.cfg.BaseURL,
		model:         e.cfg.Model,
		api:           e.cfg.API,
		cfg:           e.cfg,
		files:         e.files,
		layers:        e.layers,
		trusted:       e.settingsTrusted,
		readOnly:      ra.readOnly,
		interactive:   e.interactive,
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
}

// runSubagentPool returns a subagent's token pool for jas run: chained to the
// run's --max-tokens pool (inheriting its root cache weights) when set, else
// a standalone subagentPool.
func runSubagentPool(parent *core.TokenPool) *core.TokenPool {
	if parent != nil {
		return core.NewTokenPool("subagent", tasks.SubagentTokens, parent)
	}
	return subagentPool()
}

// newRunSubagents builds the foreground-only tasks.Manager for jas run --subagents.
func newRunSubagents(
	e *env,
	ra runArgs,
	logPath string,
	log core.EventLog,
	policy core.ExecPolicy,
	approver *core.Approver,
	parentPool *core.TokenPool,
	replayed *core.ReplayState,
	parentExec func() *core.Executor,
) *tasks.Manager {
	snap := runParentSnapshot(e, ra)
	snapFn := func() subagentParent { return snap }
	homeFn := func() string { return snap.home }

	nextID := 1
	var known []core.TaskEvent
	if replayed != nil {
		nextID = replayed.MaxTaskID + 1
		known = replayed.TaskEvents
	}

	return tasks.New(tasks.Config{
		Dir:    filepath.Join(filepath.Dir(logPath), tasksDir),
		Policy: policy,
		Log:    log,
		NextID: nextID,
		Known:  known,
		Redact: e.red.Redact,
		Subagent: buildSubagentFactory(subagentBuildOpts{
			snap: snapFn,
			prov: e.provider,
			gateFor: func(_ tasks.SubagentSpec, level core.Level, redact func(string) string) core.Gate {
				return approver.WithMinLevel(level, redact)
			},
			tokensFor:  func() *core.TokenPool { return runSubagentPool(parentPool) },
			warn:       e.warn,
			parentExec: parentExec,
		}),
		SubagentPolicy: makeSubagentPolicy(snapFn, homeFn, true),
	})
}
