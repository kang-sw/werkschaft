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
// or ssh.exe and the first logical line carries no top-level &&, ||, or ;
// chain. Compound scripts and substrings such as core.sshCommand=ssh
// never match; the heredoc body after a plain ssh first line is not
// inspected.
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

// thinSSHShellIsPlainSSH inspects the first logical line of a shell command.
func thinSSHShellIsPlainSSH(command string) bool {
	line := thinSSHFirstLine(command)
	if line == "" || thinSSHHasTopLevelSeparator(line) {
		return false
	}
	rest := strings.TrimLeft(line, " \t")
	for {
		word, next := thinSSHShellWord(rest)
		if word == "" {
			return false
		}
		if thinSSHIsEnvAssignment(word) {
			rest = strings.TrimLeft(rest[next:], " \t")
			if rest == "" {
				return false
			}
			continue
		}
		switch strings.Trim(word, `"'`) {
		case "exec", "command":
			rest = strings.TrimLeft(rest[next:], " \t")
			if rest == "" {
				return false
			}
			continue
		}
		return thinSSHIsProgram(word)
	}
}

// thinSSHFirstLine returns the first non-blank, non-comment logical line,
// joining backslash-newline continuations. Later lines (including a
// heredoc body) are not inspected, so a plain ssh heredoc invocation
// matches on its first line alone.
func thinSSHFirstLine(command string) string {
	lines := strings.Split(command, "\n")
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		logical := line
		for i+1 < len(lines) {
			trimmedRight := strings.TrimRight(logical, " \t")
			if !strings.HasSuffix(trimmedRight, `\`) || strings.HasSuffix(trimmedRight, `\\`) {
				break
			}
			i++
			logical = strings.TrimSuffix(trimmedRight, `\`) + strings.TrimSuffix(lines[i], "\r")
		}
		return logical
	}
	return ""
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
			if !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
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
