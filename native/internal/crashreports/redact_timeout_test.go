package crashreports

import (
	"strings"
	"testing"
	"time"

	"github.com/dlclark/regexp2"
)

// A redaction pass that runs out of time withholds the text: a report must never reach a public issue unredacted.
func TestRedactFailsClosed(t *testing.T) {
	re := secretRules[1].re // e-mail addresses
	old := re.MatchTimeout
	re.MatchTimeout = time.Nanosecond
	t.Cleanup(func() { re.MatchTimeout = old })
	text := strings.Repeat("a", 4<<20) + " password=hunter2"
	if got := Redact(text); got != Withheld {
		t.Fatalf("a pass past its time limit gave %d bytes, want %q", len(got), Withheld)
	}
	re.MatchTimeout = old
	if got := Redact("password=hunter2 from 203.0.113.9"); strings.Contains(got, "hunter2") || strings.Contains(got, "203.0.113.9") {
		t.Fatalf("normal redaction left a secret: %q", got)
	}
}

// noRedactLimit lets a test compare texts, not speed: the e-mail pattern takes 0.3 s on the 61 KB report of the "big" case, and with the race
// detector on a busy CI machine that passed the 5 s of redactTimeout, so Redact withheld the text (2026-12-22).
func noRedactLimit(t *testing.T) {
	res := []*regexp2.Regexp{tokRe}
	for _, r := range secretRules {
		res = append(res, r.re)
	}
	for _, re := range res {
		old := re.MatchTimeout
		re.MatchTimeout = time.Minute
		t.Cleanup(func() { re.MatchTimeout = old })
	}
}
