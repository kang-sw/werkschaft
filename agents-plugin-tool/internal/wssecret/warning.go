package wssecret

import (
	"fmt"
	"io"
	"os"
	"sync"
)

// warnState is the process-wide degraded-keyring log-once state. Its mutex is
// never held while a keyring lock is taken or while the writer runs.
var warnState struct {
	mu     sync.Mutex
	w      io.Writer // nil selects os.Stderr
	logged bool
}

// SetWarningWriter installs w as the destination of the once-per-process
// degraded-keyring warning (nil selects stderr) and returns a closure that
// restores the previous destination. Call it before opening the keyring. The
// writer is invoked outside every wssecret lock, possibly from any goroutine.
func SetWarningWriter(w io.Writer) func() {
	warnState.mu.Lock()
	prev := warnState.w
	warnState.w = w
	warnState.mu.Unlock()
	return func() {
		warnState.mu.Lock()
		warnState.w = prev
		warnState.mu.Unlock()
	}
}

// logDegraded writes Warning() once per process the first time a loaded or
// minted keyring is degraded. It must be called without k.mu held. The text
// carries the keyring path only, never key material or machine identity.
func (k *Keyring) logDegraded() {
	msg := k.Warning()
	if msg == "" {
		return
	}
	warnState.mu.Lock()
	if warnState.logged {
		warnState.mu.Unlock()
		return
	}
	warnState.logged = true
	w := warnState.w
	warnState.mu.Unlock()
	if w == nil {
		w = os.Stderr
	}
	_, _ = fmt.Fprintln(w, msg)
}

// resetWarningForTest clears the log-once state and writer.
func resetWarningForTest() {
	warnState.mu.Lock()
	warnState.logged = false
	warnState.w = nil
	warnState.mu.Unlock()
}
