package db

import (
	"fmt"
	"testing"
	"time"
)

func TestTaskPinModeValidation(t *testing.T) {
	for _, tc := range []struct {
		rotate, pin bool
		ids         []int64
		invalid     bool
	}{
		{false, false, nil, false}, {true, false, nil, false}, {false, true, nil, true},
		{true, true, []int64{1}, true}, {false, true, []int64{1}, false},
	} {
		if err := ValidateTaskLLMModes(tc.rotate, tc.pin, tc.ids); (err != nil) != tc.invalid {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	// Validation must precede opening a transaction.
	on := true
	for _, opts := range []TaskCreateOptions{{LLMPin: &on}, {LLMPin: &on, LLMRotate: &on, LLMProfileIDs: []int64{1}}} {
		if _, err := (*DB)(nil).CreateTaskWithOptions("pin", "test", opts); err == nil {
			t.Fatal("invalid create accepted")
		}
	}
}

func TestTaskPinPersistenceCompatibility(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	id, err := d.SaveProfile(&LLMProfile{Name: fmt.Sprintf("pin-%d", time.Now().UnixNano()), Format: "openai", Model: "test", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupProfile(t, d, id)
	ids := []int64{id}
	on, off := true, false
	task, err := d.CreateTaskWithOptions("pin", "test", TaskCreateOptions{LLMProfileIDs: ids, LLMPin: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	check := func(pin, rotate bool) {
		t.Helper()
		got, err := d.GetTask(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.LLMPin != pin || got.LLMRotate != rotate || len(got.LLMProfileIDs) != 1 || got.LLMProfileIDs[0] != id {
			t.Fatalf("unexpected persisted state: %+v", got)
		}
	}
	check(true, false)
	for _, modes := range [][]*bool{nil, {nil}, {nil, nil}, {&off}} {
		if err := d.ReplaceTaskLLMProfiles(task.ID, ids, 0, modes...); err != nil {
			t.Fatal(err)
		}
		check(true, false)
	}
	for _, replacement := range []struct {
		ids   []int64
		modes []*bool
	}{{nil, nil}, {ids, []*bool{&on}}} {
		if err := d.ReplaceTaskLLMProfiles(task.ID, replacement.ids, 0, replacement.modes...); err == nil {
			t.Fatal("invalid replace accepted")
		}
		check(true, false)
	}
	if err := d.ReplaceTaskLLMProfiles(task.ID, ids, 0, &on, &off); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if err := d.ReplaceTaskLLMProfiles(task.ID, ids, 0); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if err := d.ReplaceTaskLLMProfiles(task.ID, nil, 0, &off); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LLMPin || got.LLMRotate {
		t.Fatalf("disable modes: %+v", got)
	}
	legacy, err := d.CreateTaskWithOptions("legacy", "test", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(legacy.ID)
	if legacy.LLMPin {
		t.Fatal("legacy create enabled pin")
	}
	var defaultValue string
	var nullable string
	if err := d.QueryRow(`SELECT column_default,is_nullable FROM information_schema.columns WHERE table_name='tasks' AND column_name='llm_pin'`).Scan(&defaultValue, &nullable); err != nil {
		t.Fatal(err)
	}
	if defaultValue != "false" || nullable != "NO" {
		t.Fatalf("column default=%q nullable=%q", defaultValue, nullable)
	}
}

func TestTaskPinMigrationRegistered(t *testing.T) {
	migrations, err := loadMigrations(migrationsFS())
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.name == "0030_task_llm_pin.sql" {
			return
		}
	}
	t.Fatal("pin migration missing")
}
