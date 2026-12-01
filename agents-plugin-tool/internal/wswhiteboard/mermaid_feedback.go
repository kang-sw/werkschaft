package wswhiteboard

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const mermaidFeedbackCap = 256
const mermaidFeedbackTTL = 10 * time.Minute

type mermaidFeedback struct {
	session, panel, entry, message string
	at                             time.Time
	reported                       bool
}
type mermaidFeedbackStore struct {
	mu      sync.Mutex
	entries []mermaidFeedback
}

var browserMermaidFeedback mermaidFeedbackStore

// RecordMermaidError retains a bounded, transient browser diagnostic in RAM.
// Entry IDs identify immutable versions. Reported IDs remain deduplicated until
// expiry; no recovery or persistence is needed for advisory browser feedback.
func RecordMermaidError(session, panel, entry, message string) {
	browserMermaidFeedback.record(session, panel, entry, message, time.Now())
}
func (s *mermaidFeedbackStore) record(session, panel, entry, message string, now time.Time) {
	message = conciseMermaidError(message)
	if session == "" || panel == "" || entry == "" || message == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	if s.entries == nil {
		s.entries = make([]mermaidFeedback, 0, mermaidFeedbackCap)
	}
	for _, e := range s.entries {
		if e.session == session && e.panel == panel && e.entry == entry {
			return
		}
	}
	if len(s.entries) >= mermaidFeedbackCap {
		copy(s.entries, s.entries[1:])
		s.entries = s.entries[:mermaidFeedbackCap-1]
	}
	s.entries = append(s.entries, mermaidFeedback{session: session, panel: panel, entry: entry, message: message, at: now})
}
func (s *mermaidFeedbackStore) prune(now time.Time) {
	kept := s.entries[:0]
	for _, e := range s.entries {
		if now.Sub(e.at) < mermaidFeedbackTTL {
			kept = append(kept, e)
		}
	}
	s.entries = kept
}
func conciseMermaidError(message string) string {
	message, _, _ = strings.Cut(message, "\n")
	message = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message))
	if len(message) > 240 {
		message = message[:240]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	return message
}

// TakeMermaidErrors reports each recent browser error once for this session.
func TakeMermaidErrors(session string) []string {
	return browserMermaidFeedback.take(session, time.Now())
}
func (s *mermaidFeedbackStore) take(session string, now time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	var result []string
	for i := range s.entries {
		e := &s.entries[i]
		if e.session == session && !e.reported {
			result = append(result, fmt.Sprintf("Mermaid %s (%s) failed in the browser: %s; correct the diagram in a new panel version.", e.panel, e.entry, e.message))
			e.reported = true
		}
	}
	return result
}
