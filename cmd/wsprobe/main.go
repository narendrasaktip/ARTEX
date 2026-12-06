// Command wsprobe runs the real web_search tool path against a proxy value,
// exactly as a worker would, and prints what the model would see.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	actool "github.com/Autumn-27/norma/tool"

	"github.com/Autumn-27/artex/outbound"
)

func normalize(raw string) string {
	urls, err := outbound.Parse(raw)
	if err != nil || len(urls) == 0 {
		return raw
	}
	return urls[0].String()
}

func run(label string, cfg actool.WebSearchConfig, query string) {
	ws, err := actool.NewWebSearch(cfg)
	if err != nil {
		fmt.Printf("%-22s build error: %v\n", label, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	in, _ := json.Marshal(map[string]any{"query": query, "limit": 1})
	start := time.Now()
	res, err := ws.Call(ctx, in, nil)
	dur := time.Since(start).Round(time.Millisecond)
	out := res.Flatten()
	if len(out) > 500 {
		out = out[:500] + "…"
	}
	fmt.Printf("%-22s dur=%-8s err=%v\n%s\n\n", label, dur, err, out)
}

func main() {
	raw := os.Args[1]
	q := os.Args[2]
	backend := os.Getenv("WS_BACKEND")
	if backend == "" {
		backend = "ddgs"
	}
	base := actool.WebSearchConfig{
		Backend: backend,
		// deepseek search borrows the active LLM profile.
		DeepSeekBaseURL: os.Getenv("WS_DS_URL"),
		DeepSeekAPIKey:  os.Getenv("WS_DS_KEY"),
		DeepSeekModel:   os.Getenv("WS_DS_MODEL"),
	}
	fmt.Printf("backend: %s\nraw proxy: %q\nnormalized: %q\nquery: %q\n\n", backend, raw, normalize(raw), q)

	cfg := base
	cfg.Proxy = raw
	run("scheme-less (as stored)", cfg, q)
	cfg.Proxy = normalize(raw)
	run("normalized", cfg, q)
	cfg.Proxy = ""
	run("direct (no proxy)", cfg, q)
}
