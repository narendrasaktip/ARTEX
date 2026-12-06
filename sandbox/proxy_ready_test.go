package sandbox

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// readyBackend is a backend on a live unix socket that answers inspect with ip.
// A live socket matters: the gate returns at once when inspect fails, so a dead
// socket would skip the polling the tests are here to exercise.
func readyBackend(t *testing.T, ip string) *DockerBackend {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"NetworkSettings": map[string]any{
				"Networks": map[string]any{"net": map[string]any{"IPAddress": ip}},
			},
		})
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close(); _ = ln.Close() })
	return NewDockerBackend(DockerConfig{SocketPath: sock})
}

// The runner cannot dial the proxy (different Docker networks), so readiness is
// a file in the shared audit dir. Both halves of that handshake are checked
// here: the proxy writes it, the gate waits for it.
func TestProxyReadyFileHandshake(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "proxy.ready")

	policy, err := NewEgressPolicy("t", []string{"example.com"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := NewEgressProxy(policy)
	p.ReadyFile = ready

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.ListenAndServe(ctx, "127.0.0.1:0", "") }()

	b := readyBackend(t, "172.30.0.2")
	if err := b.waitProxyReady(ctx, "id", "net", ready); err != nil {
		t.Fatalf("gate did not see the ready file: %v", err)
	}
	if raw, err := os.ReadFile(ready); err != nil || len(raw) == 0 {
		t.Fatalf("ready file empty or unreadable: %v", err)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("proxy did not shut down")
	}
}

func TestWaitProxyReadyTimesOut(t *testing.T) {
	// Inspect answers but the file never appears: the gate must time out.
	b := readyBackend(t, "172.30.0.2")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.waitProxyReady(ctx, "id", "net", filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("gate passed with no ready file")
	}
}

func TestWaitProxyReadySkipsWhenInspectFails(t *testing.T) {
	// Unknowable address: proceed rather than fail the task.
	b := NewDockerBackend(DockerConfig{SocketPath: filepath.Join(t.TempDir(), "absent.sock")})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := b.waitProxyReady(ctx, "id", "net", filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatalf("gate should pass on failed inspect: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("gate waited despite failed inspect")
	}
}
