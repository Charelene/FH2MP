package scoreboard

import (
	"sync"
	"testing"
)

func TestFakeNameConcurrentRace(t *testing.T) {
	s := New(nil, []string{"DriverOne", "DriverTwo", "DriverThree"}, nil)
	xuid := FakeXuid("DriverTwo")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if got := s.FakeName(xuid); got != "DriverTwo" {
					t.Errorf("FakeName = %q, want DriverTwo", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}
