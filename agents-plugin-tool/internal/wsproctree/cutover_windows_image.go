package wsproctree

import "strings"

// Pure cross-platform helpers for the Windows rotated-canonical-image
// proof (no build tag: "_windows_image" is not a GOOS constraint).
// The dashboard publisher (wsdashboard publishCanonical, the only
// writer rotating a canonical image aside) renames the running
// canonical file to ws-mcp-dashboard.exe.ws-mcp-dashboard.<digits>.tmp.old
// in dashboard\bin. A process launched from the canonical name keeps
// that Toolhelp basename while QueryFullProcessImageNameW(0) reports
// the aside DOS path and (1, native) still names the canonical image
// under its \Device\ volume. The canonical path is reconstructed
// only when both same-handle names agree exactly (same dashboard\bin
// directory, same QueryDosDevice volume); Toolhelp alone never
// authorizes a rotation suspect.

const cutoverCanonicalDashboardExe = "ws-mcp-dashboard.exe"

const (
	cutoverRotatedAsidePrefix = "ws-mcp-dashboard.exe.ws-mcp-dashboard."
	cutoverRotatedAsideSuffix = ".tmp.old"
)

// isCutoverRotatedDashboardAsideName reports the strict aside form
// above: ASCII case-insensitive frame, decimal-digit middle only.
func isCutoverRotatedDashboardAsideName(base string) bool {
	name := cutoverWindowsBase(base)
	if len(name) < len(cutoverRotatedAsidePrefix)+len(cutoverRotatedAsideSuffix)+1 {
		return false
	}
	if !cutoverASCIIEqualFold(name[:len(cutoverRotatedAsidePrefix)], cutoverRotatedAsidePrefix) ||
		!cutoverASCIIEqualFold(name[len(name)-len(cutoverRotatedAsideSuffix):], cutoverRotatedAsideSuffix) {
		return false
	}
	for _, r := range name[len(cutoverRotatedAsidePrefix) : len(name)-len(cutoverRotatedAsideSuffix)] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// isCutoverDashboardRotationSuspectName reports a Toolhelp-style base
// name that could be a rotated canonical dashboard image: the exact
// canonical name or a strict aside name.
func isCutoverDashboardRotationSuspectName(base string) bool {
	return cutoverASCIIEqualFold(cutoverWindowsBase(base), cutoverCanonicalDashboardExe) ||
		isCutoverRotatedDashboardAsideName(base)
}

// cutoverCanonicalPathFromRotatedAside reconstructs the canonical DOS
// path for a strictly recognized aside path. The path must be an
// absolute drive path (X:\...) with valid components only (backslash
// separators, no whitespace/trailing-separator normalization, no
// empty, "." or ".." components, no Windows-invalid characters) in
// the published dashboard\bin parent directory.
func cutoverCanonicalPathFromRotatedAside(dosPath string) (string, bool) {
	comps, ok := cutoverSplitAbsoluteWindowsPath(dosPath)
	if !ok || len(comps) < 3 {
		return "", false
	}
	file := comps[len(comps)-1]
	dir := comps[:len(comps)-1]
	if !isCutoverRotatedDashboardAsideName(file) ||
		!cutoverASCIIEqualFold(dir[len(dir)-1], "bin") ||
		!cutoverASCIIEqualFold(dir[len(dir)-2], "dashboard") {
		return "", false
	}
	return dosPath[:len(dosPath)-len(file)-1] + `\` + cutoverCanonicalDashboardExe, true
}

type cutoverRotatedImageVerdict int

const (
	cutoverRotatedImageNotCandidate cutoverRotatedImageVerdict = iota
	cutoverRotatedImageProven
	cutoverRotatedImageLaunchedAsAside
	cutoverRotatedImageUncorroborated
)

// resolveCutoverRotatedDashboardImage verifies a rotation candidate
// from the same-handle DOS path, native path ("" = unavailable), and
// the current (first) QueryDosDevice target for the DOS drive
// ("" = unavailable). Proven requires native == device + the full
// DOS remainder with the canonical basename, an exact whole-path
// ASCII-case-insensitive match; native == device + the unmodified
// DOS remainder is a launch-as-aside. All else is Uncorroborated.
func resolveCutoverRotatedDashboardImage(dosPath, nativePath, dosDevice string) (string, cutoverRotatedImageVerdict) {
	canonical, ok := cutoverCanonicalPathFromRotatedAside(dosPath)
	if !ok {
		return "", cutoverRotatedImageNotCandidate
	}
	if nativePath == "" || dosDevice == "" {
		return "", cutoverRotatedImageUncorroborated
	}
	switch {
	case cutoverASCIIEqualFold(nativePath, dosDevice+canonical[2:]):
		return canonical, cutoverRotatedImageProven
	case cutoverASCIIEqualFold(nativePath, dosDevice+dosPath[2:]):
		return "", cutoverRotatedImageLaunchedAsAside
	}
	return "", cutoverRotatedImageUncorroborated
}

// markCutoverImageUncorroborated refuses authorization behind the
// existing non-authorizing ImageTruncatedUnverified hint: no image
// path, best-effort image name, so the core blocks the candidate
// (incomplete proof) instead of a false zero.
func markCutoverImageUncorroborated(p *ProcInfo, dosPath string) {
	p.ImagePath = ""
	if p.Image == "" {
		p.Image = cutoverWindowsBase(dosPath)
	}
	p.ImageTruncatedUnverified = true
}

func applyCutoverRotatedImageVerdict(p *ProcInfo, dosPath, canonicalPath string, verdict cutoverRotatedImageVerdict) {
	switch verdict {
	case cutoverRotatedImageProven:
		p.ImagePath = canonicalPath
		p.Image = cutoverCanonicalDashboardExe
		p.ImageTruncatedUnverified = false
	case cutoverRotatedImageUncorroborated:
		markCutoverImageUncorroborated(p, dosPath)
	default:
		p.ImagePath = dosPath
		if base := cutoverWindowsBase(dosPath); base != "" {
			p.Image = base
		}
		p.ImageTruncatedUnverified = false
	}
}

// cutoverSplitAbsoluteWindowsPath splits an absolute X:\ path into
// components after the drive, rejecting anything the OS would not
// return verbatim for a file image path.
func cutoverSplitAbsoluteWindowsPath(p string) ([]string, bool) {
	if len(p) < 3 || p[1] != ':' || p[2] != '\\' || !isCutoverASCIILetter(p[0]) ||
		strings.TrimSpace(p) != p || strings.Contains(p, "/") {
		return nil, false
	}
	comps := strings.Split(p[3:], `\`)
	for _, c := range comps {
		if c == "" || c == "." || c == ".." || strings.HasSuffix(c, " ") || strings.HasSuffix(c, ".") ||
			strings.ContainsAny(c, `<>:"|?*`) {
			return nil, false
		}
		for i := 0; i < len(c); i++ {
			if c[i] < 0x20 {
				return nil, false
			}
		}
	}
	return comps, true
}

func cutoverWindowsBase(p string) string {
	p = strings.TrimRight(p, `\`)
	if i := strings.LastIndex(p, `\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func isCutoverASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// cutoverASCIIEqualFold folds only ASCII A-Z; non-ASCII bytes must
// match exactly, so Unicode lookalikes never alias a canonical name.
func cutoverASCIIEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
