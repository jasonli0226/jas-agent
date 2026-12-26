package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/guard"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/settings"
)

const (
	guardAPIDecisions = "decisions"
	guardAPIChat      = "chat"
)

// buildGuard is the untrusted-result guard cfg asks for: nil when guard_model
// is unset. Its keys resolve like a session's, per the provider the model
// ref names, and sessionRedactor already covers every key they can come from.
func buildGuard(home string, cfg settings.Run, pf settings.File, auth map[string]settings.AuthEntry, red *core.Redactor) (core.Guard, error) {
	if cfg.GuardModel == "" {
		return nil, nil
	}
	chain := &guard.Chain{
		T:       guard.Thresholds{DenyAt: cfg.GuardDenyAt, AllowBelow: cfg.GuardAllowBelow},
		Timeout: cfg.GuardTimeout,
	}
	var err error
	if guardAPI(cfg, pf) == guardAPIDecisions {
		chain.Primary, err = decisionsBackend(cfg, pf, auth, red)
	} else {
		chain.Primary, err = guardChat("guard_model", cfg.GuardModel, home, cfg, pf, auth, red)
	}
	if err != nil {
		return nil, err
	}
	if cfg.GuardFallbackModel != "" {
		if chain.Fallback, err = guardChat("guard_fallback_model", cfg.GuardFallbackModel, home, cfg, pf, auth, red); err != nil {
			return nil, err
		}
	}
	return chain, nil
}

// guardAPI is the backend cfg's guard uses: an explicit decisions or chat,
// else decisions when guard_model resolves to the OpenRouter preset, else
// chat. A ref that does not resolve gets chat, whose builder reports it.
func guardAPI(cfg settings.Run, pf settings.File) string {
	if cfg.GuardAPI != "" && cfg.GuardAPI != settings.GuardAPIAuto {
		return cfg.GuardAPI
	}
	prov, baseURL, _, err := pf.ResolveModel(cfg.GuardModel, cfg.Provider, cfg.BaseURL)
	if err == nil && openRouterPreset(prov, baseURL) {
		return guardAPIDecisions
	}
	return guardAPIChat
}

// openRouterPreset reports whether prov at baseURL is OpenRouter's own
// endpoint, the only one serving the Decisions API.
func openRouterPreset(prov, baseURL string) bool {
	preset, _ := settings.LookupPreset(settings.ProviderOpenRouter)
	return prov == settings.ProviderOpenRouter && strings.TrimRight(baseURL, "/") == strings.TrimRight(preset.BaseURL, "/")
}

func guardKey(setting, provider string, auth map[string]settings.AuthEntry) (string, error) {
	key, _, err := settings.ResolveKey(provider, os.Getenv, auth)
	if err != nil {
		return "", usageErr("%s: %v", setting, err)
	}
	return key, nil
}

func decisionsBackend(cfg settings.Run, pf settings.File, auth map[string]settings.AuthEntry, red *core.Redactor) (guard.Backend, error) {
	prov, baseURL, model, err := pf.ResolveModel(cfg.GuardModel, cfg.Provider, cfg.BaseURL)
	if err != nil {
		return nil, usageErr("guard_model: %v", err)
	}
	if !openRouterPreset(prov, baseURL) {
		return nil, usageErr("guard_api=decisions needs guard_model on OpenRouter (openrouter/<model>); %q resolves to provider %q at %s: use guard_api=chat for other providers", cfg.GuardModel, prov, baseURL)
	}
	key, err := guardKey("guard_model", prov, auth)
	if err != nil {
		return nil, err
	}
	return &guard.Decisions{BaseURL: baseURL, APIKey: key, Model: model, Redact: red.Redact}, nil
}

func guardChat(setting, ref, home string, cfg settings.Run, pf settings.File, auth map[string]settings.AuthEntry, red *core.Redactor) (guard.Backend, error) {
	prov, baseURL, model, err := pf.ResolveModel(ref, cfg.Provider, cfg.BaseURL)
	if err != nil {
		return nil, usageErr("%s: %v", setting, err)
	}
	key, err := guardKey(setting, prov, auth)
	if err != nil {
		return nil, err
	}
	p, err := newProvider(home, pf.ProviderAPI(prov), baseURL, key, providers.CacheOff, red.Redact, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", setting, err)
	}
	return &guard.Chat{Provider: p, Model: model}, nil
}

// sessionGuard is the guard for a session: only one that registers web tools
// has a page to check.
func (e *env) sessionGuard() core.Guard {
	if !e.cfg.WebTools {
		return nil
	}
	return e.guard
}

// guardActionsOn is guard_actions as the session sees it: it needs the
// session's guard, which web_tools gates.
func (e *env) guardActionsOn() bool {
	return e.cfg.GuardActions && e.sessionGuard() != nil
}
