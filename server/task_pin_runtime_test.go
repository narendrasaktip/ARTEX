package server

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

func pinRuntimeHooks(t *testing.T, sel taskLLMSelection) taskLLMStreamHooks {
	t.Helper()
	return taskLLMStreamHooks{
		current: func(context.Context) (taskLLMSelection, error) { return sel, nil },
		exhaust: func(taskLLMSelection, error) (db.TaskLLMTransition, error) {
			t.Error("strict pin mutated shared chain")
			return db.TaskLLMTransition{}, errors.New("unexpected exhaust")
		},
		transition: func(taskLLMSelection, db.TaskLLMTransition, error) { t.Error("strict pin emitted failover") },
	}
}

func pinRun(ctx context.Context, stream bool, hooks taskLLMStreamHooks) error {
	if stream {
		_, err := collectTaskLLMStream(streamTaskLLM(ctx, "pin-runtime", llm.CompletionRequest{}, hooks))
		return err
	}
	_, _, _, err := completeTaskLLM(ctx, "pin-runtime", llm.CompletionRequest{}, hooks)
	return err
}

func TestStrictPinSelectionExhaustedAndBinding(t *testing.T) {
	pt := &db.Task{LLMProfileIDs: []int64{11, 22}, LLMPin: true, LLMFailoverState: "exhausted"}
	for _, binding := range []*int64{nil, &pt.LLMProfileIDs[1]} {
		sel, err := strictPinSelection(taskLLMSelection{}, pt, 22, binding)
		if err != nil || sel.profileID != 22 || !sel.strictPin {
			t.Fatalf("selection=%+v err=%v", sel, err)
		}
	}
	for _, tc := range []struct {
		pin     int64
		binding *int64
	}{{22, &pt.LLMProfileIDs[0]}, {0, nil}, {99, nil}} {
		if _, err := strictPinSelection(taskLLMSelection{}, pt, tc.pin, tc.binding); err == nil {
			t.Fatalf("accepted invalid selection: %+v", tc)
		}
	}
}

func TestStrictPinRecoveryAndHealth(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, failure := range []string{"insufficient_quota", "status 503 unavailable"} {
			t.Run(fmt.Sprintf("stream=%v/%s", stream, failure), func(t *testing.T) {
				p := &flakyThenOKProvider{failCount: 4, failErr: errors.New(failure), okEvents: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "ok"}}}
				sel := taskLLMSelection{strictPin: true, profileID: 22, healthProfileID: 22, provider: p, retry: agent.RetryConfig{StreamInterval: time.Millisecond}}
				hooks := pinRuntimeHooks(t, sel)
				var statuses []bool
				health := 0
				hooks.waitStatus = func(_ taskLLMSelection, waiting bool, _ error) { statuses = append(statuses, waiting) }
				hooks.recordHealth = func(_ context.Context, id int64, gotStream, committed bool, err error) {
					if id != 22 || gotStream != stream {
						t.Error("incorrect health attribution")
					}
					health++
				}
				resetLLMFailStreak("pin-runtime", 22)
				noteLLMCallFailure("pin-runtime", 22)
				defer resetLLMFailStreak("pin-runtime", 22)
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := pinRun(ctx, stream, hooks); err != nil {
					t.Fatal(err)
				}
				if p.calls != 5 || health != 5 || len(statuses) != 2 || !statuses[0] || statuses[1] {
					t.Fatalf("calls=%d health=%d statuses=%v", p.calls, health, statuses)
				}
				llmFailStreaks.Lock()
				streak := llmFailStreaks.m[llmFailKey("pin-runtime", 22)]
				llmFailStreaks.Unlock()
				if streak != 1 {
					t.Fatalf("pin changed shared failure streak: %d", streak)
				}
			})
		}
	}
}

func TestStrictPinCancellationAndConcurrentHealthySlot(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			failed := &scriptedLLMProvider{err: errors.New("insufficient_quota")}
			hooks := pinRuntimeHooks(t, taskLLMSelection{strictPin: true, profileID: 11, provider: failed, retry: agent.RetryConfig{StreamInterval: time.Hour}})
			waiting := make(chan struct{})
			statuses := 0
			hooks.waitStatus = func(_ taskLLMSelection, w bool, _ error) {
				statuses++
				if w {
					close(waiting)
				}
			}
			done := make(chan error, 1)
			go func() { done <- pinRun(ctx, stream, hooks) }()
			select {
			case <-waiting:
			case <-time.After(time.Second):
				t.Fatal("slot did not wait")
			}
			healthy := &scriptedLLMProvider{events: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "healthy"}}}
			healthyHooks := pinRuntimeHooks(t, taskLLMSelection{strictPin: true, profileID: 22, provider: healthy})
			healthyHooks.waitStatus = func(taskLLMSelection, bool, error) { t.Error("healthy slot waited") }
			healthyCtx, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			if err := pinRun(healthyCtx, stream, healthyHooks); err != nil {
				t.Fatal(err)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancel did not interrupt wait")
			}
			if failed.calls != 1 || statuses != 1 || healthy.calls != 1 {
				t.Fatalf("failed=%d statuses=%d healthy=%d", failed.calls, statuses, healthy.calls)
			}
		})
	}
}

func TestStrictPinStreamCommittedNeverReplays(t *testing.T) {
	for _, failure := range []string{"insufficient_quota", "status 503 unavailable", "status 400 invalid"} {
		t.Run(failure, func(t *testing.T) {
			p := &scriptedLLMProvider{events: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "partial"}}, err: errors.New(failure)}
			hooks := pinRuntimeHooks(t, taskLLMSelection{strictPin: true, profileID: 11, provider: p})
			hooks.waitStatus = func(taskLLMSelection, bool, error) { t.Error("committed stream waited") }
			events, err := collectTaskLLMStream(streamTaskLLM(context.Background(), "pin-runtime", llm.CompletionRequest{}, hooks))
			if p.calls != 1 || len(events) != 1 || !isTaskLLMRuntimeError(err) || retryableWorkerModelError(harness.ReasonModelError, err) {
				t.Fatalf("calls=%d events=%v err=%v", p.calls, events, err)
			}
		})
	}
}

func TestStrictPinResolverWaitAndBreaker(t *testing.T) {
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "0")
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			registry := llmpool.NewRegistry(nil, nil)
			registry.Restore(11, llmpool.State{OpenUntil: time.Now().Add(time.Hour)})
			p := &scriptedLLMProvider{events: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "ok"}}}
			s := &Server{llmHealth: registry, provByProfile: map[int64]*provEntry{11: {prov: p, cfg: agent.Config{Retry: agent.RetryConfig{StreamInterval: time.Millisecond}}}}, capByProfile: map[int64]*llmpool.Pool{}}
			sel := taskLLMSelection{strictPin: true, profileID: 11}
			hooks := pinRuntimeHooks(t, sel)
			attempts := 0
			hooks.current = func(context.Context) (taskLLMSelection, error) {
				attempts++
				if attempts == 1 {
					return sel, errors.New("profile missing or invalid")
				}
				if attempts == 4 {
					registry.Reset(11)
				}
				return s.strictPinnedProvider(sel)
			}
			statuses := 0
			hooks.waitStatus = func(_ taskLLMSelection, w bool, _ error) { statuses++ }
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := pinRun(ctx, stream, hooks); err != nil {
				t.Fatal(err)
			}
			if p.calls != 1 || attempts != 4 || statuses != 2 {
				t.Fatalf("calls=%d attempts=%d statuses=%d", p.calls, attempts, statuses)
			}
		})
	}
}

func TestStrictPinSelectionDeadlineAndDeterministicError(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			hooks := pinRuntimeHooks(t, taskLLMSelection{strictPin: true, profileID: 11, retry: agent.RetryConfig{StreamInterval: -time.Second}})
			attempts := 0
			hooks.current = func(context.Context) (taskLLMSelection, error) {
				attempts++
				return taskLLMSelection{strictPin: true, profileID: 11}, errors.New("missing")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
			defer cancel()
			if err := pinRun(ctx, stream, hooks); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if attempts > 4 {
				t.Fatalf("busy loop: %d", attempts)
			}
			attempts = 0
			hooks.current = func(context.Context) (taskLLMSelection, error) {
				attempts++
				return taskLLMSelection{strictPin: true}, &taskLLMError{taskID: "pin-runtime", cause: errors.New("binding conflict")}
			}
			if err := pinRun(context.Background(), stream, hooks); !isTaskLLMRuntimeError(err) || attempts != 1 {
				t.Fatalf("attempts=%d err=%v", attempts, err)
			}
			p := &scriptedLLMProvider{err: errors.New("status 400 context length exceeded")}
			hooks = pinRuntimeHooks(t, taskLLMSelection{strictPin: true, profileID: 11, provider: p})
			if err := pinRun(context.Background(), stream, hooks); !isTaskLLMRuntimeError(err) || p.calls != 1 {
				t.Fatalf("calls=%d err=%v", p.calls, err)
			}
		})
	}
}
