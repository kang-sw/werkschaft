package wsdashboard

import "strings"

// harnessSemver extracts the first SemVer token from a harness --version
// line (for example "2.1.326 (Label)", "name-cli 0.177.1", "v1.2.3"),
// without a leading "v". It answers "" when no token parses.
func harnessSemver(raw string) string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ' ', '\t', '\r', '\n', '(', ')', '[', ']', ',', ';', '/', '@', '"', '\'':
			return true
		}
		return false
	})
	for _, f := range fields {
		f = strings.TrimPrefix(strings.TrimPrefix(f, "v"), "V")
		if _, _, ok := parseVersion(f); ok {
			return f
		}
	}
	return ""
}

// harnessUpdateAvailable reports whether latest is a release strictly newer
// than current. It never offers an update when either side does not parse,
// when latest is a prerelease, when current is a 0.0.0 source-build
// placeholder, or when current is a prerelease/dev build of latest's core.
func harnessUpdateAvailable(current, latest string) bool {
	cc, cpre, okc := parseVersion(current)
	lc, lpre, okl := parseVersion(latest)
	if !okc || !okl || lpre != "" || cc == [3]int{} {
		return false
	}
	if cpre != "" && cc == lc {
		return false
	}
	return CompareVersions(latest, current) > 0
}
