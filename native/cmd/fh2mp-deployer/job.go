package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"fh2mp/internal/diag"
)

// A job's states. The first five are a running job's steps.
const (
	stFetching   = "fetching"
	stBuilding   = "building"
	stInstalling = "installing"
	stRestarting = "restarting"
	stChecking   = "checking"
	stDone       = "done"
	stFailed     = "failed"
	stRolledBack = "rolled_back"
)

func finished(state string) bool {
	return state == stDone || state == stFailed || state == stRolledBack
}

const (
	keepJobs    = 20
	keepLogLine = 4000
)

// runner runs a command in dir with env added to the deployer's own, its output (stdout and stderr) into out.
type runner func(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error

func execRun(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

// Deployed is what the dev stack runs, as the last successful job left it.
type Deployed struct {
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	Subject string `json:"subject"`
	By      string `json:"by"`
	At      string `json:"at"`
}

// jobView is a job as the API and the state file show it; Log only in the full view.
type jobView struct {
	ID      string   `json:"id"`
	Branch  string   `json:"branch"`
	Commit  string   `json:"commit"`
	Subject string   `json:"subject"`
	By      string   `json:"by"`
	State   string   `json:"state"`
	Started string   `json:"started"`
	Ended   string   `json:"ended"`
	Error   string   `json:"error"`
	Log     []string `json:"log,omitempty"`
}

// Job is one deploy.
type Job struct {
	mu   sync.Mutex
	v    jobView
	logf *os.File
	part []byte
}

func (j *Job) view(withLog bool) jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.v
	if withLog {
		v.Log = append([]string{}, j.v.Log...)
		if len(j.part) > 0 {
			v.Log = append(v.Log, string(j.part))
		}
		if v.Log == nil {
			v.Log = []string{}
		}
	} else {
		v.Log = nil
	}
	return v
}

func (j *Job) state() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.v.State
}

// Write takes command output and the deployer's own lines into the job's log, line by line.
func (j *Job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.logf != nil {
		_, _ = j.logf.Write(p)
	}
	j.part = append(j.part, p...)
	for {
		i := bytes.IndexByte(j.part, '\n')
		if i < 0 {
			break
		}
		j.v.Log = append(j.v.Log, strings.TrimRight(string(j.part[:i]), "\r"))
		j.part = j.part[i+1:]
	}
	if over := len(j.v.Log) - keepLogLine; over > 0 {
		j.v.Log = append([]string{fmt.Sprintf("(%d earlier lines are in the job's log file)", over)}, j.v.Log[over+1:]...)
	}
	return len(p), nil
}

func (j *Job) say(format string, args ...any) {
	fmt.Fprintf(j, "== "+format+"\n", args...)
}

func (j *Job) set(f func(v *jobView)) {
	j.mu.Lock()
	f(&j.v)
	j.mu.Unlock()
}

// Deployer runs the jobs, one at a time, and keeps their record in Work.
type Deployer struct {
	cfg config
	run runner
	now func() time.Time

	mu       sync.Mutex
	running  *Job
	jobs     []*Job // newest first
	deployed *Deployed
	fails    map[string][]time.Time
	done     chan struct{} // closed when the running job ends (tests wait on it)
}

type stateFile struct {
	Deployed *Deployed `json:"deployed"`
	Jobs     []jobView `json:"jobs"`
}

func newDeployer(cfg config, run runner, now func() time.Time) (*Deployer, error) {
	d := &Deployer{cfg: cfg, run: run, now: now, fails: map[string][]time.Time{}}
	if err := os.MkdirAll(filepath.Join(cfg.Work, "jobs"), 0o750); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(d.statePath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		var s stateFile
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", d.statePath(), err)
		}
		d.deployed = s.Deployed
		for _, v := range s.Jobs {
			if !finished(v.State) {
				// the deployer stopped while this job ran (a restart of the host, or of the deployer)
				v.Error = fmt.Sprintf("the deployer stopped during the job's %s step", v.State)
				v.State = stFailed
			}
			v.Log = nil
			d.jobs = append(d.jobs, &Job{v: v})
		}
	}
	return d, nil
}

func (d *Deployer) statePath() string { return filepath.Join(d.cfg.Work, "state.json") }
func (d *Deployer) src() string       { return filepath.Join(d.cfg.Work, "src") }
func (d *Deployer) out() string       { return filepath.Join(d.cfg.Work, "out") }

func (d *Deployer) logPath(id string) string { return filepath.Join(d.cfg.Work, "jobs", id+".log") }

// saveLocked writes state.json; d.mu is held.
func (d *Deployer) saveLocked() {
	s := stateFile{Deployed: d.deployed}
	for _, j := range d.jobs {
		s.Jobs = append(s.Jobs, j.view(false))
	}
	raw, _ := json.MarshalIndent(s, "", "  ")
	tmp := d.statePath() + ".new"
	if err := os.WriteFile(tmp, raw, 0o640); err == nil {
		err = os.Rename(tmp, d.statePath())
		if err == nil {
			return
		}
	}
	log.Error("state.not_saved " + diag.KV(diag.KVP{K: "path", V: d.statePath()}))
}

// state is the API's view of the deployer.
func (d *Deployer) state() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	jobs := make([]jobView, 0, len(d.jobs))
	for _, j := range d.jobs {
		jobs = append(jobs, j.view(false))
	}
	var running any
	if d.running != nil {
		running = d.running.view(false)
	}
	return map[string]any{"target": "dev", "deployed": d.deployed, "running": running, "jobs": jobs}
}

// job is one job with its log: from memory, else (an older start of the deployer) from its log file.
func (d *Deployer) job(id string) (jobView, bool) {
	d.mu.Lock()
	var j *Job
	for _, x := range d.jobs {
		if x.v.ID == id {
			j = x
			break
		}
	}
	d.mu.Unlock()
	if j == nil {
		return jobView{}, false
	}
	v := j.view(true)
	if len(v.Log) == 0 {
		if raw, err := os.ReadFile(d.logPath(id)); err == nil {
			v.Log = strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
		}
	}
	return v, true
}

// Branch is a remote branch and its commit.
type Branch struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

// validBranch is a name git takes for a branch and that cannot be read as an option or a path trick.
func validBranch(b string) bool {
	if !branchName.MatchString(b) {
		return false
	}
	for _, bad := range []string{"..", "//", "/.", ".lock/"} {
		if strings.Contains(b, bad) {
			return false
		}
	}
	return !strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".") && !strings.HasSuffix(b, ".lock")
}

// branches lists the repository's branches (git ls-remote), develop and main first, the rest by name.
func (d *Deployer) branches(ctx context.Context) ([]Branch, error) {
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := d.run(ctx, d.cfg.Work, gitEnv, &out, "git", "ls-remote", "--heads", d.cfg.Repo); err != nil {
		return nil, fmt.Errorf("git ls-remote %s: %v: %s", d.cfg.Repo, err, lastLine(out.String()))
	}
	var list []Branch
	for _, line := range strings.Split(out.String(), "\n") {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		name, isHead := strings.CutPrefix(ref, "refs/heads/")
		if !ok || !isHead || len(sha) != 40 || !validBranch(name) {
			continue
		}
		list = append(list, Branch{Name: name, Commit: sha})
	}
	rank := func(n string) int {
		switch n {
		case "develop":
			return 0
		case "main":
			return 1
		}
		return 2
	}
	sort.Slice(list, func(a, b int) bool {
		if ra, rb := rank(list[a].Name), rank(list[b].Name); ra != rb {
			return ra < rb
		}
		return list[a].Name < list[b].Name
	})
	return list, nil
}

// gitEnv keeps git from asking for anything: the repository is public.
var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false"}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

var errBusy = errors.New("busy")

// start begins a deploy of branch for by; errBusy while another runs.
func (d *Deployer) start(branch, commit, by string) (*Job, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running != nil {
		return nil, errBusy
	}
	var rnd [2]byte
	_, _ = rand.Read(rnd[:])
	now := d.now().UTC()
	j := &Job{v: jobView{
		ID:      now.Format("20060102T150405Z") + "-" + hex.EncodeToString(rnd[:]),
		Branch:  branch,
		By:      by,
		State:   stFetching,
		Started: now.Format(time.RFC3339),
	}}
	if f, err := os.OpenFile(d.logPath(j.v.ID), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640); err == nil {
		j.logf = f
	}
	d.running = j
	d.done = make(chan struct{})
	d.jobs = append([]*Job{j}, d.jobs...)
	if len(d.jobs) > keepJobs {
		d.jobs = d.jobs[:keepJobs]
	}
	d.saveLocked()
	log.Info("job.started " + diag.KV(
		diag.KVP{K: "job", V: j.v.ID}, diag.KVP{K: "branch", V: branch}, diag.KVP{K: "remote_commit", V: commit}, diag.KVP{K: "by", V: by},
	))
	go d.execute(j)
	return j, nil
}

// step moves the job to state, in its log and the deployer's.
func (d *Deployer) step(j *Job, state string) {
	prev := j.state()
	j.set(func(v *jobView) { v.State = state })
	j.say("%s", state)
	log.Info("job.step " + diag.KV(diag.KVP{K: "job", V: j.v.ID}, diag.KVP{K: "from", V: prev}, diag.KVP{K: "to", V: state}))
}

// cmd runs one command of the job, its line and output into the job's log.
func (d *Deployer) cmd(ctx context.Context, j *Job, dir string, env []string, name string, args ...string) error {
	fmt.Fprintf(j, "$ %s %s\n", name, strings.Join(args, " "))
	if err := d.run(ctx, dir, env, j, name, args...); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// capture runs a command and gives its output (trimmed), not into the log.
func (d *Deployer) capture(ctx context.Context, dir string, name string, args ...string) (string, error) {
	var out bytes.Buffer
	if err := d.run(ctx, dir, gitEnv, &out, name, args...); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLine(out.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func (d *Deployer) execute(j *Job) {
	started := d.now()
	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Timeout)
	defer cancel()
	state, err := d.pipeline(ctx, j)
	v := j.view(false)
	j.set(func(v *jobView) {
		v.State = state
		v.Ended = d.now().UTC().Format(time.RFC3339)
		if err != nil {
			v.Error = err.Error()
		}
	})
	took := d.now().Sub(started).Round(time.Second).String()
	switch state {
	case stDone:
		j.say("done: %s (%s) runs on dev", v.Branch, short(v.Commit))
		log.Info("job.done " + diag.KV(diag.KVP{K: "job", V: v.ID}, diag.KVP{K: "branch", V: v.Branch}, diag.KVP{K: "commit", V: v.Commit},
			diag.KVP{K: "by", V: v.By}, diag.KVP{K: "took", V: took}))
	default:
		j.say("%s: %v", state, err)
		log.Warn("job." + state + " " + diag.KV(diag.KVP{K: "job", V: v.ID}, diag.KVP{K: "branch", V: v.Branch},
			diag.KVP{K: "commit", V: v.Commit}, diag.KVP{K: "error", V: fmt.Sprint(err)}, diag.KVP{K: "took", V: took}))
	}
	d.mu.Lock()
	if state == stDone {
		d.deployed = &Deployed{Branch: v.Branch, Commit: v.Commit, Subject: v.Subject, By: v.By, At: j.view(false).Ended}
	}
	d.running = nil
	d.saveLocked()
	done := d.done
	d.mu.Unlock()
	j.mu.Lock()
	if j.logf != nil {
		_ = j.logf.Close()
		j.logf = nil
	}
	j.mu.Unlock()
	close(done)
}

func short(c string) string {
	if len(c) > 10 {
		return c[:10]
	}
	return c
}

// pipeline runs the job's steps; -> its end state and, unless done, why.
func (d *Deployer) pipeline(ctx context.Context, j *Job) (string, error) {
	branch := j.view(false).Branch
	// fetch: one shallow fetch of the branch into the deployer's own checkout
	if err := d.fetch(ctx, j, branch); err != nil {
		return stFailed, err
	}
	commit, err := d.capture(ctx, d.src(), "git", "rev-parse", "HEAD")
	if err != nil {
		return stFailed, err
	}
	subject, _ := d.capture(ctx, d.src(), "git", "log", "-1", "--format=%s")
	j.set(func(v *jobView) { v.Commit, v.Subject = commit, subject })
	j.say("%s is %s %s", branch, short(commit), subject)

	d.step(j, stBuilding)
	if err := os.RemoveAll(d.out()); err != nil {
		return stFailed, err
	}
	if err := os.MkdirAll(d.out(), 0o750); err != nil {
		return stFailed, err
	}
	native := filepath.Join(d.src(), "native")
	for _, b := range d.cfg.Binaries {
		if err := d.cmd(ctx, j, native, []string{"CGO_ENABLED=0"}, d.cfg.Go, "build", "-trimpath", "-o", filepath.Join(d.out(), b), "./cmd/"+b); err != nil {
			return stFailed, err
		}
	}

	d.step(j, stInstalling)
	installed, err := d.install(j)
	if err != nil {
		return d.rollback(j, installed, fmt.Errorf("install: %w", err))
	}

	d.step(j, stRestarting)
	if err := d.restart(ctx, j); err != nil {
		return d.rollback(j, installed, err)
	}
	d.step(j, stChecking)
	if err := d.check(ctx, j); err != nil {
		return d.rollback(j, installed, err)
	}
	return stDone, nil
}

func (d *Deployer) fetch(ctx context.Context, j *Job, branch string) error {
	src := d.src()
	if _, err := os.Stat(filepath.Join(src, ".git")); err != nil {
		if err := os.MkdirAll(src, 0o750); err != nil {
			return err
		}
		if err := d.cmd(ctx, j, src, gitEnv, "git", "init", "--quiet"); err != nil {
			return err
		}
		if err := d.cmd(ctx, j, src, gitEnv, "git", "remote", "add", "origin", d.cfg.Repo); err != nil {
			return err
		}
	} else if err := d.cmd(ctx, j, src, gitEnv, "git", "remote", "set-url", "origin", d.cfg.Repo); err != nil {
		return err
	}
	ref := "+refs/heads/" + branch + ":refs/remotes/origin/deploy"
	if err := d.cmd(ctx, j, src, gitEnv, "git", "fetch", "--depth=1", "--no-tags", "origin", ref); err != nil {
		return err
	}
	if err := d.cmd(ctx, j, src, gitEnv, "git", "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/deploy"); err != nil {
		return err
	}
	return d.cmd(ctx, j, src, gitEnv, "git", "clean", "-ffdxq")
}

// install puts the built binaries in place, each old one kept as <name>.prev. -> the names put in place so far (a rollback takes them back).
func (d *Deployer) install(j *Job) ([]string, error) {
	var done []string
	for _, b := range d.cfg.Binaries {
		dst := filepath.Join(d.cfg.Target, b)
		if _, err := os.Stat(dst); err == nil {
			if err := copyFile(dst, dst+".prev"); err != nil {
				return done, fmt.Errorf("keeping %s as .prev: %w", dst, err)
			}
		}
		if err := copyFile(filepath.Join(d.out(), b), dst); err != nil {
			return done, fmt.Errorf("%s: %w", dst, err)
		}
		done = append(done, b)
		j.say("installed %s", dst)
	}
	return done, nil
}

// copyFile writes src's bytes to dst through dst.new and a rename, executable.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func (d *Deployer) restart(ctx context.Context, j *Job) error {
	args := append([]string{"-n", "systemctl", "restart"}, d.cfg.Units...)
	return d.cmd(ctx, j, d.cfg.Work, nil, "sudo", args...)
}

// check waits for the status URL to answer 200, up to CheckFor.
func (d *Deployer) check(ctx context.Context, j *Job) error {
	deadline := time.Now().Add(d.cfg.CheckFor)
	client := &http.Client{Timeout: 5 * time.Second}
	last := "no answer"
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, d.cfg.StatusURL, nil)
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				j.say("%s answered 200", d.cfg.StatusURL)
				return nil
			}
			last = fmt.Sprintf("status %d", resp.StatusCode)
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not answer 200 within %s (last: %s)", d.cfg.StatusURL, d.cfg.CheckFor, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// rollback puts the .prev binaries of the installed names back and restarts on them. -> rolled_back when the old build answers again,
// failed when there was nothing to put back or the rollback failed too.
func (d *Deployer) rollback(j *Job, installed []string, cause error) (string, error) {
	j.say("the new build did not come up: %v", cause)
	var back []string
	for _, b := range installed {
		dst := filepath.Join(d.cfg.Target, b)
		if _, err := os.Stat(dst + ".prev"); err != nil {
			continue
		}
		if err := copyFile(dst+".prev", dst); err != nil {
			return stFailed, fmt.Errorf("%v; rollback of %s failed: %v", cause, dst, err)
		}
		back = append(back, b)
	}
	if len(back) == 0 {
		return stFailed, fmt.Errorf("%v; no previous build to put back", cause)
	}
	j.say("put back the previous %s", strings.Join(back, ", "))
	// a fresh deadline: the job's own may be what ran out
	rctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute+d.cfg.CheckFor)
	defer cancel()
	if err := d.restart(rctx, j); err != nil {
		return stFailed, fmt.Errorf("%v; restart on the previous build failed: %v", cause, err)
	}
	if err := d.check(rctx, j); err != nil {
		return stFailed, fmt.Errorf("%v; the previous build did not come up either: %v", cause, err)
	}
	return stRolledBack, cause
}
