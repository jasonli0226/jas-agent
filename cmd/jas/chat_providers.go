package main

import (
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

// ProviderWarning says which OpenRouter models adding name would reroute; ""
// for none.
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
	return next.VendorShadowWarning(name+"/<model>", def)
}

// SaveProvider stores a provider's entry and key globally. The key goes first
// and is taken back when the entry cannot be written, so a failure leaves
// neither.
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
	if err != nil {
		return errors.Join(err, restore())
	}
	return nil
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
	// name was not addressable, so a default model "name/x" is a bare id on
	// another provider: name that provider, or this entry would take it over.
	if model := f.Values["model"]; strings.HasPrefix(model, name+"/") {
		if next, err = next.Set("model", b.ProviderOf(model)+"/"+model); err != nil {
			return f, false, err
		}
	}
	return next, true, nil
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
