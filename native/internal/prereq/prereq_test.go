package prereq

import (
	"os"
	"strings"
	"testing"
)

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
