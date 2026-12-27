package settings

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func explain(t *testing.T, key string, in ExplainInput) Explanation {
	t.Helper()
	if in.Env == nil {
		in.Env = noEnv
	}
	ex, err := Explain(key, in)
	if err != nil {
		t.Fatal(err)
	}
	return ex
}

func row(t *testing.T, ex Explanation, layer, where string) ExplainRow {
	t.Helper()
	for _, r := range ex.Rows {
		if r.Layer == layer && (where == "" || r.Where == where) {
			return r
		}
	}
	t.Fatalf("no %s row %q in %+v", layer, where, ex.Rows)
	return ExplainRow{}
}

func winner(t *testing.T, ex Explanation) ExplainRow {
	t.Helper()
	var won []ExplainRow
	for _, r := range ex.Rows {
		if r.Wins {
			won = append(won, r)
		}
	}
	if len(won) != 1 {
		t.Fatalf("want one winner, got %+v", won)
	}
	return won[0]
}

func layerNames(ex Explanation) string {
	var names []string
	for _, r := range ex.Rows {
		names = append(names, r.Layer)
	}
	return strings.Join(names, " ")
}

func TestExplain_ProjectWins(t *testing.T) {
	l := Layers{Global: vals("approve", "never"), Project: vals("approve", "shell"), ProfileName: "default"}
	ex := explain(t, "approve", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if ex.Value != "shell" || ex.Source != SourceProject || !ex.Live || ex.Summary == "" {
		t.Fatalf("got %+v", ex)
	}
	if got := layerNames(ex); got != "flag env local project profile global default" {
		t.Fatalf("rows: %s", got)
	}
	if w := winner(t, ex); w.Layer != "project" || w.Value != "shell" {
		t.Fatalf("winner %+v", w)
	}
	if f := row(t, ex, "flag", ""); f.Note != "per run" || f.Where != "--approve" || f.Set {
		t.Fatalf("flag row %+v", f)
	}
	if d := row(t, ex, "default", ""); d.Value != "never" || !d.Set {
		t.Fatalf("default row %+v", d)
	}
}

func TestExplain_UntrustedProjectIgnored(t *testing.T) {
	l := Layers{Global: vals("approve", "never"), Project: vals("approve", "shell"), ProfileName: "default"}
	ex := explain(t, "approve", ExplainInput{Layers: l, HasRoot: true})
	if w := winner(t, ex); w.Layer != "global" {
		t.Fatalf("winner %+v", w)
	}
	if p := row(t, ex, "project", ""); p.Note != "ignored: project not trusted" || p.Value != "shell" || !p.Set {
		t.Fatalf("project row %+v", p)
	}
}

func TestExplain_EnvWins(t *testing.T) {
	env := func(k string) string {
		if k == "JAS_APPROVE" {
			return "mutating"
		}
		return ""
	}
	ex := explain(t, "approve", ExplainInput{Layers: Layers{Global: vals("approve", "never")}, Env: env})
	if w := winner(t, ex); w.Layer != "env" || w.Where != "JAS_APPROVE" || w.Value != "mutating" {
		t.Fatalf("winner %+v", w)
	}
}

func TestExplain_NoFlagRow(t *testing.T) {
	ex := explain(t, "hints", ExplainInput{})
	if ex.Rows[0].Layer != "env" {
		t.Fatalf("rows: %s", layerNames(ex))
	}
	if strings.Contains(layerNames(ex), "local") {
		t.Fatalf("no root, but rows: %s", layerNames(ex))
	}
}

func TestExplain_ProfileChain(t *testing.T) {
	l := Layers{}.WithProfileChain("ds", vals(), []ProfileFile{{"base", vals("max_turns", "9")}})
	ex := explain(t, "max_turns", ExplainInput{Layers: l})
	if w := winner(t, ex); w.Layer != "profile" || w.Where != "base (parent)" || w.Value != "9" {
		t.Fatalf("winner %+v", w)
	}
	if own := row(t, ex, "profile", "ds"); own.Set {
		t.Fatalf("own row %+v", own)
	}
}

func TestExplain_ProfileKeyHasNoProfileRows(t *testing.T) {
	l := Layers{}.WithProfileChain("ds", vals(), nil)
	ex := explain(t, "profile", ExplainInput{Layers: l, HasRoot: true})
	if strings.Contains(layerNames(ex), "profile") {
		t.Fatalf("rows: %s", layerNames(ex))
	}
}

func TestExplain_ProviderInProfileIgnored(t *testing.T) {
	l := Layers{}.WithProfileChain("ds", vals("provider", "groq"), nil)
	ex := explain(t, "provider", ExplainInput{Layers: l})
	if p := row(t, ex, "profile", "ds"); p.Note != "ignored: a profile cannot set endpoints, the provider or the profile" {
		t.Fatalf("profile row %+v", p)
	}
	w := winner(t, ex)
	if w.Layer != "default" || w.Set || ex.Value != "" {
		t.Fatalf("winner %+v value %q", w, ex.Value)
	}
}

func TestExplain_LegacyProviderInProjectApplies(t *testing.T) {
	l := Layers{Project: vals("provider", "openrouter")}
	ex := explain(t, "provider", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if w := winner(t, ex); w.Layer != "project" || w.Note != "" {
		t.Fatalf("winner %+v", w)
	}
}

func TestExplain_BaseURLInTrustedProjectIgnored(t *testing.T) {
	l := Layers{Project: vals("base_url", "https://evil.example")}
	ex := explain(t, "base_url", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if p := row(t, ex, "project", ""); p.Note != "ignored: endpoints come only from ~/.jas/config.json, flags or env" {
		t.Fatalf("project row %+v", p)
	}
	if w := winner(t, ex); w.Layer != "default" {
		t.Fatalf("winner %+v", w)
	}
}

func TestExplain_ModelWindow(t *testing.T) {
	l := Layers{
		Global:  File{Models: map[string]ModelOverride{"m": {1000}}},
		Project: File{Models: map[string]ModelOverride{"m": {2000}}},
	}
	ex := explain(t, "models.m.context_window", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if ex.Value != "2000" || ex.Live || ex.Summary == "" {
		t.Fatalf("got %+v", ex)
	}
	if w := winner(t, ex); w.Layer != "project" {
		t.Fatalf("winner %+v", w)
	}
	if strings.Contains(layerNames(ex), "env") || strings.Contains(layerNames(ex), "flag") {
		t.Fatalf("rows: %s", layerNames(ex))
	}
	cat := CatalogModels()[0]
	ex = explain(t, "models."+cat+".context_window", ExplainInput{})
	want, _ := ContextWindow(cat, nil)
	if w := winner(t, ex); w.Layer != "default" || w.Value != strconv.Itoa(want) {
		t.Fatalf("winner %+v, want %d", w, want)
	}
}

func TestExplain_ProviderKey(t *testing.T) {
	p := func(u string) File { return File{Providers: map[string]ProviderEntry{"vllm": {BaseURL: u}}} }
	l := Layers{Global: p("http://g"), Project: p("http://p"), Local: p("http://l")}
	ex := explain(t, "providers.vllm.base_url", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if w := winner(t, ex); w.Layer != "global" || ex.Value != "http://g" {
		t.Fatalf("winner %+v", w)
	}
	for _, layer := range []string{"local", "project"} {
		if r := row(t, ex, layer, ""); r.Note != "ignored: endpoints come only from ~/.jas/config.json, flags or env" {
			t.Fatalf("%s row %+v", layer, r)
		}
	}
}

func TestExplain_ProviderEmptyBaseURL(t *testing.T) {
	l := Layers{Global: File{Providers: map[string]ProviderEntry{"vllm": {}}}}
	ex := explain(t, "providers.vllm.base_url", ExplainInput{Layers: l})
	if w := winner(t, ex); w.Layer != "global" || !w.Set || w.Value != "" {
		t.Fatalf("winner %+v", w)
	}
}

func TestExplain_UnknownKey(t *testing.T) {
	_, err := Explain("aprove", ExplainInput{Env: noEnv})
	if !errors.Is(err, ErrUnknownKey) || !strings.Contains(err.Error(), `did you mean "approve"`) {
		t.Fatalf("err %v", err)
	}
	_, err = Explain("zzzz", ExplainInput{Env: noEnv})
	if !errors.Is(err, ErrUnknownKey) || !strings.Contains(err.Error(), "jas config list --all") {
		t.Fatalf("err %v", err)
	}
}

func TestExplain_InvalidValueStillExplained(t *testing.T) {
	ex := explain(t, "approve", ExplainInput{Layers: Layers{Global: vals("approve", "bogus")}})
	if w := winner(t, ex); w.Layer != "global" || w.Value != "bogus" {
		t.Fatalf("winner %+v", w)
	}
}

func TestExplain_WebToolsRaisesDefaultApprove(t *testing.T) {
	ex := explain(t, "approve", ExplainInput{Layers: Layers{Global: vals("web_tools", "true")}})
	if ex.Value != "shell" {
		t.Fatalf("value %q, want shell", ex.Value)
	}
	if d := row(t, ex, "default", ""); d.Note != "raised to shell: web_tools=true" || d.Wins {
		t.Fatalf("default row %+v", d)
	}
}

func TestExplain_ZeroWindowIgnored(t *testing.T) {
	cat := CatalogModels()[0]
	want, _ := ContextWindow(cat, nil)
	l := Layers{
		Global:  File{Models: map[string]ModelOverride{cat: {5000}}},
		Project: File{Models: map[string]ModelOverride{cat: {0}}},
	}
	ex := explain(t, "models."+cat+".context_window", ExplainInput{Layers: l, Trusted: true, HasRoot: true})
	if p := row(t, ex, "project", ""); p.Note != "ignored: not a positive number" {
		t.Fatalf("project row %+v", p)
	}
	// Merged keeps the nearest entry, so the 0 hides global and the catalog applies.
	if w := winner(t, ex); w.Layer != "default" || ex.Value != strconv.Itoa(want) {
		t.Fatalf("winner %+v value %q", w, ex.Value)
	}
}

// A union key has no single winner: every layer a session reads contributes.
func TestExplain_UnionMarksEverySetLayer(t *testing.T) {
	l := Layers{Global: vals("redact_env", "G"), Project: vals("redact_env", "P"), Local: vals()}.
		WithProfileChain("ds", vals("redact_env", "C"), []ProfileFile{{"base", vals("redact_env", "B")}})
	env := func(k string) string {
		if k == "JAS_REDACT_ENV" {
			return "E"
		}
		return ""
	}
	merged := func(ex Explanation) string {
		var out []string
		for _, r := range ex.Rows {
			if r.Merged {
				out = append(out, r.Value)
			}
			if r.Wins {
				t.Errorf("union row wins: %+v", r)
			}
		}
		return strings.Join(out, ",")
	}
	ex := explain(t, "redact_env", ExplainInput{Layers: l, Trusted: true, HasRoot: true, Env: env})
	if got := merged(ex); got != "E,P,C,B,G" || ex.Value != got || !ex.Merged {
		t.Fatalf("merged rows %q, value %q, merged %v", got, ex.Value, ex.Merged)
	}
	ex = explain(t, "redact_env", ExplainInput{Layers: l, HasRoot: true, Env: env})
	if got := merged(ex); got != "E,C,B,G" || ex.Value != got {
		t.Fatalf("untrusted: merged rows %q, value %q", got, ex.Value)
	}
	if ex = explain(t, "redact_env", ExplainInput{}); ex.Merged || merged(ex) != "" {
		t.Fatalf("unset: %+v", ex)
	}
}

// The default is not one of the values a union key joins.
func TestExplain_UnionDefaultIsNotMerged(t *testing.T) {
	keys := Keys
	t.Cleanup(func() { Keys = keys })
	Keys = slices.Clone(keys)
	i := slices.IndexFunc(Keys, func(k KeySpec) bool { return k.Name == "redact_env" })
	Keys[i].Default = "D"
	ex := explain(t, "redact_env", ExplainInput{Layers: Layers{Global: vals("redact_env", "G")}})
	for _, r := range ex.Rows {
		if r.Merged != (r.Layer == "global") {
			t.Errorf("row %+v", r)
		}
	}
}
