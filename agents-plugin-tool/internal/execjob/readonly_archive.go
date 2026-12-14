package execjob

import (
	"os"
	goruntime "runtime"
)

// readonly_archive.go is the read-only grammar of the archive readers tar and
// unzip (261214-bug-windows-readonly-tar-resolution-and-archive-flag-guard).
// Neither is in readOnlyPrograms: a parent grants them (agent.grant
// extra_commands), and checkReadOnlyArgvReach then dispatches on
// ReadOnlyProgramIdentity so a granted tar or unzip is held to these
// grammars rather than the grammar-free grantedOperands fallback.
//
// Both grammars are default-deny allowlists: only listing, integrity testing
// (unzip) and extraction to stdout are admitted, and any flag outside the
// allowlist is refused, so a write, directory-change or program-running
// option of any GNU, BSD or Info-ZIP build fails closed. Parsing follows the
// house rules at the top of readonly_operands.go: before a standalone "--"
// every dash-leading word (other than "-") is an option wherever it stands.
//
// On Windows a bare tar resolves to the built-in %SystemRoot%\System32\tar.exe
// (bsdtar) when present (resolveWindowsBuiltInTar); otherwise PATH may pick
// Git for Windows' GNU tar, which reads a drive-letter archive "C:\x" as the
// remote rsh spec host "C", so the fallback refuses any archive with a colon
// (tarFallbackRefusal).

// tarArgs is the outcome of a read-only tar argv check.
type tarArgs struct {
	// archive is the single -f/--file value; "-" is stdin.
	archive string
}

// parseTarArgs checks args (argv[1:] of a tar launch) against the read-only
// tar grammar and returns the archive it names. goos selects the host:path
// rule: an archive with a ':' before its first '/' or '\' is refused unless
// goos is "windows" and the archive starts with an absolute drive-letter
// prefix (^[A-Za-z]:[\\/]).
//
// Admitted: exactly one mode, list (-t, --list) or extract (-x, --extract,
// --get) together with -O/--to-stdout; exactly one -f/--file (value attached
// as the rest of a short cluster after 'f', as the next word, or as
// --file=value); the modifiers -v -z -j -J -a and --verbose --gzip --bzip2
// --xz --auto-compress --wildcards --exclude[=]pattern
// --strip-components[=]N (N decimal). Long options match exactly (no
// abbreviation). Non-option words, and every word after "--", are archive
// member patterns. Everything else is refused, including a dashless first
// word (old-style "tar xf"), -c -r -u -A -d and their long forms, -C,
// --directory, -I, -F, -T, -X, --to-command, --use-compress-program,
// --rsh-command, --checkpoint-action, --info-script, --new-volume-script,
// --files-from, --exclude-from, --index-file, a duplicate or missing -f, an
// archive value that starts with '-' (other than "-" itself), and any
// unknown option.
func parseTarArgs(goos string, args []string) (tarArgs, error) {
	return tarArgs{}, refuse("tar read-only grammar is not implemented")
}

// tarOperands is readOnlyOperands for tar: the archive path of args
// (parseTarArgs on the host GOOS), or none when the archive is stdin "-".
// Member patterns are archive-internal and never returned.
func tarOperands(args []string) ([]string, error) {
	return nil, refuse("tar read-only grammar is not implemented")
}

// tarFallbackRefusal refuses a tar argv whose archive contains a ':' when a
// Windows bare tar did not resolve to the built-in System32 bsdtar: the PATH
// may then pick GNU tar, which reads "C:\x" as a remote rsh spec.
func tarFallbackRefusal(args []string) error {
	return refuse("tar read-only grammar is not implemented")
}

// unzipArgs is the outcome of a read-only unzip argv check.
type unzipArgs struct {
	// archive is the first positional word (file[.zip]).
	archive string
}

// parseUnzipArgs checks args (argv[1:] of an unzip launch) against the
// read-only Info-ZIP grammar and returns the archive it names.
//
// Normal mode needs at least one read-only mode letter: -l -v -z (list),
// -t (in-memory CRC test), -p -c (extract to stdout); the modifiers -q
// (repeatable) and -C may join them in a cluster; a standalone -x starts the
// member exclude list. ZipInfo mode is a first option starting with -Z,
// after which the letters 1 2 s m l v h t z C (in that cluster or later
// clusters) and a standalone -x are admitted. Every dash-leading word
// anywhere in args is checked (Info-ZIP reads -d and -x after the archive
// and member list). Refused: no mode (default disk extraction), -d in any
// form, -M (pager) in either mode, -T in normal mode, -o -n -f -u -j -L -K
// -X -U -V -a, any word starting with "--", a lone "-", any other letter,
// a missing archive, and an archive with a wildcard (* ? [).
func parseUnzipArgs(args []string) (unzipArgs, error) {
	return unzipArgs{}, refuse("unzip read-only grammar is not implemented")
}

// unzipOperands is readOnlyOperands for unzip: the archive path, and when it
// does not end in ".zip" (any case) also archive+".zip" and archive+".ZIP",
// the spellings Info-ZIP tries in turn (ALT_ZSUFX on Unix). Members and
// exclude patterns are archive-internal and never returned.
func unzipOperands(args []string) ([]string, error) {
	return nil, refuse("unzip read-only grammar is not implemented")
}

// resolveWindowsBuiltInTar returns the built-in bsdtar, <SystemRoot>\System32\tar.exe,
// for a bare tar or tar.exe (case-insensitive) when goos is "windows" and the
// file exists as a non-directory. SystemRoot is read case-insensitively from
// environ, falling back to WINDIR (also case-insensitive) when SystemRoot is
// unset or empty. It reports false for any other name, another goos, an
// environ without either variable, or a stat miss, so the caller falls back
// to PATH lookup.
func resolveWindowsBuiltInTar(goos, name string, environ []string, stat func(string) (os.FileInfo, error)) (string, bool) {
	return "", false
}

// resolveReadOnlyArgv is resolveReadOnlyArgvFor on the host: both read-only
// launch builders resolve their programs through it.
func resolveReadOnlyArgv(argv, environ []string) (string, error) {
	return resolveReadOnlyArgvFor(goruntime.GOOS, argv, environ, os.Stat)
}

// resolveReadOnlyArgvFor resolves argv[0] for a read-only launch on goos:
// the pinned built-in tar first (resolveWindowsBuiltInTar, then
// checkReadOnlyExecutable), else, for a Windows tar identity, the fallback
// refusal (tarFallbackRefusal on argv[1:]) before resolveReadOnly's PATH
// lookup.
func resolveReadOnlyArgvFor(goos string, argv, environ []string, stat func(string) (os.FileInfo, error)) (string, error) {
	if bin, ok := resolveWindowsBuiltInTar(goos, argv[0], environ, stat); ok {
		return checkReadOnlyExecutable(argv[0], bin)
	}
	if goos == "windows" && ReadOnlyProgramIdentity(argv[0]) == "tar" {
		if err := tarFallbackRefusal(argv[1:]); err != nil {
			return "", err
		}
	}
	return resolveReadOnly(argv[0], environ)
}
