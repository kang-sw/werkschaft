package execjob

import (
	"os"
	goruntime "runtime"
	"strings"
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

const (
	tarModeHint   = "tar is limited to listing (-tf <archive>) or extraction to stdout (-xOf <archive> [member...])"
	unzipModeHint = "unzip is limited to listing (-l, -v, -z, -Z), testing (-t) or extraction to stdout (-p, -c), as in unzip -l <archive>"
)

// tarArgs is the outcome of a read-only tar argv check.
type tarArgs struct {
	// archive is the single -f/--file value; "-" is stdin.
	archive string
}

// tarShortReasons and tarLongReasons say why a known tar option is refused;
// an option in neither (and outside the allowlist) is refused as unlisted.
var tarShortReasons = map[rune]string{
	'c': "creates or modifies an archive", 'r': "creates or modifies an archive",
	'u': "creates or modifies an archive", 'A': "creates or modifies an archive",
	'd': "compares the archive against files on disk",
	'C': "changes the directory tar works in",
	'I': "runs a program", 'F': "runs a program",
	'T': "reads a file list from a file", 'X': "reads a file list from a file",
}

var tarLongReasons = map[string]string{
	"create": "creates or modifies an archive", "append": "creates or modifies an archive",
	"update": "creates or modifies an archive", "delete": "creates or modifies an archive",
	"concatenate": "creates or modifies an archive", "catenate": "creates or modifies an archive",
	"diff": "compares the archive against files on disk", "compare": "compares the archive against files on disk",
	"directory":  "changes the directory tar works in",
	"to-command": "runs a program", "use-compress-program": "runs a program", "rsh-command": "runs a program",
	"checkpoint-action": "runs a program", "info-script": "runs a program", "new-volume-script": "runs a program",
	"files-from": "reads a file list from a file", "exclude-from": "reads a file list from a file",
	"index-file": "writes a file",
}

// parseTarArgs checks args (argv[1:] of a tar launch) against the read-only
// tar grammar and returns the archive it names. goos selects the host:path
// rule: an archive with a ':' before its first path separator (only '/' on
// non-Windows, '/' or '\' on Windows) is refused unless goos is "windows"
// and the archive starts with an absolute drive-letter prefix (^[A-Za-z]:[\\/]).
//
// Admitted: exactly one mode, list (-t, --list) or extract (-x, --extract,
// --get) together with -O/--to-stdout; exactly one -f/--file (value attached
// as the rest of a short cluster after 'f', as the next word, or as
// --file=value); the modifiers -v -z -j -J -a and --verbose --gzip --bzip2
// --xz --auto-compress --wildcards --exclude[=]pattern
// --strip-components[=]N (N decimal). Long options match exactly (no
// abbreviation). Non-option words, and every word after "--", are archive
// member patterns. Every option must come before the first member (a lone
// "-" counts as one): bsdtar stops reading options there and takes a later
// "-O" as a member name, which would turn "-xf a.tar m -O" into a disk
// extraction. Everything else is refused, including a dashless first word
// (old-style "tar xf"), -c -r -u -A -d and their long forms, -C,
// --directory, -I, -F, -T, -X, --to-command, --use-compress-program,
// --rsh-command, --checkpoint-action, --info-script, --new-volume-script,
// --files-from, --exclude-from, --index-file, a duplicate or missing -f, an
// empty archive, an archive value that starts with '-' (other than "-"
// itself), and any unknown option.
func parseTarArgs(goos string, args []string) (tarArgs, error) {
	if len(args) == 0 {
		return tarArgs{}, refuse("tar needs a mode and an archive; %s", tarModeHint)
	}
	if !strings.HasPrefix(args[0], "-") {
		return tarArgs{}, refuse("tar %q: old-style options without a leading dash are refused; %s", args[0], tarModeHint)
	}
	var mode rune
	stdout, haveFile := false, false
	archive, member := "", ""
	setMode := func(word string, m rune) error {
		if mode != 0 {
			return refuse("tar option %q: only one mode is admitted; %s", word, tarModeHint)
		}
		mode = m
		return nil
	}
	setFile := func(word, value string) error {
		if haveFile {
			return refuse("tar option %q: the archive is already named; give -f/--file once", word)
		}
		haveFile, archive = true, value
		return nil
	}
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			break
		}
		if w == "-" || !strings.HasPrefix(w, "-") {
			if member == "" {
				member = w
			}
			continue
		}
		if member != "" {
			return tarArgs{}, refuse("tar option %q after member %q: options must come before member names (BSD tar reads a later option as a member name); %s", w, member, tarModeHint)
		}
		if strings.HasPrefix(w, "--") {
			name, value, hasValue := strings.Cut(w[2:], "=")
			switch name {
			case "list", "extract", "get", "to-stdout", "verbose", "gzip", "bzip2", "xz", "auto-compress", "wildcards":
				if hasValue {
					return tarArgs{}, refuse("tar option %q takes no value; %s", w, tarModeHint)
				}
				switch name {
				case "list":
					if err := setMode(w, 't'); err != nil {
						return tarArgs{}, err
					}
				case "extract", "get":
					if err := setMode(w, 'x'); err != nil {
						return tarArgs{}, err
					}
				case "to-stdout":
					stdout = true
				}
			case "exclude", "strip-components", "file":
				if !hasValue {
					if i+1 >= len(args) {
						return tarArgs{}, refuse("tar option %q needs a value", w)
					}
					i++
					value = args[i]
				}
				if name == "strip-components" && !decimalDigits(value) {
					return tarArgs{}, refuse("tar option %q: the --strip-components value %q must be a decimal number", w, value)
				}
				if name == "file" {
					if err := setFile(w, value); err != nil {
						return tarArgs{}, err
					}
				}
			default:
				reason := tarLongReasons[name]
				if reason == "" {
					reason = "is not in the read-only allowlist"
				}
				return tarArgs{}, refuse("tar option %q %s; %s", w, reason, tarModeHint)
			}
			continue
		}
		cluster := w[1:]
		for j, c := range cluster {
			switch c {
			case 't', 'x':
				if err := setMode(w, c); err != nil {
					return tarArgs{}, err
				}
				continue
			case 'O':
				stdout = true
				continue
			case 'v', 'z', 'j', 'J', 'a':
				continue
			case 'f':
				value := cluster[j+1:]
				if value == "" {
					if i+1 >= len(args) {
						return tarArgs{}, refuse("tar option %q: -f needs an archive", w)
					}
					i++
					value = args[i]
				}
				if err := setFile(w, value); err != nil {
					return tarArgs{}, err
				}
			default:
				reason := tarShortReasons[c]
				if reason == "" {
					reason = "is not in the read-only allowlist"
				}
				return tarArgs{}, refuse("tar option %q: -%c %s; %s", w, c, reason, tarModeHint)
			}
			break // 'f' took the rest of the cluster
		}
	}
	switch {
	case mode == 0:
		return tarArgs{}, refuse("tar needs a mode; %s", tarModeHint)
	case mode == 'x' && !stdout:
		return tarArgs{}, refuse("tar extraction without -O/--to-stdout writes files to disk; %s", tarModeHint)
	case !haveFile:
		return tarArgs{}, refuse("tar needs -f <archive> (without it tar reads a default tape device); %s", tarModeHint)
	case archive == "":
		return tarArgs{}, refuse("tar archive is empty; name the archive file with -f <archive>")
	case archive != "-" && strings.HasPrefix(archive, "-"):
		return tarArgs{}, refuse("tar archive %q starts with '-', which reads as an option; name it as ./%s", archive, archive)
	}
	if colon := strings.IndexByte(archive, ':'); colon >= 0 {
		seps := "/"
		if goos == "windows" {
			seps = "/\\"
		}
		sep := strings.IndexAny(archive, seps)
		if sep < 0 || colon < sep {
			if !(goos == "windows" && windowsDriveAbsolute(archive)) {
				return tarArgs{}, refuse("tar archive %q: a ':' before the first path separator reads as a remote host:path spec; use a local path without that colon", archive)
			}
		}
	}
	return tarArgs{archive: archive}, nil
}

// windowsDriveAbsolute reports whether p starts with ^[A-Za-z]:[\\/].
func windowsDriveAbsolute(p string) bool {
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false
	}
	c := p[0] | 0x20
	return c >= 'a' && c <= 'z'
}

func decimalDigits(s string) bool {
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

// tarOperands is readOnlyOperands for tar: the archive path of args
// (parseTarArgs on the host GOOS), or none when the archive is stdin "-".
// Member patterns are archive-internal and never returned.
func tarOperands(args []string) ([]string, error) {
	parsed, err := parseTarArgs(goruntime.GOOS, args)
	if err != nil {
		return nil, err
	}
	if parsed.archive == "-" {
		return nil, nil
	}
	return []string{parsed.archive}, nil
}

// tarFallbackRefusal refuses a tar argv whose archive contains a ':' when a
// Windows bare tar did not resolve to the built-in System32 bsdtar: the PATH
// may then pick GNU tar, which reads "C:\x" as a remote rsh spec. It parses
// args with goos "windows" (its only caller is the Windows fallback) and
// returns the parse refusal when args are not admitted at all.
func tarFallbackRefusal(args []string) error {
	parsed, err := parseTarArgs("windows", args)
	if err != nil {
		return err
	}
	if strings.Contains(parsed.archive, ":") {
		return refuse("tar archive %q: on Windows without the built-in System32 tar.exe, the tar on PATH may be GNU tar, which reads a drive-letter path as a remote host; use a relative archive path", parsed.archive)
	}
	return nil
}

// unzipArgs is the outcome of a read-only unzip argv check.
type unzipArgs struct {
	// archive is the first positional word (file[.zip]).
	archive string
}

// unzipReasons says why a known unzip option letter is refused; a letter
// outside it (and outside the allowlist) is refused as unlisted.
var unzipReasons = map[rune]string{
	'd': "names an output directory",
	'M': "runs a pager program",
	'T': "changes the archive's timestamp on disk",
	'o': "writes extracted files", 'n': "writes extracted files", 'f': "writes extracted files",
	'u': "writes extracted files", 'j': "writes extracted files", 'L': "writes extracted files",
	'K': "writes extracted files", 'X': "writes extracted files", 'U': "writes extracted files",
	'V': "writes extracted files", 'a': "writes extracted files",
	'x': "must stand alone as its own -x word",
	'Z': "must start the first option (-Z...)",
}

// parseUnzipArgs checks args (argv[1:] of an unzip launch) against the
// read-only Info-ZIP grammar and returns the archive it names.
//
// Normal mode needs at least one read-only mode letter: -l -v -z (list),
// -t (in-memory CRC test), -p -c (extract to stdout); the modifiers -q
// (repeatable) and -C may join them in a cluster; a standalone -x starts the
// member exclude list after the archive. ZipInfo mode is a first option starting with -Z,
// after which the letters 1 2 s m l v h t z C (in that cluster or later
// clusters) and a standalone -x are admitted. Every dash-leading word
// anywhere in args is checked (Info-ZIP reads -d and -x after the archive
// and member list). Refused: no mode (default disk extraction), -d in any
// form, -M (pager) in either mode, -T in normal mode, -o -n -f -u -j -L -K
// -X -U -V -a, any word starting with "--", a lone "-", any other letter,
// a missing or empty archive, and an archive with a wildcard (* ? [).
func parseUnzipArgs(args []string) (unzipArgs, error) {
	zipinfo := len(args) > 0 && strings.HasPrefix(args[0], "-Z")
	haveMode := zipinfo
	archive, haveArchive := "", false
	for i, w := range args {
		switch {
		case w == "-":
			return unzipArgs{}, refuse("unzip word %q: a lone '-' is refused; name the archive file; %s", w, unzipModeHint)
		case strings.HasPrefix(w, "--"):
			return unzipArgs{}, refuse("unzip option %q: a word starting with \"--\" is refused; %s", w, unzipModeHint)
		case w == "-x":
			// Info-ZIP reads -x as the exclude-list start only after the
			// archive; in the option position some builds take it as an
			// extraction mode, so it must follow the archive here.
			if !haveArchive {
				return unzipArgs{}, refuse("unzip option %q: -x starts the member exclude list and must follow the archive; %s", w, unzipModeHint)
			}
			continue
		case strings.HasPrefix(w, "-"):
			letters := w[1:]
			if zipinfo && i == 0 {
				letters = letters[1:] // the leading Z
			}
			for _, c := range letters {
				var admitted bool
				if zipinfo {
					admitted = strings.ContainsRune("12smlvhtzC", c)
				} else {
					switch c {
					case 'l', 'v', 'z', 't', 'p', 'c':
						admitted, haveMode = true, true
					case 'q', 'C':
						admitted = true
					}
				}
				if !admitted {
					reason := unzipReasons[c]
					if reason == "" || (zipinfo && c == 'T') {
						reason = "is not in the read-only allowlist"
					}
					return unzipArgs{}, refuse("unzip option %q: -%c %s; %s", w, c, reason, unzipModeHint)
				}
			}
		default:
			if !haveArchive {
				archive, haveArchive = w, true
			}
		}
	}
	switch {
	case !haveMode:
		return unzipArgs{}, refuse("unzip without a read-only mode extracts files to disk; %s", unzipModeHint)
	case archive == "":
		return unzipArgs{}, refuse("unzip needs an archive; %s", unzipModeHint)
	case strings.ContainsAny(archive, "*?["):
		return unzipArgs{}, refuse("unzip archive %q: a wildcard (* ? [) in the archive name is refused; name one archive file", archive)
	}
	return unzipArgs{archive: archive}, nil
}

// unzipOperands is readOnlyOperands for unzip: the archive path, and when it
// does not end in ".zip" (any case) also archive+".zip" and archive+".ZIP",
// the spellings Info-ZIP tries in turn (ALT_ZSUFX on Unix). Members and
// exclude patterns are archive-internal and never returned.
func unzipOperands(args []string) ([]string, error) {
	parsed, err := parseUnzipArgs(args)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(parsed.archive), ".zip") {
		return []string{parsed.archive}, nil
	}
	return []string{parsed.archive, parsed.archive + ".zip", parsed.archive + ".ZIP"}, nil
}

// resolveWindowsBuiltInTar returns the built-in bsdtar, <SystemRoot>\System32\tar.exe,
// for a bare tar or tar.exe (case-insensitive) when goos is "windows" and the
// file exists as a non-directory. SystemRoot is read case-insensitively from
// environ, falling back to WINDIR (also case-insensitive) when SystemRoot is
// unset or empty; when a name appears more than once the last entry wins, as
// in the child's environment. The path is joined with string operations (a
// trailing '\' or '/' of the root dropped) so it does not depend on the host
// path package. It reports false for any other name, another goos, an
// environ without either variable, or a stat miss, so the caller falls back
// to PATH lookup.
func resolveWindowsBuiltInTar(goos, name string, environ []string, stat func(string) (os.FileInfo, error)) (string, bool) {
	if goos != "windows" || !(strings.EqualFold(name, "tar") || strings.EqualFold(name, "tar.exe")) {
		return "", false
	}
	root := environValueFold(environ, "SystemRoot")
	if root == "" {
		root = environValueFold(environ, "WINDIR")
	}
	root = strings.TrimRight(root, `\/`)
	if root == "" {
		return "", false
	}
	bin := root + `\System32\tar.exe`
	info, err := stat(bin)
	if err != nil || info.IsDir() {
		return "", false
	}
	return bin, true
}

// environValueFold is the value of the last environ entry whose name equals
// key case-insensitively, or "" when there is none.
func environValueFold(environ []string, key string) string {
	value := ""
	for _, kv := range environ {
		if name, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, key) {
			value = v
		}
	}
	return value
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
	if len(argv) == 0 || argv[0] == "" {
		return "", refuse("no program")
	}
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
