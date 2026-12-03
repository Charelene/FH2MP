package prereq

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalPath(t *testing.T) {
	t.Setenv("FH2MP_LOCAL_ROOT", "")
	if got, want := LocalPath("../../../scratch/x.json", "scratch", "x.json"), "../../../scratch/x.json"; got != want {
		t.Errorf("no FH2MP_LOCAL_ROOT: %q, want the default %q", got, want)
	}
	root := t.TempDir()
	t.Setenv("FH2MP_LOCAL_ROOT", root)
	if got, want := LocalPath("../../../scratch/x.json", "scratch", "x.json"), filepath.Join(root, "scratch", "x.json"); got != want {
		t.Errorf("FH2MP_LOCAL_ROOT set: %q, want %q", got, want)
	}
	if got, want := LocalPath("d", "azimuth", "win1", "fh2mp", "gamedbRC.slt"), filepath.Join(root, "azimuth", "win1", "fh2mp", "gamedbRC.slt"); got != want {
		t.Errorf("FH2MP_LOCAL_ROOT set: %q, want %q", got, want)
	}
}

func TestDataDir(t *testing.T) {
	t.Setenv("FH2MP_TEST_DATA_DIR", "")
	if got, want := DataDir(), "../../../data"; got != want {
		t.Errorf("no FH2MP_TEST_DATA_DIR: %q, want %q", got, want)
	}
	t.Setenv("FH2MP_TEST_DATA_DIR", "/somewhere/data")
	if got, want := DataDir(), "/somewhere/data"; got != want {
		t.Errorf("FH2MP_TEST_DATA_DIR set: %q, want %q", got, want)
	}
}

func TestRequired(t *testing.T) {
	cases := []struct {
		ci, sw string
		want   bool
	}{
		{"", "", false},
		{"true", "", true},
		{"true", "0", false}, // a lane that does not own the prerequisite says so
		{"", "1", true},
		{"false", "1", true},
		{"", "0", false},
	}
	for _, c := range cases {
		t.Setenv("CI", c.ci)
		t.Setenv("ENCORE_REQUIRE_DATA", c.sw)
		if got := Required(Data); got != c.want {
			t.Errorf("CI=%q ENCORE_REQUIRE_DATA=%q: Required = %v, want %v", c.ci, c.sw, got, c.want)
		}
	}
}

func TestNoteWritesOneLine(t *testing.T) {
	f := t.TempDir() + "/unavailable"
	t.Setenv("ENCORE_UNAVAILABLE_FILE", f)
	note(DB, "TestX/a", "no PostgreSQL:\nrefused\there")
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), "DB\tTestX/a\tno PostgreSQL: refused here\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	t.Setenv("ENCORE_UNAVAILABLE_FILE", "")
	note(DB, "TestY", "nothing is written without a file")
	raw, _ = os.ReadFile(f)
	if strings.Count(string(raw), "\n") != 1 {
		t.Fatal("unexpected lines")
	}
}
