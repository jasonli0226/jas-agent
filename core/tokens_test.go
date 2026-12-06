package core_test

import (
	"context"

	"errors"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"math"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

func TestTokenPool_ReserveSettle(t *testing.T) {
	p := core.NewTokenPool("w", 100, nil)
	r1, err := p.Reserve(60)
	assert.NoErr(t, err)
	_, err = p.Reserve(50)
	var be *core.BudgetError
	if !errors.As(err, &be) || be.Pool != "w" {
		t.Fatalf("want BudgetError on w, got %v", err)
	}
	r1.Settle(30)
	r1.Settle(10) // idempotent: first settle wins
	_, err = p.Reserve(50)
	assert.NoErr(t, err)
	assert.Eq(t, p.Used(), 80)
}

func TestTokenPool_ParentCapsChild(t *testing.T) {
	parent := core.NewTokenPool("parent", 100, nil)
	child := core.NewTokenPool("part", 1000, parent)
	_, err := child.Reserve(150)
	var be *core.BudgetError
	if !errors.As(err, &be) || be.Pool != "parent" {
		t.Fatalf("want BudgetError on parent, got %v", err)
	}
	assert.Eq(t, child.Used(), 0)
	assert.Eq(t, parent.Used(), 0)
}

func TestTokenPool_UnlimitedWhenZero(t *testing.T) {
	p := core.NewTokenPool("x", 0, nil)
	_, err := p.Reserve(1 << 30)
	assert.NoErr(t, err)
}

func TestTokenPool_ConcurrentNeverOvershoots(t *testing.T) {
	p := core.NewTokenPool("w", 100, nil)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Reserve(10); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Eq(t, int(ok.Load()), 10)
}

func TestSession_TurnResultNamesRefusingPool(t *testing.T) {
	r := newRig(t, []fake.Turn{{Text: "never"}})
	parentPool := core.NewTokenPool("parent", 10, nil)
	part := core.NewTokenPool("part/a", 1_000_000, parentPool)
	s, err := core.NewSession(core.SessionConfig{
		Provider: r.prov, Model: "m", Exec: r.cfg.Exec, Log: r.cfg.Log, Tokens: part,
	})
	assert.NoErr(t, err)
	res, err := s.Send(context.Background(), "hi")
	assert.NoErr(t, err)
	assert.Eq(t, res.Code, core.ExitBudget)
	assert.Eq(t, res.Reason, "tokens")
	assert.Eq(t, res.Pool, "parent")
}

func TestChargeTokens(t *testing.T) {
	cases := []struct {
		name          string
		u             providers.Usage
		weight, write float64
		want          int
	}{
		{"no cache", providers.Usage{PromptTokens: 1000, CompletionTokens: 50}, 0.1, 1.25, 1050},
		{"cached", providers.Usage{PromptTokens: 1000, CachedTokens: 900, CompletionTokens: 50}, 0.1, 1.25, 240},
		{"weight 1", providers.Usage{PromptTokens: 1000, CachedTokens: 900, CompletionTokens: 50}, 1, 1.25, 1050},
		{"cached above prompt", providers.Usage{PromptTokens: 1000, CachedTokens: 5000, CompletionTokens: 50}, 0.1, 1.25, 150},
		{"negative cached", providers.Usage{PromptTokens: 1000, CachedTokens: -5, CompletionTokens: 50}, 0.1, 1.25, 1050},
		{"rounds half up", providers.Usage{PromptTokens: 10, CachedTokens: 5}, 0.1, 1.25, 6},
		{"cache write", providers.Usage{PromptTokens: 1000, CacheWriteTokens: 800, CompletionTokens: 50}, 0.1, 1.25, 1250},
		{"read and write", providers.Usage{PromptTokens: 1000, CachedTokens: 500, CacheWriteTokens: 400, CompletionTokens: 50}, 0.1, 1.25, 700},
		{"write above uncached", providers.Usage{PromptTokens: 1000, CachedTokens: 900, CacheWriteTokens: 5000}, 0.1, 1.25, 215},
		{"negative write", providers.Usage{PromptTokens: 1000, CacheWriteTokens: -5}, 0.1, 1.25, 1000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Eq(t, core.ChargeTokens(c.u, c.weight, c.write), c.want)
		})
	}
}

var cachedUsage = providers.Usage{PromptTokens: 1000, CachedTokens: 900, CompletionTokens: 50}

func TestTokenPool_SettleUsageUsesRootWeight(t *testing.T) {
	root := core.NewTokenPool("parent", 0, nil)
	root.SetCachedWeight(0.1)
	child := core.NewTokenPool("part/a", 0, root)
	r, err := child.Reserve(1050)
	assert.NoErr(t, err)
	r.SettleUsage(cachedUsage)
	assert.Eq(t, child.Used(), 240)
	assert.Eq(t, root.Used(), 240)
}

var writeUsage = providers.Usage{PromptTokens: 1000, CacheWriteTokens: 800, CompletionTokens: 50}

func TestTokenPool_SettleUsageUsesRootWriteWeight(t *testing.T) {
	root := core.NewTokenPool("parent", 0, nil)
	root.SetCacheWriteWeight(1.25)
	child := core.NewTokenPool("part/a", 0, root)
	r, err := child.Reserve(1050)
	assert.NoErr(t, err)
	r.SettleUsage(writeUsage)
	assert.Eq(t, child.Used(), 1250)
	assert.Eq(t, root.Used(), 1250)
}

// An unset or out-of-range write weight charges cache writes at 1, like
// any other prompt token.
func TestTokenPool_SettleUsageBadWriteWeightIsOne(t *testing.T) {
	for _, w := range []float64{0, math.NaN(), math.Inf(1), 0.5, 11} {
		p := core.NewTokenPool("run", 0, nil)
		p.SetCacheWriteWeight(w)
		r, err := p.Reserve(1050)
		assert.NoErr(t, err)
		r.SettleUsage(writeUsage)
		assert.Eq(t, p.Used(), 1050)
	}
}

func TestTokenPool_SettleUsageUnsetWeightIsFull(t *testing.T) {
	p := core.NewTokenPool("run", 0, nil)
	r, err := p.Reserve(1050)
	assert.NoErr(t, err)
	r.SettleUsage(cachedUsage)
	assert.Eq(t, p.Used(), 1050)
}

// A weight outside (0, 1], NaN included, set by a direct caller charges in
// full rather than undercharging or overcharging.
func TestTokenPool_SettleUsageBadWeightIsFull(t *testing.T) {
	for _, w := range []float64{math.NaN(), 1.5, -0.2} {
		p := core.NewTokenPool("run", 0, nil)
		p.SetCachedWeight(w)
		r, err := p.Reserve(1050)
		assert.NoErr(t, err)
		r.SettleUsage(cachedUsage)
		assert.Eq(t, p.Used(), 1050)
	}
}

func TestSession_CachedTokensChargedAtWeight(t *testing.T) {
	r := newRig(t, []fake.Turn{{Text: "done", Usage: cachedUsage}})
	pool := core.NewTokenPool("run", 0, nil)
	pool.SetCachedWeight(0.1)
	s, err := core.NewSession(core.SessionConfig{
		Provider: r.prov, Model: "m", Exec: r.cfg.Exec, Log: r.cfg.Log, Tokens: pool,
	})
	assert.NoErr(t, err)
	_, err = s.Send(context.Background(), "hi")
	assert.NoErr(t, err)
	assert.Eq(t, pool.Used(), 240)
}

// usage events carry reasoning and cache-write counts only when the
// provider reported them, so older logs and plain providers look the same.
func TestSession_UsageEventDetails(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Text: "a", Usage: providers.Usage{PromptTokens: 100, CompletionTokens: 500, ReasoningTokens: 480, CacheWriteTokens: 90}},
		{Text: "b", Usage: providers.Usage{PromptTokens: 100, CompletionTokens: 5}},
	})
	s := newSession(t, r)
	ctx := context.Background()
	send(t, s, ctx, "one")
	send(t, s, ctx, "two")
	usage := eventsOf(r.events(t), "usage")
	assert.Eq(t, len(usage), 2)
	assert.Eq[any](t, usage[0]["reasoning_tokens"], float64(480))
	assert.Eq[any](t, usage[0]["cache_write_tokens"], float64(90))
	_, hasReasoning := usage[1]["reasoning_tokens"]
	_, hasWrite := usage[1]["cache_write_tokens"]
	assert.Eq(t, hasReasoning, false)
	assert.Eq(t, hasWrite, false)
}

// session_ended carries every token total, so a jas run --json consumer
// gets the whole breakdown from the last event.
func TestSession_EndedCarriesTokenTotals(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Text: "a", Usage: providers.Usage{PromptTokens: 100, CachedTokens: 60, CacheWriteTokens: 30, CompletionTokens: 500, ReasoningTokens: 480}},
	})
	s := newSession(t, r)
	res := send(t, s, context.Background(), "one")
	assert.NoErr(t, s.Close(res.Status, res.Code))
	ended := eventsOf(r.events(t), "session_ended")
	assert.Eq(t, len(ended), 1)
	assert.Eq[any](t, ended[0]["cached_tokens"], float64(60))
	assert.Eq[any](t, ended[0]["cache_write_tokens"], float64(30))
	assert.Eq[any](t, ended[0]["reasoning_tokens"], float64(480))
}
