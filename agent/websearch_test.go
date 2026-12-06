package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// fakeSearch answers with a scripted sequence of results, one per call.
type fakeSearch struct {
	results []actool.Result
	calls   int
}

func (f *fakeSearch) Name() string                           { return "web_search" }
func (f *fakeSearch) Description() string                    { return "fake" }
func (f *fakeSearch) Prompt() string                         { return "" }
func (f *fakeSearch) InputSchema() map[string]any            { return map[string]any{"type": "object"} }
func (f *fakeSearch) IsReadOnly(json.RawMessage) bool        { return true }
func (f *fakeSearch) IsConcurrencySafe(json.RawMessage) bool { return true }
func (f *fakeSearch) CheckPermissions(context.Context, json.RawMessage, permission.Context) permission.Decision {
	return permission.Allowed()
}
func (f *fakeSearch) Call(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
	r := f.results[f.calls]
	f.calls++
	return r, nil
}

// TestRetryingSearchFallsBackToDirect proves a broken proxy is not fatal: the
// first attempt fails on the proxy, the next one runs on the direct twin.
func TestRetryingSearchFallsBackToDirect(t *testing.T) {
	old := searchRetryDelays
	searchRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { searchRetryDelays = old }()

	proxied := &fakeSearch{results: []actool.Result{actool.Errorf("Error searching web via ddgs: proxyconnect tcp: dial tcp :0: connect: can't assign requested address")}}
	direct := &fakeSearch{results: []actool.Result{actool.Text("results")}}

	res, err := retryingSearch{CoreTool: proxied, alt: direct}.Call(context.Background(), json.RawMessage(`{"query":"x"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("still an error after the direct fallback: %s", res.Flatten())
	}
	if proxied.calls != 1 || direct.calls != 1 {
		t.Errorf("calls proxied=%d direct=%d, want 1 and 1", proxied.calls, direct.calls)
	}
}

func TestRetryingSearch(t *testing.T) {
	old := searchRetryDelays
	searchRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { searchRetryDelays = old }()

	rateLimited := actool.Errorf("Error searching web via ddgs: DuckDuckGo is rate-limiting (HTTP 202); try again later or switch backend")
	ok := actool.Text("results")

	cases := []struct {
		name    string
		results []actool.Result
		want    int // calls made
		isErr   bool
	}{
		{"first try ok", []actool.Result{ok}, 1, false},
		{"retries a 202 then succeeds", []actool.Result{rateLimited, ok}, 2, false},
		{"gives up after the cap", []actool.Result{rateLimited, rateLimited, rateLimited}, 3, true},
		{"no retry on a plain error", []actool.Result{actool.Errorf("Error: query must not be empty")}, 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeSearch{results: c.results}
			res, err := retryingSearch{CoreTool: f}.Call(context.Background(), json.RawMessage(`{"query":"x"}`), nil)
			if err != nil {
				t.Fatal(err)
			}
			if f.calls != c.want {
				t.Errorf("calls = %d, want %d", f.calls, c.want)
			}
			if res.IsError != c.isErr {
				t.Errorf("IsError = %v, want %v", res.IsError, c.isErr)
			}
		})
	}
}

func TestWithWebSearchDisabled(t *testing.T) {
	if got := withWebSearch(nil, WebSearchOpts{}); len(got) != 0 {
		t.Errorf("disabled backend added %d tools", len(got))
	}
}
