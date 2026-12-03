package db

import (
	"slices"
	"testing"
)

// An asset id from another task (or a deleted one) must not be linked to a
// finding: the findings page would show the other task's domain.
func TestRecordFindingDropsForeignAssets(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	taskA, err := d.CreateTask("asset filter A", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(taskA.ID)
	taskB, err := d.CreateTask("asset filter B", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(taskB.ID)
	insertAsset := func(domain string, taskID int64) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,task_ids) VALUES('service',$1,$1,ARRAY[$2::bigint]) RETURNING id`, domain, taskID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine := insertAsset("mine.example", taskA.ID)
	foreign := insertAsset("foreign.example", taskB.ID)
	rec, err := d.Exploration(taskA.ExplorationID).RecordFinding(t.Context(), RecordFindingInput{
		TaskID: taskA.ID, ExplorationID: taskA.ExplorationID, Severity: "low", Summary: "linked",
		AssetIDs: []int64{mine, foreign, 999999999},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteFinding(rec.FindingID)
	if !slices.Equal(rec.AssetIDs, []int64{mine}) {
		t.Fatalf("linked=%v, want only %d", rec.AssetIDs, mine)
	}
	var raw string
	if err := d.QueryRow(`SELECT asset_ids::text FROM findings WHERE id=$1`, rec.FindingID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != "["+itoa(mine)+"]" {
		t.Fatalf("stored asset_ids=%s", raw)
	}
}
