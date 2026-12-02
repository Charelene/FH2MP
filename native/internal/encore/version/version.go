// Package version reads and compares version strings the way every Encore product does: [v]MAJOR.MINOR.PATCH[-rcN][-debug].
// The rules are written once, as test vectors, in testdata/vectors.tsv; the Rust crate rust/encore-version runs the same file.
package version

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var form = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-rc(\d+))?(-debug)?$`)

// V is a parsed version.
type V struct {
	Major, Minor, Patch uint64
	RC                  uint64 // 0 when there is no -rcN
	HasRC               bool
	Debug               bool // one of our own -debug builds
}

// Parse reads s; ok is false when s is not a version.
func Parse(s string) (v V, ok bool) {
	m := form.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return V{}, false
	}
	nums := [4]uint64{}
	for i, part := range m[1:5] {
		if part == "" {
			continue
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return V{}, false
		}
		nums[i] = n
	}
	return V{Major: nums[0], Minor: nums[1], Patch: nums[2], RC: nums[3], HasRC: m[4] != "", Debug: m[5] != ""}, true
}

// Pre is true for a pre-release: an -rcN or a -debug build.
func (v V) Pre() bool { return v.HasRC || v.Debug }

// Compare orders a and b: -1, 0 or +1. A release sorts after its pre-releases, -rcN by N.
func Compare(a, b V) int {
	ka := [5]uint64{a.Major, a.Minor, a.Patch, rel(a), a.RC}
	kb := [5]uint64{b.Major, b.Minor, b.Patch, rel(b), b.RC}
	for i := range ka {
		if ka[i] != kb[i] {
			if ka[i] < kb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func rel(v V) uint64 {
	if v.Pre() {
		return 0
	}
	return 1
}

// Newer is true when a is a later version than b; something that is not a version sorts below every version.
func Newer(a, b string) bool {
	va, oka := Parse(a)
	vb, okb := Parse(b)
	switch {
	case !oka:
		return false
	case !okb:
		return true
	}
	return Compare(va, vb) > 0
}

// AtLeast is true when have meets the minimum need. Nothing is required when need is empty, not a version, or 0.0.0; our own
// -debug builds meet every minimum.
func AtLeast(have, need string) bool {
	n, ok := Parse(need)
	if !ok || (n.Major == 0 && n.Minor == 0 && n.Patch == 0) {
		return true
	}
	h, ok := Parse(have)
	if !ok {
		return false
	}
	return h.Debug || Compare(h, n) >= 0
}

// Line is the MAJOR.MINOR release line of v, "" when v is not a version.
func Line(v string) string {
	p, ok := Parse(v)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d.%d", p.Major, p.Minor)
}
