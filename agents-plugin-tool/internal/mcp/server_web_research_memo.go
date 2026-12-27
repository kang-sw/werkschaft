package mcp

import (
	"sync"
	"sync/atomic"
	"time"
)

// Config writers invalidate all daemon servers without changing persisted data.
// The prepare.mode memo follows the same generation.
var webResearchConfigGeneration atomic.Uint64

type webResearchMemoKey struct {
	backend, bypass, researchOnly             bool
	role, recordRole, provider, session, root string
}
type webResearchMemo struct {
	mu         sync.Mutex
	now        func() time.Time
	resolved   func()
	valid      bool
	key        webResearchMemoKey
	generation uint64
	at         time.Time
	allowed    bool
}

func (s *Server) memoWebResearchTools(entry sessionEntry) bool {
	key := webResearchMemoKey{backend: s.webResearchBackend(), bypass: s.codeModeBypassEntry(entry), role: entry.companionRole, session: s.webResearchSessionKey(), root: entry.root}
	if key.root == "" {
		key.root = s.root
	}
	if s.recordReader != nil {
		if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok {
			key.researchOnly, key.recordRole, key.provider = rec.WebResearchOnly, rec.CompanionRole, rec.Provider
		}
	}
	m := &s.webResearchMemo
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.now != nil {
		now = m.now()
	}
	generation := webResearchConfigGeneration.Load()
	if s.webResearchMemoEnabled && m.valid && m.key == key && m.generation == generation && now.Sub(m.at) >= 0 && now.Sub(m.at) < time.Second {
		return m.allowed
	}
	if m.resolved != nil {
		m.resolved()
	}
	allowed := s.resolveWebResearchTools(entry)
	m.key, m.generation, m.at, m.allowed, m.valid = key, generation, now, allowed, true
	return allowed
}
