package wslockremote

import (
	"fmt"
	"strings"
)

type RsyncServerArgs struct {
	Sender  bool
	Options []string
	Path    string
}

// ValidateRsyncServerArgv parses a server invocation, never a shell command.
// Only the archive/delete option vocabulary emitted by our controller
// is accepted. GNU rsync's e.<capabilities> suffix is protocol negotiation,
// whereas a separate -e or --rsh would launch another transport.
func ValidateRsyncServerArgv(argv []string) (RsyncServerArgs, error) {
	var out RsyncServerArgs
	reject := func() (RsyncServerArgs, error) {
		return RsyncServerArgs{}, fmt.Errorf("unsupported rsync server argv: %q", argv)
	}
	if len(argv) < 4 || argv[0] != "rsync" || argv[1] != "--server" {
		return reject()
	}
	i := 2
	if argv[i] == "--sender" {
		out.Sender = true
		i++
	}
	for ; i < len(argv)-2; i++ {
		arg := argv[i]
		switch arg {
		case "--dirs", "--delete", "--delete-before", "--delete-during", "--delete-delay", "--delete-after":
		default:
			if !validRsyncCluster(arg) {
				return reject()
			}
		}
		out.Options = append(out.Options, arg)
	}
	if i != len(argv)-2 || argv[i] != "." || argv[i+1] == "" || strings.ContainsAny(argv[i+1], "\x00\r\n") {
		return reject()
	}
	out.Path = argv[i+1]
	// A full-worktree receiver operand is ./ (or .). Keep the wire spelling
	// here; ServeOpen compares its ValidateSyncRoot result against open.path.
	if _, err := ValidateSyncRoot(out.Path); err != nil {
		return reject()
	}
	return out, nil
}
func validRsyncCluster(s string) bool {
	if len(s) < 2 || s[0] != '-' || s[1] == '-' {
		return false
	}
	base := s[1:]
	if idx := strings.IndexByte(base, 'e'); idx >= 0 {
		caps := base[idx+1:]
		base = base[:idx]
		if !strings.HasPrefix(caps, ".") || len(caps) == 1 {
			return false
		}
		for _, c := range caps[1:] {
			if !strings.ContainsRune("iLsfxCIvu", c) {
				return false
			}
		}
	}
	if base == "" {
		return false
	}
	for _, c := range base {
		if !strings.ContainsRune("logDtprv", c) {
			return false
		}
	}
	return true
}
