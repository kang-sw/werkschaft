package wsruntimeupdate

import (
	"strconv"
	"strings"
)

// semver is a parsed SemVer 2.0.0 version. Build metadata is validated and
// dropped: it never takes part in precedence.
type semver struct {
	core [3]uint64
	pre  []string // nil for a release (no prerelease)
}

// parseSemver parses a SemVer 2.0.0 string, surrounding whitespace ignored:
// X.Y.Z numeric without leading zeros, each at most 2^53-1 (a JavaScript safe
// integer, so the desktop shell compares the same values), an optional
// "-prerelease" of non-empty dot-separated [0-9A-Za-z-] identifiers with no
// leading zero on a numeric one, and an optional "+build" of non-empty
// dot-separated [0-9A-Za-z-] identifiers.
func parseSemver(value string) (semver, bool) {
	var v semver
	s := strings.TrimSpace(value)
	s, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && !validIdentifiers(build, false) {
		return v, false
	}
	s, pre, hasPre := strings.Cut(s, "-")
	if hasPre {
		if !validIdentifiers(pre, true) {
			return v, false
		}
		v.pre = strings.Split(pre, ".")
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, part := range parts {
		if !isNumericIdentifier(part) {
			return v, false
		}
		n, err := strconv.ParseUint(part, 10, 53)
		if err != nil {
			return v, false
		}
		v.core[i] = n
	}
	return v, true
}

// validIdentifiers checks a dot-separated identifier list; prerelease
// identifiers additionally forbid leading zeros on numeric ones.
func validIdentifiers(list string, prerelease bool) bool {
	for _, id := range strings.Split(list, ".") {
		if id == "" {
			return false
		}
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '-') {
				return false
			}
		}
		if prerelease && allDigits(id) && !isNumericIdentifier(id) {
			return false
		}
	}
	return true
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isNumericIdentifier reports "0" or a digit string without a leading zero.
func isNumericIdentifier(s string) bool {
	return allDigits(s) && (s == "0" || s[0] != '0')
}

// compareSemver orders a and b by SemVer 2.0.0 §11 precedence: cores
// numerically; with equal cores a release outranks any prerelease; two
// prereleases compare identifier by identifier (numeric ones numerically,
// numeric below alphanumeric, alphanumeric ones by ASCII), and when every
// shared identifier is equal the longer list wins.
func compareSemver(a, b semver) int {
	for i := range a.core {
		if a.core[i] != b.core[i] {
			if a.core[i] < b.core[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.pre == nil && b.pre == nil:
		return 0
	case a.pre == nil:
		return 1
	case b.pre == nil:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := compareIdentifier(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

func compareIdentifier(a, b string) int {
	an, bn := allDigits(a), allDigits(b)
	switch {
	case an && bn:
		// No leading zeros, so the longer digit string is the larger number;
		// this stays exact beyond 64 bits.
		if len(a) != len(b) {
			if len(a) < len(b) {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}
