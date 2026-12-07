package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestTaskPinStateAndDTO(t *testing.T) {
	pt := &db.Task{LLMProfileIDs: []int64{11, 22}, LLMPin: true, LLMChainRevision: 2}
	task := taskFromPG(pt, nil, nil)
	if !task.llmStateSnapshot().Pin || !taskDTO(task, "idle").LLMPin {
		t.Fatal("reload/DTO lost pin")
	}
	for ordinal, want := range map[int]int64{1: 11, 2: 22, 3: 11} {
		if got, ok := task.profileForSlot(ordinal); !ok || got != want {
			t.Fatalf("slot %d: %d %v", ordinal, got, ok)
		}
	}
	if _, ok := task.profileForSlot(0); ok {
		t.Fatal("invalid slot accepted")
	}
	if _, ok := task.nextRotatedProfile(); ok {
		t.Fatal("pin enabled rotation")
	}
	if task.setLLMState(nil, nil, []int64{33}, 1, "ready", "", false, false) {
		t.Fatal("stale update accepted")
	}
	if !task.llmStateSnapshot().Pin {
		t.Fatal("stale update changed pin")
	}
	task.setLLMState(nil, nil, []int64{11, 22}, 3, "ready", "")
	if !task.llmStateSnapshot().Pin {
		t.Fatal("legacy sync lost pin")
	}
	s := &Server{m: &Manager{tasks: map[string]*Task{"1": task}}}
	task.ID = "1"
	pt.ID = 1
	pt.LLMPin = false
	pt.LLMRotate = true
	pt.LLMChainRevision = 4
	s.syncTaskLLMState(pt)
	if task.llmStateSnapshot().Pin || !task.llmStateSnapshot().Rotate {
		t.Fatal("sync lost modes")
	}
	if _, ok := task.profileForSlot(1); !ok {
		t.Fatal("legacy rotation slot disabled")
	}
	task.setLLMState(nil, nil, nil, 5, "default", "", false, false)
	if _, ok := task.profileForSlot(1); ok {
		t.Fatal("unconfigured slot pinned")
	}
	body, err := json.Marshal(taskDTO(task, "idle"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"llm_pin":false`) {
		t.Fatalf("missing false pin: %s", body)
	}
}

func TestTaskPinCreateRequestValidation(t *testing.T) {
	for _, body := range []string{`{"llm_pin":true}`, `{"llm_pin":true,"llm_rotate":true,"llm_profile_ids":[1]}`} {
		w := httptest.NewRecorder()
		(&Server{}).createTask(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid create: %d %s", w.Code, w.Body.String())
		}
	}
	var req createTaskReq
	if err := json.Unmarshal([]byte(`{"llm_pin":true}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.LLMPin == nil || !*req.LLMPin || req.LLMRotate != nil {
		t.Fatal("create request lost mode presence")
	}
}

func TestTaskPinAPICompatibility(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	id, err := m.pg.SaveProfile(&db.LLMProfile{Name: fmt.Sprintf("pin-api-%d", time.Now().UnixNano()), Format: "openai", Model: "test", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteProfile(id)
	on := true
	task, err := m.CreateTaskWithOptions("pin", "test", db.TaskCreateOptions{LLMProfileIDs: []int64{id}, LLMPin: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer m.DeleteTask(task.ID, DeleteTaskOptions{})
	// Terminal edits avoid launching any task runtime or background work.
	n, _ := parseTaskID(task.ID)
	if _, err := m.pg.Exec(`UPDATE tasks SET status='done' WHERE id=$1`, n); err != nil {
		t.Fatal(err)
	}
	task.Status = "done"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{m: m, ctx: ctx, provByProfile: map[int64]*provEntry{}}
	update := func(body string, code int, pin, rotate bool) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/", strings.NewReader(body))
		r.SetPathValue("id", task.ID)
		s.updateTaskLLMProfiles(w, r)
		if w.Code != code {
			t.Fatalf("update %s: %d %s", body, w.Code, w.Body.String())
		}
		if task.llmStateSnapshot().Pin != pin || task.llmStateSnapshot().Rotate != rotate {
			t.Fatal("live modes changed unexpectedly")
		}
		persisted, err := m.pg.GetTask(n)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.LLMPin != pin || persisted.LLMRotate != rotate {
			t.Fatal("persisted modes changed unexpectedly")
		}
		if code == 200 {
			var response map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response["llm_pin"] != pin || response["llm_rotate"] != rotate {
				t.Fatalf("response modes: %s", w.Body.String())
			}
		}
	}
	chain := fmt.Sprintf(`"llm_profile_ids":[%d]`, id)
	update(`{`+chain+`}`, 200, true, false)
	update(`{`+chain+`,"llm_rotate":null,"llm_pin":null}`, 200, true, false)
	update(`{`+chain+`,"llm_rotate":true}`, 400, true, false)
	update(`{"llm_profile_ids":[]}`, 400, true, false)
	update(`{`+chain+`,"llm_pin":false,"llm_rotate":true}`, 200, false, true)
	update(`{`+chain+`}`, 200, false, true)
	update(`{`+chain+`,"llm_rotate":false,"llm_pin":true}`, 200, true, false)
	update(`{"llm_profile_ids":[],"llm_pin":false}`, 200, false, false)
}
