// Package version holds the build version.
package version

import "runtime/debug"

// Base is the version being developed; a test keeps it equal to the VERSION
// file, which release tags must match.
const Base = "0.2.1"

// Version is set by release builds with -ldflags "-X"; other builds report
// Base with a -dev suffix and, when known, the commit.
var Version string

func init() {
	if Version != "" {
		return
	}
	Version = Base + "-dev"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return
	}
	Version += "+" + rev[:min(len(rev), 7)]
	if dirty {
		Version += ".dirty"
	}
}
