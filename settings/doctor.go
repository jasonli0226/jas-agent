package settings

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// FindingLevel grades a jas config doctor finding.
type FindingLevel string

const (
	LevelFail FindingLevel = "fail" // the next session cannot work
	LevelWarn FindingLevel = "warn" // something is ignored
	LevelInfo FindingLevel = "info"
)

// Finding is one jas config doctor line. Message never carries a setting's
// value: a value can be a secret pasted into the wrong key.
type Finding struct {
	Level   FindingLevel `json:"level"`
	Key     string       `json:"key"`
	File    string       `json:"file"`
	Message string       `json:"message"`
	Fix     string       `json:"fix"`
}

// DoctorFile is one config file as written. Profile names the profile a
// ScopeProfile file belongs to; Parent marks an ancestor of the active one.
type DoctorFile struct {
	Scope   Scope
	Profile string
	Parent  bool
	Path    string
	File    File
}

// DoctorInput is what Doctor checks. Files run lowest precedence first;
// Layers is the same files assembled, for the checks on resolved values.
// Incomplete marks Layers as missing a layer a session would read (a
// profile that does not load), which skips those checks.
type DoctorInput struct {
	Files      []DoctorFile
	Trusted    bool
	HasProject bool
	Env        func(string) string
	Auth       map[string]AuthEntry
	Layers     Layers
	Incomplete bool
}

// RetiredKeys were settings once; a stored value is ignored.
var RetiredKeys = []string{"farm_bell", "cached_token_weight", "cache_write_weight"}

const schemaKey = "$schema"

// Doctor reports broken or ignored configuration using the same rules a
// session applies. It reads nothing and never fails.
func Doctor(in DoctorInput) []Finding {
	var out []Finding
	if !in.Trusted && in.HasProject {
		out = append(out, Finding{Level: LevelInfo,
			Message: "project and local config apply only once the project is trusted: the next chat asks; jas run needs --trust-project"})
	}
	for _, df := range in.Files {
		out = append(out, checkFile(df)...)
	}
	out = append(out, checkEnv(in.Env)...)
	return append(out, checkResolved(in)...)
}

// checkResolved checks the values a trusted session would resolve, so an
// untrusted project's mistakes show before the trust prompt. A value invalid
// on its own (the file or env check reported it) and a broken guard rule are
// set back to their defaults for the endpoint checks, so one run shows every
// problem; an invalid endpoint key skips those checks instead.
func checkResolved(in DoctorInput) []Finding {
	if in.Incomplete {
		return nil
	}
	layers, _ := in.Layers.ForProject(true)
	e := Resolve(nil, in.Env, layers)
	defaults := Resolve(nil, func(string) string { return "" }, Layers{})
	probe := maps.Clone(e)
	for _, k := range Keys {
		if e.validateKey(k) == nil {
			continue
		}
		if k.Name == "provider" || k.Name == "model" || k.Name == "base_url" {
			return nil
		}
		probe[k.Name] = defaults[k.Name]
	}
	var out []Finding
	for _, p := range guardProblems(probe) {
		key := p.Key
		if key == "guard_deny_at" && probe[key].Source == SourceDefault {
			key = "guard_allow_below"
		}
		out = append(out, Finding{Level: LevelFail, Key: key, File: string(probe[key].Source), Message: p.Rule})
	}
	if len(out) > 0 {
		for _, k := range Keys {
			if strings.HasPrefix(k.Name, "guard_") {
				probe[k.Name] = defaults[k.Name]
			}
		}
	}
	out = append(out, webExposure(e)...)
	run, err := probe.Build()
	switch {
	case errors.Is(err, ErrNoModel):
		return append(out, Finding{Level: LevelFail, Key: "model", Message: "no model is set",
			Fix: "jas config init (or jas config set model <id>)"})
	case errors.Is(err, ErrNoBaseURL):
		return append(out, Finding{Level: LevelFail, Key: "base_url", Message: "no endpoint: neither a provider preset nor base_url is set",
			Fix: "jas config set provider openrouter"})
	case err != nil:
		return append(out, Finding{Level: LevelFail, Key: "provider", Message: "provider and model do not resolve to an endpoint",
			Fix: "jas config list"})
	}
	if _, _, err := ResolveKey(run.Provider, in.Env, in.Auth); err != nil {
		msg := "no API key found for this provider"
		if strings.TrimPrefix(in.Auth[run.Provider].Env, "$") != "" {
			msg = "auth.json refers to an environment variable that is not set"
		}
		out = append(out, Finding{Level: LevelFail, Key: "provider", File: "auth.json", Message: msg,
			Fix: "jas auth add " + run.Provider})
	}
	if window, known := ContextWindow(run.Model, layers.ContextOverrides()); !known {
		out = append(out, Finding{Level: LevelWarn, Key: "model", File: string(e["model"].Source),
			Message: fmt.Sprintf("unknown context window for this model; jas assumes %d tokens", window),
			Fix:     "jas config set models.<id>.context_window <tokens> (id: jas config get model)"})
	}
	return out
}

// webExposure notes valid setups that leave a session open to injected web
// content. approve=never with sandbox=off is the default, so it is reported
// only with web tools on, where never must have been set explicitly.
func webExposure(e Effective) []Finding {
	if e["web_tools"].Raw != "true" {
		return nil
	}
	var out []Finding
	if e.SessionApprove() == "never" && e["sandbox"].Raw == "off" {
		out = append(out, Finding{Level: LevelInfo, Key: "sandbox", File: string(e["sandbox"].Source),
			Message: "web tools are on and shell commands run unasked and unconfined, so a web page can steer them",
			Fix:     "jas config set sandbox auto (or jas config set approve shell)"})
	}
	if strings.TrimSpace(e["guard_model"].Raw) == "" {
		out = append(out, Finding{Level: LevelInfo, Key: "guard_model", File: string(e["guard_model"].Source),
			Message: "web tools are on and no guard checks fetched pages for prompt injection",
			Fix:     "jas config set guard_model <provider>/<model> (manual: Guard)"})
	}
	return out
}

func checkFile(df DoctorFile) []Finding {
	var out []Finding
	add := func(level FindingLevel, key, msg, fix string) {
		out = append(out, Finding{Level: level, Key: key, File: df.Path, Message: msg, Fix: fix})
	}
	keys := make([]string, 0, len(df.File.Values))
	for k := range df.File.Values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		value := df.File.Values[key]
		spec, known := LookupKey(key)
		switch {
		case key == schemaKey:
		case slices.Contains(RetiredKeys, key):
			add(LevelInfo, key, "retired setting, ignored", unsetFix(df, key))
		case !known:
			msg := "unknown setting, ignored"
			if s := didYouMean(key); s != "" {
				msg += fmt.Sprintf(`; did you mean %q?`, s)
			}
			add(LevelWarn, key, msg, unsetFix(df, key))
		case ignoredReason(df, key, value) != "":
			add(LevelWarn, key, "ignored here: "+ignoredReason(df, key, value), unsetFix(df, key))
		case value != "" && spec.Validate != nil && spec.Validate(value) != nil:
			add(LevelFail, key, invalidMessage(key, spec.Validate(value)), unsetFix(df, key))
		}
	}
	for _, name := range df.File.ModelNames() {
		if df.File.Models[name].ContextWindow <= 0 {
			key := modelsPrefix + name + contextWindow
			add(LevelFail, key, "invalid value for "+key+" (want a positive integer)", unsetFix(df, key))
		}
	}
	names := make([]string, 0, len(df.File.Providers))
	for n := range df.File.Providers {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, name := range names {
		p := df.File.Providers[name]
		for _, key := range providerEntryKeys(name, p) {
			if why := ignoredReason(df, key, ""); why != "" {
				add(LevelWarn, key, "ignored here: "+why, unsetFix(df, key))
				continue
			}
			if err := checkProviderField(name, key, p); err != nil {
				add(LevelFail, key, invalidMessage(key, err), unsetFix(df, key))
			}
		}
	}
	return out
}

func checkProviderField(name, key string, p ProviderEntry) error {
	if err := ValidProviderName(name); err != nil {
		return err
	}
	if strings.HasSuffix(key, apiSuffix) {
		return ValidAPI(p.API)
	}
	return validURL(p.BaseURL)
}

// ignoredReason is why a session drops key from df's file, "" when it applies.
func ignoredReason(df DoctorFile, key, value string) string {
	switch df.Scope {
	case ScopeProject, ScopeLocal:
		return projectIgnoreReason(key, value)
	case ScopeProfile:
		if UserOnly(key) || slices.Contains(profileForbiddenKeys, key) {
			return "a profile cannot set endpoints, the provider or the profile"
		}
	}
	return ""
}

func checkEnv(env func(string) string) []Finding {
	var out []Finding
	for _, k := range Keys {
		name := k.EnvName()
		v := env(name)
		if v == "" || k.Validate == nil {
			continue
		}
		if err := k.Validate(v); err != nil {
			out = append(out, Finding{Level: LevelFail, Key: k.Name, File: string(envSource(name)),
				Message: invalidMessage(k.Name, err), Fix: "unset " + name})
		}
	}
	return out
}

// invalidMessage names key and, when the validator says it, what is wanted.
// The text after "want" lists options or a shape, never the value.
func invalidMessage(key string, err error) string {
	msg := "invalid value for " + key
	if _, want, ok := strings.Cut(err.Error(), ": want "); ok {
		msg += " (want " + want + ")"
	}
	return msg
}

// unsetFix is the command that removes key from df's file.
func unsetFix(df DoctorFile, key string) string {
	switch df.Scope {
	case ScopeProfile:
		if df.Parent {
			return fmt.Sprintf("JAS_PROFILE=%s jas config unset --in-profile %s", df.Profile, key)
		}
		return "jas config unset --in-profile " + key
	case ScopeProject, ScopeLocal:
		return fmt.Sprintf("jas config unset --%s %s", df.Scope, key)
	}
	return "jas config unset " + key
}

const (
	suggestMaxDistance = 2
	suggestMinLen      = 4
)

// didYouMean is the setting nearest to key, or "" when none is close.
func didYouMean(key string) string {
	if len(key) < suggestMinLen {
		return ""
	}
	best, bestD := "", suggestMaxDistance+1
	for _, k := range Keys {
		if d := levenshtein(key, k.Name); d < bestD {
			best, bestD = k.Name, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
