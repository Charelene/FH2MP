package lsp

import (
	"net/http"
	"strings"
	"testing"

	"fh2mp/internal/auth"
	"fh2mp/internal/diag"
)

// A refused token's line, as the log file gets it (after diag.Scrub): the code, the method and the route are all there (prod 2026-12-03..05 had
// "refused 401 invalid_<redacted> /v1/community": the scrubber took "token: GET" for a secret), the token is not, and one client's refusals are told
// from another's by a tag of the token's hash, each with its own 120 s line.
func TestRefusalLineSurvivesScrub(t *testing.T) {
	var lines []string
	diag.SetSink(func(level int, sub, msg string) { lines = append(lines, diag.Scrub(msg)) })
	t.Cleanup(func() { diag.SetSink(nil) })
	l := &Launcher{rate: diag.NewRateLimit(nil, 0)}
	dead := "fh2.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	other := "fh2.BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	refused := func() *auth.Error {
		return auth.NewError(401, "invalid_token", "").WithDetail("no live session for this token (signed out, replaced by a newer sign-in, revoked or kicked, or issued by another realm)")
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+dead)
	tag := tokenTag(h)
	if len(tag) != 8 || strings.Contains(dead, tag) {
		t.Fatalf("tag %q", tag)
	}
	l.noteRefusal("GET", "/v1/community", h, refused())
	l.noteRefusal("GET", "/v1/community", h, refused()) // the same client again: inside its 120 s
	if len(lines) != 1 {
		t.Fatalf("lines %q", lines)
	}
	for _, part := range []string{"launcher: refused 401 invalid_token GET /v1/community tok=" + tag + " detail='no live session for this token"} {
		if !strings.Contains(lines[0], part) {
			t.Errorf("line %q lacks %q", lines[0], part)
		}
	}
	if strings.Contains(lines[0], "redacted") || strings.Contains(lines[0], dead) {
		t.Errorf("line %q", lines[0])
	}
	// another client's dead token, as the game sends it: a line of its own
	g := http.Header{}
	g.Set("X-FH2MP-Token", other)
	l.noteRefusal("GET", "/v1/community", g, refused())
	if len(lines) != 2 || !strings.Contains(lines[1], "refused 401 invalid_token GET /v1/community tok="+tokenTag(g)) || tokenTag(g) == tag ||
		strings.Contains(lines[1], other) {
		t.Fatalf("lines %q", lines)
	}
	// a refusal that names its player carries the xuid, not a tag; one without any token carries neither
	l.noteRefusal("POST", "/v1/profile/7", h, auth.NewError(403, "banned", "banned").WithXuid(0x9000123456789))
	l.noteRefusal("GET", "/v1/home", http.Header{}, auth.NewError(401, "invalid_token", ""))
	if len(lines) != 4 || !strings.Contains(lines[2], "refused 403 banned POST /v1/profile/N xuid=0x9000123456789") || strings.Contains(lines[2], "tok=") ||
		!strings.Contains(lines[3], "refused 401 invalid_token GET /v1/home") || strings.Contains(lines[3], "tok=") {
		t.Fatalf("lines %q", lines)
	}
}
