package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tui"
)

// endpoint is a configured provider and where its requests go.
type endpoint struct{ name, baseURL string }

// defaultEndpoint is the provider bare model ids go to: the provider and
// base_url settings as written. cfg holds what the default model resolved to
// instead, so saving a default like "er/x" would otherwise move bare ids, and
// this provider's own URL, to er. With only named providers set up custom has
// no URL, and the default model's provider stands in.
func (b *chatBackend) defaultEndpoint() endpoint {
	eff := settings.Resolve(b.e.flags, os.Getenv, b.e.layers)
	d := endpoint{name: cmp.Or(eff["provider"].Raw, settings.ProviderCustom), baseURL: eff["base_url"].Raw}
	if d.baseURL == "" {
		d.baseURL = b.e.layers.Merged().ProviderURL(d.name)
	}
	if d.baseURL == "" {
		return endpoint{name: b.e.cfg.Provider, baseURL: b.e.cfg.BaseURL}
	}
	return d
}

// endpoints lists the providers the owner has set up: the default one, the
// default model's, every providers.<name> entry, and OpenRouter once it has a
// key of its own. Presets nobody opted into are left out, and so is one with
// no base URL (custom, when only named providers are used).
func (b *chatBackend) endpoints() []endpoint {
	merged, def := b.e.layers.Merged(), b.defaultEndpoint()
	names := []string{def.name, b.e.cfg.Provider}
	for n := range merged.Providers {
		names = append(names, n)
	}
	if key, _, err := settings.OwnKey(settings.ProviderOpenRouter, os.Getenv, b.e.auth); err == nil && key != "" {
		names = append(names, settings.ProviderOpenRouter)
	}
	slices.Sort(names)
	var out []endpoint
	for _, n := range slices.Compact(names) {
		url := merged.ProviderURL(n)
		if n == def.name {
			url = def.baseURL
		}
		if n != "" && url != "" {
			out = append(out, endpoint{name: n, baseURL: url})
		}
	}
	return out
}

// Models offers the default model, the models with stored overrides, and what
// is known without a request about every configured provider's models: its
// cached list, however old, and the context-window catalog for OpenRouter.
func (b *chatBackend) Models() []string {
	model := cmp.Or(settings.Resolve(b.e.flags, os.Getenv, b.e.layers)["model"].Raw, b.e.cfg.Model)
	var names []string
	for _, m := range append(b.e.layers.ModelNames(), model) {
		names = append(names, b.qualified(m))
	}
	for _, ep := range b.endpoints() {
		var ids []string
		if ep.name == settings.ProviderOpenRouter {
			ids = settings.CatalogModels()
		}
		if c, ok := loadModelsCache(b.e.home, ep.baseURL); ok {
			ids = append(ids, c.IDs...)
		}
		names = append(names, qualify(ep.name, ids)...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ModelSources lists the configured providers whose model list is due a
// fetch. Each Fetch holds copies of what it needs, so it can run off the
// event loop while the chat's settings change.
func (b *chatBackend) ModelSources() []tui.ModelSource {
	merged, now := b.e.layers.Merged(), time.Now()
	var out []tui.ModelSource
	for _, ep := range b.endpoints() {
		if c, ok := loadModelsCache(b.e.home, ep.baseURL); ok && c.fresh(now) {
			continue
		}
		if merged.ProviderAPI(ep.name) != settings.APIOpenAICompletions {
			continue
		}
		// OwnKey, not ResolveKey: opening the picker must not send
		// JAS_API_KEY to every configured vendor.
		key, _, err := settings.OwnKey(ep.name, os.Getenv, b.e.auth)
		if err != nil || (key == "" && settings.KeyRequired(ep.name)) {
			continue
		}
		home := b.e.home
		out = append(out, tui.ModelSource{Provider: ep.name, Fetch: func(ctx context.Context) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
			defer cancel()
			ids, err := cachedModels(ctx, home, ep.baseURL, &providers.OpenAI{BaseURL: ep.baseURL, APIKey: key}, time.Now())
			if err != nil {
				return nil, err
			}
			return qualify(ep.name, ids), nil
		}})
	}
	return out
}

// qualify turns a provider's model ids into model references. The legacy
// custom default stays bare: "custom/…" names no endpoint.
func qualify(provider string, ids []string) []string {
	if provider == settings.ProviderCustom {
		return slices.Clone(ids)
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = provider + "/" + id
	}
	return out
}

// qualified prefixes model with the default provider unless it already names
// one.
func (b *chatBackend) qualified(model string) string {
	def := b.defaultEndpoint()
	merged := b.e.layers.Merged()
	if _, _, ok := settings.SplitModelRef(model, func(n string) bool { return merged.Addressable(n, def.name) }); ok || def.name == "" {
		return model
	}
	return qualify(def.name, []string{model})[0]
}

// refFor is a reference that resolves to model id on provider: the bare id
// when that is enough, else the qualified one. An id that lost its prefix may
// name another provider ("deepseek/chat" with a providers.deepseek).
func (b *chatBackend) refFor(provider, id string) string {
	if name, _, bare, err := b.providerFor(id); err == nil && name == provider && bare == id {
		return id
	}
	return provider + "/" + id
}

// startModel is the reference the chat's first session opens on.
func (b *chatBackend) startModel() string { return b.refFor(b.e.cfg.Provider, b.e.cfg.Model) }

// CheckModel says why a session on model could not open, without a request.
func (b *chatBackend) CheckModel(model string) error {
	name, baseURL, _, err := b.providerFor(model)
	if err != nil {
		return err
	}
	if baseURL == "" {
		return fmt.Errorf("no base_url for provider %q", name)
	}
	_, _, err = settings.ResolveKey(name, os.Getenv, b.e.auth)
	return err
}

// resumeModel picks the model reference a saved session continues on: its
// recorded model on the provider at its recorded URL, whatever the default is
// now. When that endpoint is not configured any more it is an error, because
// any fallback would send the conversation to another vendor.
func (b *chatBackend) resumeModel(st core.ReplayState) (model, notice string, err error) {
	if st.Model == "" || st.BaseURL == "" { // a log from before the endpoint was recorded
		model, notice = core.ResumeModel(st, b.e.cfg.BaseURL, b.startModel())
		return model, notice, nil
	}
	at := func(name string) bool {
		got, baseURL, _, err := b.providerFor(name + "/" + st.Model)
		return err == nil && got == name && sameEndpointURL(baseURL, st.BaseURL)
	}
	if st.Provider != "" && at(st.Provider) {
		return b.refFor(st.Provider, st.Model), "", nil
	}
	for _, ep := range b.endpoints() { // the same endpoint under a new name
		if at(ep.name) {
			return b.refFor(ep.name, st.Model), "", nil
		}
	}
	key := "base_url"
	if st.Provider != "" && st.Provider != settings.ProviderCustom {
		key = "providers." + st.Provider + ".base_url"
	}
	return "", "", fmt.Errorf("this session was held on %s (%s), which is not configured now; its messages are not sent to another provider. To resume it, run `jas config set %s %s`",
		cmp.Or(st.Provider, settings.ProviderCustom), st.BaseURL, key, st.BaseURL)
}
