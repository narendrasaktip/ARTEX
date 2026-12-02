package server

import (
	"strings"
	"testing"
)

// A URL in either field is operator intent. The seed text joins description and
// goal, so scope extraction must cover both; before this only the goal counted.
func TestCreateTaskApprovesScopeFromDescriptionAndGoal(t *testing.T) {
	g := newGateServer(t)
	goal := "Probe https://a.example.com/v1 for unauthenticated data exposure and record one record as evidence."
	code, body := g.do(t, "POST", "/api/tasks", `{"description":"also check https://b.example.org/x","goal":"`+goal+`"}`)
	id, _ := body["id"].(string)
	if code != 201 || id == "" {
		t.Fatalf("create: %d %v", code, body)
	}
	g.cleanupTask(t, id)
	rows, err := g.m.Assets().ListTaskScope(mustTaskID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	approved := map[string]bool{}
	for _, row := range rows {
		if row.ApprovedByOperator {
			approved[row.Domain] = true
		}
	}
	for _, want := range []string{"a.example.com", "b.example.org"} {
		if !approved[want] {
			t.Fatalf("%s is not operator-approved scope: %+v", want, rows)
		}
	}
}

// [targetless] must not approve anything even when a URL is quoted.
func TestCreateTaskTargetlessApprovesNoScope(t *testing.T) {
	g := newGateServer(t)
	goal := "[targetless] " + strings.Repeat("summarize the material ", 5) + "https://c.example.com/x"
	code, body := g.do(t, "POST", "/api/tasks", `{"description":"note","goal":"`+goal+`"}`)
	id, _ := body["id"].(string)
	if code != 201 || id == "" {
		t.Fatalf("create: %d %v", code, body)
	}
	g.cleanupTask(t, id)
	rows, err := g.m.Assets().ListTaskScope(mustTaskID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("targetless approved %+v", rows)
	}
}
