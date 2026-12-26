package wsredact

import "time"

const (
	// RuleLiveToken identifies an exact credential match in audit metadata.
	RuleLiveToken = "live_token"

	// LiveTokenSize counts bytes in the lowercase hex wire representation.
	LiveTokenSize = 64
)

// LiveLookup loads the runner's current immutable snapshot. A nil callback
// or nil result leaves the caller's existing redaction policy unchanged.
type LiveLookup func() *LiveTokens

// LiveTokens tracks exact values. A zero deadline denotes an active token.
// Consult the clock on reads so an idle runner still expires revoked tokens.
type LiveTokens struct {
	expires map[string]time.Time
	now     func() time.Time
}

func (lookup LiveLookup) snapshot() *LiveTokens {
	if lookup == nil {
		return nil
	}
	return lookup()
}

// Enabled reports whether a read might need context outside its byte window.
func (lookup LiveLookup) Enabled() bool {
	s := lookup.snapshot()
	return s != nil && len(s.expires) != 0
}
