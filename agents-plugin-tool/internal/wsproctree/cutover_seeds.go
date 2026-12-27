package wsproctree

import (
	"path/filepath"
	"regexp"
	"strings"
)

// OS-verified holder roots. Holder record/descriptor files are never
// authority: a planted or corrupt record cannot make an arbitrary PID
// a cutover root, and a malformed record never blocks the census (file
// quarantine is the caller's separate concern). Roots come only from
// what the OS reports about the live process: a canonical ws-mcp
// family executable basename, the Go holder launch argv, or the strict
// staged legacy-Python holder argv grammar below.

// Cache-root bases under the dashboard state directory: the pre-cutover
// root itself and the live root (<dir>/live, not <dir>/dashboard).
// Go holders are launched with --cache-dir=<base>; legacy Python
// holders keep their state under <base>/holders/<id>.
func cutoverBases(stateDir string) []string {
	bases := []string{stateDir}
	if live := filepath.Join(stateDir, cutoverLiveDir); live != stateDir {
		bases = append(bases, live)
	}
	return bases
}

const (
	cutoverLegacyDir    = "holders"
	cutoverLegacyBin    = "bin"
	cutoverGoHoldersDir = "holders-go"
	cutoverLiveDir      = "live"
)

// stagedHolderScriptName is the staged legacy script file name:
// holder-<first 16 hex of the script sha256>.py (see wsholder).
var stagedHolderScriptName = regexp.MustCompile(`^holder-([0-9a-f]{16})\.py$`)

var legacyHolderIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// legacyHolderMatches reports whether p's OS-reported command line is
// exactly the staged legacy Python holder launch:
//
//	<python> [no-arg interpreter flags] <base>/holders/bin/holder-<16hex>.py
//	    --dir <base>/holders/<id> --id <id> [extra args...]
//
// or direct execution of the script (argv0 is the script itself, via
// its shebang; the OS image is then the interpreter). The script must
// be the first non-flag argument: a script name embedded in a
// `python -c` payload, a `python -m` module, or any non-Python
// executable's argv never matches. Python identity must come from
// the OS-reported image, never from argv alone: a non-Python
// executable can set argv0 to a Python-looking string (or embed the
// whole holder grammar) without being a Python holder process.
func legacyHolderMatches(p ProcInfo, bases []string) bool {
	holderBase, ok := extractLegacyHolderBase(p)
	if !ok {
		return false
	}
	for _, base := range bases {
		if cutoverPathEqual(holderBase, base) {
			return true
		}
	}
	return false
}

// extractLegacyHolderBase applies the legacyHolderMatches grammar
// without a cache-root restriction and returns the <base> that the
// script and --dir arguments agree on.
func extractLegacyHolderBase(p ProcInfo) (string, bool) {
	argv := p.Cmdline
	if !p.CmdlineKnown || len(argv) == 0 {
		return "", false
	}
	// The OS image decides Python identity; argv is only the grammar
	// being checked against it, never a substitute executable.
	if !osPythonImage(p) {
		return "", false
	}
	idx := -1
	switch {
	case isPythonImageName(argv[0]):
		idx = 1
		for idx < len(argv) && isPythonNoArgFlag(argv[idx]) {
			idx++
		}
	case stagedHolderScriptName.MatchString(cutoverPathBase(argv[0])):
		idx = 0 // direct shebang execution
	default:
		return "", false
	}
	if idx+4 >= len(argv) || argv[idx+1] != "--dir" || argv[idx+3] != "--id" {
		return "", false
	}
	id := argv[idx+4]
	if id == cutoverLegacyBin || !legacyHolderIDPattern.MatchString(id) {
		return "", false
	}
	binDir, script := cutoverSplitPath(argv[idx])
	if !stagedHolderScriptName.MatchString(script) {
		return "", false
	}
	named := func(got, want string) bool {
		return got == want || (isWindowsShapedCutoverPath(argv[idx]) && cutoverASCIIEqualFold(got, want))
	}
	holders, bin := cutoverSplitPath(binDir)
	base, holdersName := cutoverSplitPath(holders)
	if !named(bin, cutoverLegacyBin) || !named(holdersName, cutoverLegacyDir) {
		return "", false
	}
	if !cutoverPathEqual(argv[idx+2], filepath.Join(base, cutoverLegacyDir, id)) {
		return "", false
	}
	return base, true
}

// isPythonNoArgFlag reports interpreter flags that take no argument and
// may precede the script in a legacy holder launch. Flags that consume
// or replace the script argument (-c, -m, -W, ...) are excluded, so a
// script appearing after them is never the positional script.
func isPythonNoArgFlag(arg string) bool {
	switch arg {
	case "-u", "-B", "-E", "-s", "-I", "-O", "-OO":
		return true
	}
	return false
}

// goHolderArgvMatches verifies the Go holder launch argv reported by
// the OS against the target bases:
//
//	<exe> holder serve --kind=<core|pty|shard> --cache-dir=<base> [...]
//
// (see holderhub launchCore). The executable basename is verified
// separately by the caller; this checks only the argv grammar.
func goHolderArgvMatches(argv []string, bases []string) bool {
	dir, ok := extractGoHolderCacheDir(argv)
	return ok && cutoverBaseMatches(dir, bases)
}

// extractGoHolderCacheDir returns the --cache-dir of a valid Go holder
// launch, whichever cache root it names. Flags are accepted as
// --name=value and --name value; the last occurrence wins, as in the
// holder's own flag parsing.
func extractGoHolderCacheDir(argv []string) (string, bool) {
	if len(argv) < 5 || argv[1] != "holder" || argv[2] != "serve" {
		return "", false
	}
	kindOK, cacheDir := false, ""
	for i := 3; i < len(argv); i++ {
		name, value, hasValue := strings.Cut(argv[i], "=")
		if name != "--kind" && name != "--cache-dir" {
			continue
		}
		if !hasValue {
			if i++; i == len(argv) {
				return "", false
			}
			value = argv[i]
		}
		if name == "--cache-dir" {
			cacheDir = value
			continue
		}
		switch value {
		case "", "core", "pty", "shard":
			kindOK = true
		default:
			kindOK = false
		}
	}
	return cacheDir, kindOK && strings.TrimSpace(cacheDir) != ""
}
