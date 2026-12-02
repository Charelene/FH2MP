package buildinfo

import (
	"encoding/json"
	"runtime"
	"runtime/debug"
	"sort"
	"testing"
)

// A test binary is built by go test, which stamps no version control settings, so Read finds none: the commit and time are empty,
// the build is not modified, and only the Go version is known.
func TestATestBinaryHasNoVersionControlSettings(t *testing.T) {
	got := Read()
	want := Info{GoVersion: runtime.Version()}
	if got != want {
		t.Fatalf("Read() = %+v, want only the Go version %+v", got, want)
	}
}

func TestTheVersionControlSettingsAreRead(t *testing.T) {
	bi := &debug.BuildInfo{GoVersion: "go1.25.4", Settings: []debug.BuildSetting{
		{Key: "-compiler", Value: "gc"},
		{Key: "vcs", Value: "git"},
		{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
		{Key: "vcs.time", Value: "2026-11-26T21:04:05Z"},
		{Key: "vcs.modified", Value: "true"},
	}}
	want := Info{Commit: "0123456789abcdef0123456789abcdef01234567", Time: "2026-11-26T21:04:05Z", Modified: true, GoVersion: "go1.25.4"}
	if got := From(bi); got != want {
		t.Fatalf("From = %+v, want %+v", got, want)
	}
	bi.Settings[4].Value = "false"
	if got := From(bi); got.Modified {
		t.Fatalf("vcs.modified=false read as modified: %+v", got)
	}
}

func TestNoSettingsMeansNoCommit(t *testing.T) {
	got := From(&debug.BuildInfo{GoVersion: "go1.25.4"})
	if got.Commit != "" || got.Time != "" || got.Modified || got.GoVersion != "go1.25.4" {
		t.Fatalf("From without settings = %+v, want only the Go version", got)
	}
}

// The status answer's "build" object has exactly the four keys the monitoring side reads, with the types the rule gives.
func TestTheStatusFieldIsABuildObject(t *testing.T) {
	raw, err := json.Marshal(StatusField())
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if len(top) != 1 || top["build"] == nil {
		t.Fatalf("%s: want one key, build", raw)
	}
	var keys []string
	for k := range top["build"] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if want := []string{"commit", "goVersion", "modified", "time"}; len(keys) != 4 || keys[0] != want[0] || keys[1] != want[1] || keys[2] != want[2] || keys[3] != want[3] {
		t.Fatalf("build keys = %v, want %v (%s)", keys, want, raw)
	}
	b := top["build"]
	if _, ok := b["commit"].(string); !ok {
		t.Errorf("commit is %T, want a string", b["commit"])
	}
	if _, ok := b["time"].(string); !ok {
		t.Errorf("time is %T, want a string", b["time"])
	}
	if _, ok := b["modified"].(bool); !ok {
		t.Errorf("modified is %T, want a bool", b["modified"])
	}
	if v, _ := b["goVersion"].(string); v != runtime.Version() {
		t.Errorf("goVersion = %q, want %q", v, runtime.Version())
	}
}
