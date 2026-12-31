package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tui"
)

// endpoint is a configured provider and where its requests go.
type endpoint struct{ name, baseURL string }

// endpoints lists the providers the owner has set up: the default one, every
// providers.<name> entry, and OpenRouter once it has a key of its own.
// Presets nobody opted into are left out, and so is one with no base URL
// (custom, when only named providers are used).
func (b *chatBackend) endpoints() []endpoint {
	merged := b.e.layers.Merged()
	var names []string
	for n := range merged.Providers {
		names = append(names, n)
	}
	if b.e.cfg.Provider != "" {
		names = append(names, b.e.cfg.Provider)
	}
	if key, _, err := settings.OwnKey(settings.ProviderOpenRouter, os.Getenv, b.e.auth); err == nil && key != "" {
		names = append(names, settings.ProviderOpenRouter)
	}
	slices.Sort(names)
	var out []endpoint
	for _, n := range slices.Compact(names) {
		url := merged.ProviderURL(n)
		if n == b.e.cfg.Provider && b.e.cfg.BaseURL != "" {
			url = b.e.cfg.BaseURL
		}
		if url != "" {
			out = append(out, endpoint{name: n, baseURL: url})
		}
	}
	return out
}

// Models offers the configured model (bare or qualified), the models with
// stored overrides, and what is known without a request about every
// configured provider's models: its cached list, however old, and the
// context-window catalog for OpenRouter.
func (b *chatBackend) Models() []string {
	var names []string
	for _, m := range append(b.e.layers.ModelNames(), b.e.cfg.Model) {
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
	merged := b.e.layers.Merged()
	if _, _, ok := settings.SplitModelRef(model, func(n string) bool { return merged.Addressable(n, b.e.cfg.Provider) }); ok || b.e.cfg.Provider == "" {
		return model
	}
	return qualify(b.e.cfg.Provider, []string{model})[0]
}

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

// resumeModel picks the model reference a saved session continues on. A
// session held on a provider that is still configured at the same URL stays
// there, whatever the default is now: resuming must not send its history to
// another vendor. Otherwise core.ResumeModel decides.
func (b *chatBackend) resumeModel(st core.ReplayState) (model, notice string) {
	if st.Model != "" && st.Provider != "" && st.Provider != b.e.cfg.Provider {
		ref := st.Provider + "/" + st.Model
		name, baseURL, _, err := b.providerFor(ref)
		if err == nil && name == st.Provider && strings.TrimRight(baseURL, "/") == strings.TrimRight(st.BaseURL, "/") {
			return ref, ""
		}
	}
	return core.ResumeModel(st, b.e.cfg.BaseURL, b.e.cfg.Model)
}
