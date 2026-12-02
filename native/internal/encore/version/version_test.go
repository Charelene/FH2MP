package version

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// TestVectors runs every line of testdata/vectors.tsv, the rules both this package and the Rust crate must follow.
func TestVectors(t *testing.T) {
	f, err := os.Open("testdata/vectors.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	ran := map[string]int{}
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		col := strings.Split(text, "\t")
		if len(col) < 2 || len(col) > 4 {
			t.Fatalf("vectors.tsv:%d: want 2 to 4 tab-separated fields, got %d", line, len(col))
		}
		for len(col) < 4 { // trailing empty fields (editors strip trailing tabs)
			col = append(col, "")
		}
		kind, a, b, want := col[0], col[1], col[2], col[3]
		var got string
		switch kind {
		case "valid":
			_, ok := Parse(a)
			got = boolText(ok)
		case "newer":
			got = boolText(Newer(a, b))
		case "at_least":
			got = boolText(AtLeast(a, b))
		case "line":
			got = Line(a)
		default:
			t.Fatalf("vectors.tsv:%d: unknown kind %q", line, kind)
		}
		ran[kind]++
		if got != want {
			t.Errorf("vectors.tsv:%d: %s(%q, %q) = %q, want %q", line, kind, a, b, got, want)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"valid", "newer", "at_least", "line"} {
		if ran[kind] == 0 {
			t.Errorf("vectors.tsv has no %s cases", kind)
		}
	}
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
