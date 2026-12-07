package scoreboard

import (
	"strings"
	"testing"

	"fh2mp/internal/diag"
)

// A ghost whose scoreId matches no submission: an empty (all-zero) id is a game whose SubmitScore was refused just before (all 30 such uploads on
// prod on 2026-12-05 came within seconds of their player's refusal), INFO; an id this server never issued is still a WARN.
func TestNoRunLine(t *testing.T) {
	level, msg := noRunLine(make([]byte, 16))
	if level != diag.Info || !strings.Contains(msg, "scoreId is empty") {
		t.Errorf("zero id: %d %q", level, msg)
	}
	id := make([]byte, 16)
	id[15] = 1
	level, msg = noRunLine(id)
	if level != diag.Warn || !strings.Contains(msg, "no submission has this scoreId") {
		t.Errorf("unknown id: %d %q", level, msg)
	}
	if level, _ = noRunLine(nil); level != diag.Warn {
		t.Errorf("no id at all: %d", level)
	}
}
