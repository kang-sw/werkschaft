package mcp

import (
	"container/heap"
	"context"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// The standalone fallback shares grants across connections without opening SQLite.
var processGeneratedPathTokens memoryGeneratedPathStore
var _ generatedPathTokenStore = (*memoryGeneratedPathStore)(nil)

type memoryGeneratedPathStore struct {
	mu       sync.Mutex
	now      func() time.Time
	sessions map[string]map[string]*memoryGeneratedPath
	expiry   memoryGeneratedPathHeap
}
type memoryGeneratedPath struct {
	key              wsmeta.GeneratedPathKey
	grant            wsmeta.GeneratedPathGrant
	created, expires int64
	consumed         bool
	index            int
}
type memoryGeneratedPathHeap []*memoryGeneratedPath

func (h memoryGeneratedPathHeap) Len() int { return len(h) }

func (h memoryGeneratedPathHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	if a.expires != b.expires {
		return a.expires < b.expires
	}
	if a.key.SessionKey != b.key.SessionKey {
		return a.key.SessionKey < b.key.SessionKey
	}
	return a.key.Path < b.key.Path
}

func (h memoryGeneratedPathHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *memoryGeneratedPathHeap) Push(v any) {
	n := v.(*memoryGeneratedPath)
	n.index = len(*h)
	*h = append(*h, n)
}

func (h *memoryGeneratedPathHeap) Pop() any {
	old := *h
	n := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	n.index = -1
	return n
}

func (s *memoryGeneratedPathStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// remove unlinks both indexes, including the last entry's session bucket.
func (s *memoryGeneratedPathStore) remove(n *memoryGeneratedPath) {
	heap.Remove(&s.expiry, n.index)
	session := s.sessions[n.key.SessionKey]
	delete(session, n.key.Path)
	if len(session) == 0 {
		delete(s.sessions, n.key.SessionKey)
	}
}

func (s *memoryGeneratedPathStore) GrantGeneratedPaths(ctx context.Context, sessionKey string, grants []wsmeta.GeneratedPathGrant) ([]wsmeta.GeneratedPathKey, error) {
	selected := make([]wsmeta.GeneratedPathGrant, 0, wsmeta.MaxGeneratedPathGrantsPerSession)
	seen := make(map[string]bool, wsmeta.MaxGeneratedPathGrantsPerSession)
	for i := len(grants) - 1; i >= 0 && len(selected) < wsmeta.MaxGeneratedPathGrantsPerSession; i-- {
		g := grants[i]
		if g.Valid() && !seen[g.Path] {
			selected = append(selected, g)
			seen[g.Path] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := s.clock()
	nowNano := now.UnixNano()
	if s.sessions == nil {
		s.sessions = make(map[string]map[string]*memoryGeneratedPath)
	}
	for i := len(selected) - 1; i >= 0; i-- {
		g := selected[i]
		if old := s.sessions[sessionKey][g.Path]; old != nil {
			s.remove(old)
		}
		session := s.sessions[sessionKey]
		if session == nil {
			session = make(map[string]*memoryGeneratedPath)
			s.sessions[sessionKey] = session
		}
		n := &memoryGeneratedPath{key: wsmeta.GeneratedPathKey{SessionKey: sessionKey, Path: g.Path}, grant: g,
			created: nowNano + int64(len(selected)-1-i), expires: now.Add(wsmeta.GeneratedPathGrantTTL).UnixNano()}
		session[g.Path] = n
		heap.Push(&s.expiry, n)
	}
	var removed []wsmeta.GeneratedPathKey
	expiredEvicted := 0
	session := s.sessions[sessionKey]
	if excess := len(session) - wsmeta.MaxGeneratedPathGrantsPerSession; excess > 0 {
		// Only this session is inspected; even during upsert it holds at most 128 entries.
		candidates := make([]*memoryGeneratedPath, 0, len(session))
		for _, n := range session {
			candidates = append(candidates, n)
		}
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.consumed != b.consumed {
				return a.consumed
			}
			if a.created != b.created {
				return a.created < b.created
			}
			return a.key.Path < b.key.Path
		})
		for _, victim := range candidates[:excess] {
			removed = append(removed, victim.key)
			if victim.expires <= nowNano {
				expiredEvicted++
			}
			s.remove(victim)
		}
	}
	// Share the per-grant expiry ceiling across cap eviction and TTL pruning
	// while keeping live 64-cap evictions outside the expiry budget.
	pruneBudget := wsmeta.GeneratedPathGrantPruneBatch - expiredEvicted
	for i := 0; i < pruneBudget && len(s.expiry) > 0 && s.expiry[0].expires <= nowNano; i++ {
		n := s.expiry[0]
		removed = append(removed, n.key)
		s.remove(n)
	}
	return removed, nil
}

func (s *memoryGeneratedPathStore) ConsumeGeneratedPath(ctx context.Context, key wsmeta.GeneratedPathKey) (wsmeta.GeneratedPathGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return wsmeta.GeneratedPathGrant{}, err
	}
	n := s.sessions[key.SessionKey][key.Path]
	if n == nil || n.expires <= s.clock().UnixNano() {
		return wsmeta.GeneratedPathGrant{}, wsmeta.ErrGeneratedPathMissing
	}
	if n.consumed {
		return wsmeta.GeneratedPathGrant{}, wsmeta.ErrGeneratedPathConsumed
	}
	n.consumed = true
	return n.grant, nil
}
