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
	Merged bool // one of the values a union key joins
}

// Explanation is every layer's value for one key and which one a session uses.
type Explanation struct {
	Key, Value string
	Source     Source
	Summary    string
	Live       bool
	Merged     bool // a union key: Value joins every row marked Merged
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

// Explain lists key's value in every layer, marking the one (for a union key,
// each one) a session started with in's trust decision would use. It never
// judges a value: doctor does.
func Explain(key string, in ExplainInput) (Explanation, error) {
	env := in.Env
	if env == nil {
		env = func(string) string { return "" }
	}
	view, _ := in.Layers.ForProject(in.Trusted)
	ex := Explanation{Key: key}
	var head, tail []ExplainRow
	plain, union := false, false
	if k, ok := LookupKey(key); ok {
		plain, union = true, k.Union
		ex.Summary, ex.Live = k.Summary, k.Live
		if k.Flag {
			head = append(head, ExplainRow{Layer: "flag", Where: "--" + k.Name, Note: "per run"})
		}
		v := env(k.EnvName())
		head = append(head, ExplainRow{Layer: "env", Where: k.EnvName(), Value: v, Set: v != "", Source: envSource(k.EnvName())})
		resolved := Resolve(nil, env, view)
		eff := resolved[key]
		ex.Value, ex.Source = eff.Raw, eff.Source
		def := ExplainRow{Layer: "default", Value: k.Default, Set: k.Default != "", Source: SourceDefault}
		if key == "approve" {
			if raised := resolved.SessionApprove(); raised != eff.Raw {
				ex.Value, def.Note = raised, "raised to "+raised+": web_tools=true"
			}
		}
		tail = []ExplainRow{def}
	} else if name, ok := modelKey(key); ok {
		ex.Summary = "context window for this model, in tokens"
		def := ExplainRow{Layer: "default", Source: SourceDefault}
		if w, known := ContextWindow(name, nil); known {
			def.Value, def.Set = strconv.Itoa(w), true
		}
		// A window <= 0 still shadows farther layers (Merged keeps the nearest
		// entry), and ContextWindow then skips it for the catalog.
		if w, src, ok := view.ModelSource(name); ok && w > 0 {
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
		if union {
			rows[i].Merged = rows[i].Set && rows[i].Note == "" && rows[i].Source != SourceDefault // union never joins the default
			ex.Merged = ex.Merged || rows[i].Merged
			continue
		}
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
	_, isModel := modelKey(key)
	badWindow := func(v string) string {
		if n, _ := strconv.Atoi(v); isModel && n <= 0 {
			return "not a positive number"
		}
		return ""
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
				r.Note = ignoredNote(firstReason(untrustedOr(in.Trusted, projectIgnoreReason(key, v)), badWindow(v)))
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
				r.Note = ignoredNote(firstReason(ignoredReason(DoctorFile{Scope: ScopeProfile}, key, v), badWindow(v)))
			}
			rows = append(rows, r)
		}
	}
	v, set := read(in.Layers.Global)
	g := ExplainRow{Layer: "global", Value: v, Set: set, Source: SourceFile}
	if set {
		g.Note = ignoredNote(badWindow(v))
	}
	return append(rows, g)
}

func firstReason(reasons ...string) string {
	for _, r := range reasons {
		if r != "" {
			return r
		}
	}
	return ""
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
