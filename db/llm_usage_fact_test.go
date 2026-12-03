package db

import (
	"strconv"
	"testing"
)

// A fact run reports the profile of the worker slot that wrote it, and does not
// borrow a call from another slot.
func TestRecentTaskFactProfiles(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	tk, err := d.CreateTask("fact profile", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)
	s := d.Exploration(tk.ExplorationID)
	if _, err := d.Exec(`INSERT INTO llm_usage(task_id,exploration_id,worker,worker_slot,profile_name,status) VALUES($1,$2,'worker','work#1','profile-a','ok')`, tk.ID, tk.ExplorationID); err != nil {
		t.Fatal(err)
	}
	var fact int64
	if err := d.QueryRow(`INSERT INTO exploration_nodes(exploration_id,kind,payload,priority,state,origin,owner) VALUES($1,'fact','{}',5,'confirmed','worker','work#1') RETURNING id`, tk.ExplorationID).Scan(&fact); err != nil {
		t.Fatal(err)
	}
	var other int64
	if err := d.QueryRow(`INSERT INTO exploration_nodes(exploration_id,kind,payload,priority,state,origin,owner) VALUES($1,'fact','{}',5,'confirmed','worker','work#2') RETURNING id`, tk.ExplorationID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	got, err := d.RecentTaskFactProfiles(strconv.FormatInt(tk.ID, 10), tk.ExplorationID, 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]LLMFactProfile{}
	for _, f := range got {
		byID[f.FactID] = f
	}
	if byID[fact].ProfileName != "profile-a" || byID[fact].WorkerSlot != "work#1" {
		t.Fatalf("fact profile=%+v", byID[fact])
	}
	if byID[other].ProfileName != "" {
		t.Fatalf("other slot borrowed %q", byID[other].ProfileName)
	}
	_ = s
}
