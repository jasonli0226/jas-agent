package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/skills"
	"github.com/jasonli0226/jas-agent/tui"
)

// Models offers the configured model (bare or qualified), the models with
// stored overrides, the context-window catalog qualified by its provider,
// and every other configured provider's current model.
func (b *chatBackend) Models() []string {
	var names []string
	for _, m := range append(b.e.layers.ModelNames(), b.e.cfg.Model) {
		names = append(names, b.qualified(m))
	}
	if b.e.cfg.Provider == settings.ProviderOpenRouter {
		for _, id := range settings.CatalogModels() {
			names = append(names, b.qualified(id))
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// qualified prefixes model with its provider unless it already names one.
// The legacy custom default is left bare: "custom/…" names no endpoint.
func (b *chatBackend) qualified(model string) string {
	merged := b.e.layers.Merged()
	if _, _, ok := settings.SplitModelRef(model, func(n string) bool { return merged.Addressable(n, b.e.cfg.Provider) }); ok {
		return model
	}
	if b.e.cfg.Provider != "" && b.e.cfg.Provider != settings.ProviderCustom {
		return b.e.cfg.Provider + "/" + model
	}
	return model
}

// ProviderOf names the provider a model reference resolves to: for the
// picker's cross-provider refusal. Bare ids resolve to the default provider.
func (b *chatBackend) ProviderOf(model string) string {
	name, _, _, err := b.providerFor(model)
	if err != nil {
		return ""
	}
	return name
}

// BareModel resolves a model reference to the bare id on the provider it
// names; a ref with no known provider is a bare id itself (OpenRouter ids
// carry slashes). Unresolvable refs come back unchanged, so a bad switch
// fails at the provider instead of silently here.
func (b *chatBackend) BareModel(ref string) string {
	_, _, bare, err := b.providerFor(ref)
	if err != nil {
		return ref
	}
	return bare
}

// Window is model's context window, DefaultContextWindow (known=false)
// when neither the catalog nor models.<name>.context_window has it.
func (b *chatBackend) Window(model string) (int, bool) {
	return b.e.window(model)
}

// SetDefaultModel stores model as the default in the global config.json, so a
// new jas starts on it. The picked reference is stored verbatim: a qualified
// one ("vllm/qwen3") keeps naming its provider, a bare id stays on the default.
func (b *chatBackend) SetDefaultModel(model string) error {
	if err := b.writeSetting(settings.ScopeGlobal, "model", model); err != nil {
		return err
	}
	// Keep the reference the user picked (e.g. "openrouter/gpt-5.2"), not the
	// bare id Build resolves for the wire.
	b.envMu.Lock()
	b.e.cfg.Model = model
	b.envMu.Unlock()
	return nil
}

// DefaultSettingsScope is the write scope /settings uses when none is given:
// global, like jas config set, so a choice follows the user to every project.
func (b *chatBackend) DefaultSettingsScope() string {
	return string(settings.ScopeGlobal)
}

// modelWindowSummary describes the models.<name>.context_window lines.
const modelWindowSummary = "context window for a model the catalog does not know"

// ListSettings returns every plain key's effective value and source, basic
// keys first and the rest in settings.Groups order, then model overrides,
// for /settings.
func (b *chatBackend) ListSettings() []tui.SettingLine {
	eff := settings.Resolve(b.e.flags, os.Getenv, b.e.layers)
	var out []tui.SettingLine
	for _, k := range settings.KeysBasicFirst() {
		out = append(out, settingLine(k, eff[k.Name]))
	}
	for _, n := range b.e.layers.ModelNames() {
		w, src, ok := b.e.layers.ModelSource(n)
		if !ok {
			continue
		}
		out = append(out, tui.SettingLine{
			Key: "models." + n + ".context_window", Value: fmt.Sprintf("%d", w), Source: string(src),
			Group: settings.GroupModel, Summary: modelWindowSummary,
		})
	}
	return out
}

func settingLine(k settings.KeySpec, v settings.Value) tui.SettingLine {
	raw := v.Raw
	if raw == "" {
		raw = "(not set)"
	}
	return tui.SettingLine{Key: k.Name, Value: raw, Source: string(v.Source), Options: k.Options,
		Group: k.Group, Summary: k.Summary, Basic: k.Basic}
}

// GetSetting returns one effective setting (plain key or models.*).
func (b *chatBackend) GetSetting(key string) (tui.SettingLine, error) {
	if spec, plain := settings.LookupKey(key); plain {
		return settingLine(spec, settings.Resolve(b.e.flags, os.Getenv, b.e.layers)[key]), nil
	}
	name, ok := modelKeyName(key)
	if !ok {
		return tui.SettingLine{}, fmt.Errorf("unknown setting %q", key)
	}
	w, src, found := b.e.layers.ModelSource(name)
	if !found {
		return tui.SettingLine{}, fmt.Errorf("%s is not set", key)
	}
	return tui.SettingLine{Key: key, Value: fmt.Sprintf("%d", w), Source: string(src),
		Group: settings.GroupModel, Summary: modelWindowSummary}, nil
}

func modelKeyName(key string) (string, bool) {
	const prefix, suffix = "models.", ".context_window"
	if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, suffix) {
		return "", false
	}
	name := strings.TrimSuffix(strings.TrimPrefix(key, prefix), suffix)
	return name, name != ""
}

// SetSetting writes key=value to scope (global|profile|project|local) and refreshes
// the effective Run config. Empty scope uses DefaultSettingsScope.
func (b *chatBackend) SetSetting(scope, key, value string) error {
	s, err := parseWriteScope(scope, b.DefaultSettingsScope())
	if err != nil {
		return err
	}
	return b.writeSetting(s, key, value)
}

// UnsetSetting removes key from scope and refreshes the effective Run config.
func (b *chatBackend) UnsetSetting(scope, key string) error {
	s, err := parseWriteScope(scope, b.DefaultSettingsScope())
	if err != nil {
		return err
	}
	return b.unsetSetting(s, key)
}

// SettingNote is what the confirmation of a write of key=value to scope
// adds: the parent profile it overrides or reveals (see inheritedNote) and
// the narrower layer that still wins (see overrideNote).
func (b *chatBackend) SettingNote(scope, key, value string, unset bool) string {
	s, err := parseWriteScope(scope, b.DefaultSettingsScope())
	if err != nil {
		return ""
	}
	note := inheritedNote(b.e.files, s, key, unset)
	if line, err := b.GetSetting(key); err == nil {
		note += overrideNote(settings.Value{Raw: line.Value, Source: settings.Source(line.Source)}, s, key, value, unset, b.e.activeProfile())
	}
	return note
}

// sourceRank orders sources from the narrowest (a flag) to the widest (the
// default), as Resolve applies them; every profile in the chain shares a
// rank, since a write to the active profile overrides its parents.
func sourceRank(src settings.Source) int {
	switch {
	case src == settings.SourceFlag:
		return 0
	case strings.HasPrefix(string(src), "env "):
		return 1
	case src == settings.SourceLocal:
		return 2
	case src == settings.SourceProject:
		return 3
	case strings.HasPrefix(string(src), "profile config"):
		return 4
	case src == settings.SourceFile:
		return 5
	}
	return 6
}

// scopeSource is the source a value written to scope reports.
var scopeSource = map[settings.Scope]settings.Source{
	settings.ScopeLocal:   settings.SourceLocal,
	settings.ScopeProject: settings.SourceProject,
	settings.ScopeProfile: settings.ProfileSource(""),
	settings.ScopeGlobal:  settings.SourceFile,
}

// scopeFlag is the /settings flag that writes the layer src names.
func scopeFlag(src settings.Source) string {
	switch sourceRank(src) {
	case 2:
		return "local"
	case 3:
		return "project"
	case 4:
		return "in-profile"
	}
	return ""
}

// overrideNote is the clause a write of key=value (or an unset of key) to
// scope adds when eff, the effective value after it, comes from a narrower
// layer: the change is stored but not what this session uses. active is the
// chat's profile: --in-profile writes only its config.json, so an unset there
// cannot remove a value a parent profile sets. A union key gets no note: its
// layers add up.
func overrideNote(eff settings.Value, scope settings.Scope, key, value string, unset bool, active string) string {
	if isUnionKey(key) || sourceRank(eff.Source) >= sourceRank(scopeSource[scope]) {
		return ""
	}
	flag := scopeFlag(eff.Source)
	if unset {
		note := " — " + string(eff.Source) + " still sets it here"
		if flag == "in-profile" && eff.Source != settings.ProfileSource(active) {
			flag = ""
		}
		if flag != "" {
			note += fmt.Sprintf("; /settings --%s unset %s to remove it there", flag, key)
		}
		return note
	}
	note := " — " + string(eff.Source) + " overrides it here"
	if flag != "" {
		note += fmt.Sprintf("; /settings --%s %s %s to change it there", flag, key, value)
	}
	return note
}

func isUnionKey(key string) bool {
	k, ok := settings.LookupKey(key)
	return ok && k.Union
}

func parseWriteScope(scope, def string) (settings.Scope, error) {
	if scope == "" {
		scope = def
	}
	return settings.ParseScope(scope)
}

func (b *chatBackend) writeSetting(scope settings.Scope, key, value string) error {
	if err := settings.CheckWriteScope(key, scope); err != nil {
		return err
	}
	return b.changeSetting(scope, func(f settings.File) (settings.File, error) { return f.Set(key, value) })
}

func (b *chatBackend) unsetSetting(scope settings.Scope, key string) error {
	return b.changeSetting(scope, func(f settings.File) (settings.File, error) { return f.Unset(key) })
}

// changeSetting applies change to scope's file, saves it and recomputes the
// effective settings. The profile scope is the chat's active profile's
// config.json (as `jas config --in-profile` writes it): outside the project,
// so it needs no project trust and has no trust bundle to refresh.
func (b *chatBackend) changeSetting(scope settings.Scope, change func(settings.File) (settings.File, error)) error {
	e := b.e
	path, err := scope.PathFor(e.home, e.root, e.activeProfile())
	if err != nil {
		return err
	}
	if err := e.projectWritable(scope); err != nil {
		return err
	}
	next, err := change(e.files.File(scope))
	if err != nil {
		return err
	}
	if scope == settings.ScopeProfile {
		err = next.Save(path)
	} else {
		err = saveSettingsFile(e.root, e.startDir(), e.home, scope, path, next)
	}
	if err != nil {
		return err
	}
	b.envMu.Lock()
	defer b.envMu.Unlock()
	e.setFile(scope, next)
	return b.reconfigure()
}

// reconfigure rebuilds e.cfg, and the exec policy's settings-driven fields,
// from flags + env + layers after a settings write. Sessions copy both at
// start, so the change reaches the next /new. The caller holds envMu.
func (b *chatBackend) reconfigure() error {
	cfg, err := settings.Resolve(b.e.flags, os.Getenv, b.e.layers).Build()
	if err != nil {
		return err
	}
	level, err := core.ParseLevel(cfg.Approve)
	if err != nil {
		return err
	}
	g, err := buildGuard(b.e.home, cfg, b.e.layers.Merged(), b.e.auth, b.e.red)
	if err != nil {
		return err
	}
	b.e.cfg, b.e.level, b.e.guard = cfg, level, g
	b.e.policy.MaxOutput, b.e.policy.RedactSkip = cfg.MaxToolOutput, cfg.RedactSkipPaths
	return nil
}

// SkillNames lists every skill the user can invoke, including those hidden
// from the model.
func (b *chatBackend) SkillNames() []string {
	names := make([]string, 0, len(b.e.pc.skills))
	for _, s := range b.e.pc.skills {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	return names
}

// ContextFiles lists the context file and project skills that were offered
// to this session; Loaded is the trust decision.
func (b *chatBackend) ContextFiles() []tui.ContextFile {
	files := make([]tui.ContextFile, len(b.e.pc.files))
	for i, f := range b.e.pc.files {
		files[i] = tui.ContextFile{Path: f.Path, Loaded: f.Loaded}
	}
	return files
}

// SkillFiles maps each skill's SKILL.md path to its name, so the chat can
// show the model loading one as a skill row.
func (b *chatBackend) SkillFiles() map[string]string {
	home := catalogHome()
	files := make(map[string]string, 2*len(b.e.pc.skills))
	for _, s := range b.e.pc.skills {
		files[s.Location] = s.Name
		files[skills.DisplayPath(s.Location, home)] = s.Name // the catalog's ~/ form
	}
	return files
}

// SkillPrompt is the user message that invokes skill name with text.
func (b *chatBackend) SkillPrompt(name, text string) (string, bool) {
	return b.e.skillPrompt(name, text)
}

// skillPrompt is the user message for /skill:<name> [text], in the chat and
// in jas run.
func (e *env) skillPrompt(name, text string) (string, bool) {
	i := slices.IndexFunc(e.pc.skills, func(s skills.Skill) bool { return s.Name == name })
	if i < 0 {
		return "", false
	}
	s := e.pc.skills[i]
	p := fmt.Sprintf("Use the \"%s\" skill for this request. Its instructions (%s):\n\n%s", s.Name, skills.DisplayPath(s.Location, catalogHome()), strings.TrimSpace(string(s.Content)))
	if text = strings.TrimSpace(text); text != "" {
		p += "\n\n" + text
	}
	return e.red.Redact(p), true
}

// runPrompt expands a leading /skill:<name> in a jas run task; an unknown
// name is a usage error rather than literal text sent to the model.
func (e *env) runPrompt(task string) (string, error) {
	rest, ok := strings.CutPrefix(task, "/skill:")
	if !ok {
		return task, nil
	}
	name, text := rest, ""
	if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
		name, text = rest[:i], rest[i:]
	}
	p, ok := e.skillPrompt(name, text)
	if !ok {
		names := make([]string, 0, len(e.pc.skills))
		for _, s := range e.pc.skills {
			names = append(names, s.Name)
		}
		return "", usageErr("unknown skill %q (skills: %s)", name, strings.Join(names, ", "))
	}
	return p, nil
}
