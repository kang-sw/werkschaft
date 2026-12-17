package wsagent

import (
	"container/list"
	"crypto/sha256"
	"slices"
	"sync"
	"time"
)

const (
	railClosePlanTTL           = 2 * time.Minute
	railClosePlanMaxEntries    = 128
	railClosePlanMaxBytes      = 1 << 20
	railClosePlanEntryOverhead = 512
)

type railCloseLookupError int

const (
	railClosePlanOK railCloseLookupError = iota
	railClosePlanMissing
	railClosePlanExpired
	railClosePlanWrongCaller
	railClosePlanWrongTarget
	railClosePlanConsumed
	railClosePlanIncomplete
)

type railCloseStoredPlan struct {
	key       [32]byte
	caller    [32]byte
	targetID  string
	plan      *railClosePlan
	order     []string
	createdAt time.Time
	expiresAt time.Time
	consumed  bool
	done      bool
	outcome   railCloseOutcome
	size      int
	elem      *list.Element
}

type railClosePlanStore struct {
	mu      sync.Mutex
	entries map[[32]byte]*railCloseStoredPlan
	order   *list.List
	bytes   int
}

type railCloseConsumedPlan struct {
	key    [32]byte
	caller [32]byte
	plan   *railClosePlan
}

func (s *railClosePlanStore) removeLocked(e *railCloseStoredPlan) {
	if e == nil {
		return
	}
	delete(s.entries, e.key)
	if e.elem != nil && s.order != nil {
		s.order.Remove(e.elem)
	}
	s.bytes -= e.size
	if s.bytes < 0 {
		s.bytes = 0
	}
}

func (s *railClosePlanStore) expireFrontLocked(now time.Time) {
	if s.order == nil {
		return
	}
	for {
		front := s.order.Front()
		if front == nil {
			return
		}
		e := front.Value.(*railCloseStoredPlan)
		if now.Before(e.expiresAt) {
			return
		}
		s.removeLocked(e)
	}
}

func railClosePlanSize(plan *railClosePlan) int {
	size := railClosePlanEntryOverhead
	if plan == nil {
		return size
	}
	addNode := func(n railCloseNode) {
		size += len(n.ID) + len(n.Label) + len(n.State) + 16
	}
	size += len(plan.targetID)
	for _, n := range plan.preview.Affected {
		addNode(n)
	}
	for _, n := range plan.preview.Excluded {
		addNode(n)
	}
	addNode(plan.preview.Target)
	size += len(plan.order) * 16
	return size
}

func (s *railClosePlanStore) put(now time.Time, token string, caller [32]byte, plan *railClosePlan) bool {
	if s.entries == nil {
		s.entries = map[[32]byte]*railCloseStoredPlan{}
	}
	if s.order == nil {
		s.order = list.New()
	}
	size := railClosePlanSize(plan)
	if size > railClosePlanMaxBytes {
		return false
	}
	key := sha256.Sum256([]byte(token))
	order := slices.Clone(plan.order)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireFrontLocked(now)
	for len(s.entries) >= railClosePlanMaxEntries || (len(s.entries) > 0 && s.bytes+size > railClosePlanMaxBytes) {
		front := s.order.Front()
		if front == nil {
			break
		}
		s.removeLocked(front.Value.(*railCloseStoredPlan))
	}
	if _, exists := s.entries[key]; exists {
		// A colliding token is practically impossible; refuse rather than
		// replace an outstanding plan.
		return false
	}
	e := &railCloseStoredPlan{
		key:       key,
		caller:    caller,
		targetID:  plan.targetID,
		plan:      plan,
		order:     order,
		createdAt: now,
		expiresAt: now.Add(railClosePlanTTL),
		size:      size,
	}
	e.elem = s.order.PushBack(e)
	s.entries[key] = e
	s.bytes += size
	return true
}

func (s *railClosePlanStore) consume(now time.Time, token string, caller [32]byte, targetID string) (railCloseConsumedPlan, railCloseLookupError) {
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil {
		return railCloseConsumedPlan{}, railClosePlanMissing
	}
	if !now.Before(e.expiresAt) {
		s.removeLocked(e)
		return railCloseConsumedPlan{}, railClosePlanExpired
	}
	if e.caller != caller {
		return railCloseConsumedPlan{}, railClosePlanWrongCaller
	}
	if e.targetID != targetID {
		return railCloseConsumedPlan{}, railClosePlanWrongTarget
	}
	if e.consumed {
		return railCloseConsumedPlan{}, railClosePlanConsumed
	}
	if e.plan == nil || !e.plan.complete {
		return railCloseConsumedPlan{}, railClosePlanIncomplete
	}
	e.consumed = true
	return railCloseConsumedPlan{key: key, caller: caller, plan: e.plan}, railClosePlanOK
}

func (s *railClosePlanStore) recordOutcome(key [32]byte, outcome railCloseOutcome) {
	outcome.Closed = railCloseNonNilStrings(outcome.Closed)
	outcome.Failed = railCloseNonNilStrings(outcome.Failed)
	outcome.Unattempted = railCloseNonNilStrings(outcome.Unattempted)
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil {
		return
	}
	e.outcome = outcome
	e.done = true
}

func (s *railClosePlanStore) outcome(now time.Time, token string, caller [32]byte, targetID string) (railCloseOutcome, railCloseLookupError) {
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil {
		return railCloseOutcome{}, railClosePlanMissing
	}
	if !now.Before(e.expiresAt) {
		s.removeLocked(e)
		return railCloseOutcome{}, railClosePlanExpired
	}
	if e.caller != caller {
		return railCloseOutcome{}, railClosePlanWrongCaller
	}
	if e.targetID != targetID {
		return railCloseOutcome{}, railClosePlanWrongTarget
	}
	if !e.done {
		return railCloseOutcome{Closed: []string{}, Failed: []string{}, Unattempted: slices.Clone(e.order)}, railClosePlanOK
	}
	return railCloseCopyOutcome(e.outcome), railClosePlanOK
}

func railCloseNonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func railCloseCopyOutcome(in railCloseOutcome) railCloseOutcome {
	return railCloseOutcome{
		Closed:            railCloseNonNilStrings(slices.Clone(in.Closed)),
		Failed:            railCloseNonNilStrings(slices.Clone(in.Failed)),
		Unattempted:       railCloseNonNilStrings(slices.Clone(in.Unattempted)),
		PreCascadeFailure: in.PreCascadeFailure,
		Stale:             in.Stale,
	}
}

func (s *railClosePlanStore) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = nil
	s.order = nil
	s.bytes = 0
}
