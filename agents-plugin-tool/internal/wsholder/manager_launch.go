package wsholder

import (
	"encoding/json"
	"errors"
	"time"
)

// LaunchSpec is one holder start.
type LaunchSpec struct {
	// Session is a JSON object the holder records in its descriptor, nil
	// for none.
	Session json.RawMessage
	// RingBytes is the retained size of this holder's output ring; zero is
	// Options.RingBytes.
	RingBytes int
	// RingCeilingBytes caps the ring with output waiting to be sent. Zero
	// keeps the ring fixed at its retained size.
	RingCeilingBytes int
	// RingSkip is a regular expression (the syntax Go and Python share):
	// the pipe child's whole stdout lines it matches from their start stay
	// out of the ring, so they take no sequence and reach no client. Empty
	// keeps every line.
	RingSkip string
	// RingPulse is a content-free line emitted at a bounded rate while
	// RingSkip drops matching lines. Empty emits nothing.
	RingPulse string
	// ExitCopy is a file that also receives the holder's exit record (the
	// exit.json object) when the holder exits gracefully. It belongs
	// outside the holder directory: the generic cleanup removes that
	// directory and never touches this file, so a terminal status survives
	// a daemon that consumes and discards exit.json. The caller owns and
	// removes it. Empty writes no copy.
	ExitCopy string
}

// ErrLegacyLaunchDisabled refuses all new Python holders. Retained holders
// remain discoverable and drain through the v1 client.
var ErrLegacyLaunchDisabled = errors.New("new legacy Python holders are disabled")

// Launch is retained for source compatibility and always refuses new holders.
func (m *Manager) Launch(session json.RawMessage) (string, error) {
	return "", ErrLegacyLaunchDisabled
}

// LaunchWith is retained for source compatibility and always refuses new holders.
func (m *Manager) LaunchWith(spec LaunchSpec) (string, error) {
	return "", ErrLegacyLaunchDisabled
}

// PruneScripts removes the staged scripts that no live holder's descriptor
// names. Run calls it once after its first scan.
func (m *Manager) PruneScripts() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	keep := map[string]bool{}
	m.mu.Lock()
	if m.incomplete {
		m.mu.Unlock()
		return
	}
	for _, e := range m.entries {
		if e.desc.ScriptHash != "" {
			keep[e.desc.ScriptHash] = true
		}
	}
	m.mu.Unlock()
	pruneStagedScripts(m.opts.Dir, keep, time.Now())
}
