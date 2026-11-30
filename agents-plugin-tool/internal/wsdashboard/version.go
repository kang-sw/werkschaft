package wsdashboard

import (
	"strconv"
	"strings"
)

// CompareVersions orders two ws-mcp versions by SemVer 2.0 precedence,
// returning -1, 0, or 1.
//
// A version is MAJOR.MINOR.PATCH with an optional leading "v", an optional
// "-<pre>" prerelease suffix, and optional "+<build>" metadata (ignored for
// precedence per SemVer 2.0 §10). The numeric core compares first; with equal
// cores a bare release outranks any prerelease, and two prereleases compare
// dot-separated identifiers (numeric identifiers numerically, numeric lower
// than non-numeric, non-numeric lexically in ASCII, fewer fields lower than
// more). A version that does not parse is older than any that does, and two
// unparseable versions are equal.
//
// The order is total, so two ws-mcp builds never each see the other's daemon
// as older: replacement cannot flap.
func CompareVersions(a, b string) int {
	ca, pa, oka := parseVersion(a)
	cb, pb, okb := parseVersion(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return sign(ca[i] - cb[i])
		}
	}
	return comparePrerelease(pa, pb)
}

func comparePrerelease(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		aNum := isAllDigits(ap[i])
		bNum := isAllDigits(bp[i])
		switch {
		case aNum && bNum:
			if c := compareNumericIdentifiers(ap[i], bp[i]); c != 0 {
				return c
			}
		case aNum:
			return -1
		case bNum:
			return 1
		default:
			return strings.Compare(ap[i], bp[i])
		}
	}
	return sign(len(ap) - len(bp))
}

func compareNumericIdentifiers(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return sign(len(a) - len(b))
	}
	return strings.Compare(a, b)
}

func isAllDigits(s string) bool {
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

func validDotIdentifiers(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-') {
				return false
			}
		}
	}
	return true
}

// SameMinor reports whether a and b share a major.minor, the current
// launcher-to-daemon connection boundary. Directional compatibility tiers
// T0–T2 permit patches; old-client-blocking T3 requires a minor bump and
// owner approval. T4 (new code cannot read old data) never ships.
// This comparison does not classify changes. An unparseable version matches
// nothing.
func SameMinor(a, b string) bool {
	ca, _, oka := parseVersion(a)
	cb, _, okb := parseVersion(b)
	return oka && okb && ca[0] == cb[0] && ca[1] == cb[1]
}

func parseVersion(v string) (core [3]int, pre string, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if base, build, hasBuild := strings.Cut(v, "+"); hasBuild {
		if !validDotIdentifiers(build) {
			return core, "", false
		}
		v = base
	}
	if base, suffix, hasPre := strings.Cut(v, "-"); hasPre {
		if !validDotIdentifiers(suffix) {
			return core, "", false
		}
		v, pre = base, suffix
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return core, "", false
	}
	for i, p := range parts {
		if !isAllDigits(p) {
			return core, "", false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return core, "", false
		}
		core[i] = n
	}
	return core, pre, true
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
