package execjob

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// thinSSHLockNotice is the non-blocking advisory for a local exec.locked
// launch whose payload is a plain ssh client. Holding the local lock slot
// while waiting on remote-only work blocks local heavy jobs without
// protecting the remote host, so the launch still runs but the caller is
// told to prefer exec.shell/exec.run (or a remote detach / profile).
const thinSSHLockNotice = "wslock: local exec.locked invoked with a plain ssh client; holding a local lock slot while waiting on remote-only work blocks local builds and tests without protecting the remote host. Use exec.shell or exec.run (or detach remotely) for thin SSH waits, or pass a configured profile in exec.lock_profiles for managed remote offload."

// thinSSHPayloadNotice reports thinSSHLockNotice when a local (profile-less,
// non-hold) hosted launch payload is a plain ssh client, without probing
// the filesystem or starting a process. It follows the pure-advisory
// precedent of wslock.BreakawayPayloadNotice.
//
// Detection is deliberately high-precision: a direct argv payload matches
// only when argv[0]'s basename is exactly ssh or ssh.exe, and a shell
// payload matches only when its first command word (after leading blank or
// comment lines, KEY=VAL assignments, and an exec/command prefix) is ssh
// or ssh.exe, the first logical line carries no top-level &&, ||, or ;
// chain, and no later executable line follows the first command. Heredoc
// bodies declared on the first line are not inspected, but a local command
// after the heredoc terminator suppresses the advisory like any other
// later line. Compound scripts and substrings such as core.sshCommand=ssh
// never match.
func thinSSHPayloadNotice(profile, mode string, argv []string, command string) string {
	if profile != "" || mode == wslockremote.ModeHold {
		return ""
	}
	if strings.TrimSpace(command) != "" {
		if thinSSHShellIsPlainSSH(command) {
			return thinSSHLockNotice
		}
		return ""
	}
	if len(argv) > 0 && thinSSHIsProgram(argv[0]) {
		return thinSSHLockNotice
	}
	return ""
}

// thinSSHIsProgram reports whether name's basename, normalized across
// Windows and POSIX separators, is exactly ssh or ssh.exe.
func thinSSHIsProgram(name string) bool {
	base := strings.ToLower(strings.TrimSpace(name))
	base = strings.ReplaceAll(base, `\`, "/")
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.Trim(base, `"'`)
	switch base {
	case "ssh", "ssh.exe":
		return true
	}
	return false
}

// thinSSHShellIsPlainSSH inspects a shell command: the first logical line
// must be a plain ssh invocation, heredoc bodies declared on that line are
// skipped, and no executable line may remain afterward.
func thinSSHShellIsPlainSSH(command string) bool {
	lines := strings.Split(command, "\n")
	start := -1
	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		start = i
		break
	}
	if start < 0 {
		return false
	}
	line, next := thinSSHLogicalLine(lines, start)
	if strings.TrimSpace(line) == "" || thinSSHHasTopLevelSeparator(line) || !thinSSHLeadingIsSSH(line) {
		return false
	}
	for _, delim := range thinSSHHeredocDelimiters(line) {
		found := false
		for next < len(lines) {
			text := strings.TrimSpace(strings.TrimSuffix(lines[next], "\r"))
			next++
			if text == delim {
				found = true
				break
			}
		}
		if !found {
			// The heredoc body runs to end of command; nothing follows it.
			return true
		}
	}
	for ; next < len(lines); next++ {
		trimmed := strings.TrimSpace(lines[next])
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return false
		}
	}
	return true
}

// thinSSHLeadingIsSSH reports whether the first command word of the line,
// after optional KEY=VAL assignments and an exec/command prefix, is ssh.
func thinSSHLeadingIsSSH(line string) bool {
	rest := strings.TrimLeft(line, " \t\r\n")
	for {
		word, next := thinSSHShellWord(rest)
		if word == "" {
			return false
		}
		if thinSSHIsEnvAssignment(word) {
			rest = strings.TrimLeft(rest[next:], " \t\r\n")
			if rest == "" {
				return false
			}
			continue
		}
		switch strings.Trim(word, `"'`) {
		case "exec", "command":
			rest = strings.TrimLeft(rest[next:], " \t\r\n")
			if rest == "" {
				return false
			}
			continue
		}
		return thinSSHIsProgram(word)
	}
}

// thinSSHLogicalLine returns the logical line starting at lines[start]
// plus the index of the first unconsumed line. Backslash-newline
// continuations and lines joined by a still-open single or double quote
// belong to the same command; later lines are separate commands.
func thinSSHLogicalLine(lines []string, start int) (string, int) {
	logical := strings.TrimSuffix(lines[start], "\r")
	next := start + 1
	for next < len(lines) {
		trimmedRight := strings.TrimRight(logical, " \t")
		switch {
		case strings.HasSuffix(trimmedRight, `\`) && !strings.HasSuffix(trimmedRight, `\\`):
			logical = strings.TrimSuffix(trimmedRight, `\`) + strings.TrimSuffix(lines[next], "\r")
		case thinSSHQuoteOpen(logical):
			logical += "\n" + strings.TrimSuffix(lines[next], "\r")
		default:
			return logical, next
		}
		next++
	}
	return logical, next
}

// thinSSHQuoteOpen reports whether scanning s ends inside a single or
// double quote (a trailing comment does not open a quote).
func thinSSHQuoteOpen(s string) bool {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'':
			if !inDouble {
				inSingle = true
			}
		case '"':
			inDouble = !inDouble
		case '#':
			if !inDouble && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t' || s[i-1] == '\n') {
				return inSingle || inDouble
			}
		}
	}
	return inSingle || inDouble
}

// thinSSHHeredocDelimiters lists, in order, the heredoc terminators
// declared by << operators outside quotes on one logical line. Herestrings
// (<<<) declare no body lines and are skipped.
func thinSSHHeredocDelimiters(line string) []string {
	var delims []string
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'':
			if !inDouble {
				inSingle = true
			}
		case '"':
			inDouble = !inDouble
		case '#':
			if !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == '\n') {
				return delims
			}
		case '<':
			if inDouble || i+1 >= len(line) || line[i+1] != '<' {
				continue
			}
			j := i + 2
			if j < len(line) && line[j] == '<' {
				i = j
				continue
			}
			if j < len(line) && line[j] == '-' {
				j++
			}
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j >= len(line) {
				i = j - 1
				continue
			}
			if line[j] == '\'' || line[j] == '"' {
				quote := line[j]
				j++
				wordStart := j
				for j < len(line) && line[j] != quote {
					j++
				}
				if wordStart < j {
					delims = append(delims, line[wordStart:j])
				}
				i = j
				continue
			}
			wordStart := j
			for j < len(line) && !strings.ContainsRune(" \t\r\n;&|()<>", rune(line[j])) {
				j++
			}
			if wordStart < j {
				delims = append(delims, line[wordStart:j])
			}
			i = j - 1
		}
	}
	return delims
}

// thinSSHHasTopLevelSeparator reports whether the line chains commands
// with a top-level &&, ||, or ; outside quotes (a trailing comment does
// not count). Precision wins over coverage: any such chain suppresses
// the advisory even when the first segment is ssh.
func thinSSHHasTopLevelSeparator(line string) bool {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'':
			if !inDouble {
				inSingle = true
			}
		case '"':
			inDouble = !inDouble
		case ';':
			if !inDouble {
				return true
			}
		case '&':
			if !inDouble && i+1 < len(line) && line[i+1] == '&' {
				return true
			}
		case '|':
			if !inDouble && i+1 < len(line) && line[i+1] == '|' {
				return true
			}
		case '#':
			if !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == '\n') {
				return false
			}
		}
	}
	return false
}

// thinSSHShellWord reads one shell word from the start of s: characters up
// to the first unquoted space or tab, honoring single/double quotes and
// backslash escapes. It returns the raw word and the offset just past it.
func thinSSHShellWord(s string) (string, int) {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'':
			if !inDouble {
				inSingle = true
			}
		case '"':
			inDouble = !inDouble
		case ' ', '\t':
			if !inDouble {
				return s[:i], i
			}
		}
	}
	return s, len(s)
}

// thinSSHIsEnvAssignment reports whether word is a KEY=VAL shell assignment
// with a plain identifier key.
func thinSSHIsEnvAssignment(word string) bool {
	i := strings.Index(word, "=")
	if i <= 0 {
		return false
	}
	for j := 0; j < i; j++ {
		c := word[j]
		switch {
		case c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z'):
		case j > 0 && '0' <= c && c <= '9':
		default:
			return false
		}
	}
	return true
}
