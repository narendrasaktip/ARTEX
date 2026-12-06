package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

// withWebSearch returns tools plus the web_search tool of an agent session, when
// the backend is enabled. The tool is built here rather than through
// agentcore.Options.EnableWebSearch so the call can be wrapped: the ddgs backend
// answers a rate-limited address with HTTP 202/429 and norma surfaces that as a
// plain error with no retry, so one busy minute kills every search of the run.
// The wrapper retries a bounded number of times with a backoff, and only for the
// answers a later attempt can fix — a bad query or an unknown backend fails on
// the first try. tools is not modified.
func withWebSearch(tools []actool.CoreTool, o WebSearchOpts) []actool.CoreTool {
	if !o.Enabled {
		return tools
	}
	ws, err := actool.NewWebSearch(actool.WebSearchConfig{
		Backend: o.Backend, BraveAPIKey: o.BraveKey, TavilyAPIKey: o.TavilyKey,
		KeenableAPIKey: o.KeenableKey, KeenableTitle: KeenableSearchTitle,
		DeepSeekBaseURL: o.DeepSeekBaseURL, DeepSeekAPIKey: o.DeepSeekAPIKey,
		DeepSeekModel: o.DeepSeekModel, Proxy: o.Proxy,
	})
	if err != nil {
		return tools // misconfigured backend: the run stays usable without the tool
	}
	return append(tools[:len(tools):len(tools)], retryingSearch{ws})
}

// searchRetryDelays is the backoff between attempts; len+1 is the attempt cap.
var searchRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

type retryingSearch struct{ actool.CoreTool }

func (r retryingSearch) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	res, err := r.CoreTool.Call(ctx, in, tc)
	for _, d := range searchRetryDelays {
		if !searchRetryable(ctx, res, err) {
			return res, err
		}
		select {
		case <-ctx.Done():
			return res, err
		case <-time.After(d):
		}
		res, err = r.CoreTool.Call(ctx, in, tc)
	}
	return res, err
}

// searchRetryable reports whether the call failed for a reason a later attempt
// can fix: the backend refused the address (202/429) or the request ran out of
// time while the run's own context is still alive.
func searchRetryable(ctx context.Context, res actool.Result, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		return true
	}
	if !res.IsError {
		return false
	}
	s := res.Flatten()
	return strings.Contains(s, "rate-limiting") || strings.Contains(s, "HTTP 429") ||
		strings.Contains(s, "context deadline exceeded")
}
