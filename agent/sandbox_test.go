package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/sandbox"
	actool "github.com/Autumn-27/norma/tool"
)

// TestSandboxWebFetchBlocksNonScopeIP verifies that in ARTEX_SANDBOX=required
// mode WebFetch blocks requests to non-scope IPs (IMDS, arbitrary public IP,
// and un-scoped loopback servers) while allowing explicitly scoped targets.
func TestSandboxWebFetchBlocksNonScopeIP(t *testing.T) {
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired})
	t.Cleanup(func() { SetSandboxExecutor(nil) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("LOCAL_CANARY_BODY"))
	}))
	t.Cleanup(srv.Close)

	host, _, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}

	// Empty-scope task: IMDS, 1.1.1.1, and local loopback server must ALL be blocked.
	ctxUnscoped := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID:       "wf-block",
		ScopeDomains: []string{"allowed.example.com"},
	})
	tools := withWebFetch(ctxUnscoped, nil, "", "")
	wf := tools[len(tools)-1]

	for _, target := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://1.1.1.1/",
		srv.URL + "/secret",
	} {
		raw, _ := json.Marshal(map[string]any{"url": target})
		res, callErr := wf.Call(ctxUnscoped, raw, &actool.ToolContext{})
		if callErr != nil {
			t.Fatalf("WebFetch(%s) unexpected error: %v", target, callErr)
		}
		if !res.IsError || !strings.Contains(res.Flatten(), "sandbox WebFetch blocked") {
			t.Fatalf("WebFetch(%s) should have been blocked, got isError=%v text=%q", target, res.IsError, res.Flatten())
		}
	}

	// Explicitly scoped to srv's IP/32: allowed.
	ctxScoped := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID:     "wf-allow",
		ScopeCIDRs: []string{host + "/32"},
	})
	toolsAllowed := withWebFetch(ctxScoped, nil, "", "")
	wfAllowed := toolsAllowed[len(toolsAllowed)-1]
	rawOK, _ := json.Marshal(map[string]any{"url": srv.URL + "/ok"})
	resOK, err := wfAllowed.Call(ctxScoped, rawOK, &actool.ToolContext{})
	if err != nil {
		t.Fatalf("scoped WebFetch error: %v", err)
	}
	if resOK.IsError || !strings.Contains(resOK.Flatten(), "LOCAL_CANARY_BODY") {
		t.Fatalf("expected scoped WebFetch to succeed, got isError=%v text=%q", resOK.IsError, resOK.Flatten())
	}
}

type unavailableRunner struct{ err error }

func (r unavailableRunner) Exec(context.Context, string, sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	return sandbox.ExecResponse{}, r.err
}

// recordingRunner captures the request so a test can assert the timeout the
// tool actually sent to the runner.
type recordingRunner struct{ got sandbox.ExecRequest }

func (r *recordingRunner) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	r.got = req
	return sandbox.ExecResponse{ExitCode: 0}, nil
}

// TestSandboxBashClampsTimeout: the SDK schema caps timeout_ms at 600000 for the
// local tool, but the runner honours MaxTimeoutMS. An over-max ask must clamp,
// not fail validation, and the schema must advertise the real ceiling.
func TestSandboxBashClampsTimeout(t *testing.T) {
	rec := &recordingRunner{}
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired, Runner: rec})
	t.Cleanup(func() { SetSandboxExecutor(nil) })

	tool := &sandboxBashTool{CoreTool: actool.NewBash()}
	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{TaskID: "t1", TaskDir: t.TempDir()})

	props, _ := tool.InputSchema()["properties"].(map[string]any)
	if desc, _ := props["timeout_ms"].(map[string]any)["description"].(string); !strings.Contains(desc, "3600000") {
		t.Fatalf("schema does not advertise the runner ceiling: %q", desc)
	}

	for _, tc := range []struct{ in, want int }{
		{0, sandbox.DefaultTimeoutMS},
		{99999999, sandbox.MaxTimeoutMS},
		{30000, 30000},
	} {
		raw, _ := json.Marshal(map[string]any{"command": "true", "timeout_ms": tc.in})
		if _, err := tool.Call(ctx, raw, &actool.ToolContext{}); err != nil {
			t.Fatalf("timeout_ms=%d: %v", tc.in, err)
		}
		if rec.got.TimeoutMS != tc.want {
			t.Fatalf("timeout_ms=%d sent %d, want %d", tc.in, rec.got.TimeoutMS, tc.want)
		}
	}
}

// TestExecInSandboxDoesNotReportCancelledContext: a tool cut off by the run's
// own deadline or a pause is not a runner outage; pausing again would be noise.
func TestExecInSandboxDoesNotReportCancelledContext(t *testing.T) {
	var reported []string
	SetSandboxExecutor(&SandboxExecutor{
		Mode:   sandbox.ModeRequired,
		Runner: unavailableRunner{err: errors.New("transport: context deadline exceeded")},
		OnUnavailable: func(taskID string, _ error) {
			reported = append(reported, taskID)
		},
	})
	t.Cleanup(func() { SetSandboxExecutor(nil) })
	info := SandboxRunInfo{TaskID: "t1", TaskDir: t.TempDir()}

	cancelled, cancel := context.WithCancel(WithSandboxRunInfo(context.Background(), info))
	cancel()
	if _, err := ExecInSandbox(cancelled, []string{"true"}, "", 0, nil); err == nil {
		t.Fatal("expected the runner error to surface")
	}
	if len(reported) != 0 {
		t.Fatalf("cancelled ctx reported unavailable: %v", reported)
	}

	// Without cancellation the same error must reach OnUnavailable.
	live := WithSandboxRunInfo(context.Background(), info)
	deadlineErr := fmt.Errorf("%w: context deadline exceeded", sandbox.ErrRunnerUnavailable)
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired, Runner: unavailableRunner{err: deadlineErr},
		OnUnavailable: func(taskID string, _ error) { reported = append(reported, taskID) }})
	if _, err := ExecInSandbox(live, []string{"true"}, "", 0, nil); err == nil {
		t.Fatal("expected the runner error to surface")
	}
	if len(reported) != 1 || reported[0] != "t1" {
		t.Fatalf("live failure not reported: %v", reported)
	}
}

// The recording proxy is dialled at 127.0.0.1; the empty-scope policy must not
// reject it as a target (the URL itself was already checked).
func TestSandboxScopeDialPassesLoopbackProxy(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8788", "[::1]:8788", "localhost:8788"} {
		var seen string
		d := SandboxScopeDialContext("WebFetch", nil, func(ctx context.Context, network, a string) (net.Conn, error) {
			seen = a
			return nil, nil
		})
		if _, err := d(context.Background(), "tcp", addr); err != nil || seen != addr {
			t.Fatalf("%s: err=%v seen=%q", addr, err, seen)
		}
	}
}

// The global egress proxy is a public IP, not a target: a listed proxy address
// passes through, an unlisted public IP is still refused by the empty policy.
func TestSandboxScopeDialPassesListedProxy(t *testing.T) {
	pol, err := sandbox.NewEgressPolicy("t", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	d := SandboxScopeDialContext("WebFetch", pol, func(ctx context.Context, network, a string) (net.Conn, error) {
		seen = a
		return nil, nil
	}, proxySkipAddr("http://216.26.250.186:3128"))
	if _, err := d(context.Background(), "tcp", "216.26.250.186:3128"); err != nil || seen != "216.26.250.186:3128" {
		t.Fatalf("listed proxy refused: err=%v seen=%q", err, seen)
	}
	if _, err := d(context.Background(), "tcp", "203.0.113.9:443"); err == nil {
		t.Fatal("unlisted public IP passed")
	}
}
