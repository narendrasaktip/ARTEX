package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/Autumn-27/artex/sandbox"
	actool "github.com/Autumn-27/norma/tool"
)

// SandboxRunner is the minimal execution interface the agent package needs from
// the runner client (*sandbox.Client in production, fakes in unit tests).
type SandboxRunner interface {
	Exec(ctx context.Context, taskID string, req sandbox.ExecRequest) (sandbox.ExecResponse, error)
}

// SandboxExecutor wires the panel's sandbox mode and runner client into agent tools.
type SandboxExecutor struct {
	Mode          string
	Runner        SandboxRunner
	OnUnavailable func(taskID string, err error)
}

var activeSandboxExecutor atomic.Pointer[SandboxExecutor]

// SetSandboxExecutor installs (or clears when nil) the process-wide sandbox executor.
func SetSandboxExecutor(ex *SandboxExecutor) {
	activeSandboxExecutor.Store(ex)
}

// CurrentSandboxExecutor returns the installed sandbox executor, if any.
func CurrentSandboxExecutor() *SandboxExecutor {
	return activeSandboxExecutor.Load()
}

// SandboxRequired reports whether the process-wide sandbox executor is in required mode.
func SandboxRequired() bool {
	ex := activeSandboxExecutor.Load()
	return ex != nil && ex.Mode == sandbox.ModeRequired
}

// SandboxRunInfo carries per-task sandbox metadata on context.Context.
type SandboxRunInfo struct {
	TaskID       string
	TaskDir      string // panel host path for /app/data/tasks/<id>
	ScopeDomains []string
	ScopeCIDRs   []string
	// ScopeResolvedCIDRs are the scope domains' addresses at task start. They
	// widen the proxy allowlist for literal-IP targets but are not hashed.
	ScopeResolvedCIDRs []string
	// EgressUpstreams is the global proxy pool the task's egress proxy rotates
	// over (comma separated, empty = direct).
	EgressUpstreams string
}

type sandboxCtxKey struct{}

// WithSandboxRunInfo attaches per-task sandbox metadata to ctx.
func WithSandboxRunInfo(ctx context.Context, info SandboxRunInfo) context.Context {
	return context.WithValue(ctx, sandboxCtxKey{}, info)
}

// SandboxRunInfoFromContext retrieves per-task sandbox metadata from ctx.
func SandboxRunInfoFromContext(ctx context.Context) (SandboxRunInfo, bool) {
	if ctx == nil {
		return SandboxRunInfo{}, false
	}
	v, ok := ctx.Value(sandboxCtxKey{}).(SandboxRunInfo)
	return v, ok && v.TaskID != ""
}

// containerWorkdir maps a panel WorkingDir under TaskDir onto /workspace inside the worker.
func containerWorkdir(taskDir, workingDir string) string {
	if strings.TrimSpace(workingDir) == "" || strings.TrimSpace(taskDir) == "" {
		return "/workspace"
	}
	rel, err := filepath.Rel(filepath.Clean(taskDir), filepath.Clean(workingDir))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "/workspace"
	}
	return path.Clean("/workspace/" + filepath.ToSlash(rel))
}

// ExecInSandbox runs argv inside the task's worker container via the configured runner.
// In ARTEX_SANDBOX=required mode it fails closed (no local fallback) and notifies
// OnUnavailable when the runner cannot be reached so the engine pauses the task.
func ExecInSandbox(ctx context.Context, argv []string, workingDir string, timeoutMS int, env []string) (sandbox.ExecResponse, error) {
	ex := activeSandboxExecutor.Load()
	if ex == nil || ex.Mode != sandbox.ModeRequired {
		return sandbox.ExecResponse{}, errors.New("sandbox executor not in required mode")
	}
	info, ok := SandboxRunInfoFromContext(ctx)
	if !ok || info.TaskID == "" {
		return sandbox.ExecResponse{}, fmt.Errorf("%w: missing task sandbox context (no local fallback)", sandbox.ErrRunnerUnavailable)
	}
	if ex.Runner == nil {
		err := fmt.Errorf("%w: runner client is not configured", sandbox.ErrRunnerUnavailable)
		if ex.OnUnavailable != nil {
			ex.OnUnavailable(info.TaskID, err)
		}
		return sandbox.ExecResponse{}, err
	}
	req := sandbox.ExecRequest{
		Argv:               argv,
		Workdir:            containerWorkdir(info.TaskDir, workingDir),
		TimeoutMS:          timeoutMS,
		Env:                sandbox.FilterPanelEnv(env),
		ScopeDomains:       info.ScopeDomains,
		ScopeCIDRs:         info.ScopeCIDRs,
		ScopeResolvedCIDRs: info.ScopeResolvedCIDRs,
		EgressUpstreams:    info.EgressUpstreams,
	}
	resp, err := ex.Runner.Exec(ctx, info.TaskID, req)
	// A cancelled ctx is not a runner fault: the panel already stopped the run
	// (pause/delete). A timeout is not one either: the command ran out of its own
	// budget. Reporting either as unavailable would pause the whole task.
	if err != nil && ctx.Err() == nil && !errors.Is(err, sandbox.ErrTimeout) && sandbox.IsUnavailable(err) && ex.OnUnavailable != nil {
		ex.OnUnavailable(info.TaskID, err)
	}
	return resp, err
}

// sandboxBashTool wraps the SDK Bash tool so all Bash invocations route through
// artex-runner when ARTEX_SANDBOX=required (CONTRACT.md §§3, 6).
type sandboxBashTool struct {
	actool.CoreTool
}

// InputSchema advertises the runner's real ceiling. The SDK schema says "max
// 600000" because the local Bash tool clamps there; in sandbox mode the runner
// honours up to MaxTimeoutMS, so a long sqlmap/nuclei sweep can ask for an hour
// instead of being told 10 minutes is the limit.
func (t *sandboxBashTool) InputSchema() map[string]any {
	s := t.CoreTool.InputSchema()
	if !SandboxRequired() {
		return s
	}
	props, _ := s["properties"].(map[string]any)
	if props == nil {
		return s
	}
	props["timeout_ms"] = map[string]any{
		"type":        "integer",
		"description": fmt.Sprintf("Timeout in ms (default %d, max %d).", sandbox.DefaultTimeoutMS, sandbox.MaxTimeoutMS),
	}
	return s
}

func (t *sandboxBashTool) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if !SandboxRequired() {
		return t.CoreTool.Call(ctx, input, tc)
	}
	var in struct {
		Command   string `json:"command"`
		TimeoutMS int    `json:"timeout_ms"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Errorf(fmt.Sprintf("Error: invalid Bash arguments: %v", err)), nil
	}
	if strings.TrimSpace(in.Command) == "" {
		return actool.Errorf("Error: command is required"), nil
	}
	// Clamp here rather than let validate.go reject: an over-max ask is a model
	// mistake, not a reason to fail the command.
	if in.TimeoutMS <= 0 {
		in.TimeoutMS = sandbox.DefaultTimeoutMS
	} else if in.TimeoutMS > sandbox.MaxTimeoutMS {
		in.TimeoutMS = sandbox.MaxTimeoutMS
	}
	workDir := ""
	var env []string
	if tc != nil {
		workDir = tc.WorkingDir
		env = tc.Env
	}
	resp, err := ExecInSandbox(ctx, []string{"bash", "-c", in.Command}, workDir, in.TimeoutMS, env)
	if err != nil {
		if errors.Is(err, sandbox.ErrTimeout) {
			return actool.Errorf(fmt.Sprintf("Error: sandbox command timed out (timeout_ms=%d): %v", in.TimeoutMS, err)), nil
		}
		return actool.Errorf(fmt.Sprintf("Error: sandbox execution failed (ARTEX_SANDBOX=required, no local fallback): %v", err)), nil
	}
	return formatSandboxExecResult(resp, tc), nil
}

func formatSandboxExecResult(resp sandbox.ExecResponse, tc *actool.ToolContext) actool.Result {
	var b strings.Builder
	if resp.Stdout != "" {
		b.WriteString(resp.Stdout)
	}
	if resp.Stderr != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(resp.Stderr)
	}
	if resp.Truncated {
		b.WriteString("\n[output truncated at 1 MiB]")
	}
	out := b.String()
	if tc != nil {
		out = actool.Capture(tc, out)
	}
	if resp.TimedOut {
		return actool.Errorf(fmt.Sprintf("%s\n\n[command timed out (exit code %d)]", out, resp.ExitCode))
	}
	if resp.ExitCode != 0 {
		if strings.TrimSpace(out) == "" {
			out = "(no output)"
		}
		return actool.Errorf(fmt.Sprintf("%s\n\n[exit code %d]", out, resp.ExitCode))
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(out)
}

// SandboxEgressPolicy is the task's sandbox.EgressPolicy for ctx, the one
// WebFetch enforces in ARTEX_SANDBOX=required mode: the scope domains and CIDRs
// of the run, or, when they do not parse or the run carries none, a policy that
// allows nothing.
func SandboxEgressPolicy(ctx context.Context) *sandbox.EgressPolicy {
	info, _ := SandboxRunInfoFromContext(ctx)
	pol, err := sandbox.NewEgressPolicy(info.TaskID, info.ScopeDomains, info.ScopeCIDRs, nil)
	if err != nil {
		pol, _ = sandbox.NewEgressPolicy(info.TaskID, nil, nil, nil)
	}
	return pol
}

// sandboxScopeDialContext wraps baseDial so every TCP connection made by panel
// WebFetch in ARTEX_SANDBOX=required mode validates and pins the target IP via
// the task's sandbox.EgressPolicy (blocking non-scope IPs, IMDS, loopback,
// RFC1918, and IPv6 across all hops and redirects). skip lists the addresses of
// the proxy in the path, which are not targets.
func sandboxScopeDialContext(policy *sandbox.EgressPolicy, baseDial func(ctx context.Context, network, addr string) (net.Conn, error), skip ...string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return SandboxScopeDialContext("WebFetch", policy, baseDial, skip...)
}

// proxySkipAddr normalizes a proxy setting (URL or host:port) to the host:port
// the dialer sees, or "" when there is no proxy.
func proxySkipAddr(proxy string) string {
	if proxy == "" {
		return ""
	}
	if !strings.Contains(proxy, "://") {
		return proxy
	}
	if u, err := url.Parse(proxy); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}

// isLoopbackHost reports a literal loopback dial address (the recording proxy).
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// SandboxScopeDialContext is the WebFetch sandbox dialer for another panel tool
// that connects out from the panel process; label names the tool in a refusal.
// skip lists the addresses of the proxy in the path (host or host:port): the
// proxy is not a target, it enforces the same policy on the far side, and the
// URL was already checked before the dial.
func SandboxScopeDialContext(label string, policy *sandbox.EgressPolicy, baseDial func(ctx context.Context, network, addr string) (net.Conn, error), skip ...string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	skipSet := make(map[string]bool, len(skip))
	for _, s := range skip {
		if s != "" {
			skipSet[s] = true
		}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("sandbox %s blocked invalid target %q: %w", label, addr, err)
		}
		// ARTEX's own proxy is never a target: the recording proxy is dialled at
		// a loopback address, the global egress proxy at a public one. The URL was
		// already checked against the scope before the dial, so passing the proxy
		// through must not demand a scope CIDR entry for it.
		if isLoopbackHost(host) || skipSet[addr] || skipSet[host] {
			if baseDial != nil {
				return baseDial(ctx, network, addr)
			}
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("sandbox %s blocked invalid port %q", label, portStr)
		}
		pinnedIP, err := policy.ResolveAndCheck(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("sandbox %s blocked: %w", label, err)
		}
		pinnedAddr := net.JoinHostPort(pinnedIP.String(), strconv.Itoa(port))
		if baseDial != nil {
			return baseDial(ctx, network, pinnedAddr)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, pinnedAddr)
	}
}

// sandboxScopeWebFetchTool gates WebFetch inputs against the task's
// sandbox.EgressPolicy before Norma issues any HTTP request.
type sandboxScopeWebFetchTool struct {
	actool.CoreTool
	policy *sandbox.EgressPolicy
}

func (t *sandboxScopeWebFetchTool) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if SandboxRequired() {
		var in struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(input, &in); err != nil {
			return actool.Errorf(fmt.Sprintf("Error: invalid WebFetch arguments: %v", err)), nil
		}
		if t.policy == nil {
			return actool.Errorf("Error: sandbox WebFetch blocked: missing task egress policy"), nil
		}
		if err := t.policy.CheckURL(ctx, in.URL); err != nil {
			return actool.Errorf(fmt.Sprintf("Error: sandbox WebFetch blocked: %v", err)), nil
		}
	}
	return t.CoreTool.Call(ctx, input, tc)
}
