package wsfspipe

import (
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

const outputMarker = "\n[output truncated]\n"

var errOutputLimit = errors.New("output_limit")

// The two writers share one lock and byte counter, including the final marker.
type pipeOutput struct {
	mu          sync.Mutex
	inv         *invocation
	out, errOut []byte
	truncated   bool
}

type outputWriter struct {
	output *pipeOutput
	stderr bool
}

func (w outputWriter) Write(p []byte) (int, error) {
	o := w.output
	o.mu.Lock()
	room := MaxOutput - len(o.out) - len(o.errOut)
	n := min(len(p), room)
	if w.stderr {
		o.errOut = append(o.errOut, p[:n]...)
	} else {
		o.out = append(o.out, p[:n]...)
	}
	overflow := n < len(p)
	if overflow {
		o.truncated = true
	}
	o.mu.Unlock()
	if overflow {
		o.inv.Fail(reasonOutputLimit)
		return n, errOutputLimit
	}
	return n, nil
}

func (o *pipeOutput) snapshot() (string, string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// JSON replaces malformed UTF-8. Do that here so its expansion cannot make
	// the combined final strings exceed the byte budget.
	out := strings.ToValidUTF8(string(o.out), "\ufffd")
	errOut := strings.ToValidUTF8(string(o.errOut), "\ufffd")
	truncated := o.truncated || len(out)+len(errOut) > MaxOutput
	if truncated {
		excess := len(out) + len(errOut) + len(outputMarker) - MaxOutput
		if excess > 0 {
			n := min(excess, len(errOut))
			errOut = utf8Prefix(errOut, len(errOut)-n)
			excess = len(out) + len(errOut) + len(outputMarker) - MaxOutput
			if excess > 0 {
				out = utf8Prefix(out, len(out)-excess)
			}
		}
		errOut += outputMarker
	}
	return out, errOut, truncated
}

func utf8Prefix(s string, n int) string {
	n = max(0, min(n, len(s)))
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
