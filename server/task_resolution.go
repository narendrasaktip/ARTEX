package server

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/db"
)

type taskLLMResolution struct {
	ProfileID *int64 `json:"profile_id,omitempty"`
	Name      string `json:"name"`
	Format    string `json:"format"`
	Model     string `json:"model"`
	Source    string `json:"source"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

func (s *Server) resolutionFromProfile(p *db.LLMProfile, source string) taskLLMResolution {
	if p == nil {
		return taskLLMResolution{Source: source, Reason: "LLM profile does not exist"}
	}
	id := p.ID
	result := taskLLMResolution{
		ProfileID: &id,
		Name:      p.Name,
		Format:    p.Format,
		Model:     p.Model,
		Source:    source,
	}
	// Ollama profiles are keyless by design; the other formats need a key.
	if p.APIKey == "" && p.Format != "ollama" {
		result.Reason = "LLM profile has no API Key set"
		return result
	}
	if _, _, ok := s.providerForProfile(p.ID); !ok {
		result.Reason = "LLM profile format or parameters are invalid"
		return result
	}
	result.Available = true
	return result
}

// resolveTaskRoleLLM mirrors taskLLMRuntime.currentFor without creating a provider:
// role Agent binding -> explicit task chain -> active/global environment config.
// Database failures are returned rather than represented as an unavailable model.
func (s *Server) resolveTaskRoleLLM(t *Task, agentKey string) (taskLLMResolution, error) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return taskLLMResolution{}, fmt.Errorf("database unavailable")
	}
	a, err := s.m.pg.GetAgentByKey(agentKey)
	if err != nil {
		return taskLLMResolution{}, fmt.Errorf("load agent %q: %w", agentKey, err)
	}
	if a != nil && a.LLMProfileID != nil {
		p, err := s.m.pg.ProfileByID(*a.LLMProfileID)
		if err != nil {
			return taskLLMResolution{}, fmt.Errorf("load agent LLM profile: %w", err)
		}
		if p != nil {
			resolved := s.resolutionFromProfile(p, "agent_binding")
			if resolved.Available {
				return resolved, nil
			}
		}
	}
	state := t.llmStateSnapshot()
	if len(state.ProfileIDs) > 0 {
		if state.ActiveID == nil {
			return taskLLMResolution{Source: "task_chain", Reason: "task LLM profile chain quota exhausted"}, nil
		}
		p, err := s.m.pg.ProfileByID(*state.ActiveID)
		if err != nil {
			return taskLLMResolution{}, fmt.Errorf("load task LLM profile: %w", err)
		}
		return s.resolutionFromProfile(p, "task_chain"), nil
	}
	p, err := s.m.pg.ActiveProfile()
	if err != nil {
		return taskLLMResolution{}, fmt.Errorf("load global LLM profile: %w", err)
	}
	if p != nil {
		resolved := s.resolutionFromProfile(p, "global_profile")
		if resolved.Available {
			return resolved, nil
		}
	}
	s.cfgMu.Lock()
	on, name, cfg := s.llmOn, s.llmProf, s.llmCfg
	s.cfgMu.Unlock()
	if on {
		if name == "" {
			name = "global configuration"
		}
		return taskLLMResolution{
			Name: name, Format: cfg.Provider(), Model: cfg.Model,
			Source: "environment", Available: true,
		}, nil
	}
	return taskLLMResolution{Source: "global", Reason: "no available LLM profile"}, nil
}

func (s *Server) taskLLMResolutionHandler(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	roles := map[string]taskLLMResolution{}
	for responseKey, agentKey := range map[string]string{
		"mainagent": "mainagent",
		"planner":   "planner",
		"worker":    "worker",
	} {
		resolved, err := s.resolveTaskRoleLLM(t, agentKey)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		roles[responseKey] = resolved
	}
	writeJSON(w, http.StatusOK, roles)
}

// taskRotationMember is one configured chain entry in the rotation audit.
type taskRotationMember struct {
	ProfileID string `json:"profile_id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	Position  int    `json:"position"`
	Status    string `json:"status,omitempty"`
	Source    string `json:"source"` // task_chain | global_pool
}

// taskRotationSlot reports one pool slot and the profile it is pinned to.
type taskRotationSlot struct {
	Slot          string `json:"slot"`
	PinnedProfile string `json:"pinned_profile,omitempty"` // task-chain pin, empty under global rotation
	PinnedName    string `json:"pinned_name,omitempty"`
	LatestProfile string `json:"latest_profile,omitempty"` // profile of the slot's newest call
	Calls         int    `json:"calls"`
	Distinct      int    `json:"distinct_profiles"`
}

// taskRotationProof is the measured evidence that rotation ran, not just that a
// toggle is on: real per-slot profile counts from the usage ledger.
type taskRotationProof struct {
	Calls            int                  `json:"calls"`
	DistinctProfiles int                  `json:"distinct_profiles"`
	Profiles         []db.LLMProfileCount `json:"profiles"`
	SlotProfiles     []db.LLMSlotProfile  `json:"slot_profiles"`
	OK               bool                 `json:"ok"`
	Reason           string               `json:"reason"`
}

// taskRotationState is the GET /api/tasks/{id}/llm/rotation body.
type taskRotationState struct {
	Rotate         bool                  `json:"rotate"`
	Source         string                `json:"source"` // task_chain | global_pool | off
	Members        []taskRotationMember  `json:"members"`
	Slots          []taskRotationSlot    `json:"slots"`
	Proof          taskRotationProof     `json:"proof"`
	FactProfiles   []db.LLMFactProfile   `json:"fact_profiles"`
	RunningIntents []db.LLMIntentProfile `json:"running_intents"`
	RecentCalls    []db.LLMSlotCall      `json:"recent_calls"`
}

// taskLLMRotationHandler proves whether profile rotation is configured and,
// from the always-on usage ledger, whether it actually spread calls across
// profiles and worker slots. Read-only.
func (s *Server) taskLLMRotationHandler(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	n, err := parseTaskID(t.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	state := t.llmStateSnapshot()
	out := taskRotationState{Rotate: state.Rotate, Members: []taskRotationMember{}, Slots: []taskRotationSlot{}, FactProfiles: []db.LLMFactProfile{}, RunningIntents: []db.LLMIntentProfile{}, RecentCalls: []db.LLMSlotCall{}}
	out.Proof.Profiles = []db.LLMProfileCount{}
	out.Proof.SlotProfiles = []db.LLMSlotProfile{}

	// Explicit task chain first: it defines per-slot pins.
	chain, err := s.m.pg.TaskLLMProfiles(n)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(chain) > 0 {
		out.Source = "task_chain"
		for _, e := range chain {
			name, model := "", ""
			if p, perr := s.m.pg.ProfileByID(e.ProfileID); perr == nil && p != nil {
				name, model = p.Name, p.Model
			}
			out.Members = append(out.Members, taskRotationMember{
				ProfileID: strconv.FormatInt(e.ProfileID, 10), Name: name, Model: model,
				Position: e.Position, Status: e.Status, Source: "task_chain",
			})
		}
	} else if s.m.LLMPoolEnabled() {
		// No task chain: rotation can still run over the global pool.
		out.Source = "global_pool"
		out.Rotate = out.Rotate || s.m.LLMRoundRobin()
		profs, perr := s.m.pg.PoolProfiles()
		if perr != nil {
			writeErr(w, http.StatusInternalServerError, perr.Error())
			return
		}
		for i, p := range profs {
			out.Members = append(out.Members, taskRotationMember{
				ProfileID: strconv.FormatInt(p.ID, 10), Name: p.Name, Model: p.Model,
				Position: i, Source: "global_pool",
			})
		}
	} else {
		out.Source = "off"
	}
	out.Proof.OK = false
	if !out.Rotate {
		out.Proof.Reason = "rotation is off"
	}

	// Slots: task pins when a chain exists; otherwise the configured slot count
	// with no pin (the global RR counter decides per request).
	workers := s.m.Workers()
	if t.Workers > 0 {
		workers = t.Workers
	}
	if workers < 1 {
		workers = 1
	}
	for i := 1; i <= workers; i++ {
		slot := taskRotationSlot{Slot: fmt.Sprintf("work#%d", i)}
		if out.Source == "task_chain" {
			if id, pinned := t.TaskPinForSlot(i); pinned {
				slot.PinnedProfile = strconv.FormatInt(id, 10)
				if p, perr := s.m.pg.ProfileByID(id); perr == nil && p != nil {
					slot.PinnedName = p.Name
				}
			}
		}
		out.Slots = append(out.Slots, slot)
	}

	calls, err := s.m.pg.RecentTaskLLMCalls(t.ID, 200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	counts, err := s.m.pg.TaskLLMProfileCounts(t.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	bySlot, err := s.m.pg.TaskLLMSlotProfiles(t.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	facts, err := s.m.pg.RecentTaskFactProfiles(t.ID, t.ExpID, 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out.FactProfiles = facts
	running, err := s.m.pg.RunningIntentProfiles(t.ID, t.ExpID, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out.RunningIntents = running
	if len(calls) > 5 {
		calls = calls[:5]
	}
	out.RecentCalls = calls
	out.Proof.Profiles = counts
	out.Proof.SlotProfiles = bySlot
	out.Proof.Calls = 0
	for _, c := range counts {
		out.Proof.Calls += c.Calls
	}
	out.Proof.DistinctProfiles = len(counts)
	latest, err := s.m.pg.LatestTaskSlotProfiles(t.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	perSlot := map[string]int{}
	for _, sp := range bySlot {
		perSlot[sp.WorkerSlot]++
	}
	for i := range out.Slots {
		out.Slots[i].Distinct = perSlot[out.Slots[i].Slot]
		out.Slots[i].LatestProfile = latest[out.Slots[i].Slot]
		for _, sp := range bySlot {
			if sp.WorkerSlot == out.Slots[i].Slot {
				out.Slots[i].Calls += sp.Calls
			}
		}
	}
	if out.Rotate && out.Proof.Calls > 0 {
		configured := len(out.Members)
		if configured > workers {
			configured = workers
		}
		switch {
		case configured < 2:
			out.Proof.Reason = "fewer than two profiles configured"
		case out.Proof.DistinctProfiles < 2:
			out.Proof.Reason = "every call used the same profile"
		default:
			out.Proof.OK = true
			out.Proof.Reason = "calls are spread across profiles"
		}
	}
	writeJSON(w, http.StatusOK, out)
}
