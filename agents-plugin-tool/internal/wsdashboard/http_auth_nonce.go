package wsdashboard

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
	"time"
)

const (
	// httpAuthNonceMax bounds outstanding nonces of every action; minting
	// past it evicts the oldest, so an abandoned form never pins memory.
	httpAuthNonceMax = 32
	// httpAuthNonceTTL is how long the owner may take to fill one form.
	httpAuthNonceTTL = 10 * time.Minute
	httpAuthNonceLen = 24
)

// httpAuthNonceAction separates the owner's writes: a nonce minted for one
// action never authorizes another.
type httpAuthNonceAction uint8

const (
	// httpAuthNonceRegistration covers save, delete, reject, and sign-in.
	httpAuthNonceRegistration httpAuthNonceAction = iota
	httpAuthNonceDelegation
	httpAuthNonceApproval
)

// httpAuthNonceIntent is what one nonce authorizes. A registration nonce is a
// decision on one owner request (RequestID set), or a save or delete of one
// stored slot (SlotID set), or a new slot (both empty). Requester and Target
// come from the trusted request record; Generation is the target slot's
// generation when the nonce was minted (0 for a new or missing slot). A
// delegation nonce binds SlotID at Generation, LinkedGeneration (a linked
// slot's key generation) and Change, and an approval nonce binds ApprovalID.
type httpAuthNonceIntent struct {
	Action     httpAuthNonceAction
	ApprovalID string
	Change     uint64
	RequestID  string
	SlotID     string
	Requester  string
	Target     string
	Generation uint64

	LinkedGeneration uint64
}

type httpAuthNonce struct {
	value   []byte
	intent  httpAuthNonceIntent
	expires time.Time
}

// httpAuthNonceStore is the in-memory, bounded, single-use nonce set behind
// the owner's forms and decisions. Nonces never persist: a daemon restart
// invalidates every open form, which must then mint a fresh nonce.
type httpAuthNonceStore struct {
	mu      sync.Mutex
	entries []httpAuthNonce
	// now and read are test seams.
	now  func() time.Time
	read func([]byte) (int, error)
}

func (s *httpAuthNonceStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// mint returns a fresh nonce bound to intent, or "" when no randomness is
// available.
func (s *httpAuthNonceStore) mint(intent httpAuthNonceIntent) string {
	buf := make([]byte, httpAuthNonceLen)
	read := s.read
	if read == nil {
		read = rand.Read
	}
	if n, err := read(buf); err != nil || n != len(buf) {
		return ""
	}
	value := hex.EncodeToString(buf)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	s.evictExpiredLocked(now)
	if len(s.entries) >= httpAuthNonceMax {
		s.entries = append(s.entries[:0], s.entries[len(s.entries)-httpAuthNonceMax+1:]...)
	}
	s.entries = append(s.entries, httpAuthNonce{value: []byte(value), intent: intent, expires: now.Add(httpAuthNonceTTL)})
	return value
}

// consume removes and returns the live entry matching value. Every entry is
// compared in constant time, and a matched nonce is spent whatever the
// caller then decides, so any retry needs a fresh nonce.
func (s *httpAuthNonceStore) consume(value string) (httpAuthNonceIntent, bool) {
	if len(value) != 2*httpAuthNonceLen {
		return httpAuthNonceIntent{}, false
	}
	given := []byte(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictExpiredLocked(s.clock())
	hit := -1
	for i := range s.entries {
		if subtle.ConstantTimeCompare(s.entries[i].value, given) == 1 {
			hit = i
		}
	}
	if hit < 0 {
		return httpAuthNonceIntent{}, false
	}
	intent := s.entries[hit].intent
	s.entries = append(s.entries[:hit], s.entries[hit+1:]...)
	return intent, true
}

func (s *httpAuthNonceStore) evictExpiredLocked(now time.Time) {
	kept := s.entries[:0]
	for _, e := range s.entries {
		if now.Before(e.expires) {
			kept = append(kept, e)
		}
	}
	clear(s.entries[len(kept):])
	s.entries = kept
}
