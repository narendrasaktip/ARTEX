package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is the panel-side HTTP client for artex-runner.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient constructs a runner client. Ambient HTTP_PROXY is explicitly disabled
// (Proxy: nil) so panel->runner calls on runner-net are never proxied.
func NewClient(baseURL, token string) *Client {
	tr := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 0, // exec calls can run up to MaxTimeoutMS
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		http:    &http.Client{Transport: tr},
	}
}

// defaultCallTimeout bounds the short runner calls (health, kill, delete). Exec
// sets its own, longer deadline.
const defaultCallTimeout = 60 * time.Second

// execSlack is the extra budget over timeout_ms for container start and the
// response read. A var so tests can shrink it.
var execSlack = 30 * time.Second

// wrapCallErr classifies a transport failure: a deadline is the command running
// out of time, not the runner being down.
func wrapCallErr(ctx context.Context, format string, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: "+format, ErrTimeout, err)
	}
	return fmt.Errorf("%w: "+format, ErrRunnerUnavailable, err)
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody, out any) error {
	if c == nil || c.baseURL == "" {
		return fmt.Errorf("%w: runner URL is empty", ErrRunnerUnavailable)
	}
	// The transport has ResponseHeaderTimeout 0 and the runner writes headers
	// only after the handler returns, so a stalled daemon would block forever.
	// Callers that need longer (Exec) set their own deadline; a shorter one
	// already on ctx still wins.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultCallTimeout)
		defer cancel()
	}
	var body io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return wrapCallErr(ctx, "%v", err)
	}
	defer resp.Body.Close()

	// Cap error/JSON reads to 4 MiB (ExecResponse carries <= 2 MiB of stdout+stderr + JSON overhead).
	respRaw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return wrapCallErr(ctx, "read response: %v", err)
	}
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(respRaw))
		switch resp.StatusCode {
		case http.StatusBadRequest:
			return fmt.Errorf("%w: %s", ErrBadRequest, msg)
		case http.StatusUnauthorized:
			return fmt.Errorf("%w: %s", ErrUnauthorized, msg)
		case http.StatusNotFound:
			return fmt.Errorf("%w: %s", ErrNotFound, msg)
		case http.StatusConflict:
			return fmt.Errorf("%w: %s", ErrDockerUnavailable, msg)
		default:
			return fmt.Errorf("%w: HTTP %d: %s", ErrRunnerUnavailable, resp.StatusCode, msg)
		}
	}
	if out != nil && len(respRaw) > 0 {
		if err := json.Unmarshal(respRaw, out); err != nil {
			return fmt.Errorf("decode runner response: %w", err)
		}
	}
	return nil
}

// Health calls GET /v1/health.
func (c *Client) Health(ctx context.Context) (HealthResponse, error) {
	var out HealthResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/health", nil, &out)
	return out, err
}

// Exec calls POST /v1/tasks/{id}/exec.
func (c *Client) Exec(ctx context.Context, taskID string, req ExecRequest) (ExecResponse, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return ExecResponse{}, err
	}
	// Mirror the runner's own budget (timeout_ms + 12s) plus slack for container
	// start, so a wedged exec cannot pin the worker forever.
	//
	// The caller's ctx is the run's wall-clock budget (harness MaxDuration), which
	// is usually far shorter than timeout_ms. Deriving from it directly let a
	// nearly-expired run kill a command that still had budget, and the runner then
	// destroyed the worker and threw the output away. Detach instead: the exec is
	// bounded by timeout_ms alone, and a panel-side deadline no longer tears the
	// container down. ponytail: pause/delete no longer aborts an in-flight exec
	// early; add a cancel watcher if that latency ever matters.
	ms := req.TimeoutMS
	if ms <= 0 {
		ms = DefaultTimeoutMS
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(ms)*time.Millisecond+execSlack)
	defer cancel()
	var out ExecResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(taskID)+"/exec", req, &out)
	return out, err
}

// Kill calls POST /v1/tasks/{id}/kill.
func (c *Client) Kill(ctx context.Context, taskID string) (KillResponse, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return KillResponse{}, err
	}
	var out KillResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(taskID)+"/kill", nil, &out)
	return out, err
}

// Delete calls DELETE /v1/tasks/{id}.
func (c *Client) Delete(ctx context.Context, taskID string) (DeleteResponse, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return DeleteResponse{}, err
	}
	var out DeleteResponse
	err := c.doJSON(ctx, http.MethodDelete, "/v1/tasks/"+url.PathEscape(taskID), nil, &out)
	return out, err
}
