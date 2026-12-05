package server

import "testing"

// Unset must not mean unlimited: a gateway freezes the key above four in-flight
// requests and the resulting 403 trips the failover breaker for every worker.
func TestLLMMaxConcurrentDefault(t *testing.T) {
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "")
	if got := llmMaxConcurrent(); got != defaultLLMMaxConcurrent {
		t.Fatalf("unset = %d, want %d", got, defaultLLMMaxConcurrent)
	}
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "0")
	if got := llmMaxConcurrent(); got != 0 {
		t.Fatalf("explicit 0 = %d, want unlimited (0)", got)
	}
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "7")
	if got := llmMaxConcurrent(); got != 7 {
		t.Fatalf("7 = %d, want 7", got)
	}
	t.Setenv("ARTEX_LLM_MAX_CONCURRENT", "junk")
	if got := llmMaxConcurrent(); got != defaultLLMMaxConcurrent {
		t.Fatalf("junk = %d, want the default %d", got, defaultLLMMaxConcurrent)
	}
}

// The status list drives the "pooling order" strip in the UI, so it has to match the
// order PoolProfiles actually runs: active first, then priority DESC, then id ASC
// (input arrives id-ordered, so equal priorities must keep their relative order).
func TestSortPoolStatusMatchesChainOrder(t *testing.T) {
	in := []LLMPoolMemberStatus{
		{ProfileID: "1", Name: "low", Priority: 0},
		{ProfileID: "2", Name: "active", Priority: 0, Active: true},
		{ProfileID: "3", Name: "high", Priority: 10},
		{ProfileID: "4", Name: "mid-a", Priority: 5},
		{ProfileID: "5", Name: "mid-b", Priority: 5},
	}
	sortPoolStatus(in)

	want := []string{"active", "high", "mid-a", "mid-b", "low"}
	for i, w := range want {
		if in[i].Name != w {
			got := make([]string, len(in))
			for j, m := range in {
				got[j] = m.Name
			}
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// The active profile heads the chain no matter how low its own priority is —
// that's the documented precedence, and the UI must not imply otherwise.
func TestActiveProfileHeadsStatusList(t *testing.T) {
	in := []LLMPoolMemberStatus{
		{ProfileID: "1", Name: "loud", Priority: 999},
		{ProfileID: "2", Name: "active", Priority: -5, Active: true},
	}
	sortPoolStatus(in)
	if in[0].Name != "active" {
		t.Fatalf("head = %q, want the active profile regardless of priority", in[0].Name)
	}
}
