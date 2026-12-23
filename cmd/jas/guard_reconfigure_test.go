package main

import (
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tasks"
)

func guardSession(t *testing.T, b *chatBackend) core.SessionConfig {
	t.Helper()
	c, _ := b.configProv(b.e.provider, b.e.cfg.Provider, b.e.cfg.BaseURL, "m", nil, core.NewQuietUI(), core.AllowAll{}, tasks.Config{})
	return c
}

func TestChatReconfigure_GuardFollowsSettings(t *testing.T) {
	orKey(t)
	e, _, _ := profileChatEnv(t)
	b := &chatBackend{e: e}
	assert.Eq(t, guardSession(t, b).Exec.Guard == nil, true)

	assert.NoErr(t, b.SetSetting("profile", "web_tools", "true"))
	assert.NoErr(t, b.SetSetting("profile", "guard_model", "openrouter/typesafe/jev-1.13"))
	c := guardSession(t, b)
	assert.Eq(t, c.Exec.Guard != nil, true)
	assert.Eq(t, c.Meta["guard_model"], "openrouter/typesafe/jev-1.13")

	assert.NoErr(t, b.UnsetSetting("profile", "guard_model"))
	c = guardSession(t, b)
	assert.Eq(t, c.Exec.Guard == nil, true)
	_, has := c.Meta["guard_model"]
	assert.Eq(t, has, false)
}

func TestChatReconfigure_ProfileSwitchBuildsGuard(t *testing.T) {
	orKey(t)
	e, _, _ := profileChatEnv(t)
	writeJSON(t, settings.ProfileConfigPath(e.home, "ds"), `{"web_tools":"true","guard_model":"openrouter/typesafe/jev-1.13"}`)
	b := &chatBackend{e: e}
	_, err := b.SwitchProfile(quietSession(t, e), "ds", nil)
	assert.NoErr(t, err)
	assert.Eq(t, guardSession(t, b).Exec.Guard != nil, true)
}

func TestChatReconfigure_GuardWithoutKeyErrors(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("JAS_API_KEY", "")
	e, _, _ := profileChatEnv(t)
	b := &chatBackend{e: e}
	if err := b.SetSetting("profile", "guard_model", "openrouter/typesafe/jev-1.13"); err == nil {
		t.Fatal("want an error for a guard with no key")
	}
}
