package db

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Lanes group intents by the prerequisite they share, so the planner can queue
// work whose precondition does not exist yet without the dispatcher running it
// and burning a worker on a guaranteed failure. A lane is orchestration
// metadata, never a permission: scope, intercept rules and constraints still
// apply unchanged to every intent inside one.
const (
	LaneRecon      = "recon"
	LaneAuth       = "auth-session"
	LanePayment    = "payment-gateway"
	LaneLogic      = "business-logic"
	LaneObjectAuth = "object-auth"
	LaneCrypto     = "crypto-secret"
)

// laneSkill names the skill that covers each lane. It is documentation the
// agent reads, not a dispatch mechanism: the worker still picks its skill from
// the intent text.
var laneSkill = map[string]string{
	LaneRecon:      "api-recon",
	LaneAuth:       "auth-account-lifecycle",
	LanePayment:    "payment-gateway",
	LaneLogic:      "business-logic",
	LaneObjectAuth: "idor-bola",
	LaneCrypto:     "payment-gateway",
}

// ValidLane reports whether lane is known. The empty lane is valid: an intent
// created without one dispatches exactly as it did before lanes existed.
func ValidLane(lane string) bool {
	if lane == "" {
		return true
	}
	_, ok := laneSkill[lane]
	return ok
}

// LaneSkill returns the skill covering lane, "" when lane is unknown.
func LaneSkill(lane string) string { return laneSkill[lane] }

// LaneNames lists every lane in stable order, for the add_intent schema and
// for the error message a rejected lane gets.
func LaneNames() []string {
	out := make([]string, 0, len(laneSkill))
	for k := range laneSkill {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LaneGateReasonPrefix marks an intent blocked by the dispatch gate. The exact
// prefix is load-bearing: ReopenIntentsByBlockedReasonPrefix matches on it to
// release every gated intent when a capability lands.
const LaneGateReasonPrefix = "lane-gate:"

// LaneGateReason is the blocked_reason written when a prerequisite is missing.
// It names the lane and what is missing, so the planner plans the unblocking
// intent instead of re-queueing the blocked one.
func LaneGateReason(lane, missing string) string {
	if lane == "" {
		lane = "unlaned"
	}
	if missing == "" {
		return LaneGateReasonPrefix + lane
	}
	return fmt.Sprintf("%s%s requires %s", LaneGateReasonPrefix, lane, missing)
}

// capabilityKey is one held capability in the shape the gate matches a consume
// entry against: by node id, or by the (verb, object) pair it names.
type capabilityKey struct {
	ID     int64
	Verb   string
	Object string
}

// heldCapabilities reads every capability this task holds AND verified.
// Unverified capabilities are deliberately absent: a claimed foothold with no
// proving finding/fact/traffic reference must not release downstream work.
func (s *ExplorationStore) heldCapabilities() ([]capabilityKey, error) {
	nodes, err := s.ListByKind(KindFact, 2000)
	if err != nil {
		return nil, err
	}
	out := make([]capabilityKey, 0, 8)
	for _, n := range nodes {
		var p struct {
			Subtype  string `json:"subtype"`
			Status   string `json:"status"`
			Verb     string `json:"verb"`
			Object   string `json:"object"`
			Verified bool   `json:"verified"`
		}
		if json.Unmarshal(n.Payload, &p) != nil || p.Subtype != FactSubtypeCapability {
			continue
		}
		if p.Status == "" {
			p.Status = "held"
		}
		if p.Status != "held" || !p.Verified {
			continue
		}
		out = append(out, capabilityKey{ID: n.ID, Verb: p.Verb, Object: p.Object})
	}
	return out, nil
}

// IntentLaneGate decides whether an intent may be dispatched now. Fail-closed:
// an unreadable payload, an unknown lane, or a consumed capability that is not
// held+verified all block with a reason rather than dispatching. An intent with
// no lane and no consumes passes unchanged.
func (s *ExplorationStore) IntentLaneGate(n *Node) (ok bool, reason string, err error) {
	if n == nil || n.Kind != KindIntent {
		return true, "", nil
	}
	var p struct {
		Lane     string            `json:"lane"`
		Consumes []json.RawMessage `json:"consumes"`
	}
	if len(n.Payload) > 0 {
		if err := json.Unmarshal(n.Payload, &p); err != nil {
			return false, LaneGateReason("", "a readable intent payload"), nil
		}
	}
	lane := strings.TrimSpace(p.Lane)
	if !ValidLane(lane) {
		return false, LaneGateReason(lane, "a known lane"), nil
	}
	if len(p.Consumes) == 0 {
		return true, "", nil
	}
	held, err := s.heldCapabilities()
	if err != nil {
		return false, "", err
	}
	for _, raw := range p.Consumes {
		if missing := missingCapability(raw, held); missing != "" {
			return false, LaneGateReason(lane, missing), nil
		}
	}
	return true, "", nil
}

// missingCapability returns "" when raw names a held capability, else a short
// human description of what is missing. A consume entry is either a capability
// node id or a {verb, object} reference.
func missingCapability(raw json.RawMessage, held []capabilityKey) string {
	var id int64
	if json.Unmarshal(raw, &id) == nil && id > 0 {
		for _, h := range held {
			if h.ID == id {
				return ""
			}
		}
		return fmt.Sprintf("capability #%d (not held)", id)
	}
	var ref struct {
		Verb   string `json:"verb"`
		Object string `json:"object"`
	}
	if json.Unmarshal(raw, &ref) != nil || (ref.Verb == "" && ref.Object == "") {
		return "a malformed consumes entry"
	}
	for _, h := range held {
		if h.Verb == ref.Verb && h.Object == ref.Object {
			return ""
		}
	}
	return fmt.Sprintf("capability %q %q (not held)", ref.Verb, ref.Object)
}

// ReopenIntentsByBlockedReasonPrefix releases every intent the dispatch gate
// blocked. Called when a capability becomes held. Reopening broadly is safe and
// cheap: the gate re-evaluates each intent at claim time and re-blocks the ones
// still missing a prerequisite, so no unmet work ever runs.
func (s *ExplorationStore) ReopenIntentsByBlockedReasonPrefix(prefix string) (int64, error) {
	if prefix == "" {
		return 0, fmt.Errorf("reopen prefix must not be empty")
	}
	res, err := s.db.Exec(`UPDATE exploration_nodes
SET state='open', blocked_reason=NULL, completed_at=NULL
WHERE exploration_id=$1 AND kind='intent' AND state='blocked'
  AND COALESCE(blocked_reason,'') LIKE $2`, s.expID, prefix+"%")
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
