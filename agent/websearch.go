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
//
// When a proxy is configured, a direct twin is built too and the wrapper falls
// back to it: a proxy that is down, rejects auth, or is itself rate-limited by
// the backend must not be the only path to the search endpoint. The direct twin
// is skipped for deepseek, whose search runs on DeepSeek's servers and never
// touches the local proxy.
func withWebSearch(tools []actool.CoreTool, o WebSearchOpts) []actool.CoreTool {
	if !o.Enabled {
		return tools
	}
	build := func(proxy string) (actool.CoreTool, error) {
		return actool.NewWebSearch(actool.WebSearchConfig{
			Backend: o.Backend, BraveAPIKey: o.BraveKey, TavilyAPIKey: o.TavilyKey,
			KeenableAPIKey: o.KeenableKey, KeenableTitle: KeenableSearchTitle,
			DeepSeekBaseURL: o.DeepSeekBaseURL, DeepSeekAPIKey: o.DeepSeekAPIKey,
			DeepSeekModel: o.DeepSeekModel, Proxy: proxy,
		})
	}
	ws, err := build(o.Proxy)
	if err != nil {
		return tools // misconfigured backend: the run stays usable without the tool
	}
	var alt actool.CoreTool
	if o.Proxy != "" && o.Backend != "deepseek" {
		if d, err := build(""); err == nil {
			alt = d
		}
	}
	return append(tools[:len(tools):len(tools)], retryingSearch{CoreTool: ws, alt: alt})
}

// searchRetryDelays is the backoff between attempts; len+1 is the attempt cap.
var searchRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

// retryingSearch retries the primary tool, and switches to alt (the direct twin)
// once the primary has failed for a reason the transport can explain.
type retryingSearch struct {
	actool.CoreTool
	alt actool.CoreTool
}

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
		if r.alt != nil {
			// One attempt on the other path, then keep whichever is in hand.
			r.CoreTool, r.alt = r.alt, nil
		}
		res, err = r.CoreTool.Call(ctx, in, tc)
	}
	return res, err
}

// searchRetryable reports whether the call failed for a reason a later attempt
// can fix: the backend refused the address (202/429), the request ran out of
// time while the run's own context is still alive, or the proxy itself could not
// be reached (a scheme-less proxy value dials ":0" and dies in milliseconds).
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
		strings.Contains(s, "context deadline exceeded") || strings.Contains(s, "proxyconnect")
}
