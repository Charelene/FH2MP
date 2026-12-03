package lsp

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Requests that find the boards cache expired wait for the one query in flight instead of each running it.
func TestBoardsOneQueryPerExpiry(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	l := &Launcher{boards: map[string]boardsHit{}, Boards: func(kind string, n int) (any, error) {
		calls.Add(1)
		<-release
		return "board", nil
	}}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := l.boardsGet("challenges", 3); err != nil || v != "board" {
				t.Errorf("got %v, %v", v, err)
			}
		}()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d queries for one expiry, want 1", n)
	}
	if _, err := l.boardsGet("challenges", 3); err != nil || calls.Load() != 1 {
		t.Fatalf("the cached answer was not used: err %v, %d queries", err, calls.Load())
	}
}
