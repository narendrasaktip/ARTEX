package db

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestLaneGateBlocksUntilCapabilityHeld is the self-check for the lane gate: an
// intent that consumes a capability must not be dispatchable until a verified
// held capability satisfies it, and must become dispatchable the moment one is
// recorded — then re-block if that capability is unverified.
func TestLaneGateBlocksUntilCapabilityHeld(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("lane gate", "exercise the lane dispatch gate", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	s := d.Exploration(task.ExplorationID)

	gated, err := s.AddIntent(map[string]any{
		"summary":  "forge the invoice callback once a session exists",
		"lane":     LanePayment,
		"consumes": []any{map[string]any{"verb": "login", "object": "member"}},
	}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.AddIntent(map[string]any{"summary": "enumerate the public catalogue"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unmet prerequisite: gated intent blocks with a plan-readable reason,
	//    unlaned intent dispatches untouched.
	n, err := s.GetNode(gated)
	if err != nil || n == nil {
		t.Fatalf("load gated intent: %v", err)
	}
	ok, reason, err := s.IntentLaneGate(n)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("gated intent must not pass the lane gate with no held capability")
	}
	if !strings.HasPrefix(reason, LaneGateReasonPrefix) || !strings.Contains(reason, LanePayment) || !strings.Contains(reason, "login") {
		t.Fatalf("reason must name the lane and the missing capability, got %q", reason)
	}
	pn, err := s.GetNode(plain)
	if err != nil || pn == nil {
		t.Fatalf("load plain intent: %v", err)
	}
	if ok, _, err := s.IntentLaneGate(pn); err != nil || !ok {
		t.Fatalf("an intent with no lane and no consumes must pass, got ok=%v err=%v", ok, err)
	}

	// 2. Record the capability UNVERIFIED: still blocked. A claimed foothold with
	//    no proving evidence must not release downstream work.
	unverified, err := s.AddNode(KindFact, map[string]any{
		"subtype": FactSubtypeCapability, "status": "held", "verified": false,
		"holder": "member_session", "verb": "login", "object": "member",
		"evidence": "guessed", "confidence": "inferred",
	}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := s.IntentLaneGate(n); ok {
		t.Fatal("an unverified capability must not release a gated intent")
	}

	// 3. Record it VERIFIED: the gate opens.
	verified, err := s.AddNode(KindFact, map[string]any{
		"subtype": FactSubtypeCapability, "status": "held", "verified": true,
		"holder": "member_session", "verb": "login", "object": "member",
		"evidence": "POST /api/login set session cookie", "confidence": "observed",
	}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, reason, err := s.IntentLaneGate(n); err != nil || !ok {
		t.Fatalf("a verified held capability must release the gated intent, got ok=%v reason=%q err=%v", ok, reason, err)
	}

	// 4. Consuming by node id works the same way.
	byID, err := s.AddIntent(map[string]any{
		"summary":  "reuse the session to read another member's invoice",
		"lane":     LaneObjectAuth,
		"consumes": []any{verified},
	}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	bn, err := s.GetNode(byID)
	if err != nil || bn == nil {
		t.Fatalf("load by-id intent: %v", err)
	}
	if ok, _, err := s.IntentLaneGate(bn); err != nil || !ok {
		t.Fatalf("consume-by-id of a verified capability must pass, got ok=%v err=%v", ok, err)
	}
	if ok, _, _ := s.IntentLaneGate(&Node{Kind: KindIntent, Payload: json.RawMessage(`{"consumes":[` + laneTestID(unverified) + `]}`)}); ok {
		t.Fatal("consume-by-id of an unverified capability must block")
	}

	// 5. Reopening by prefix releases exactly the gate-blocked intents.
	if err := s.SetIntentBlockedReason(gated, LaneGateReason(LanePayment, "capability \"login\" \"member\" (not held)")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetIntentBlockedReason(plain, "unrelated reason"); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.ReopenIntentsByBlockedReasonPrefix(LaneGateReasonPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if reopened != 1 {
		t.Fatalf("expected exactly the gated intent to reopen, got %d", reopened)
	}
}

func laneTestID(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestLaneGateDecisions runs with no database. The PG-backed test above skips
// when no DSN is configured, so the decision logic — the part that decides
// whether a worker is spent — needs assertions that always execute.
func TestLaneGateDecisions(t *testing.T) {
	if !ValidLane("") || !ValidLane(LanePayment) || ValidLane("payment") || ValidLane("PAYMENT-GATEWAY") {
		t.Fatal("ValidLane must accept the empty lane and the exact names only")
	}
	for _, lane := range LaneNames() {
		if LaneSkill(lane) == "" {
			t.Fatalf("lane %q has no covering skill", lane)
		}
		if !ValidLane(lane) {
			t.Fatalf("lane %q listed by LaneNames must be valid", lane)
		}
	}
	if got := LaneGateReason(LanePayment, `capability "login" "member" (not held)`); got != `lane-gate:payment-gateway requires capability "login" "member" (not held)` {
		t.Fatalf("reason format changed, planner prompt reads it: %q", got)
	}
	if got := LaneGateReason("", ""); got != LaneGateReasonPrefix+"unlaned" {
		t.Fatalf("empty lane/missing reason must still carry the prefix, got %q", got)
	}

	held := []capabilityKey{{ID: 42, Verb: "login", Object: "member"}}
	cases := []struct {
		name, raw, want string
	}{
		{"held by id", `42`, ""},
		{"missing by id", `7`, `capability #7`},
		{"held by verb/object", `{"verb":"login","object":"member"}`, ""},
		{"missing by verb/object", `{"verb":"login","object":"admin"}`, `"login" "admin"`},
		{"zero id is malformed", `0`, "malformed"},
		{"object only", `{"object":"member"}`, `"" "member"`},
		{"garbage", `"login"`, "malformed"},
	}
	for _, c := range cases {
		got := missingCapability(json.RawMessage(c.raw), held)
		if c.want == "" && got != "" {
			t.Fatalf("%s: expected satisfied, got %q", c.name, got)
		}
		if c.want != "" && !strings.Contains(got, c.want) {
			t.Fatalf("%s: expected %q in %q", c.name, c.want, got)
		}
	}

	// Fail-closed on unreadable payload: a corrupt intent must never dispatch.
	if ok, reason, _ := (&ExplorationStore{}).IntentLaneGate(&Node{Kind: KindIntent, Payload: json.RawMessage(`{`)}); ok || reason == "" {
		t.Fatalf("corrupt payload must block with a reason, got ok=%v reason=%q", ok, reason)
	}
	// Unknown lane blocks rather than falling through to dispatch.
	if ok, _, _ := (&ExplorationStore{}).IntentLaneGate(&Node{Kind: KindIntent, Payload: json.RawMessage(`{"lane":"payment"}`)}); ok {
		t.Fatal("unknown lane must block")
	}
	// No lane, no consumes: unchanged dispatch path.
	if ok, _, _ := (&ExplorationStore{}).IntentLaneGate(&Node{Kind: KindIntent, Payload: json.RawMessage(`{"summary":"public catalogue"}`)}); !ok {
		t.Fatal("an intent with no lane and no consumes must pass")
	}
	// Non-intent nodes are never gated.
	if ok, _, _ := (&ExplorationStore{}).IntentLaneGate(&Node{Kind: KindFact}); !ok {
		t.Fatal("a fact must not be gated")
	}
}
