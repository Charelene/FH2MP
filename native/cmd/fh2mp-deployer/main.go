// Command fh2mp-deployer deploys a branch of the FH2MP repository to the dev stack on the server host, for the forza.scuffed.af admin
// panel's Deploy page. It runs on the host beside the servers: it fetches the branch, builds fh2mp-lsp and fh2mp-server from it, puts them
// in place of the dev stack's (keeping the old ones as *.prev, as ops/deploy-go.sh does), restarts the dev units and waits for the dev LSP
// to answer. When the new build does not come up, the previous binaries go back and the units are restarted on them. One deploy runs at
// a time. Prod is never touched: its path stays the signed, tagged release.
//
// HTTP API (JSON), every route behind the same guard as the LSP's operator API (/ops/v1): `Authorization: Bearer <FH2MP_DEPLOY_TOKEN>`,
// straight from an address in FH2MP_DEPLOY_ALLOW, no proxy headers; wrong tokens are rate limited per address.
//
//	GET  /deploy/v1/state        {"target", "deployed": {branch, commit, subject, by, at} | null, "running": job | null, "jobs": [job...]}
//	GET  /deploy/v1/branches     {"branches": [{"name", "commit"}...]}
//	POST /deploy/v1/deploy       {"branch", "by"} -> 202 {"job"}; 409 busy, 400 bad_branch / unknown_branch
//	GET  /deploy/v1/jobs/<id>    the job with its "log" lines; 404 not_found
//
// A job's state: fetching, building, installing, restarting, checking (running), then done, failed (nothing was changed, or the
// rollback failed too) or rolled_back (the new build did not come up; the previous one runs again).
//
// Environment (the host's /etc/fh2mp/deployer.env):
//
//	FH2MP_DEPLOY_TOKEN      required; the panel's FORZA_DEPLOY_TOKEN
//	FH2MP_DEPLOY_LISTEN     address to listen on (default 127.0.0.1:5185)
//	FH2MP_DEPLOY_ALLOW      comma separated CIDRs allowed to call (default loopback only)
//	FH2MP_DEPLOY_REPO       git URL (default https://github.com/Charelene/FH2MP.git)
//	FH2MP_DEPLOY_WORK       the deployer's checkout, builds, job logs and state (default /var/lib/fh2mp-deployer)
//	FH2MP_DEPLOY_TARGET     where the dev stack's binaries live (default /opt/fh2mp-dev/go)
//	FH2MP_DEPLOY_UNITS      units restarted after an install (default "fh2mp-lsp-dev-go fh2mp-dev-go")
//	FH2MP_DEPLOY_STATUS_URL what must answer 200 after the restart (default http://127.0.0.1:5180/v1/status)
//	FH2MP_DEPLOY_GO         the go command (default go)
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"fh2mp/internal/diag"
)

var log = diag.Get("deploy")

// config is what the deployer works with; fromEnv reads it.
type config struct {
	Listen    string
	Token     string
	Allow     []*net.IPNet
	Repo      string
	Work      string
	Target    string
	Units     []string
	StatusURL string
	Go        string
	// Binaries are built from ./cmd/<name> of the branch's native module and installed under Target.
	Binaries []string
	// CheckFor is how long the status URL has to answer 200 after a restart.
	CheckFor time.Duration
	// Timeout bounds a whole job.
	Timeout time.Duration
}

func env(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// parseAllow reads comma separated addresses or CIDRs (a bare address is a /32 or /128), as FH2MP_OPS_ALLOW is read.
func parseAllow(raw string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, a := range strings.Split(raw, ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if !strings.Contains(a, "/") {
			ip := net.ParseIP(a)
			if ip == nil {
				return nil, fmt.Errorf("%q is not an address or CIDR", a)
			}
			if ip.To4() != nil {
				a += "/32"
			} else {
				a += "/128"
			}
		}
		_, n, err := net.ParseCIDR(a)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or CIDR", a)
		}
		out = append(out, n)
	}
	return out, nil
}

func fromEnv() (config, error) {
	c := config{
		Listen:    env("FH2MP_DEPLOY_LISTEN", "127.0.0.1:5185"),
		Token:     env("FH2MP_DEPLOY_TOKEN", ""),
		Repo:      env("FH2MP_DEPLOY_REPO", "https://github.com/Charelene/FH2MP.git"),
		Work:      env("FH2MP_DEPLOY_WORK", "/var/lib/fh2mp-deployer"),
		Target:    env("FH2MP_DEPLOY_TARGET", "/opt/fh2mp-dev/go"),
		Units:     strings.Fields(env("FH2MP_DEPLOY_UNITS", "fh2mp-lsp-dev-go fh2mp-dev-go")),
		StatusURL: env("FH2MP_DEPLOY_STATUS_URL", "http://127.0.0.1:5180/v1/status"),
		Go:        env("FH2MP_DEPLOY_GO", "go"),
		Binaries:  []string{"fh2mp-lsp", "fh2mp-server"},
		CheckFor:  60 * time.Second,
		Timeout:   30 * time.Minute,
	}
	if c.Token == "" {
		return c, fmt.Errorf("FH2MP_DEPLOY_TOKEN is not set")
	}
	if len(c.Token) < 24 {
		return c, fmt.Errorf("FH2MP_DEPLOY_TOKEN is %d characters; at least 24 are needed", len(c.Token))
	}
	allow, err := parseAllow(env("FH2MP_DEPLOY_ALLOW", "127.0.0.1,::1"))
	if err != nil {
		return c, fmt.Errorf("FH2MP_DEPLOY_ALLOW: %w", err)
	}
	c.Allow = allow
	if len(c.Units) == 0 {
		return c, fmt.Errorf("FH2MP_DEPLOY_UNITS names no unit")
	}
	return c, nil
}

func main() {
	cfg, err := fromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fh2mp-deployer:", err)
		os.Exit(2)
	}
	d, err := newDeployer(cfg, execRun, time.Now)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fh2mp-deployer:", err)
		os.Exit(1)
	}
	log.Info("deployer.started " + diag.KV(
		diag.KVP{K: "listen", V: cfg.Listen},
		diag.KVP{K: "allow", V: len(cfg.Allow)},
		diag.KVP{K: "target", V: cfg.Target},
		diag.KVP{K: "units", V: strings.Join(cfg.Units, ",")},
	))
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           d.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Error("deployer.stopped " + diag.KV(diag.KVP{K: "error", V: err.Error()}))
		os.Exit(1)
	}
}
