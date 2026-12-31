package main

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/memory"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/skills"
	"github.com/jasonli0226/jas-agent/tasks"
)

// subagentParent is a thread-safe snapshot of the parent session's live state
// used to validate and build a subagent session without holding envMu across
// I/O or network setup.
type subagentParent struct {
	home, root, today string
	activeProfile     string
	prof              profileState
	provName          string
	baseURL           string
	model             string
	api               string
	cfg               settings.Run
	files             settings.Layers
	layers            settings.Layers
	trusted           bool
	readOnly          bool
	interactive       bool
	level             core.Level
	policy            core.ExecPolicy
	pc                projectContext
	scenario          *scenario.Scenario
	guard             core.Guard
	guardActions      bool
	key               string
	auth              map[string]settings.AuthEntry
	red               *core.Redactor
	memDirs           memory.Dirs
}

// resolvedSubagentProfile is the monotonically clamped config for one
// subagent call.
type resolvedSubagentProfile struct {
	name            string // target profile name (always populated)
	sameProfile     bool   // true when profile was omitted or matches parent
	prof            profileState
	provider        string
	baseURL         string
	model           string
	api             string
	crossProvider   bool
	reasoningEffort string
	approve         core.Level
	sandboxLevel    sandbox.Level
	tighterSandbox  bool
	webTools        bool
	guardActions    bool
	guardCfg        settings.Run
	merged          settings.File
	maxTurns        int
	maxOutputTokens int
	redactEnv       []string
}

// listSubagentProfiles returns every delegatable profile under home, sorted by
// name, skipping profiles that set subagent: false or have a broken chain.
func listSubagentProfiles(home string) []tasks.ProfileSummary {
	names, err := settings.ListProfiles(home)
	if err != nil {
		return nil
	}
	var out []tasks.ProfileSummary
	for _, name := range names {
		links, err := settings.ResolveChain(home, name)
		if err != nil || len(links) == 0 {
			continue
		}
		own := links[len(links)-1].Meta
		if !own.SubagentAllowed() {
			continue
		}
		out = append(out, tasks.ProfileSummary{
			Name:        name,
			Description: own.Description,
			ReadOnly:    settings.ChainReadOnly(links),
		})
	}
	return out
}

// resolveSubagentProfile resolves target profile against parent under
// monotonic attenuation: a subagent may specialize instructions, skills, and
// model, and may tighten safety, but can never loosen parent safety settings.
func resolveSubagentProfile(parent subagentParent, mode string, background bool, profile string) (resolvedSubagentProfile, error) {
	if mode == "" {
		mode = tasks.ModeReadOnly
	}
	if mode != tasks.ModeReadOnly && mode != tasks.ModeEdit {
		return resolvedSubagentProfile{}, fmt.Errorf("invalid mode %q: want %q or %q", mode, tasks.ModeReadOnly, tasks.ModeEdit)
	}
	if background && mode != tasks.ModeReadOnly {
		return resolvedSubagentProfile{}, fmt.Errorf("background subagents must be read_only")
	}
	if parent.readOnly && mode == tasks.ModeEdit {
		return resolvedSubagentProfile{}, fmt.Errorf("parent session is read-only; edit subagents are not allowed")
	}

	parentSb, err := sandbox.ParseLevel(cmp.Or(parent.cfg.Sandbox, string(sandbox.LevelOff)))
	if err != nil {
		parentSb = sandbox.LevelOff
	}

	explicit := strings.TrimSpace(profile)
	if explicit == "" {
		// Check whether the active profile chain itself is marked read_only.
		chain := parent.prof.parts()
		if len(parent.prof.chain) == 0 && parent.home != "" && parent.activeProfile != "" {
			if loaded, _, lerr := loadChain(parent.home, parent.activeProfile); lerr == nil {
				chain = loaded
			}
		}
		if mode == tasks.ModeEdit && partsReadOnly(chain) {
			return resolvedSubagentProfile{}, fmt.Errorf("profile %q is read_only and cannot run in edit mode", parent.activeProfile)
		}
		return resolvedSubagentProfile{
			name:            parent.activeProfile,
			sameProfile:     true,
			prof:            parent.prof,
			provider:        parent.provName,
			baseURL:         parent.baseURL,
			model:           parent.model,
			api:             parent.api,
			reasoningEffort: parent.cfg.ReasoningEffort,
			approve:         parent.level,
			sandboxLevel:    parentSb,
			webTools:        parent.cfg.WebTools,
			guardActions:    parent.guardActions,
			merged:          parent.layers.Merged(),
			maxTurns:        parent.cfg.MaxTurns,
			maxOutputTokens: parent.cfg.MaxOutputTokens,
			redactEnv:       slices.Clone(parent.cfg.RedactEnv),
		}, nil
	}

	if err := settings.ValidProfileName(explicit); err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("invalid profile %q: %w", explicit, err)
	}
	if explicit != settings.DefaultProfile && !profileExists(parent.home, explicit) {
		return resolvedSubagentProfile{}, fmt.Errorf("unknown profile %q", explicit)
	}
	chain, _, err := loadChain(parent.home, explicit)
	if err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	active := chain[len(chain)-1]
	if !active.meta.SubagentAllowed() {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q disallows subagent delegation (subagent: false)", explicit)
	}
	if mode == tasks.ModeEdit && partsReadOnly(chain) {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q is read_only and cannot run in edit mode", explicit)
	}
	if explicit == parent.activeProfile {
		return resolvedSubagentProfile{
			name:            explicit,
			sameProfile:     true,
			prof:            parent.prof,
			provider:        parent.provName,
			baseURL:         parent.baseURL,
			model:           parent.model,
			api:             parent.api,
			reasoningEffort: parent.cfg.ReasoningEffort,
			approve:         parent.level,
			sandboxLevel:    parentSb,
			webTools:        parent.cfg.WebTools,
			guardActions:    parent.guardActions,
			merged:          parent.layers.Merged(),
			maxTurns:        parent.cfg.MaxTurns,
			maxOutputTokens: parent.cfg.MaxOutputTokens,
			redactEnv:       slices.Clone(parent.cfg.RedactEnv),
		}, nil
	}

	targetProf := profileState{
		name: explicit, layer: active.layer, agents: active.agents,
		agentsPath: active.agentsPath, skillsDir: active.skillsDir, chain: chain,
	}
	targetFiles := parent.files.WithProfileChain(targetProf.name, targetProf.layer, targetProf.parentFiles())
	targetLayers, _ := targetFiles.ForProject(parent.trusted)
	eff := settings.Resolve(nil, os.Getenv, targetLayers)
	if err := eff.Validate(); err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	merged := targetLayers.Merged()

	// Provider, base_url, and model inherit from parent's live values unless
	// explicitly set by the target profile's own chain.
	profProvider := chainSetting(targetProf, "provider")
	profBaseURL := chainSetting(targetProf, "base_url")
	profModel := chainSetting(targetProf, "model")
	profEffort := chainSetting(targetProf, "reasoning_effort")

	baseProv, baseURL, modelRef := parent.provName, parent.baseURL, parent.model
	if profProvider != "" {
		if !knownMergedProvider(merged, profProvider) {
			return resolvedSubagentProfile{}, fmt.Errorf("profile %q: unknown provider %q", explicit, profProvider)
		}
		baseProv = profProvider
		baseURL = profBaseURL // empty lets ResolveModel pick the provider's configured/preset URL
	} else if profBaseURL != "" {
		baseURL = profBaseURL
	}
	if profModel != "" {
		modelRef = profModel
	}
	resProv, resBaseURL, resModel, err := merged.ResolveModel(modelRef, baseProv, baseURL)
	if err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	if resModel == "" {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: missing model", explicit)
	}
	if resBaseURL == "" {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: missing base_url for provider %q", explicit, resProv)
	}
	resAPI := merged.ProviderAPI(resProv)
	crossProvider := resProv != parent.provName || !sameEndpointURL(resBaseURL, parent.baseURL)

	effort := parent.cfg.ReasoningEffort
	if profEffort != "" {
		effort = profEffort
	}

	profLevel, err := core.ParseLevel(eff.SessionApprove())
	if err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	effectiveApprove := max(parent.level, profLevel)

	sbRun, err := eff.SandboxRun()
	if err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	profSb, err := sandbox.ParseLevel(sbRun.Sandbox)
	if err != nil {
		return resolvedSubagentProfile{}, fmt.Errorf("profile %q: %w", explicit, err)
	}
	effectiveSb := maxSandboxLevel(parentSb, profSb)

	profWeb := eff["web_tools"].Raw == "true"
	webTools := parent.cfg.WebTools && profWeb

	profMaxTurns, _ := strconv.Atoi(eff["max_turns"].Raw)
	profMaxOutput, _ := strconv.Atoi(eff["max_output_tokens"].Raw)
	profGuardActions := eff["guard_actions"].Raw == "true"

	guardCfg := settings.Run{
		Provider:           resProv,
		BaseURL:            resBaseURL,
		GuardModel:         strings.TrimSpace(eff["guard_model"].Raw),
		GuardAPI:           eff["guard_api"].Raw,
		GuardFallbackModel: strings.TrimSpace(eff["guard_fallback_model"].Raw),
	}
	guardCfg.GuardDenyAt, _ = strconv.ParseFloat(eff["guard_deny_at"].Raw, 64)
	guardCfg.GuardAllowBelow, _ = strconv.ParseFloat(eff["guard_allow_below"].Raw, 64)
	guardCfg.GuardTimeout, _ = time.ParseDuration(eff["guard_timeout"].Raw)

	return resolvedSubagentProfile{
		name:            explicit,
		sameProfile:     false,
		prof:            targetProf,
		provider:        resProv,
		baseURL:         resBaseURL,
		model:           resModel,
		api:             resAPI,
		crossProvider:   crossProvider,
		reasoningEffort: effort,
		approve:         effectiveApprove,
		sandboxLevel:    effectiveSb,
		tighterSandbox:  sandboxRank(effectiveSb) > sandboxRank(parentSb),
		webTools:        webTools,
		guardActions:    parent.guardActions || profGuardActions,
		guardCfg:        guardCfg,
		merged:          merged,
		maxTurns:        minPos(parent.cfg.MaxTurns, profMaxTurns),
		maxOutputTokens: minPos(parent.cfg.MaxOutputTokens, profMaxOutput),
		redactEnv:       mergeStrings(parent.cfg.RedactEnv, eff.RedactEnv()),
	}, nil
}

// buildSubagentContext builds the system prompt and skill read roots for a
// subagent running on targetProf, excluding memory write instructions.
func buildSubagentContext(parent subagentParent, res resolvedSubagentProfile, mode string, background bool, redact func(string) string) (system string, childPolicy core.ExecPolicy) {
	childPolicy = parent.policy
	childPolicy.Stamps = core.NewFileStamps()
	// Subagents never get profile-home or memory write lifts.
	childPolicy.JasHome = ""
	childPolicy.ProfileMemory = ""

	brief := subagentBrief(mode, background, parent.readOnly)
	if res.sameProfile {
		base := withoutMemory(parent.pc).system
		// Keep parent's skill read roots without any profile memory dir.
		childPolicy.ReadRoots = dropDir(parent.policy.ReadRoots, parent.memDirs.Profile)
		return core.BuildSystem(base, parent.today, brief), childPolicy
	}

	childPolicy.ProfileSkills = filepath.Join(settings.ProfileDir(parent.home, res.prof.name), "skills")
	childPolicy.InheritedSkills = res.prof.inheritedSkillDirs()
	userSkills, _, _ := discoverUserSkills(childPolicy, parent.home, res.prof)

	mergedSkills := userSkills
	if parent.pc.trusted && len(parent.pc.projectSkills) > 0 {
		mergedSkills, _ = skills.Merge(parent.pc.projectSkills, userSkills)
	}
	catHome := catalogHome()
	kept, _ := skills.Fit(mergedSkills, skills.MaxCatalogBytes, catHome)
	_, skillDirs := listedSkills(kept)
	childPolicy.ReadRoots = skillDirs

	profileInstructions := profileAgentsText(res.prof, redact)
	orientation := ""
	if parent.pc.trusted && parent.scenario != nil {
		orientation = redact(core.Sanitize(parent.scenario.Summary()))
	}
	base := core.BuildSystem(
		core.BasePrompt,
		redact(skills.Catalog(kept, catHome)),
		profileInstructions,
		parent.pc.instructions,
		orientation,
	)
	return core.BuildSystem(base, parent.today, brief), childPolicy
}

func subagentBrief(mode string, background, parentReadOnly bool) string {
	switch {
	case mode == tasks.ModeEdit:
		return "You are an edit subagent started from the parent session. Complete the bounded task using the available tools, including write, edit, and shell. You cannot spawn nested subagents or write to profile skills or memory. End with a concise, self-contained summary of the changes made and verification run; your final message is returned directly to the parent agent."
	case parentReadOnly:
		return "You are a read-only subagent started from a read-only parent session. Complete the task using read-only tools (no shell, write, or edit). Do not create, edit or delete files. You cannot spawn nested subagents or write memory. End with a self-contained report; your final message is returned directly to the parent agent."
	case background:
		return "You are a background read-only subagent started from the parent session. Research the question you are given using read-only tools. Do not create, edit or delete files. You cannot spawn nested subagents or write memory. End with a self-contained report that answers the question; it is delivered to the parent agent when you finish."
	default:
		return "You are a read-only subagent started from the parent session. Complete the task using read-only tools. Do not create, edit or delete files. You cannot spawn nested subagents or write memory. End with a self-contained report; your final message is returned directly to the parent agent."
	}
}

func partsReadOnly(parts []profilePart) bool {
	for _, p := range parts {
		if p.meta.ReadOnly {
			return true
		}
	}
	return false
}

// chainSetting returns the first non-empty value for key in ps's own profile
// or its ancestors (nearest first), ignoring global/project/local layers.
func chainSetting(ps profileState, key string) string {
	if v := strings.TrimSpace(ps.layer.Values[key]); v != "" {
		return v
	}
	for _, anc := range ps.ancestors() {
		if v := strings.TrimSpace(anc.layer.Values[key]); v != "" {
			return v
		}
	}
	return ""
}

func knownMergedProvider(f settings.File, name string) bool {
	if _, ok := f.Providers[name]; ok {
		return true
	}
	_, ok := settings.LookupPreset(name)
	return ok
}

func sameEndpointURL(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func sandboxRank(l sandbox.Level) int {
	switch l {
	case sandbox.LevelAuto:
		return 1
	case sandbox.LevelRequired:
		return 2
	case sandbox.LevelStrict:
		return 3
	default:
		return 0
	}
}

func maxSandboxLevel(a, b sandbox.Level) sandbox.Level {
	if sandboxRank(b) > sandboxRank(a) {
		return b
	}
	return a
}

func minPos(a, b int) int {
	switch {
	case a > 0 && b > 0:
		return min(a, b)
	case a > 0:
		return a
	default:
		return b
	}
}

func mergeStrings(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func dropDir(dirs []string, drop string) []string {
	if drop == "" {
		return slices.Clone(dirs)
	}
	dropClean := filepath.Clean(drop)
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if filepath.Clean(d) == dropClean {
			continue
		}
		out = append(out, d)
	}
	return out
}
