package sandbox

import (
	"testing"
	"time"

	"github.com/Autumn-27/artex/outbound"
)

func newRotateProxy(t *testing.T) (*EgressProxy, *outbound.Pool) {
	t.Helper()
	p, err := outbound.New("http://a:1,http://b:2,http://c:3", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ep := NewEgressProxy(nil)
	ep.Upstreams = p
	return ep, p
}

// Two blocked responses for one host rotate the upstream; a 2xx clears the
// streak first.
func TestNoteBlockRotatesAfterTwoBlocks(t *testing.T) {
	ep, pool := newRotateProxy(t)
	first := pool.Next()
	ep.noteBlock("target.example", 403)
	ep.noteBlock("target.example", 200)
	ep.noteBlock("target.example", 403)
	if got := pool.Next(); got.Host != first.Host {
		t.Fatalf("rotated after a cleared streak: %s -> %s", first.Host, got.Host)
	}
	ep.noteBlock("target.example", 403)
	if got := pool.Next(); got.Host == first.Host {
		t.Fatal("two consecutive blocks did not rotate the upstream")
	}
}
