package execjob

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
)

// readonly_confine.go holds a read-only launch's path operands
// (readOnlyOperands) to the read-only reach: the session root, the
// parent-granted read roots (Reach.Roots), the ws workflow artifacts the
// injected cache guard admits (Reach.Cache), and /dev/null
// (261213-bug-exec-readonly-path-confinement). A refusal reads the same
// whatever made it, and names only the caller's own spelling, so it tells
// nothing about whether a refused path exists or where it leads.
//
// The boundary is honest about its reach: launch-time checks cover the
// explicit path operands and the indirect-file and link-following flags
// (readonly_operands.go). A symlink nested inside an admitted tree that a
// recursive tool walks through, a path swapped after the check (TOCTOU),
// and files a parent-granted binary opens on its own need the separate OS
// runtime file-system sandbox track.

// operandSource is the rule that admitted one spelling of a path operand.
type operandSource int

const (
	sourceWorkspace operandSource = iota
	sourceReadRoot
	sourceCacheArtifact
	sourceDevNull
)

// admittedPath is one resolved spelling of an admitted path operand and the
// rule that admitted it. HostedLaunch.admittedPaths keeps them so the
// spawn-lock re-check can drop a spelling a revoked read root admitted.
type admittedPath struct {
	path   string
	source operandSource
}

// operandRefusal is the one reason every operand refusal carries, whichever
// rule refused it: a reason that differed by rule, by existence or by
// resolved spelling would let a read-only worker probe paths it cannot read.
const operandRefusal = "path %q is outside the read-only exec reach (the worktree, parent-granted read roots, ws workflow artifacts such as review/report/prompt paths, shared docs and scratch, or /dev/null); ask the spawning session for agent.grant extra_paths"

// maxOperandLinkHops bounds the symlinks one operand's resolution follows
// (the kernel's own ELOOP bound is of the same order).
const maxOperandLinkHops = 40

// darwinDataVolume is the macOS firmlink prefix under which the data volume
// is reachable a second time (/System/Volumes/Data/Users is /Users).
const darwinDataVolume = "/System/Volumes/Data"

// confineOperands judges each operand of one command (readOnlyOperands)
// against the read-only reach. root is the session root as the call named
// it; cwd is the launch's resolved working directory, which relative
// operands are resolved against. It returns every admitted spelling, or the
// uniform refusal (an *ErrReadOnlyLaunch) for the first operand outside the
// reach.
//
// Each operand is judged in three spellings: lexical (cleaned, never
// resolved), physical (resolved as the kernel walks it: a "link/.." climbs
// from the link's target, which is why the joined path is not cleaned
// first), and logical (the cleaned path resolved, as a tool that cleans a
// path before opening it sees it). A spelling the cache guard calls
// protected refuses the operand wherever else it lies (deny first); then
// the physical and the logical spelling must each lie in the session root,
// a read root, or a sanctioned cache artifact.
func confineOperands(root, cwd string, reach Reach, operands []string) ([]admittedPath, error) {
	var admitted []admittedPath
	canonicalRoot := ""
	for _, op := range operands {
		if op == "/dev/null" {
			admitted = appendAdmitted(admitted, admittedPath{path: "/dev/null", source: sourceDevNull})
			continue
		}
		if goruntime.GOOS == "windows" && windowsOperandRefused(op) {
			return nil, refuse(operandRefusal, op)
		}
		if canonicalRoot == "" {
			// Once per call, and only for a command that names a path.
			real, err := resolvePath(filepath.Clean(root))
			if err != nil {
				real = canonicalWorkingPath(root)
			}
			canonicalRoot = comparablePath(real)
		}
		joined := op
		if !filepath.IsAbs(op) {
			joined = cwd + string(filepath.Separator) + op
		}
		lexical := filepath.Clean(joined)
		physical, ok := physicalPath(joined)
		if !ok {
			return nil, refuse(operandRefusal, op)
		}
		logical := physical
		if lexical != joined {
			if logical, ok = physicalPath(lexical); !ok {
				return nil, refuse(operandRefusal, op)
			}
		}
		if reach.Cache != nil {
			for _, s := range []string{lexical, physical, logical} {
				if reach.Cache(s) == CacheProtected {
					return nil, refuse(operandRefusal, op)
				}
				if c := comparablePath(s); c != s && reach.Cache(c) == CacheProtected {
					return nil, refuse(operandRefusal, op)
				}
			}
		}
		for _, s := range []string{physical, logical} {
			s = comparablePath(s)
			source, ok := admitSpelling(canonicalRoot, reach, s)
			if !ok {
				return nil, refuse(operandRefusal, op)
			}
			admitted = appendAdmitted(admitted, admittedPath{path: s, source: source})
		}
	}
	return admitted, nil
}

// admitSpelling names the rule that admits one resolved, comparable
// spelling, in precedence order: the session root, a read root, a cache
// artifact.
func admitSpelling(canonicalRoot string, reach Reach, s string) (operandSource, bool) {
	if within(canonicalRoot, s) {
		return sourceWorkspace, true
	}
	if withinReadRoot(reach.Roots, s) {
		return sourceReadRoot, true
	}
	if reach.Cache != nil && reach.Cache(s) == CacheArtifact {
		return sourceCacheArtifact, true
	}
	return 0, false
}

// withinReadRoot reports whether the comparable spelling s lies in one of
// roots (canonical read roots, compared without a firmlink prefix).
func withinReadRoot(roots []string, s string) bool {
	for _, r := range roots {
		if within(comparablePath(r), s) {
			return true
		}
	}
	return false
}

// admittedPathsStillGranted reports whether every read-root-admitted
// spelling still lies in one of roots, the session's current read roots.
// The spawn-lock re-check calls it; the other sources do not depend on
// grants.
func admittedPathsStillGranted(paths []admittedPath, roots []string) bool {
	for _, p := range paths {
		if p.source == sourceReadRoot && !withinReadRoot(roots, p.path) {
			return false
		}
	}
	return true
}

// appendAdmitted appends p unless an equal spelling is already there.
func appendAdmitted(list []admittedPath, p admittedPath) []admittedPath {
	for _, have := range list {
		if have == p {
			return list
		}
	}
	return append(list, p)
}

// comparablePath is p as admission compares it: on macOS without the
// /System/Volumes/Data firmlink prefix, which names the data volume's
// /Users, /private and the rest a second time.
func comparablePath(p string) string {
	if goruntime.GOOS != "darwin" {
		return p
	}
	n := len(darwinDataVolume)
	if len(p) > n && p[n] == '/' && strings.EqualFold(p[:n], darwinDataVolume) {
		return p[n:]
	}
	return p
}

// windowsOperandRefused reports a Windows operand spelling admission
// cannot place: a rooted "/x" or "\x" (Git Bash's MSYS runtime maps /c/...
// and /etc/... to its own mounts, and a rooted \x names the current drive's
// root, which joining to cwd would misplace), every extended or device
// prefix (\\?\, \\.\, \??\, //?/) and UNC path, all of which start that
// way, and a drive-relative "C:x", which names that drive's own current
// directory.
func windowsOperandRefused(op string) bool {
	if op == "" {
		return false
	}
	if op[0] == '/' || op[0] == '\\' {
		return true
	}
	return filepath.VolumeName(op) != "" && !filepath.IsAbs(op)
}

// physicalPath is the absolute path p as the kernel resolves it, without
// requiring it to exist: every symlink on the existing prefix is followed
// (at most maxOperandLinkHops) and ".." climbs from the resolved parent; the
// first component that does not resolve keeps itself and the rest lexically
// beneath its resolved parent. It reports false when the hop bound is
// exceeded or a link cannot be read or placed.
func physicalPath(p string) (string, bool) {
	if real, err := resolvePath(p); err == nil {
		return real, true
	}
	vol := filepath.VolumeName(p)
	dest := vol + string(filepath.Separator)
	rest := pathComponents(p[len(vol):])
	hops := 0
	for len(rest) > 0 {
		c := rest[0]
		rest = rest[1:]
		switch c {
		case ".":
			continue
		case "..":
			dest = filepath.Dir(dest)
			continue
		}
		next := filepath.Join(dest, c)
		if real, err := resolvePath(next); err == nil {
			dest = real
			continue
		}
		if info, err := os.Lstat(next); err == nil && info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxOperandLinkHops {
				return "", false
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", false
			}
			tvol := filepath.VolumeName(target)
			switch {
			case filepath.IsAbs(target):
				dest = tvol + string(filepath.Separator)
				target = target[len(tvol):]
			case tvol != "" || target != "" && (target[0] == '/' || target[0] == '\\'):
				// A drive-relative or rooted Windows target.
				return "", false
			}
			rest = append(pathComponents(target), rest...)
			continue
		}
		// Missing, not a directory, or not traversable: the remainder
		// keeps its names beneath the resolved existing ancestor.
		return filepath.Join(append([]string{next}, rest...)...), true
	}
	return dest, true
}

// pathComponents splits p at every separator, dropping empty components.
func pathComponents(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator })
}
