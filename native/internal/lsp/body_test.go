package lsp

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"fh2mp/internal/diag"
	"fh2mp/internal/ugc"
)

func bodyCore() *Core {
	return &Core{Out: func(string) {}, rate: diag.NewRateLimit(nil, 0), Verbosity: diag.Verbosity{Base: diag.Info}}
}

// A chunked body is read and held to the same limit as an announced one; an announced length above the limit is refused before anything is
// read or allocated.
func TestRequestBodyLimits(t *testing.T) {
	c := bodyCore()
	big := httptest.NewRequest("POST", "/ops/players", bytes.NewReader(make([]byte, 70000)))
	big.ContentLength = -1
	w := httptest.NewRecorder()
	c.ServeHTTP(w, big)
	if w.Code != 413 {
		t.Fatalf("chunked body of 70000 bytes to /ops/: status %d, want 413", w.Code)
	}

	small := httptest.NewRequest("POST", "/admin/result", strings.NewReader(`{"mode": "x"}`))
	small.ContentLength = -1
	w = httptest.NewRecorder()
	c.ServeHTTP(w, small)
	if w.Code != 403 {
		t.Fatalf("small chunked body to /admin/ from outside: status %d, want 403 (the body read, then the address check)", w.Code)
	}

	huge := httptest.NewRequest("POST", "/v1/crash-reports", strings.NewReader("x"))
	huge.ContentLength = int64(ugc.MaxRequestBody) + 1
	w = httptest.NewRecorder()
	c.ServeHTTP(w, huge)
	if w.Code != 413 {
		t.Fatalf("announced length above the limit: status %d, want 413", w.Code)
	}
}
