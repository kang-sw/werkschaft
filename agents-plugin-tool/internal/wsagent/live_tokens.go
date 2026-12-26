package wsagent

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// live_tokens.go publishes the runner's bearer values for exact-value
// redaction: capability tokens (Runner.tokens), hosted ws-mcp session tokens
// (Runner.mcpTokens, parked and staged entries included) and the persisted
// session tokens awaiting startup recovery (Runner.mcpPending).
//
// Code that adds or deletes a key of those maps calls touchLiveTokenLocked for
// it and publishLiveTokensLocked before it releases r.mu, so a token is in the
// snapshot before anything outside the runner can hold it.

const (
	// liveTokenRetention is how long a revoked token stays masked, for output
	// that arrives after the revocation.
	liveTokenRetention = 10 * time.Minute
	// maxRetiredLiveTokens caps the revoked tokens kept; the oldest go first.
	maxRetiredLiveTokens = 1024
	// maxIdleTouchedTokens caps the touched buffer kept between publications,
	// so a startup batch does not leave a large one behind.
	maxIdleTouchedTokens = 64
)

type retiredLiveToken struct {
	value   string
	expires time.Time
}

// liveTokenState is the published snapshot and what the next one is built
// from. Everything but snapshot is guarded by Runner.mu.
type liveTokenState struct {
	snapshot atomic.Pointer[wsredact.LiveTokens]
	// touched are the tokens whose map entries changed since the last
	// publication.
	touched []string
	// active are the snapshot's active tokens.
	active map[string]struct{}
	// retired are the revoked tokens, oldest first and never also active.
	retired []retiredLiveToken
}

// LiveTokens is the current snapshot of the runner's bearer values, nil before
// the first one. It takes no lock; pass the method value as a
// wsredact.LiveLookup.
func (r *Runner) LiveTokens() *wsredact.LiveTokens {
	if r == nil {
		return nil
	}
	return r.liveTokens.snapshot.Load()
}

// touchLiveTokenLocked notes that token entered or left one of the token maps;
// r.mu is held.
func (r *Runner) touchLiveTokenLocked(token string) {
	r.liveTokens.touched = append(r.liveTokens.touched, token)
}

// publishLiveTokensLocked publishes a new snapshot when a touched token became
// active or was revoked; r.mu is held. Only the maps' state now counts, so a
// token that moved between them changes nothing.
func (r *Runner) publishLiveTokensLocked() {
	s := &r.liveTokens
	if len(s.touched) == 0 {
		return
	}
	now, changed := r.now(), false
	for _, token := range s.touched {
		_, was := s.active[token]
		is := r.liveTokenActiveLocked(token)
		if is == was {
			continue
		}
		changed = true
		if !is {
			delete(s.active, token)
			s.retired = append(s.retired, retiredLiveToken{token, now.Add(liveTokenRetention)})
			continue
		}
		if s.active == nil {
			s.active = map[string]struct{}{}
		}
		s.active[token] = struct{}{}
		// A recovery that was given up can still restore its token later.
		s.retired = slices.DeleteFunc(s.retired, func(t retiredLiveToken) bool { return t.value == token })
	}
	clear(s.touched)
	s.touched = s.touched[:0]
	if cap(s.touched) > maxIdleTouchedTokens {
		s.touched = nil
	}
	if !changed {
		return
	}
	drop := max(0, len(s.retired)-maxRetiredLiveTokens)
	for drop < len(s.retired) && !now.Before(s.retired[drop].expires) {
		drop++
	}
	s.retired = slices.Delete(s.retired, 0, drop)
	if cap(s.retired) > 2*maxRetiredLiveTokens {
		// A large batch was revoked at once; keep only what the cap allows.
		s.retired = append(make([]retiredLiveToken, 0, len(s.retired)), s.retired...)
	}
	active := make([]string, 0, len(s.active))
	for token := range s.active {
		active = append(active, token)
	}
	retired := make(map[string]time.Time, len(s.retired))
	for _, t := range s.retired {
		retired[t.value] = t.expires
	}
	s.snapshot.Store(wsredact.NewLiveTokens(active, retired, r.opts.Now))
}

// liveTokenActiveLocked reports whether token is in any of the token maps.
func (r *Runner) liveTokenActiveLocked(token string) bool {
	if _, ok := r.tokens[token]; ok {
		return true
	}
	if _, ok := r.mcpTokens[token]; ok {
		return true
	}
	_, ok := r.mcpPending[token]
	return ok
}
