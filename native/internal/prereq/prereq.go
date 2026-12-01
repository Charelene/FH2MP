// Package prereq is what a test does when something it needs is not on this machine: the PostgreSQL for tests, the game catalog database, the local
// data files (<repo>/data, never in Git). A test that was not executed is not a passing test, so the answer is never a quiet skip:
//
//   - the prerequisite is required (ENCORE_REQUIRE_<KIND>=1, or CI=true unless ENCORE_REQUIRE_<KIND>=0): the test fails;
//   - otherwise it is skipped with "UNAVAILABLE(<kind>): <reason>" and, when ENCORE_UNAVAILABLE_FILE names a file (release/ci.sh does), one line
//     "<kind> TAB <test> TAB <reason>" is appended to it, so the run can report it as unavailable and never as a pass.
//
// release/ci.sh decides per lane what is required: the go lane requires the database under CI, the traces and catalog lanes require their data.
package prereq

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The kinds of prerequisite; ENCORE_REQUIRE_<kind> names the switch.
const (
	DB      = "DB"      // a PostgreSQL that answers on FH2MP_TEST_PG_ADMIN_DSN
	Catalog = "CATALOG" // the game catalog database (fh2mp_cat, the template of the catalog tests)
	Data    = "DATA"    // local files that are not in Git: <repo>/data (FH2MP_TEST_DATA_DIR), scratch/, azimuth/
)

// Required says whether a missing prerequisite of this kind fails the test.
func Required(kind string) bool {
	switch os.Getenv("ENCORE_REQUIRE_" + kind) {
	case "1":
		return true
	case "0":
		return false
	}
	return os.Getenv("CI") == "true"
}

// Missing ends the test because a prerequisite is not there: a failure when it is required, else a skip that says UNAVAILABLE and is counted.
func Missing(t testing.TB, kind, format string, args ...any) {
	t.Helper()
	reason := fmt.Sprintf(format, args...)
	if Required(kind) {
		t.Fatalf("required prerequisite %s is missing (ENCORE_REQUIRE_%s=1 or CI=true): %s", kind, kind, reason)
	}
	note(kind, t.Name(), reason)
	t.Skipf("UNAVAILABLE(%s): %s", kind, reason)
}

// DataDir is the folder of the local data files: FH2MP_TEST_DATA_DIR, else <repo>/data relative to a package of native/internal/<pkg>.
func DataDir() string {
	if v := os.Getenv("FH2MP_TEST_DATA_DIR"); v != "" {
		return v
	}
	return "../../../data"
}

// LocalPath is where a test finds a local file that is not in Git and not under data/ (azimuth/, scratch/): with FH2MP_LOCAL_ROOT set, the path rel
// inside that checkout (the one that has the files); else def, the place relative to the package that the test has always looked in. verify runs in a
// clean worktree, which has none of those files, so it names the checkout that does.
func LocalPath(def string, rel ...string) string {
	if v := os.Getenv("FH2MP_LOCAL_ROOT"); v != "" {
		return filepath.Join(append([]string{v}, rel...)...)
	}
	return def
}

func note(kind, test, reason string) {
	path := os.Getenv("ENCORE_UNAVAILABLE_FILE")
	if path == "" {
		return
	}
	one := func(s string) string { return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s) }
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\t%s\t%s\n", kind, one(test), one(reason))
}
