package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"fh2mp/internal/diag"
)

type apiErr struct {
	status  int
	code    string
	message string
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, e apiErr) {
	writeJSON(w, e.status, map[string]any{"error": map[string]string{"code": e.code, "message": e.message}})
}

func peerOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (d *Deployer) permits(peer string) bool {
	ip := net.ParseIP(peer)
	if ip == nil {
		return false
	}
	for _, n := range d.cfg.Allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// tooManyFails counts a wrong token from peer: over 10 a minute is refused.
func (d *Deployer) tooManyFails(peer string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	kept := d.fails[peer][:0]
	for _, t := range d.fails[peer] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	kept = append(kept, now)
	d.fails[peer] = kept
	return len(kept) > 10
}

// authorize is the operator API's guard (native/internal/lsp/ops.go Ops.authorize): no proxy headers, an allowed sender, the token.
func (d *Deployer) authorize(r *http.Request) *apiErr {
	peer := peerOf(r)
	refuse := func(e apiErr, why string) *apiErr {
		log.Warn("request.refused " + diag.KV(diag.KVP{K: "peer", V: peer}, diag.KVP{K: "path", V: r.URL.Path},
			diag.KVP{K: "status", V: e.status}, diag.KVP{K: "reason", V: why}))
		return &e
	}
	if r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
		return refuse(apiErr{403, "forbidden", ""}, "the request carries proxy headers: it came through a proxy")
	}
	if !d.permits(peer) {
		return refuse(apiErr{403, "forbidden", ""}, fmt.Sprintf("the sender is not in FH2MP_DEPLOY_ALLOW (%d network(s) allowed)", len(d.cfg.Allow)))
	}
	given, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(given), []byte(d.cfg.Token)) != 1 {
		if d.tooManyFails(peer) {
			return refuse(apiErr{429, "rate_limited", "too many wrong tokens"}, "over 10 wrong tokens per minute from this sender")
		}
		why := "no bearer token sent"
		if given != "" {
			why = fmt.Sprintf("the bearer token does not match (%d characters sent)", len(given))
		}
		return refuse(apiErr{401, "unauthorized", ""}, why)
	}
	return nil
}

var jobID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4}$`)

// cleanBy is the panel's user name as the record keeps it: printable, at most 64 characters.
func cleanBy(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	return s
}

func (d *Deployer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /deploy/v1/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.state())
	})
	mux.HandleFunc("GET /deploy/v1/branches", func(w http.ResponseWriter, r *http.Request) {
		list, err := d.branches(r.Context())
		if err != nil {
			log.Warn("branches.unread " + diag.KV(diag.KVP{K: "error", V: err.Error()}))
			writeErr(w, apiErr{502, "git_failed", err.Error()})
			return
		}
		if list == nil {
			list = []Branch{}
		}
		writeJSON(w, 200, map[string]any{"branches": list})
	})
	mux.HandleFunc("POST /deploy/v1/deploy", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Branch string `json:"branch"`
			By     string `json:"by"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		if err != nil || json.Unmarshal(raw, &body) != nil {
			writeErr(w, apiErr{400, "bad_request", "the body is not a JSON object with branch and by"})
			return
		}
		if !validBranch(body.Branch) {
			writeErr(w, apiErr{400, "bad_branch", fmt.Sprintf("%q is not a branch name", body.Branch)})
			return
		}
		by := cleanBy(body.By)
		if by == "" {
			writeErr(w, apiErr{400, "bad_request", "by names no one"})
			return
		}
		list, err := d.branches(r.Context())
		if err != nil {
			writeErr(w, apiErr{502, "git_failed", err.Error()})
			return
		}
		commit := ""
		for _, b := range list {
			if b.Name == body.Branch {
				commit = b.Commit
			}
		}
		if commit == "" {
			writeErr(w, apiErr{400, "unknown_branch", fmt.Sprintf("the repository has no branch %s", body.Branch)})
			return
		}
		j, err := d.start(body.Branch, commit, by)
		if errors.Is(err, errBusy) {
			running := d.state()["running"]
			msg := "another deploy is running"
			if v, ok := running.(jobView); ok {
				msg = fmt.Sprintf("%s is being deployed (%s, by %s)", v.Branch, v.State, v.By)
			}
			writeErr(w, apiErr{409, "busy", msg})
			return
		}
		writeJSON(w, 202, map[string]any{"job": j.view(true)})
	})
	mux.HandleFunc("GET /deploy/v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		v, ok := d.job(id)
		if !jobID.MatchString(id) || !ok {
			writeErr(w, apiErr{404, "not_found", "no such job"})
			return
		}
		writeJSON(w, 200, v)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e := d.authorize(r); e != nil {
			writeErr(w, *e)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
