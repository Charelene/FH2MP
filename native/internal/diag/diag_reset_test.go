package diag

import "testing"

// ResetRateLimits clears what a limiter suppressed, without any list of the limiters (which used to keep every one alive).
func TestResetRateLimitsByGeneration(t *testing.T) {
	now := 100.0
	r := NewRateLimit(func() float64 { return now }, 0)
	if ok, _ := r.Allow("k", 60); !ok {
		t.Fatal("first line suppressed")
	}
	if ok, _ := r.Allow("k", 60); ok {
		t.Fatal("second line within the interval written")
	}
	ResetRateLimits()
	if ok, _ := r.Allow("k", 60); !ok {
		t.Fatal("after ResetRateLimits the line is still suppressed")
	}
}
