package traffic

import (
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/outbound"
)

// Concurrent responses for the same host must not race on the block streak.
func TestNoteBlockStatusConcurrent(t *testing.T) {
	p, err := outbound.New("http://a:1,http://b:2", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tr := &Traffic{}
	tr.upstream.Store(p)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tr.noteBlockStatus("target.example", 403)
		}()
	}
	wg.Wait()
	if got := tr.blockWatch["target.example"]; got == nil || got.n != 0 {
		t.Fatalf("streak=%+v, want a reset counter after rotations", got)
	}
}
