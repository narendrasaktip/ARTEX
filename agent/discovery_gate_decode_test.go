package agent

import (
	"encoding/json"
	"testing"
)

// Models send `discovered` as a count, a bare string, or a list. All three must
// decode; only the list and the string carry paths. A regression here is silent
// — record_coverage just starts failing again — so pin the shapes.
func TestDiscoveryWordlistRunLenientDecode(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
		ents int
		word string
	}{
		{"canonical list", `{"wordlist":"api.txt","entries_tested":120,"discovered":["/a","/b"]}`, []string{"/a", "/b"}, 120, "api.txt"},
		{"count instead of list", `{"wordlist":"api.txt","entries_tested":120,"discovered":0}`, nil, 120, "api.txt"},
		{"bare string", `{"wordlist":"api.txt","entries_tested":120,"discovered":"/admin"}`, []string{"/admin"}, 120, "api.txt"},
		{"null discovered", `{"wordlist":"api.txt","entries_tested":120,"discovered":null}`, nil, 120, "api.txt"},
		{"absent discovered", `{"wordlist":"api.txt","entries_tested":120}`, nil, 120, "api.txt"},
		{"string entries", `{"wordlist":"api.txt","entries_tested":"120"}`, nil, 120, "api.txt"},
		{"empty object", `{}`, nil, 0, ""},
	}
	for _, c := range cases {
		var got DiscoveryWordlistRun
		if err := json.Unmarshal([]byte(c.in), &got); err != nil {
			t.Fatalf("%s: unmarshal: %v", c.name, err)
		}
		if got.EntriesTested != c.ents {
			t.Fatalf("%s: entries = %d, want %d", c.name, got.EntriesTested, c.ents)
		}
		if got.Wordlist != c.word {
			t.Fatalf("%s: wordlist = %q, want %q", c.name, got.Wordlist, c.word)
		}
		if len(got.Discovered) != len(c.want) {
			t.Fatalf("%s: discovered = %v, want %v", c.name, got.Discovered, c.want)
		}
		for i := range c.want {
			if got.Discovered[i] != c.want[i] {
				t.Fatalf("%s: discovered[%d] = %q, want %q", c.name, i, got.Discovered[i], c.want[i])
			}
		}
	}
}

// The gate must still pass on a well-formed artifact and still fail on a thin one
// — tolerance in the decoder must not become tolerance in the gate.
func TestDiscoveryArtifactGateUnchanged(t *testing.T) {
	full := `{"discovery_artifact":{"wordlist_run":{"wordlist":"api.txt","entries_tested":120,"discovered":0},` +
		`"nested_paths":["/api/v1"],"parameters_tested":["id"],"method_matrix":["GET","POST"],` +
		`"static_docs_js_reviewed":["app.js"]}}`
	var w struct {
		DiscoveryArtifact *DiscoveryArtifact `json:"discovery_artifact"`
	}
	if err := json.Unmarshal([]byte(full), &w); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if w.DiscoveryArtifact == nil {
		t.Fatal("artifact dropped")
	}
	if missing := w.DiscoveryArtifact.MissingChecks(); len(missing) != 0 {
		t.Fatalf("full artifact reported missing: %v", missing)
	}

	thin := `{"discovery_artifact":{"wordlist_run":{"wordlist":"api.txt","entries_tested":3}}}`
	var w2 struct {
		DiscoveryArtifact *DiscoveryArtifact `json:"discovery_artifact"`
	}
	if err := json.Unmarshal([]byte(thin), &w2); err != nil {
		t.Fatalf("unmarshal thin: %v", err)
	}
	if missing := w2.DiscoveryArtifact.MissingChecks(); len(missing) != 5 {
		t.Fatalf("thin artifact should miss 5 checks, got %d: %v", len(missing), missing)
	}
}
