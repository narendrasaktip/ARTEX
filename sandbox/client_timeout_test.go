package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// slowRunner answers /exec after delay, echoing a fixed response.
func slowRunner(t *testing.T, delay time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		_ = json.NewEncoder(w).Encode(ExecResponse{ExitCode: 0, Stdout: "ok"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The caller's ctx is the run's wall-clock budget, usually far shorter than
// timeout_ms. It must not kill an exec that still has budget of its own.
func TestExecOutlivesCallerDeadline(t *testing.T) {
	srv := slowRunner(t, 200*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	res, err := NewClient(srv.URL, "tok").Exec(ctx, "1", ExecRequest{Argv: []string{"true"}, TimeoutMS: 5000})
	if err != nil {
		t.Fatalf("caller deadline killed the exec: %v", err)
	}
	if res.Stdout != "ok" {
		t.Fatalf("stdout lost: %+v", res)
	}
}

// A real overrun is a timeout, not a runner outage: it must not pause the task.
func TestExecOverrunIsTimeoutNotUnavailable(t *testing.T) {
	old := execSlack
	execSlack = 0
	t.Cleanup(func() { execSlack = old })

	srv := slowRunner(t, 500*time.Millisecond)
	_, err := NewClient(srv.URL, "tok").Exec(context.Background(), "1", ExecRequest{Argv: []string{"true"}, TimeoutMS: 50})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("want ErrTimeout, got %v", err)
	}
	if IsUnavailable(err) {
		t.Fatalf("timeout reported as unavailable: %v", err)
	}
}
