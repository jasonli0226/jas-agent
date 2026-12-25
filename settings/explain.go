package settings

import (
	"errors"
	"fmt"
	"strconv"
)

var ErrUnknownKey = errors.New("unknown setting")

// ExplainRow is one layer's value for the explained key.
type ExplainRow struct {
	Layer  string // flag, env, local, project, profile, global or default
	Where  string // flag or env name, profile name; "" for files the caller locates
	Value  string
	Set    bool
	Note   string // "per run", or "ignored: <reason>" for a value a session drops
	Source Source // the label Resolve gives this layer; "" for the flag row
	Wins   bool
}

// Explanation is every layer's value for one key and which one a session uses.
type Explanation struct {
	Key, Value string
	Source     Source
	Summary    string
	Live       bool
	Rows       []ExplainRow
}

// ExplainInput holds the layers as loaded (not trust-filtered) and the
// stored trust decision.
type ExplainInput struct {
	Layers  Layers
	Trusted bool
	HasRoot bool
	Env     func(string) string
}

const untrustedReason = "project not trusted"

// Explain lists key's value in every layer, marking the one a session started
// with in's trust decision would use. It never judges a value: doctor does.
func Explain(key string, in ExplainInput) (Explanation, error) {
	env := in.Env
	if env == nil {
		env = func(string) string { return "" }
	}
	view, _ := in.Layers.ForProject(in.Trusted)
	ex := Explanation{Key: key}
	var head, tail []ExplainRow
	plain := false
	if k, ok := LookupKey(key); ok {
		plain = true
		ex.Summary, ex.Live = k.Summary, k.Live
		if k.Flag {
			head = append(head, ExplainRow{Layer: "flag", Where: "--" + k.Name, Note: "per run"})
		}
		v := env(k.EnvName())
		head = append(head, ExplainRow{Layer: "env", Where: k.EnvName(), Value: v, Set: v != "", Source: envSource(k.EnvName())})
		eff := Resolve(nil, env, view)[key]
		ex.Value, ex.Source = eff.Raw, eff.Source
		tail = []ExplainRow{{Layer: "default", Value: k.Default, Set: k.Default != "", Source: SourceDefault}}
	} else if name, ok := modelKey(key); ok {
		ex.Summary = "context window for this model, in tokens"
		def := ExplainRow{Layer: "default", Source: SourceDefault}
		if w, known := ContextWindow(name, nil); known {
			def.Value, def.Set = strconv.Itoa(w), true
		}
		if w, src, ok := view.ModelSource(name); ok {
			ex.Value, ex.Source = strconv.Itoa(w), src
		} else if def.Set {
			ex.Value, ex.Source = def.Value, SourceDefault
		}
		tail = []ExplainRow{def}
	} else if _, field, ok := providerKey(key); ok {
		ex.Summary = "endpoint of this named provider"
		if field == "api" {
			ex.Summary = "wire protocol of this named provider"
		}
		if v, found := Resolve(nil, env, view)[key]; found {
			ex.Value, ex.Source = v.Raw, v.Source
		}
		tail = []ExplainRow{{Layer: "default", Source: SourceDefault}}
	} else {
		if s := didYouMean(key); s != "" {
			return Explanation{}, fmt.Errorf("%w %q (did you mean %q?)", ErrUnknownKey, key, s)
		}
		return Explanation{}, fmt.Errorf("%w %q: jas config list --all shows every key", ErrUnknownKey, key)
	}
	rows := append(head, in.fileRows(key, plain)...)
	rows = append(rows, tail...)
	for i := range rows {
		// An ignored value is absent from view, so it can never be the source.
		rows[i].Wins = rows[i].Source != "" && rows[i].Source == ex.Source && rows[i].Note == ""
	}
	ex.Rows = rows
	return ex, nil
}

// fileRows lists key in local, project, the profile chain and global, most
// specific first. A plain key's empty value counts as unset, as in Resolve.
func (in ExplainInput) fileRows(key string, plain bool) []ExplainRow {
	read := func(f File) (string, bool) {
		v, found, _ := f.Stored(key)
		return v, found && (!plain || v != "")
	}
	var rows []ExplainRow
	if in.HasRoot {
		for _, l := range []struct {
			layer string
			f     File
			src   Source
		}{{"local", in.Layers.Local, SourceLocal}, {"project", in.Layers.Project, SourceProject}} {
			v, set := read(l.f)
			r := ExplainRow{Layer: l.layer, Value: v, Set: set, Source: l.src}
			if set {
				r.Note = ignoredNote(untrustedOr(in.Trusted, projectIgnoreReason(key, v)))
			}
			rows = append(rows, r)
		}
	}
	if key != "profile" && in.Layers.ProfileName != "" {
		profiles := []ProfileFile{{in.Layers.ProfileName, in.Layers.Profile}}
		profiles = append(profiles, in.Layers.ProfileParents...)
		for i, p := range profiles {
			v, set := read(p.File)
			r := ExplainRow{Layer: "profile", Where: p.Name, Value: v, Set: set, Source: ProfileSource(p.Name)}
			if i > 0 {
				r.Where += " (parent)"
			}
			if set {
				r.Note = ignoredNote(ignoredReason(DoctorFile{Scope: ScopeProfile}, key, v))
			}
			rows = append(rows, r)
		}
	}
	v, set := read(in.Layers.Global)
	return append(rows, ExplainRow{Layer: "global", Value: v, Set: set, Source: SourceFile})
}

func untrustedOr(trusted bool, reason string) string {
	if !trusted {
		return untrustedReason
	}
	return reason
}

func ignoredNote(reason string) string {
	if reason == "" {
		return ""
	}
	return "ignored: " + reason
}
