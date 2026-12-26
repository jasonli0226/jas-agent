package settings

import (
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func buildGuard(env, local map[string]string) (Run, error) {
	vals := map[string]string{"model": "m", "base_url": "http://x.test/v1"}
	for k, v := range local {
		vals[k] = v
	}
	return Resolve(nil, envOf(env), Layers{Local: File{Values: vals}}).Build()
}

func TestGuardSettings(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		r, err := buildGuard(nil, nil)
		assert.NoErr(t, err)
		assert.Eq(t, r.GuardModel, "")
		assert.Eq(t, r.GuardAPI, "auto")
		assert.Eq(t, r.GuardFallbackModel, "")
		assert.Eq(t, r.GuardDenyAt, 0.9)
		assert.Eq(t, r.GuardAllowBelow, 0.6)
		assert.Eq(t, r.GuardTimeout, 10*time.Second)
	})
	t.Run("deny_at must exceed allow_below", func(t *testing.T) {
		_, err := buildGuard(nil, map[string]string{"guard_deny_at": "0.4", "guard_allow_below": "0.5"})
		if err == nil || !strings.Contains(err.Error(), "guard_deny_at") || !strings.Contains(err.Error(), "guard_allow_below") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("fallback needs guard_model", func(t *testing.T) {
		_, err := buildGuard(nil, map[string]string{"guard_fallback_model": "openrouter/x/y"})
		if err == nil || !strings.Contains(err.Error(), "guard_fallback_model") || !strings.Contains(err.Error(), "guard_model") {
			t.Fatalf("err = %v", err)
		}
		_, err = buildGuard(nil, map[string]string{"guard_fallback_model": "openrouter/x/y", "guard_model": "openrouter/a/b"})
		assert.NoErr(t, err)
	})
	t.Run("bad timeout", func(t *testing.T) {
		for _, v := range []string{"0s", "abc", "-1s"} {
			if _, err := buildGuard(nil, map[string]string{"guard_timeout": v}); err == nil {
				t.Errorf("guard_timeout=%q accepted", v)
			}
		}
	})
	t.Run("explicit guard_api without model errors", func(t *testing.T) {
		for _, c := range []struct{ env, local map[string]string }{
			{local: map[string]string{"guard_api": "chat"}},
			{env: map[string]string{"JAS_GUARD_API": "chat"}},
		} {
			_, err := buildGuard(c.env, c.local)
			if err == nil || !strings.Contains(err.Error(), "guard_model") {
				t.Fatalf("err = %v", err)
			}
		}
	})
	t.Run("guard_api auto without model is inert", func(t *testing.T) {
		for _, c := range []struct{ env, local map[string]string }{
			{local: map[string]string{"guard_api": "auto"}},
			{env: map[string]string{"JAS_GUARD_API": "auto"}},
		} {
			_, err := buildGuard(c.env, c.local)
			assert.NoErr(t, err)
		}
	})
	t.Run("guard_api rejects other values", func(t *testing.T) {
		_, err := buildGuard(nil, map[string]string{"guard_api": "x", "guard_model": "openrouter/x/y"})
		if err == nil || !strings.Contains(err.Error(), "guard_api") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("guard_api with model ok", func(t *testing.T) {
		r, err := buildGuard(nil, map[string]string{"guard_api": "chat", "guard_model": "openrouter/x/y"})
		assert.NoErr(t, err)
		assert.Eq(t, r.GuardAPI, "chat")
	})
	t.Run("env model", func(t *testing.T) {
		r, err := buildGuard(map[string]string{"JAS_GUARD_MODEL": "openrouter/typesafe/jev-1.13"}, nil)
		assert.NoErr(t, err)
		assert.Eq(t, r.GuardModel, "openrouter/typesafe/jev-1.13")
	})
}

func TestValidateGuard_ActionsNeedModel(t *testing.T) {
	_, err := buildGuard(nil, map[string]string{"guard_actions": "true", "web_tools": "true"})
	if err == nil || !strings.Contains(err.Error(), "guard_actions") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateGuard_ActionsNeedWebTools(t *testing.T) {
	_, err := buildGuard(nil, map[string]string{"guard_actions": "true", "guard_model": "openrouter/a/b", "web_tools": "false"})
	if err == nil || !strings.Contains(err.Error(), "guard_actions") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunSettings_GuardActionsEnv(t *testing.T) {
	r, err := buildGuard(nil, nil)
	assert.NoErr(t, err)
	assert.Eq(t, r.GuardActions, false)
	r, err = buildGuard(map[string]string{"JAS_GUARD_ACTIONS": "true"}, map[string]string{"guard_model": "openrouter/a/b", "web_tools": "true"})
	assert.NoErr(t, err)
	assert.Eq(t, r.GuardActions, true)
}
