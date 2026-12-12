package server

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/sandbox"
)

// reapClient records Delete calls; every other runner call is a no-op. A task id
// listed in missing answers DELETE with ErrNotFound, standing in for a runner
// that holds no resources for that conversation.
type reapClient struct {
	mu      sync.Mutex
	deleted []string
	missing map[string]bool
}

func (c *reapClient) Health(context.Context) (sandbox.HealthResponse, error) {
	return sandbox.HealthResponse{}, nil
}
func (c *reapClient) Exec(context.Context, string, sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	return sandbox.ExecResponse{}, nil
}
func (c *reapClient) Kill(context.Context, string) (sandbox.KillResponse, error) {
	return sandbox.KillResponse{}, nil
}
func (c *reapClient) Delete(_ context.Context, taskID string) (sandbox.DeleteResponse, error) {
	c.mu.Lock()
	c.deleted = append(c.deleted, taskID)
	missing := c.missing[taskID]
	c.mu.Unlock()
	if missing {
		return sandbox.DeleteResponse{}, fmt.Errorf("%w: %s", sandbox.ErrNotFound, taskID)
	}
	return sandbox.DeleteResponse{}, nil
}

func (c *reapClient) has(taskID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range c.deleted {
		if id == taskID {
			return true
		}
	}
	return false
}

// TestReapIdleConvSandboxes checks the reaper tears down the sandbox of an
// abandoned thread and leaves a busy one alone.
func TestReapIdleConvSandboxes(t *testing.T) {
	s, _ := newRetestServer(t)
	pg := s.m.pg
	idle, err := pg.CreateConversation("auto", "reap idle", nil)
	if err != nil {
		t.Fatal(err)
	}
	busy, err := pg.CreateConversation("auto", "reap busy", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.chatMu.Lock()
		clear(s.chatBusy)
		s.chatMu.Unlock()
		for _, id := range []int64{idle.ID, busy.ID} {
			_, _ = pg.Exec(`DELETE FROM conversations WHERE id=$1`, id)
		}
	})
	// Both far in the past so they sort ahead of any other test's rows; the busy
	// one is newer so it is not the one the batch cap drops.
	if _, err := pg.Exec(`UPDATE conversations SET updated_at = now() - interval '100 years' WHERE id=$1`, idle.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`UPDATE conversations SET updated_at = now() - interval '99 years' WHERE id=$1`, busy.ID); err != nil {
		t.Fatal(err)
	}
	s.chatMu.Lock()
	s.chatBusy[s.convBusyKey(busy.ID)] = true
	s.chatMu.Unlock()

	cl := &reapClient{}
	s.sandboxClient = cl
	s.sandboxMode = sandbox.ModeRequired
	newScheduler(s).reapIdleConvSandboxes()

	if !cl.has(s.convBusyKey(idle.ID)) {
		t.Fatalf("idle conversation %d was not reaped (deleted=%v)", idle.ID, cl.deleted)
	}
	if cl.has(s.convBusyKey(busy.ID)) {
		t.Fatalf("busy conversation %d was reaped", busy.ID)
	}
}

// TestIdleConversationIDsOrderAndLimit pins the query contract the reaper relies
// on: oldest first, capped.
func TestIdleConversationIDsOrderAndLimit(t *testing.T) {
	s, _ := newRetestServer(t)
	pg := s.m.pg
	var ids []int64
	for i := 0; i < 3; i++ {
		c, err := pg.CreateConversation("auto", "idle order", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = pg.Exec(`DELETE FROM conversations WHERE id=$1`, id)
		}
	})
	for i, id := range ids {
		age := 100 - i
		if _, err := pg.Exec(`UPDATE conversations SET updated_at = now() - make_interval(years => $2) WHERE id=$1`, id, age); err != nil {
			t.Fatal(err)
		}
	}
	got, err := pg.IdleConversationIDs(time.Now().Add(-time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("limit not applied: got %d ids", len(got))
	}
	if got[0] != ids[0] || got[1] != ids[1] {
		t.Fatalf("want oldest first %v, got %v", ids[:2], got)
	}
}

// TestReapSkipsConversationsWithNoSandbox is the regression for the address-pool
// leak: the batch cap used to take the five oldest idle rows every tick, and when
// those five held no runner resources (DELETE -> 404) the loop made no progress,
// so no conversation behind them was ever reaped and the task networks piled up
// until Docker ran out of pools.
func TestReapSkipsConversationsWithNoSandbox(t *testing.T) {
	s, _ := newRetestServer(t)
	pg := s.m.pg

	var ids []int64
	for i := 0; i < 8; i++ {
		c, err := pg.CreateConversation("auto", "reap starvation", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	t.Cleanup(func() {
		s.chatMu.Lock()
		clear(s.chatBusy)
		s.chatMu.Unlock()
		for _, id := range ids {
			_, _ = pg.Exec(`DELETE FROM conversations WHERE id=$1`, id)
		}
	})
	// Oldest-first: the first five are the ones the old batch cap always picked.
	for i, id := range ids {
		age := 100 - i
		if _, err := pg.Exec(`UPDATE conversations SET updated_at = now() - make_interval(years => $2) WHERE id=$1`, id, age); err != nil {
			t.Fatal(err)
		}
	}

	cl := &reapClient{missing: map[string]bool{}}
	for _, id := range ids[:5] {
		cl.missing[s.convBusyKey(id)] = true // runner holds nothing for these
	}
	s.sandboxClient = cl
	s.sandboxMode = sandbox.ModeRequired

	sc := newScheduler(s)
	sc.reapIdleConvSandboxes()
	// One tick must reach past the five empty rows and tear down a real sandbox.
	if len(cl.deleted) == 0 {
		t.Fatal("reaper made no progress past conversations that hold no sandbox")
	}
	for _, id := range ids[:5] {
		if cl.has(s.convBusyKey(id)) {
			t.Fatalf("conversation %d has no sandbox and must not be counted as reaped", id)
		}
	}
	// A second tick continues the walk instead of re-examining the same five.
	before := len(cl.deleted)
	sc.reapIdleConvSandboxes()
	if len(cl.deleted) <= before {
		t.Fatal("reaper stalled: the second tick re-examined the same rows")
	}
}
