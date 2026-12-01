package server

import (
	"context"
	"testing"
	"time"
)

// RestartTask must resize a running task downward: StopTask tears the loops
// down, Run spawns exactly the new count. Needs PostgreSQL (ARTEX_PG_DSN).
func TestRestartTaskAppliesLowerWorkerCount(t *testing.T) {
	_, task, e := planningLoopFixture(t)
	task.Workers = 3
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.Run(ctx, task)
	if got := e.WorkerSlots(task.ID); got != 3 {
		t.Fatalf("initial slots = %d, want 3", got)
	}
	task.Workers = 1
	e.RestartTask(ctx, task)
	if got := e.WorkerSlots(task.ID); got != 1 {
		t.Fatalf("slots after restart = %d, want 1", got)
	}
	if !e.Started(task.ID) {
		t.Fatal("task not running after restart")
	}
}

// A paused task must stay paused across a restart (StopTask clears the flag).
func TestRestartTaskKeepsPause(t *testing.T) {
	_, task, e := planningLoopFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.Run(ctx, task)
	e.paused.Store(task.ID, true)
	task.Workers = 1
	e.RestartTask(ctx, task)
	if !e.IsPaused(task.ID) {
		t.Fatal("restart cleared the pause flag")
	}
	// give the loops a moment to settle so StopTask in cleanup does not race
	time.Sleep(20 * time.Millisecond)
}
