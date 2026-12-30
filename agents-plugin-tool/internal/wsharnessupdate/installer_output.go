package wsharnessupdate

import (
	"net/url"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// Pending lines are never exposed until complete: a credential or ANSI sequence
// may straddle any Write. Oversized lines are suppressed whole, not truncated
// into fragments that the redactor can no longer recognize.
const installPendingLimit = 16 << 10

type installerOutput struct {
	mu         sync.Mutex
	emit       func(string)
	secrets    []string
	pending    []byte
	escape     byte
	discard    bool
	privateKey bool
	prompt     bool
	network    bool
}

func (o *installerOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, b := range p {
		switch o.escape {
		case 1: // ESC
			switch b {
			case '[':
				o.escape = 2
			case ']', 'P', '^', '_', 'X':
				o.escape = 3
			default:
				if b >= 0x30 && b <= 0x7e {
					o.escape = 0
				}
			}
			continue
		case 2: // CSI
			if b >= 0x40 && b <= 0x7e {
				o.escape = 0
			}
			continue
		case 3: // OSC / control string, through BEL or ST
			if b == 7 {
				o.escape = 0
			} else if b == 27 {
				o.escape = 4
			}
			continue
		case 4:
			if b == '\\' || b == 7 {
				o.escape = 0
			} else if b != 27 {
				o.escape = 3
			}
			continue
		}
		switch {
		case b == 27:
			o.escape = 1
		case b == '\r' || b == '\n':
			o.line(true)
		case b >= 0x20 || b == '\t':
			if !o.discard {
				if len(o.pending) == installPendingLimit {
					o.pending = o.pending[:0]
					o.discard = true
				} else {
					o.pending = append(o.pending, b)
				}
			}
		}
	}
	return len(p), nil
}

func (o *installerOutput) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.line(false)
}

func (o *installerOutput) line(terminated bool) {
	s := strings.ToValidUTF8(string(o.pending), "�")
	o.pending = o.pending[:0]
	if o.discard {
		s = "[installer output line suppressed]"
		o.discard = false
	}
	// PEM bodies span lines; suppress all body lines, not just the header.
	if strings.Contains(s, "-----BEGIN") && strings.Contains(s, "PRIVATE KEY-----") {
		o.privateKey = true
	}
	if o.privateKey {
		if strings.Contains(s, "-----END") && strings.Contains(s, "PRIVATE KEY-----") {
			o.privateKey = false
		}
		s = "[redacted]"
	} else {
		s = wsredact.Secrets(wsredact.Credentials(s, o.secrets...))
	}
	lower := strings.ToLower(s)
	for _, marker := range []string{"interactive prompt", "requires interaction", "non-interactive", "/dev/tty", "input required", "press enter", "press any key", "prompt required", "cannot prompt", "confirmation required", "[y/n]", "stdin is not a tty", "read a response"} {
		o.prompt = o.prompt || strings.Contains(lower, marker)
	}
	for _, marker := range []string{"could not resolve", "failed to connect", "connection refused", "connection timed out", "network is unreachable", "could not establish", "tls handshake", "ssl certificate problem", "unable to download", "failed to download"} {
		o.network = o.network || strings.Contains(lower, marker)
	}
	if terminated {
		s += "\n"
	}
	if s != "" && o.emit != nil {
		o.emit(s)
	}
}

// Also mask sensitive parent values that are deliberately excluded from the
// child environment, and proxy components vendors might echo separately.
func installerSecrets(base, secrets []string) []string {
	secrets = append([]string(nil), secrets...)
	for _, e := range base {
		key, val, ok := strings.Cut(e, "=")
		key = strings.ToLower(key)
		if !ok || val == "" {
			continue
		}
		if strings.Contains(key, "proxy") || strings.Contains(key, "token") ||
			strings.Contains(key, "secret") || strings.Contains(key, "password") ||
			strings.Contains(key, "api_key") || strings.Contains(key, "apikey") ||
			strings.Contains(key, "credential") {
			secrets = append(secrets, val)
		}
		if strings.Contains(key, "proxy") {
			if u, err := url.Parse(val); err == nil && u.User != nil {
				if user := u.User.Username(); user != "" {
					secrets = append(secrets, user)
				}
				if pass, ok := u.User.Password(); ok && pass != "" {
					secrets = append(secrets, pass)
				}
			}
		}
	}
	return secrets
}
