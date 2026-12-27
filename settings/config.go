package settings

import (
	"fmt"
	"strconv"
	"strings"
)

// Source says which layer supplied a value.
type Source string

const (
	SourceFlag    Source = "flag"
	SourceFile    Source = "global config"
	SourceDefault Source = "default"
)

func envSource(name string) Source { return Source("env " + name) }

// Value is one resolved setting.
type Value struct {
	Raw    string
	Source Source
}

// Effective is the resolved value of every key.
type Effective map[string]Value

// Resolve merges layers: flag > env > local > project > profile > parents > global > default.
// The profile key skips the profile layer (a profile cannot choose itself).
// An empty string counts as unset in every layer. Stored named providers are
// exposed as "providers.<name>.base_url" keys for Build (local > project > global).
func Resolve(flags map[string]string, env func(string) string, layers Layers) Effective {
	out := Effective{}
	for _, k := range Keys {
		switch {
		case k.Union:
			if raw, src := union(env(k.EnvName()), envSource(k.EnvName()), layers, k.Name); raw != "" {
				out[k.Name] = Value{raw, src}
			} else {
				out[k.Name] = Value{k.Default, SourceDefault}
			}
		case flags[k.Name] != "":
			out[k.Name] = Value{flags[k.Name], SourceFlag}
		case env(k.EnvName()) != "":
			out[k.Name] = Value{env(k.EnvName()), envSource(k.EnvName())}
		default:
			var profile []candidate
			if k.Name != "profile" {
				profile = layers.profileValues(k.Name)
			}
			raw, src := pick(layers.Local.Values[k.Name], layers.Project.Values[k.Name], profile, layers.Global.Values[k.Name])
			if raw == "" {
				out[k.Name] = Value{k.Default, SourceDefault}
			} else {
				out[k.Name] = Value{raw, src}
			}
		}
	}
	// Providers: overlay global → profile → project → local so the most specific wins.
	type pe struct {
		entry ProviderEntry
		src   Source
	}
	providers := map[string]pe{}
	for _, l := range []struct {
		f   File
		src Source
	}{{layers.Global, SourceFile}, {layers.Profile, ProfileSource(layers.ProfileName)}, {layers.Project, SourceProject}, {layers.Local, SourceLocal}} {
		for name, p := range l.f.Providers {
			providers[name] = pe{p, l.src}
		}
	}
	for name, p := range providers {
		if p.entry.BaseURL != "" || p.entry.API == "" { // an empty URL still counts as configured: ResolveModel fails loudly
			out[providersPrefix+name+baseURLSuffix] = Value{p.entry.BaseURL, p.src}
		}
		if p.entry.API != "" {
			out[providersPrefix+name+apiSuffix] = Value{p.entry.API, p.src}
		}
	}
	return out
}

// union joins key's non-empty values, most specific first: env, local,
// project, the profile chain, global. The source is the most specific one.
func union(envVal string, envSrc Source, layers Layers, key string) (string, Source) {
	cands := []candidate{{envVal, envSrc}, {layers.Local.Values[key], SourceLocal}, {layers.Project.Values[key], SourceProject}}
	cands = append(cands, layers.profileValues(key)...)
	cands = append(cands, candidate{layers.Global.Values[key], SourceFile})
	var parts []string
	var src Source
	for _, c := range cands {
		if c.value == "" {
			continue
		}
		if src == "" {
			src = c.src
		}
		parts = append(parts, c.value)
	}
	return strings.Join(parts, ","), src
}

// SessionApprove is the approve level for a chat / jas run session.
// When web_tools is enabled and approve is still the built-in default
// (never), it rises to shell so prompt injection from fetched pages cannot
// drive shell silently (design §11). An explicit never from flag, env, or
// any config layer is preserved.
func (e Effective) SessionApprove() string {
	approve := e["approve"].Raw
	if e["web_tools"].Raw == "true" && e["approve"].Source == SourceDefault {
		return "shell"
	}
	return approve
}

// Validate checks every non-default value, naming the key and its source.
func (e Effective) Validate() error {
	for _, k := range Keys {
		if err := e.validateKey(k); err != nil {
			return err
		}
	}
	return e.validateGuard()
}

// guardProblem is one broken cross-key guard rule. Rule names keys, never
// values, so jas config doctor can print it as is.
type guardProblem struct {
	Key, Rule string
}

// guardProblems lists the cross-key guard rules e breaks; the
// Decisions/OpenRouter pairing needs the resolved provider and is checked
// where the guard is built.
func guardProblems(e Effective) []guardProblem {
	var out []guardProblem
	noModel := strings.TrimSpace(e["guard_model"].Raw) == ""
	const needModel = " is set but guard_model is not: set guard_model to enable the guard"
	if e["guard_api"].Source != SourceDefault && strings.TrimSpace(e["guard_api"].Raw) != GuardAPIAuto && noModel {
		out = append(out, guardProblem{"guard_api", "guard_api" + needModel})
	}
	if strings.TrimSpace(e["guard_fallback_model"].Raw) != "" && noModel {
		out = append(out, guardProblem{"guard_fallback_model", "guard_fallback_model" + needModel})
	}
	if e["guard_actions"].Raw == "true" {
		if noModel {
			out = append(out, guardProblem{"guard_actions", "guard_actions" + needModel})
		} else if e["web_tools"].Raw != "true" {
			out = append(out, guardProblem{"guard_actions", "guard_actions needs web_tools=true: the guard only runs in sessions with web tools"})
		}
	}
	deny, _ := strconv.ParseFloat(e["guard_deny_at"].Raw, 64)
	allow, _ := strconv.ParseFloat(e["guard_allow_below"].Raw, 64)
	if deny <= allow {
		out = append(out, guardProblem{"guard_deny_at", "guard_deny_at must be greater than guard_allow_below"})
	}
	return out
}

// validateGuard formats the first broken guard rule with its source, or for
// the thresholds with both values.
func (e Effective) validateGuard() error {
	ps := guardProblems(e)
	if len(ps) == 0 {
		return nil
	}
	p := ps[0]
	if p.Key == "guard_deny_at" {
		return fmt.Errorf("guard_deny_at (%s) must be greater than guard_allow_below (%s)", e["guard_deny_at"].Raw, e["guard_allow_below"].Raw)
	}
	name, rest, _ := strings.Cut(p.Rule, " ")
	return fmt.Errorf("%s (%s) %s", name, e[p.Key].Source, rest)
}

func (e Effective) validateKey(k KeySpec) error {
	v := e[k.Name]
	if v.Source == SourceDefault || k.Validate == nil {
		return nil
	}
	if err := k.Validate(v.Raw); err != nil {
		return fmt.Errorf("invalid %s (%s): %w", k.Name, v.Source, err)
	}
	return nil
}
