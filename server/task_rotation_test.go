package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The rotation audit must report the configured chain, the per-slot pins and,
// from real usage rows, whether calls actually spread across profiles.
func TestTaskLLMRotationProof(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, m: &Manager{pg: pg, tasks: map[string]*Task{}}}

	var ids []int64
	for _, name := range []string{"rot-a", "rot-b"} {
		var id int64
		if err := pg.QueryRow(`INSERT INTO llm_profiles(name,format,model,api_key) VALUES($1,'anthropic','test-model','k') RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rotate := true
	task, err := s.m.CreateTaskWithOptions("desc", "goal", db.TaskCreateOptions{
		LLMProfileIDs: ids, LLMRotate: &rotate, Workers: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_, _ = pg.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, task.ID)
		_, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{})
		_, _ = pg.Exec(`DELETE FROM llm_profiles WHERE id = ANY($1)`, ids)
		pg.Close()
	})

	for _, row := range []struct {
		slot, profile string
	}{{"work#1", "rot-a"}, {"work#2", "rot-b"}, {"work#1", "rot-a"}} {
		if err := pg.InsertLLMUsage(&db.LLMUsage{TaskID: task.ID, Worker: "worker", WorkerSlot: row.slot, ProfileName: row.profile, Status: "ok"}); err != nil {
			t.Fatal(err)
		}
	}

	r := httptest.NewRequest("GET", "/", nil)
	r.SetPathValue("id", task.ID)
	w := httptest.NewRecorder()
	s.taskLLMRotationHandler(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got taskRotationState
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Rotate || got.Source != "task_chain" {
		t.Fatalf("rotate=%v source=%s", got.Rotate, got.Source)
	}
	if len(got.Slots) != 2 || got.Slots[0].PinnedName != "rot-a" || got.Slots[1].PinnedName != "rot-b" {
		t.Fatalf("slots=%+v", got.Slots)
	}
	if !got.Proof.OK || got.Proof.DistinctProfiles != 2 || got.Proof.Calls != 3 {
		t.Fatalf("proof=%+v", got.Proof)
	}
	if got.Slots[0].Calls != 2 {
		t.Fatalf("slot call count=%d, want 2", got.Slots[0].Calls)
	}
	if len(got.RecentCalls) != 3 || got.RecentCalls[0].ProfileName != "rot-a" || got.RecentCalls[0].WorkerSlot != "work#1" {
		t.Fatalf("recent calls=%+v", got.RecentCalls)
	}
}

// Rotation off must not claim success even when several profiles were used.
func TestTaskLLMRotationOffIsNotOK(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, m: &Manager{pg: pg, tasks: map[string]*Task{}}}

	var pid int64
	if err := pg.QueryRow(`INSERT INTO llm_profiles(name,format,model,api_key) VALUES('rot-off','anthropic','m','k') RETURNING id`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	task, err := s.m.CreateTaskWithOptions("desc", "goal", db.TaskCreateOptions{LLMProfileIDs: []int64{pid}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_, _ = pg.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, task.ID)
		_, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{})
		_, _ = pg.Exec(`DELETE FROM llm_profiles WHERE id=$1`, pid)
		pg.Close()
	})
	_ = pg.InsertLLMUsage(&db.LLMUsage{TaskID: task.ID, Worker: "worker", WorkerSlot: "work#1", ProfileName: "rot-off", Status: "ok"})

	r := httptest.NewRequest("GET", "/", nil)
	r.SetPathValue("id", task.ID)
	w := httptest.NewRecorder()
	s.taskLLMRotationHandler(w, r)
	var got taskRotationState
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Rotate || got.Proof.OK {
		t.Fatalf("rotate=%v proof=%+v", got.Rotate, got.Proof)
	}
}
