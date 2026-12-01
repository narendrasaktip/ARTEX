package server

import (
	"context"
	"testing"
)

// ScaleWorkers must be a no-op for a task whose engine never started, and must
// never spawn loops for a task that is being deleted.
func TestScaleWorkersNoopWhenNotStarted(t *testing.T) {
	e := NewEngine(nil)
	task := &Task{ID: "t1", Workers: 8}
	if got := e.ScaleWorkers(task); got != 0 {
		t.Fatalf("ScaleWorkers on a not-started task = %d, want 0", got)
	}
	if _, ok := e.workerSlots.Load("t1"); ok {
		t.Fatal("ScaleWorkers recorded slots for a task that never started")
	}
}

// A raised count spawns exactly the missing loops and records the new total.
func TestScaleWorkersSpawnsMissingLoops(t *testing.T) {
	e := NewEngine(nil)
	rt := e.registerTaskRoutines(context.Background(), "t1", 1)
	if rt == nil {
		t.Fatal("runtime was not registered")
	}
	e.started.Store("t1", true)
	e.workerSlots.Store("t1", int64(2))

	task := &Task{ID: "t1", Workers: 5}
	if got := e.ScaleWorkers(task); got != 5 {
		t.Fatalf("ScaleWorkers = %d, want 5", got)
	}
	if v, _ := e.workerSlots.Load("t1"); v.(int64) != 5 {
		t.Fatalf("workerSlots = %v, want 5", v)
	}
	// Shrinking is not supported: the live count stays put.
	task.Workers = 1
	if got := e.ScaleWorkers(task); got != 5 {
		t.Fatalf("ScaleWorkers shrink = %d, want 5 (loops are never killed)", got)
	}
	rt.cancel(nil)
}
