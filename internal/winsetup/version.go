// Package winsetup installs xChaos for the current Windows user the first
// time a downloaded copy runs: it copies itself to the user's Programs
// folder, adds a Start menu shortcut and an Apps & features entry, and
// starts the installed copy. Running a newer download later updates it.
// No administrator rights are needed. Elsewhere it does nothing.
package winsetup

import (
	"strconv"
	"strings"
)

// Options configures Run.
type Options struct {
	Version     string   // this build, e.g. "0.1.3"
	SessionFile string   // where a running xChaos records its console port and token
	Args        []string // command-line flags to pass on to the installed copy
	Logf        func(format string, args ...interface{})
}

// compareVersions compares "x.y.z" strings: -1, 0 or 1. An unreadable
// version counts as older than any readable one.
func compareVersions(a, b string) int {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// versionFromOutput reads the version from "xChaos 0.1.3 (windows/amd64)".
func versionFromOutput(out string) string {
	f := strings.Fields(out)
	if len(f) >= 2 && f[0] == "xChaos" {
		if _, ok := parseVersion(f[1]); ok {
			return f[1]
		}
	}
	return ""
}
