// Package buildinfo tells which commit a running server was built from, so a status answer can say what is live and a report can tell
// whether that commit is on the source repository's main line.
//
// Go stamps the commit into a binary by itself when it is built inside a git checkout (go build and go install, not go test), which every
// deploy script here does; the server needs no build flag and no generated file.
package buildinfo

import (
	"runtime"
	"runtime/debug"
)

// Info is what a binary knows about how it was built. Commit and Time are empty when the binary was built outside a git checkout (or
// with -buildvcs=false).
type Info struct {
	Commit    string `json:"commit"`    // the full commit hash (vcs.revision)
	Time      string `json:"time"`      // the commit's time, RFC 3339 (vcs.time)
	Modified  bool   `json:"modified"`  // files had uncommitted changes when it was built (vcs.modified)
	GoVersion string `json:"goVersion"` // the Go toolchain that built it
}

// Read is the running binary's Info.
func Read() Info {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Info{GoVersion: runtime.Version()}
	}
	return From(bi)
}

// From reads the Info out of build information: the vcs.revision, vcs.time and vcs.modified settings, and the Go version.
func From(bi *debug.BuildInfo) Info {
	info := Info{GoVersion: bi.GoVersion}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			info.Commit = s.Value
		case "vcs.time":
			info.Time = s.Value
		case "vcs.modified":
			info.Modified = s.Value == "true"
		}
	}
	return info
}

// StatusField is the part of a server's status answer that says what it runs: {"build": {...}}. A server that answers with a map
// copies its entries into the answer (maps.Copy); realm.Fetch reads it back as Status.Build.
func StatusField() map[string]any {
	return map[string]any{"build": Read()}
}
