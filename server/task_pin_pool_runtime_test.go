package server

import (
	"context"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/norma/llm"
)

func TestStrictPinKeepsSingleProfileThrottleAndHealth(t *testing.T) {
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "1")
	registry := llmpool.NewRegistry(nil, nil)
	p := &scriptedLLMProvider{events: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "ok"}}}
	s := &Server{llmHealth: registry, provByProfile: map[int64]*provEntry{11: {prov: p, cfg: agent.Config{}}}, capByProfile: map[int64]*llmpool.Pool{}}
	sel, err := s.strictPinnedProvider(taskLLMSelection{strictPin: true, profileID: 11})
	if err != nil {
		t.Fatal(err)
	}
	pool, ok := sel.provider.(*llmpool.Pool)
	if !ok || len(pool.Members()) != 1 || pool.Head().ID != 11 || pool.Head().MaxConcurrent != 1 || sel.healthProfileID != 0 {
		t.Fatalf("incorrect strict provider: %+v", sel)
	}
	again, err := s.strictPinnedProvider(taskLLMSelection{strictPin: true, profileID: 11})
	if err != nil || again.provider != sel.provider {
		t.Fatal("profile semaphore not reused")
	}
	registry.Restore(11, llmpool.State{Fails: 2})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := pinRun(ctx, false, pinRuntimeHooks(t, sel)); err != nil {
		t.Fatal(err)
	}
	if registry.Get(11).Fails != 0 || p.calls != 1 {
		t.Fatal("pool did not report profile recovery")
	}
	registry.Restore(11, llmpool.State{OpenUntil: time.Now().Add(time.Hour)})
	if _, err := s.strictPinnedProvider(sel); err == nil {
		t.Fatal("open breaker bypassed")
	}
}
