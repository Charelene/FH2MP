package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testToken = "0123456789abcdef0123456789abcdef"
	devSHA    = "1111111111111111111111111111111111111111"
	featSHA   = "2222222222222222222222222222222222222222"
)

// rig is a deployer whose commands are faked: git answers for a repository with develop, main and feature/x, go build writes
// "built <name> of <branch>", sudo systemctl restart is counted; the status URL is a test server whose answer the test picks.
type rig struct {
	t        *testing.T
	d        *Deployer
	target   string
	restarts atomic.Int32
	status   func(restarts int32) int
	block    chan struct{} // when set, go build waits on it
	mu       sync.Mutex
	branch   string
	calls    []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, target: t.TempDir(), status: func(int32) int { return 200 }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(r.status(r.restarts.Load()))
	}))
	t.Cleanup(srv.Close)
	allow, _ := parseAllow("127.0.0.1,10.0.0.7")
	cfg := config{
		Token:     testToken,
		Allow:     allow,
		Repo:      "https://example.invalid/FH2MP.git",
		Work:      t.TempDir(),
		Target:    r.target,
		Units:     []string{"fh2mp-lsp-dev-go", "fh2mp-dev-go"},
		StatusURL: srv.URL + "/v1/status",
		Go:        "go",
		Binaries:  []string{"fh2mp-lsp", "fh2mp-server"},
		CheckFor:  300 * time.Millisecond,
		Timeout:   time.Minute,
	}
	d, err := newDeployer(cfg, r.run, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	r.d = d
	return r
}

func (r *rig) run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	r.mu.Lock()
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	r.mu.Unlock()
	switch {
	case name == "git" && args[0] == "ls-remote":
		fmt.Fprintf(out, "%s\trefs/heads/main\n%s\trefs/heads/feature/x\n%s\trefs/heads/develop\n%s\trefs/tags/v1.0.0\n", devSHA, featSHA, devSHA, devSHA)
	case name == "git" && args[0] == "fetch":
		ref := args[len(args)-1]
		r.mu.Lock()
		r.branch = strings.TrimPrefix(strings.Split(ref, ":")[0], "+refs/heads/")
		r.mu.Unlock()
	case name == "git" && args[0] == "rev-parse":
		if r.branch == "feature/x" {
			fmt.Fprint(out, featSHA+"\n")
		} else {
			fmt.Fprint(out, devSHA+"\n")
		}
	case name == "git" && args[0] == "log":
		fmt.Fprintf(out, "the head of %s\n", r.branch)
	case name == "go" && args[0] == "build":
		if r.block != nil {
			select {
			case <-r.block:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		o := args[3]
		fmt.Fprintf(out, "building %s\n", filepath.Base(o))
		return os.WriteFile(o, []byte("built "+filepath.Base(o)+" of "+r.branch), 0o755)
	case name == "sudo":
		if strings.Join(args, " ") != "-n systemctl restart fh2mp-lsp-dev-go fh2mp-dev-go" {
			return fmt.Errorf("unexpected sudo %v", args)
		}
		r.restarts.Add(1)
	}
	return nil
}

func (r *rig) call(method, path, body string, edit func(*http.Request)) (int, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "10.0.0.7:41234"
	req.Header.Set("Authorization", "Bearer "+testToken)
	if edit != nil {
		edit(req)
	}
	w := httptest.NewRecorder()
	r.d.handler().ServeHTTP(w, req)
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v
}

func (r *rig) wait() {
	r.d.mu.Lock()
	done := r.d.done
	r.d.mu.Unlock()
	if done == nil {
		r.t.Fatal("no job started")
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		r.t.Fatal("the job did not end")
	}
}

func (r *rig) file(name string) string {
	raw, err := os.ReadFile(filepath.Join(r.target, name))
	if err != nil {
		return ""
	}
	return string(raw)
}

func TestBranchNames(t *testing.T) {
	for _, ok := range []string{"develop", "main", "feature/deploy-by-branch", "hotfix/1.4", "test/quickchat-dev", "a.b_c"} {
		if !validBranch(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "-x", "--upload-pack=x", "/x", "x/", "a..b", "a//b", "x.lock", "a/.b", "x.", "a b", "a;b", "a~1", "a^", "a:b", "@{x}", strings.Repeat("a", 201)} {
		if validBranch(bad) {
			t.Errorf("%q taken", bad)
		}
	}
}

func TestTheGuardRefusesProxiesStrangersAndWrongTokens(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		name string
		edit func(*http.Request)
		want int
	}{
		{"proxied", func(q *http.Request) { q.Header.Set("X-Forwarded-For", "1.2.3.4") }, 403},
		{"real ip", func(q *http.Request) { q.Header.Set("X-Real-IP", "1.2.3.4") }, 403},
		{"stranger", func(q *http.Request) { q.RemoteAddr = "10.0.0.8:5000" }, 403},
		{"no token", func(q *http.Request) { q.Header.Del("Authorization") }, 401},
		{"wrong token", func(q *http.Request) { q.Header.Set("Authorization", "Bearer nope") }, 401},
		{"right", nil, 200},
	}
	for _, c := range cases {
		if got, _ := r.call("GET", "/deploy/v1/state", "", c.edit); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	wrong := func(q *http.Request) { q.Header.Set("Authorization", "Bearer nope") }
	last := 0
	for range 12 {
		last, _ = r.call("GET", "/deploy/v1/state", "", wrong)
	}
	if last != 429 {
		t.Errorf("after a dozen wrong tokens: %d, want 429", last)
	}
}

func TestBranchesComeDevelopAndMainFirst(t *testing.T) {
	r := newRig(t)
	code, v := r.call("GET", "/deploy/v1/branches", "", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	var names []string
	for _, b := range v["branches"].([]any) {
		names = append(names, b.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "develop,main,feature/x" {
		t.Errorf("branches %v", names)
	}
}

func TestADeployInstallsKeepsThePreviousAndRecordsIt(t *testing.T) {
	r := newRig(t)
	for _, b := range []string{"fh2mp-lsp", "fh2mp-server"} {
		os.WriteFile(filepath.Join(r.target, b), []byte("old "+b), 0o755)
	}
	code, v := r.call("POST", "/deploy/v1/deploy", `{"branch":"feature/x","by":"maple"}`, nil)
	if code != 202 {
		t.Fatalf("%d %v", code, v)
	}
	id := v["job"].(map[string]any)["id"].(string)
	r.wait()
	_, job := r.call("GET", "/deploy/v1/jobs/"+id, "", nil)
	if job["state"] != stDone || job["commit"] != featSHA || job["subject"] != "the head of feature/x" || job["by"] != "maple" {
		t.Fatalf("job %v", job)
	}
	if r.file("fh2mp-lsp") != "built fh2mp-lsp of feature/x" || r.file("fh2mp-lsp.prev") != "old fh2mp-lsp" ||
		r.file("fh2mp-server") != "built fh2mp-server of feature/x" || r.file("fh2mp-server.prev") != "old fh2mp-server" {
		t.Fatalf("target: %q %q %q %q", r.file("fh2mp-lsp"), r.file("fh2mp-lsp.prev"), r.file("fh2mp-server"), r.file("fh2mp-server.prev"))
	}
	if n := r.restarts.Load(); n != 1 {
		t.Errorf("%d restarts, want 1", n)
	}
	logText := strings.Join(toStrings(job["log"]), "\n")
	for _, want := range []string{"$ git fetch --depth=1 --no-tags origin +refs/heads/feature/x:refs/remotes/origin/deploy", "building fh2mp-server", "answered 200", "== done"} {
		if !strings.Contains(logText, want) {
			t.Errorf("log lacks %q:\n%s", want, logText)
		}
	}
	_, st := r.call("GET", "/deploy/v1/state", "", nil)
	dep := st["deployed"].(map[string]any)
	if dep["branch"] != "feature/x" || dep["commit"] != featSHA || dep["by"] != "maple" || st["running"] != nil {
		t.Errorf("state %v", st)
	}
	// a new start of the deployer reads the record, the job's log from its file
	d2, err := newDeployer(r.d.cfg, r.run, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if d2.deployed == nil || d2.deployed.Commit != featSHA {
		t.Errorf("deployed after a restart: %+v", d2.deployed)
	}
	if again, ok := d2.job(id); !ok || again.State != stDone || !strings.Contains(strings.Join(again.Log, "\n"), "== done") {
		t.Errorf("job after a restart: %+v", again)
	}
}

func TestANewBuildThatDoesNotAnswerIsRolledBack(t *testing.T) {
	r := newRig(t)
	for _, b := range []string{"fh2mp-lsp", "fh2mp-server"} {
		os.WriteFile(filepath.Join(r.target, b), []byte("old "+b), 0o755)
	}
	// the new build (first restart) never answers; the previous one (second restart) does
	r.status = func(n int32) int {
		if n >= 2 {
			return 200
		}
		return 503
	}
	if code, v := r.call("POST", "/deploy/v1/deploy", `{"branch":"develop","by":"maple"}`, nil); code != 202 {
		t.Fatalf("%d %v", code, v)
	}
	r.wait()
	_, st := r.call("GET", "/deploy/v1/state", "", nil)
	job := st["jobs"].([]any)[0].(map[string]any)
	if job["state"] != stRolledBack || !strings.Contains(job["error"].(string), "status 503") {
		t.Fatalf("job %v", job)
	}
	if r.file("fh2mp-lsp") != "old fh2mp-lsp" || r.file("fh2mp-server") != "old fh2mp-server" {
		t.Errorf("not rolled back: %q %q", r.file("fh2mp-lsp"), r.file("fh2mp-server"))
	}
	if n := r.restarts.Load(); n != 2 {
		t.Errorf("%d restarts, want 2", n)
	}
	if st["deployed"] != nil {
		t.Errorf("a rolled back job is recorded as deployed: %v", st["deployed"])
	}
}

func TestAFirstDeployThatFailsHasNothingToPutBack(t *testing.T) {
	r := newRig(t)
	r.status = func(int32) int { return 500 }
	r.call("POST", "/deploy/v1/deploy", `{"branch":"develop","by":"maple"}`, nil)
	r.wait()
	_, st := r.call("GET", "/deploy/v1/state", "", nil)
	job := st["jobs"].([]any)[0].(map[string]any)
	if job["state"] != stFailed || !strings.Contains(job["error"].(string), "no previous build") {
		t.Fatalf("job %v", job)
	}
}

func TestOneDeployAtATimeAndOnlyBranchesThatExist(t *testing.T) {
	r := newRig(t)
	r.block = make(chan struct{})
	if code, v := r.call("POST", "/deploy/v1/deploy", `{"branch":"develop","by":"maple"}`, nil); code != 202 {
		t.Fatalf("%d %v", code, v)
	}
	code, v := r.call("POST", "/deploy/v1/deploy", `{"branch":"main","by":"fox"}`, nil)
	if code != 409 || v["error"].(map[string]any)["code"] != "busy" || !strings.Contains(v["error"].(map[string]any)["message"].(string), "develop") {
		t.Errorf("second deploy: %d %v", code, v)
	}
	_, st := r.call("GET", "/deploy/v1/state", "", nil)
	if st["running"].(map[string]any)["branch"] != "develop" {
		t.Errorf("running %v", st["running"])
	}
	close(r.block)
	r.wait()
	for body, want := range map[string]string{
		`{"branch":"nope","by":"maple"}`:        "unknown_branch",
		`{"branch":"--upload-pack=x","by":"m"}`: "bad_branch",
		`{"branch":"develop","by":"  "}`:        "bad_request",
		`not json`:                              "bad_request",
	} {
		code, v := r.call("POST", "/deploy/v1/deploy", body, nil)
		if code != 400 || v["error"].(map[string]any)["code"] != want {
			t.Errorf("%s: %d %v, want %s", body, code, v, want)
		}
	}
	if code, _ := r.call("GET", "/deploy/v1/jobs/../../etc", "", nil); code == 200 {
		t.Error("a path as a job id was answered")
	}
	if code, _ := r.call("GET", "/deploy/v1/jobs/20990101T000000Z-abcd", "", nil); code != 404 {
		t.Errorf("unknown job: %d", code)
	}
}

func TestAJobCutShortByAStopIsFailedOnTheNextStart(t *testing.T) {
	r := newRig(t)
	st := stateFile{Jobs: []jobView{{ID: "20261120T190000Z-abcd", Branch: "develop", State: stBuilding}}}
	raw, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(r.d.cfg.Work, "state.json"), raw, 0o640)
	d, err := newDeployer(r.d.cfg, r.run, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := d.job("20261120T190000Z-abcd")
	if !ok || v.State != stFailed || !strings.Contains(v.Error, "building") {
		t.Errorf("%+v", v)
	}
	if d.running != nil {
		t.Error("a job of the last start counts as running")
	}
}

func TestTheEnvironmentIsChecked(t *testing.T) {
	t.Setenv("FH2MP_DEPLOY_TOKEN", "")
	if _, err := fromEnv(); err == nil {
		t.Error("no token taken")
	}
	t.Setenv("FH2MP_DEPLOY_TOKEN", "short")
	if _, err := fromEnv(); err == nil {
		t.Error("a short token taken")
	}
	t.Setenv("FH2MP_DEPLOY_TOKEN", testToken)
	t.Setenv("FH2MP_DEPLOY_ALLOW", "10.0.0.0/24, 10.1.2.3")
	c, err := fromEnv()
	if err != nil || len(c.Allow) != 2 || c.Target != "/opt/fh2mp-dev/go" || strings.Join(c.Units, " ") != "fh2mp-lsp-dev-go fh2mp-dev-go" {
		t.Errorf("%+v %v", c, err)
	}
	t.Setenv("FH2MP_DEPLOY_ALLOW", "not-an-address")
	if _, err := fromEnv(); err == nil {
		t.Error("a bad allow list taken")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
