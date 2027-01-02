package mcp

import (
	pathpkg "path"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// fsShortPathIdentity captures the verified, no-reparse filesystem identity
// and canonical stored path of a Windows drive-letter path.
type fsShortPathIdentity struct {
	stored string
	volume uint32
	high   uint32
	low    uint32
	isDir  bool
}

type fsShortPathRootCache struct {
	probed bool
	id     fsShortPathIdentity
}

func (id fsShortPathIdentity) valid() bool {
	return id.stored != "" && (id.high != 0 || id.low != 0)
}

func (id fsShortPathIdentity) sameObject(other fsShortPathIdentity) bool {
	return id.valid() && other.valid() &&
		id.volume == other.volume && id.high == other.high && id.low == other.low &&
		id.isDir == other.isDir
}

// fsReadIsShortSegment reports whether seg syntactically matches a Windows 8.3
// tilde short name (for example "RUNNER~1", "PROGRA~1", "MICROS~1.NET", or "A~1.GO").
func fsReadIsShortSegment(seg string) bool {
	if len(seg) < 2 || len(seg) > 12 {
		return false
	}
	base, ext, hasDot := strings.Cut(seg, ".")
	if hasDot {
		if strings.ContainsRune(ext, '.') || len(base) < 1 || len(base) > 8 || len(ext) < 1 || len(ext) > 3 {
			return false
		}
	} else if len(base) < 2 || len(base) > 8 {
		return false
	}
	idx := strings.LastIndexByte(base, '~')
	if idx < 0 {
		return false
	}
	suffix := base[idx+1:]
	if len(suffix) < 1 {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return false
		}
	}
	return true
}

// fsReadWindowsDriveRaw validates an absolute Windows local-drive path (with
// optional extended local-drive prefix stripped) and splits off the drive volume.
// UNC, volume-GUID, device-namespace, NUL, and alternate-data-stream paths fail.
func fsReadWindowsDriveRaw(path string) (vol, rest string, ok bool) {
	if strings.ContainsRune(path, '\x00') {
		return "", "", false
	}
	plain := wsstate.LocalDrivePath(path)
	if len(plain) < 3 {
		return "", "", false
	}
	d := plain[0]
	if !((d >= 'A' && d <= 'Z') || (d >= 'a' && d <= 'z')) || plain[1] != ':' || (plain[2] != '\\' && plain[2] != '/') {
		return "", "", false
	}
	if strings.ContainsRune(plain[2:], ':') {
		return "", "", false
	}
	return plain[:2], plain[2:], true
}

// fsReadWindowsStrictSplit parses an absolute Windows local-drive path without
// cleaning and rejects any "." or ".." segment.
func fsReadWindowsStrictSplit(path string) (vol string, segs []string, ok bool) {
	vol, rest, ok := fsReadWindowsDriveRaw(path)
	if !ok {
		return "", nil, false
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' })
	for _, part := range parts {
		if part == "." || part == ".." {
			return "", nil, false
		}
	}
	return vol, parts, true
}

// fsReadWindowsCleanSplit parses an absolute Windows local-drive path and
// lexically cleans the path component using OS-independent slash semantics.
func fsReadWindowsCleanSplit(path string) (vol string, segs []string, ok bool) {
	vol, rest, ok := fsReadWindowsDriveRaw(path)
	if !ok {
		return "", nil, false
	}
	cleaned := pathpkg.Clean(strings.ReplaceAll(rest, `\`, "/"))
	trimmed := strings.TrimPrefix(cleaned, "/")
	if trimmed == "" {
		return vol, nil, true
	}
	return vol, strings.Split(trimmed, "/"), true
}

func fsReadWindowsJoin(vol string, segs []string) string {
	if len(segs) == 0 {
		return vol + `\`
	}
	return vol + `\` + strings.Join(segs, `\`)
}

// fsReadShortStoredConsistent ensures stored is an exact same-volume, same-depth
// 8.3 expansion of input so SUBST/mount-point redirection or hard-link aliases
// cannot pass as short-name reconciliation.
func fsReadShortStoredConsistent(input, stored string) bool {
	inVol, inSegs, inOK := fsReadWindowsStrictSplit(input)
	stVol, stSegs, stOK := fsReadWindowsStrictSplit(stored)
	if !inOK || !stOK || !strings.EqualFold(inVol, stVol) || len(inSegs) != len(stSegs) {
		return false
	}
	for i := range inSegs {
		if !strings.EqualFold(inSegs[i], stSegs[i]) && !fsReadIsShortSegment(inSegs[i]) {
			return false
		}
	}
	return true
}

// fsReadShortPathMatchCached reconciles root and path (prefix when !exactDepth,
// full depth when exactDepth) across Windows 8.3 short-name segments using an
// optional per-root cache. It returns ("", "") with zero allocations when
// neither input contains '~' or the cached root probe already failed.
func fsReadShortPathMatchCached(root, path string, exactDepth bool, cache *fsShortPathRootCache, probe func(string) fsShortPathIdentity) (matched, stored string) {
	if probe == nil || (cache != nil && cache.probed && !cache.id.valid()) {
		return "", ""
	}
	if strings.IndexByte(root, '~') < 0 && strings.IndexByte(path, '~') < 0 {
		return "", ""
	}
	rVol, rSegs, rOK := fsReadWindowsCleanSplit(root)
	pVol, pSegs, pOK := fsReadWindowsCleanSplit(path)
	if !rOK || !pOK || len(rSegs) == 0 || !strings.EqualFold(rVol, pVol) {
		return "", ""
	}
	if exactDepth {
		if len(pSegs) != len(rSegs) {
			return "", ""
		}
	} else if len(pSegs) < len(rSegs) {
		return "", ""
	}
	differ := false
	for i := range rSegs {
		if strings.EqualFold(rSegs[i], pSegs[i]) {
			continue
		}
		if !fsReadIsShortSegment(rSegs[i]) && !fsReadIsShortSegment(pSegs[i]) {
			return "", ""
		}
		differ = true
	}
	if !differ {
		return "", ""
	}
	var rootID fsShortPathIdentity
	if cache != nil && cache.probed {
		rootID = cache.id
	} else {
		cleanRoot := fsReadWindowsJoin(rVol, rSegs)
		rootID = probe(cleanRoot)
		if !rootID.valid() || !fsReadShortStoredConsistent(cleanRoot, rootID.stored) {
			rootID = fsShortPathIdentity{}
		}
		if cache != nil {
			cache.probed = true
			cache.id = rootID
		}
	}
	if !rootID.valid() {
		return "", ""
	}
	stVol, stSegs, stOK := fsReadWindowsStrictSplit(rootID.stored)
	if !stOK || !strings.EqualFold(stVol, pVol) || len(stSegs) != len(rSegs) {
		return "", rootID.stored
	}
	for i := range stSegs {
		if !strings.EqualFold(stSegs[i], pSegs[i]) && !fsReadIsShortSegment(pSegs[i]) {
			return "", rootID.stored
		}
	}
	prefix := fsReadWindowsJoin(pVol, pSegs[:len(rSegs)])
	prefixID := probe(prefix)
	if !prefixID.valid() || !fsReadShortStoredConsistent(prefix, prefixID.stored) {
		return "", rootID.stored
	}
	if !rootID.sameObject(prefixID) || rootID.stored != prefixID.stored {
		return "", rootID.stored
	}
	return prefix, rootID.stored
}

// fsReadShortPathMatch mirrors Darwin's fsReadCaseMatch for Windows 8.3 short
// names. It returns zero syscalls unless root and path share a drive, path is at
// least as deep as root, and every differing authority-prefix segment has a
// syntactic 8.3 short name on at least one side.
func fsReadShortPathMatch(root, path string, probe func(string) fsShortPathIdentity) (matched, stored string) {
	matched, stored = fsReadShortPathMatchCached(root, path, false, nil, probe)
	if matched == "" {
		return "", ""
	}
	return matched, stored
}

// fsReadShortPathSame proves that two distinct cleaned Windows drive paths
// differing only in 8.3 short-name segments refer to the exact same no-reparse
// filesystem object with identical canonical stored path.
func fsReadShortPathSame(a, b string, probe func(string) fsShortPathIdentity) bool {
	matched, _ := fsReadShortPathMatchCached(a, b, true, nil, probe)
	return matched != ""
}

// fsReadShortPathCanonicalWith returns the proven no-reparse canonical stored
// spelling of path when path contains at least one 8.3 short-name segment and
// no "." or ".." segments.
func fsReadShortPathCanonicalWith(path string, probe func(string) fsShortPathIdentity) string {
	if strings.IndexByte(path, '~') < 0 {
		return ""
	}
	vol, segs, ok := fsReadWindowsStrictSplit(path)
	if !ok || len(segs) == 0 {
		return ""
	}
	hasShort := false
	for _, seg := range segs {
		if fsReadIsShortSegment(seg) {
			hasShort = true
			break
		}
	}
	if !hasShort {
		return ""
	}
	clean := fsReadWindowsJoin(vol, segs)
	id := probe(clean)
	if !id.valid() || !fsReadShortStoredConsistent(clean, id.stored) {
		return ""
	}
	return id.stored
}
