package wsproctree

import "strings"

// Pure cross-platform helpers for the Windows rotated-canonical-image
// proof. This file intentionally carries no build tag (the
// "_windows_image" infix is not a GOOS/GOARCH filename constraint), so
// the helpers are unit-testable on every platform; only the native
// queries in cutover_windows.go are Windows-gated.
//
// Background: the dashboard publisher (wsdashboard publishCanonical,
// the only writer that rotates a canonical daemon image aside) copies
// the new build to a numeric os.CreateTemp file
// "ws-mcp-dashboard.*.tmp" in the dashboard bin directory, renames the
// running canonical image to
// "ws-mcp-dashboard.exe.<temp base>.old", then renames the temp onto
// the canonical name. A process launched from the canonical name and
// still running across that rename keeps the canonical Toolhelp32
// basename, while QueryFullProcessImageNameW(0) on an opened handle
// reports the rotated ".tmp.old" path and the native
// QueryFullProcessImageNameW(1) still names the canonical image under
// its \Device\ volume path. Trusting either name alone is wrong:
// Toolhelp alone would authorize on a stale basename, and the DOS
// rotated basename alone matches no canonical family. The resolver
// below therefore returns the reconstructed canonical DOS path only
// when both names, obtained from the same handle by the caller,
// agree on the same directory and the same actual volume (the DOS
// drive mapped through QueryDosDevice), and it never widens the
// global canonical-family match to any ".tmp.old" shape.

// cutoverCanonicalDashboardExe is the published canonical dashboard
// executable name (the dashboard alias is the only image the Windows
// publisher rotates aside; see wsdashboard canonicalDaemonName).
const cutoverCanonicalDashboardExe = "ws-mcp-dashboard.exe"

// cutoverRotatedAsidePrefix/Suffix frame the numeric CreateTemp
// middle of a rotated canonical image name:
// ws-mcp-dashboard.exe.ws-mcp-dashboard.<digits>.tmp.old
const (
	cutoverRotatedAsidePrefix = "ws-mcp-dashboard.exe.ws-mcp-dashboard."
	cutoverRotatedAsideSuffix = ".tmp.old"
)

// isCutoverRotatedDashboardAsideName reports whether a base name is
// strictly the rotated-aside form of the canonical dashboard image
// produced by the publisher: the canonical name, a dot, the CreateTemp
// base "ws-mcp-dashboard.<decimal digits>.tmp", and ".old". Matching
// is case-insensitive (Windows file names are), but the middle must be
// decimal digits only and nonempty: arbitrary "*.tmp.old" names,
// hex/alpha middles, and lookalike prefixes never qualify. A full path
// is tolerated (its base name is judged). This predicate alone never
// authorizes anything; it only marks a rotation candidate whose dual
// same-handle proof the resolver must still verify.
func isCutoverRotatedDashboardAsideName(base string) bool {
	name := strings.ToLower(cutoverWindowsBase(base))
	if !strings.HasPrefix(name, cutoverRotatedAsidePrefix) || !strings.HasSuffix(name, cutoverRotatedAsideSuffix) {
		return false
	}
	mid := name[len(cutoverRotatedAsidePrefix) : len(name)-len(cutoverRotatedAsideSuffix)]
	if mid == "" {
		return false
	}
	for _, r := range mid {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// cutoverCanonicalPathFromRotatedAside reconstructs the original
// canonical DOS path for a strictly recognized rotated-aside DOS path:
// the DOS directory unchanged plus the canonical dashboard exe name.
// It reports false for every non-candidate path. Reconstruction is
// only a candidate spelling until the resolver's dual proof succeeds;
// callers must not report it as the process image on this alone.
func cutoverCanonicalPathFromRotatedAside(dosPath string) (string, bool) {
	if !isCutoverRotatedDashboardAsideName(dosPath) {
		return "", false
	}
	dir := cutoverWindowsDir(dosPath)
	if dir == "" {
		return "", false
	}
	return dir + `\` + cutoverCanonicalDashboardExe, true
}

// cutoverRotatedImageVerdict is the outcome of the dual same-handle
// image proof for one process.
type cutoverRotatedImageVerdict int

const (
	// cutoverRotatedImageNotCandidate: the DOS image path is not a
	// strictly recognized rotated dashboard aside, so ordinary image
	// handling applies unchanged (canonical, Python, staged, and
	// non-family images all take this path).
	cutoverRotatedImageNotCandidate cutoverRotatedImageVerdict = iota
	// cutoverRotatedImageProven: the DOS rotated path and the native
	// path, mapped onto the DOS drive's QueryDosDevice volume,
	// agree on the same directory and name the canonical dashboard
	// image; the returned canonical DOS path may be reported.
	cutoverRotatedImageProven
	// cutoverRotatedImageLaunchedAsAside: the native path positively
	// names the very aside file in the same directory on the same
	// volume — the process was launched from the aside name itself,
	// not rotated after a canonical launch — so it is rejected as a
	// non-canonical image (ordinary exclusion, no hint).
	cutoverRotatedImageLaunchedAsAside
	// cutoverRotatedImageUncorroborated: the DOS path is a strict
	// rotation candidate but the native/device corroboration is
	// unavailable (empty native path or no device targets) or
	// mismatches (other volume, directory, or name). Authorization
	// is refused and callers must leave a non-authorizing hint so
	// the census blocks the candidate instead of reporting a false
	// zero over it.
	cutoverRotatedImageUncorroborated
)

// resolveCutoverRotatedDashboardImage decides a rotation candidate
// from the two same-handle image spellings and the DOS drive's device
// targets:
//
//   - dosPath: QueryFullProcessImageNameW(0) (PROCESS_NAME_WIN32)
//   - nativePath: QueryFullProcessImageNameW(1) (PROCESS_NAME_NATIVE),
//     or "" when that query was unavailable
//   - dosDevices: QueryDosDevice targets for the dosPath drive letter
//     (e.g. \Device\HarddiskVolume3), or nil/empty when unavailable
//
// It returns the reconstructed canonical DOS path only on the Proven
// verdict. Proof is exact, never suffix-only: for some device target
// D, the native path must equal D + (dosPath after its drive letter,
// with the basename replaced by the canonical name) — the full
// remainder, hence the same directory and the same actual volume —
// compared case-insensitively. A native path equal to D + the
// unmodified DOS remainder is a launch-as-aside. Everything else
// (other volumes or devices, other directories, other names,
// lookalikes, missing drive letter) is Uncorroborated.
func resolveCutoverRotatedDashboardImage(dosPath, nativePath string, dosDevices []string) (string, cutoverRotatedImageVerdict) {
	canonical, ok := cutoverCanonicalPathFromRotatedAside(dosPath)
	if !ok {
		return "", cutoverRotatedImageNotCandidate
	}
	if strings.TrimSpace(nativePath) == "" || len(dosDevices) == 0 {
		return "", cutoverRotatedImageUncorroborated
	}
	suffix, ok := cutoverWindowsSuffixAfterDrive(dosPath)
	if !ok {
		return "", cutoverRotatedImageUncorroborated
	}
	dirSuffix := cutoverWindowsDir(suffix)
	asideBase := cutoverWindowsBase(dosPath)
	for _, device := range dosDevices {
		device = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(device), "/", `\`), `\`)
		if device == "" {
			continue
		}
		if cutoverWindowsPathEqual(nativePath, device+dirSuffix+`\`+cutoverCanonicalDashboardExe) {
			return canonical, cutoverRotatedImageProven
		}
		if cutoverWindowsPathEqual(nativePath, device+dirSuffix+`\`+asideBase) {
			return "", cutoverRotatedImageLaunchedAsAside
		}
	}
	return "", cutoverRotatedImageUncorroborated
}

// applyCutoverRotatedImageVerdict records a resolved image verdict on
// p. Proven reports the reconstructed canonical DOS path (the process
// keeps its owner/birth/ancestry proof untouched, so the normal
// kill-time reproof still applies). NotCandidate and
// LaunchedAsAside report the DOS path as-is — non-canonical family
// exclusion for the aside spellings. Uncorroborated refuses
// authorization: it clears any image path, keeps the Toolhelp/previous
// image name (or falls back to the DOS base name), and sets the
// existing strictly non-authorizing ImageTruncatedUnverified hint —
// "a family-shaped image with no trustworthy verified executable
// path" — so the core reports the candidate as blocked
// (incomplete proof) instead of a false zero, and a kill-time
// re-inspect in this state fails closed. The hint never authorizes.
func applyCutoverRotatedImageVerdict(p *ProcInfo, dosPath, canonicalPath string, verdict cutoverRotatedImageVerdict) {
	switch verdict {
	case cutoverRotatedImageProven:
		p.ImagePath = canonicalPath
		p.Image = cutoverWindowsBase(canonicalPath)
		p.ImageTruncatedUnverified = false
	case cutoverRotatedImageUncorroborated:
		p.ImagePath = ""
		if p.Image == "" {
			p.Image = cutoverWindowsBase(dosPath)
		}
		p.ImageTruncatedUnverified = true
	default: // NotCandidate, LaunchedAsAside
		p.ImagePath = dosPath
		if base := cutoverWindowsBase(dosPath); base != "" {
			p.Image = base
		}
		p.ImageTruncatedUnverified = false
	}
}

// cutoverWindowsBase returns the final component of a Windows path,
// treating both separators as delimiters on every host OS.
func cutoverWindowsBase(p string) string {
	p = strings.TrimRight(p, `\/`)
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// cutoverWindowsDir returns everything before the final separator of
// a Windows path ("" when there is none), preserving the path's own
// separators and spelling.
func cutoverWindowsDir(p string) string {
	p = strings.TrimRight(p, `\/`)
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[:i]
	}
	return ""
}

// cutoverWindowsSuffixAfterDrive returns p without its "X:" drive
// prefix. It reports false for paths with no drive-letter prefix
// (UNC, device, or relative spellings), which QueryDosDevice drive
// mapping cannot corroborate.
func cutoverWindowsSuffixAfterDrive(p string) (string, bool) {
	p = strings.ReplaceAll(p, "/", `\`)
	if len(p) >= 2 && p[1] == ':' && isCutoverASCIILetter(p[0]) {
		return p[2:], true
	}
	return "", false
}

func isCutoverASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// cutoverWindowsPathEqual compares Windows paths case-insensitively
// after separator normalization and trailing-separator trimming. It
// is an exact whole-path comparison, never a suffix comparison.
func cutoverWindowsPathEqual(a, b string) bool {
	clean := func(p string) string {
		return strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "/", `\`), `\`)
	}
	return strings.EqualFold(clean(a), clean(b))
}
