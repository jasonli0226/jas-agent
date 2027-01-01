package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tui"
)

// Providers lists every preset and providers.<name> entry for /provider. One
// with no base URL (custom, when only named providers are used) is left out.
func (b *chatBackend) Providers() []tui.ProviderLine {
	merged, def := b.e.layers.Merged(), b.defaultEndpoint()
	names := append(settings.PresetNames(), slices.Collect(maps.Keys(merged.Providers))...)
	slices.Sort(names)
	var out []tui.ProviderLine
	for _, n := range slices.Compact(names) {
		url := merged.ProviderURL(n)
		if n == def.name { // a flat base_url moves the default provider, and its key
			url = def.baseURL
		}
		if url != "" {
			out = append(out, b.providerLine(n, url))
		}
	}
	return out
}

// providerLine reads the key state from the provider's own key only: a
// JAS_API_KEY may belong to another vendor.
func (b *chatBackend) providerLine(name, url string) tui.ProviderLine {
	need := settings.KeyRequired(name)
	l := tui.ProviderLine{Name: name, URL: url, KeyState: "no key", AskKey: true, KeepKey: !need, NeedKey: need}
	env := strings.TrimPrefix(b.e.auth[name].Env, "$")
	key, src, err := settings.OwnKey(name, os.Getenv, b.e.auth)
	switch {
	case err != nil:
		l.KeyState, l.KeepKey = "$"+env+" not set", true
	case key != "" && src == "auth.json":
		l.KeyState, l.KeepKey = "key stored", true
	case key != "":
		if env == "" {
			p, _ := settings.LookupPreset(name)
			env = p.KeyEnv
		}
		l.KeyState, l.KeepKey = "$"+env, true
	case name == settings.ProviderOllama:
		l.KeyState, l.AskKey = "no key needed", false
	}
	l.SharedKey = l.AskKey && !need && key == "" && err == nil && os.Getenv(settings.EnvAPIKey) != ""
	return l
}

// NewProviderLine checks a custom endpoint the owner is adding; an empty url
// checks the name alone.
func (b *chatBackend) NewProviderLine(name, url string) (tui.ProviderLine, error) {
	if err := b.e.layers.Merged().ValidNewProvider(name); err != nil {
		return tui.ProviderLine{}, err
	}
	if url != "" {
		if err := settings.ValidEndpointURL(url); err != nil {
			return tui.ProviderLine{}, err
		}
	}
	return b.providerLine(name, url), nil
}

// modelRefKeys are the settings that hold a model reference.
var modelRefKeys = []string{"model", "guard_model", "guard_fallback_model"}

// ProviderWarning says which model references adding name would reroute: bare
// OpenRouter ids, when this session or the global config defaults to
// OpenRouter, and a model set outside the global file, where SaveProvider
// cannot keep it in place. "" for none.
func (b *chatBackend) ProviderWarning(name string) string {
	merged, def := b.e.layers.Merged(), b.defaultEndpoint().name
	if merged.Addressable(name, def) {
		return ""
	}
	// Only the name decides the warning; the URL is a placeholder.
	next, err := merged.Set("providers."+name+".base_url", "https://localhost")
	if err != nil {
		return ""
	}
	var out []string
	for _, d := range []string{def, b.globalDefault()} {
		if w := next.VendorShadowWarning(name+"/<model>", d); w != "" {
			out = append(out, w)
			break
		}
	}
	eff := settings.Resolve(b.e.flags, os.Getenv, b.e.layers)
	for _, k := range modelRefKeys {
		if v := eff[k]; strings.HasPrefix(v.Raw, name+"/") && v.Source != settings.SourceFile {
			out = append(out, fmt.Sprintf("%s %s (%s) will go to the new provider; put %s/ in front of it there to keep it where it is", k, v.Raw, v.Source, b.refProvider(k, v.Raw)))
		}
	}
	return strings.Join(out, "\n")
}

// refProvider is the provider a model reference in setting key runs on now: a
// bare guard model follows the default model's provider.
func (b *chatBackend) refProvider(key, ref string) string {
	if key == "model" {
		return b.ProviderOf(ref)
	}
	return b.e.cfg.Provider
}

// globalDefault is the default provider of a session with no narrower config.
func (b *chatBackend) globalDefault() string {
	return cmp.Or(b.e.files.File(settings.ScopeGlobal).Values["provider"], settings.ProviderCustom)
}

// SaveProvider stores a provider's entry and key globally. The key goes first
// and both are taken back when the entry cannot be written or the settings no
// longer build with it, so a failure leaves neither.
func (b *chatBackend) SaveProvider(s tui.ProviderSetup) error {
	entry, secret, err := parseKey(s.Key)
	if err != nil {
		return err
	}
	cur := b.e.files.File(settings.ScopeGlobal)
	next, changed, err := b.withProvider(cur, s.Name, s.URL)
	if err != nil {
		return err
	}
	restore := func() error { return nil }
	if secret != "" {
		b.e.red.Add(secret) // before the key can reach a request or an error
		if restore, err = b.storeKey(s.Name, entry); err != nil {
			return err
		}
	}
	if changed {
		err = b.changeSetting(settings.ScopeGlobal, func(settings.File) (settings.File, error) { return next, nil })
	} else { // the guard holds a provider key of its own
		b.envMu.Lock()
		err = b.reconfigure()
		b.envMu.Unlock()
	}
	if err == nil {
		return nil
	}
	err = errors.Join(err, restore())
	// changeSetting can fail after the write. Left there, the entry would stop
	// the next start too.
	if _, written := b.e.files.File(settings.ScopeGlobal).Providers[s.Name]; changed && written {
		if undo := b.changeSetting(settings.ScopeGlobal, func(settings.File) (settings.File, error) { return cur, nil }); undo != nil && undo.Error() != err.Error() {
			err = errors.Join(err, undo)
		}
	}
	return err
}

// parseKey reads what was typed at the key prompt: a literal key, or $NAME to
// refer to a variable. Errors never quote it.
func parseKey(typed string) (entry settings.AuthEntry, secret string, err error) {
	if typed == "" {
		return entry, "", nil
	}
	if strings.ContainsFunc(typed, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return entry, "", errors.New("a key cannot contain spaces or line breaks")
	}
	name, ref := strings.CutPrefix(typed, "$")
	if !ref {
		return settings.AuthEntry{Key: typed}, typed, nil
	}
	if err := settings.ValidEnvName(name); err != nil {
		return entry, "", err
	}
	if secret = os.Getenv(name); secret == "" {
		return entry, "", errors.New("that environment variable is not set")
	}
	return settings.AuthEntry{Env: name}, secret, nil
}

// withProvider is the global file once name can be used as <name>/<model>.
func (b *chatBackend) withProvider(f settings.File, name, url string) (next settings.File, changed bool, err error) {
	merged := b.e.layers.Merged()
	if url != "" {
		if _, err := b.NewProviderLine(name, url); err != nil {
			return f, false, err
		}
	} else {
		if merged.Addressable(name, b.defaultEndpoint().name) {
			return f, false, nil
		}
		if url = merged.ProviderURL(name); url == "" {
			return f, false, fmt.Errorf("unknown provider %q", name)
		}
	}
	if next, err = f.Set("providers."+name+".base_url", url); err != nil {
		return f, false, err
	}
	next, err = b.pinModels(f, next, name)
	return next, err == nil, err
}

// pinModels keeps the global file's models where they run now: until this
// entry, "name/x" was a bare id on another provider. That provider is the
// global file's own, since other sessions read the file without this one's
// flags, environment and project.
func (b *chatBackend) pinModels(f, next settings.File, name string) (settings.File, error) {
	def := b.globalDefault()
	if f.Addressable(name, def) {
		return next, nil
	}
	modelProvider := def
	if p, _, _, err := f.ResolveModel(f.Values["model"], def, f.Values["base_url"]); err == nil {
		modelProvider = p
	}
	for _, k := range modelRefKeys {
		ref, on := f.Values[k], modelProvider // a bare guard model follows the default model
		if !strings.HasPrefix(ref, name+"/") {
			continue
		}
		if k == "model" {
			on = def
		}
		var err error
		if next, err = next.Set(k, on+"/"+ref); err != nil {
			return f, err
		}
	}
	return next, nil
}

// storeKey writes name's auth.json entry and returns how to put back what was
// there before.
func (b *chatBackend) storeKey(name string, entry settings.AuthEntry) (restore func() error, err error) {
	path := filepath.Join(b.e.home, authFile)
	before, err := settings.LoadAuth(path)
	if err != nil {
		return nil, err
	}
	if err := settings.AuthAdd(path, name, entry, os.Getenv); err != nil {
		return nil, err
	}
	old, had := before[name]
	restore = func() error {
		m, err := settings.LoadAuth(path)
		if err != nil {
			return err
		}
		if delete(m, name); had {
			m[name] = old
		}
		if err := settings.SaveAuth(path, m); err != nil {
			return err
		}
		return b.reloadAuth(path)
	}
	return restore, b.reloadAuth(path)
}

// reloadAuth replaces the auth map rather than changing it: subagent
// snapshots read the old one off the event loop.
func (b *chatBackend) reloadAuth(path string) error {
	m, err := settings.LoadAuth(path)
	if err != nil {
		return err
	}
	b.envMu.Lock()
	b.e.auth = m
	b.envMu.Unlock()
	return nil
}
