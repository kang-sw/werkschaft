// Package childenv keeps daemon lifetime permissions and per-job values out of
// hosted children.
package childenv

import (
	"os"
	"path"
	"regexp"
	"runtime"
	"strings"
)

// Scrub copies env without the daemon-only job lifetime opt-in.
// windows selects the platform's case-insensitive environment key semantics.
func Scrub(env []string, windows bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key == "WS_MCP_DAEMON_JOB_LIFETIME" || (windows && strings.EqualFold(key, "WS_MCP_DAEMON_JOB_LIFETIME")) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

const goTmpKey = "GOTMPDIR"

// jobGoTmpRoot names the per-daemon root of per-job Go temp directories.
var jobGoTmpRoot = regexp.MustCompile(`^ws-gotmp-[0-9a-f]{12}$`)

// ScrubInheritedGoTmp copies env without a GOTMPDIR that belongs to an exec
// job, whose directory is removed when that job ends. A user-configured value
// is kept. Apply it only to an inherited environment: an explicit job
// environment carries that job's own live directory. The result is never nil,
// so os/exec cannot fall back to inheriting the process environment.
func ScrubInheritedGoTmp(env []string, windows bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if (key == goTmpKey || (windows && strings.EqualFold(key, goTmpKey))) && isJobGoTmp(value, windows) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// UnsetInheritedGoTmp removes a job-owned GOTMPDIR from this process and
// returns the value it removed.
func UnsetInheritedGoTmp() (string, bool) {
	value := os.Getenv(goTmpKey)
	if !isJobGoTmp(value, runtime.GOOS == "windows") || os.Unsetenv(goTmpKey) != nil {
		return "", false
	}
	return value, true
}

// isJobGoTmp reports whether value is a per-job root or its direct child:
// <temp>/ws-gotmp-<12 hex>[/<job>], or the older <dir>/exec-exits/gotmp[/<job>].
// Any daemon's root matches, not only this one's.
func isJobGoTmp(value string, windows bool) bool {
	if windows {
		value = strings.ToLower(strings.ReplaceAll(value, `\`, "/"))
	}
	isRoot := func(dir string) bool {
		name := path.Base(dir)
		return jobGoTmpRoot.MatchString(name) || (name == "gotmp" && path.Base(path.Dir(dir)) == "exec-exits")
	}
	value = path.Clean(value)
	return isRoot(value) || isRoot(path.Dir(value))
}
