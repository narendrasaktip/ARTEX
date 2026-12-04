package db

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
)

// mcpRowState reports whether an (agent, mcp) row exists and whether it is
// enabled. Same distinction as skillRowState: seedBuiltinMCPVisibility is
// insert-if-absent, so "never seeded" and "explicitly turned off" must differ.
func mcpRowState(t *testing.T, d *DB, agentID, serverID int64) (exists, enabled bool) {
	t.Helper()
	err := d.QueryRow(`SELECT enabled FROM agent_visibility
WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2 AND mcp_tool_name=''`, agentID, serverID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false
	}
	if err != nil {
		t.Fatalf("read mcp visibility row (%d, %d): %v", agentID, serverID, err)
	}
	return true, enabled
}

// TestMCPVisibilityOffIsNotResurrectedBySeed pins the same policy for MCP that
// TestSkillVisibilityOffIsNotResurrectedBySeed pins for skills. Without it the
// seed would silently re-grant a server the operator revoked, because the seed
// only inserts and a DELETE leaves nothing to conflict with.
func TestMCPVisibilityOffIsNotResurrectedBySeed(t *testing.T) {
	const server = "browser" // seeded by db.go, and in builtinMCPVisibility
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	var serverID int64
	all, err := d.ListMCP()
	if err != nil {
		t.Fatalf("list mcp: %v", err)
	}
	for _, m := range all {
		if m.Name == server {
			serverID = m.ID
		}
	}
	if serverID == 0 {
		t.Fatalf("seeded server %q missing", server)
	}

	// Restore every agent the seed touches, then close — one cleanup, in that
	// order (t.Cleanup is LIFO, so a later Close would shut the pool first).
	type agentState struct {
		id  int64
		ids []int64
	}
	var states []agentState
	for _, key := range []string{"pentest", "worker"} {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		orig, err := d.AgentVisible(ag.ID, "mcp")
		if err != nil {
			t.Fatalf("read original visibility for %q: %v", key, err)
		}
		states = append(states, agentState{id: ag.ID, ids: orig})
	}
	t.Cleanup(func() {
		for _, st := range states {
			if err := d.SetAgentVisibilityKind(st.id, "mcp", st.ids); err != nil {
				t.Errorf("restore mcp visibility for agent %d: %v", st.id, err)
			}
		}
		d.Close()
	})

	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent missing: %v", err)
	}

	// Baseline: visible, and seeding again is a no-op (control).
	if err := d.ToggleVisibility(worker.ID, "mcp", serverID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinMCPVisibility(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if ids, _ := d.AgentVisible(worker.ID, "mcp"); !slices.Contains(ids, serverID) {
		t.Fatalf("baseline: %s should be visible to worker after seeding, got %v", server, ids)
	}

	// Toggle-off must leave a disabled row behind...
	if err := d.ToggleVisibility(worker.ID, "mcp", serverID, false); err != nil {
		t.Fatal(err)
	}
	if ids, _ := d.AgentVisible(worker.ID, "mcp"); slices.Contains(ids, serverID) {
		t.Fatalf("after toggle-off %s is still visible: %v", server, ids)
	}
	exists, enabled := mcpRowState(t, d, worker.ID, serverID)
	if !exists {
		t.Fatalf("toggle-off deleted the %s row; an explicit off must be recorded, not erased", server)
	}
	if enabled {
		t.Fatalf("toggle-off left %s enabled=true", server)
	}

	// ...and the next startup must respect it.
	if err := d.seedBuiltinMCPVisibility(); err != nil {
		t.Fatalf("seed after toggle-off: %v", err)
	}
	if ids, _ := d.AgentVisible(worker.ID, "mcp"); slices.Contains(ids, serverID) {
		t.Fatalf("seed resurrected %s for worker after an explicit toggle-off: %v", server, ids)
	}

	// Same for the bulk setter used by the agent editor.
	if err := d.ToggleVisibility(worker.ID, "mcp", serverID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentVisibilityKind(worker.ID, "mcp", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinMCPVisibility(); err != nil {
		t.Fatalf("seed after clear: %v", err)
	}
	if ids, _ := d.AgentVisible(worker.ID, "mcp"); len(ids) != 0 {
		t.Fatalf("seed resurrected mcp after SetAgentVisibilityKind(nil): %v", ids)
	}

	// The server-delete path is different on purpose: DeleteMCP removes the rows
	// with the server, so a re-created server may be seeded again as visible.
	if err := d.ToggleVisibility(worker.ID, "mcp", serverID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM agent_visibility WHERE resource_kind='mcp' AND resource_id=$1`, serverID); err != nil {
		t.Fatal(err)
	}
	if exists, _ := mcpRowState(t, d, worker.ID, serverID); exists {
		t.Fatalf("server-delete path left a %s row behind", server)
	}
	if err := d.seedBuiltinMCPVisibility(); err != nil {
		t.Fatalf("seed after server delete: %v", err)
	}
	if ids, _ := d.AgentVisible(worker.ID, "mcp"); !slices.Contains(ids, serverID) {
		t.Fatalf("a deleted-then-seeded %s should be visible again, got %v", server, ids)
	}
}

// TestBuiltinMCPVisibilityAgentsExist keeps the map honest: a typo in an agent
// key makes the seed a silent no-op (the INSERT..SELECT matches no row), so the
// server would ship with no default visibility at all.
func TestBuiltinMCPVisibilityAgentsExist(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	defer d.Close()
	for server, keys := range BuiltinMCPVisibility() {
		if len(keys) == 0 {
			t.Errorf("server %q has no default agent", server)
		}
		for _, key := range keys {
			ag, err := d.GetAgentByKey(key)
			if err != nil {
				t.Fatalf("agent %q: %v", key, err)
			}
			if ag == nil {
				t.Errorf("server %q names unknown agent %q", server, key)
			}
		}
	}
}
