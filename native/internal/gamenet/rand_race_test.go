package gamenet

import (
	"sync"
	"testing"
)

func TestPCGRandConcurrentSafe(t *testing.T) {
	r := newRand()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				_ = r.Intn(100)
				_ = r.Float64()
			}
		}()
	}
	wg.Wait()
}
