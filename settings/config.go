package settings

import (
	"fmt"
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
	return nil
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
