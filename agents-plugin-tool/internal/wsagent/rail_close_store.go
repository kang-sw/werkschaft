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
	railClosePlanEntryOverhead = 1024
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
	closed  bool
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
	addStr := func(s string) {
		if s != "" {
			size += len(s) + 8
		}
	}
	addNode := func(n railCloseNode) {
		addStr(n.ID)
		addStr(n.Label)
		addStr(n.State)
		size += 24
	}
	// Account for the preview DTO even though the stored plan drops it: the
	// caller's plan may be arbitrarily large, and refusing/evicting on it is
	// conservative and keeps the bound independent of which fields are retained.
	addNode(plan.preview.Target)
	for _, n := range plan.preview.Affected {
		addNode(n)
	}
	for _, n := range plan.preview.Excluded {
		addNode(n)
	}
	addStr(plan.targetID)
	addStr(plan.miniID)
	sliceCount := len(plan.order) * 4 // order + three outcome partitions
	sliceCount += len(plan.targetOrder) + len(plan.miniOrder) + len(plan.roots)
	size += sliceCount * 24
	for _, id := range plan.order {
		addStr(id)
	}
	for _, id := range plan.targetOrder {
		addStr(id)
	}
	for _, id := range plan.miniOrder {
		addStr(id)
	}
	for _, id := range plan.roots {
		addStr(id)
	}
	for id, node := range plan.nodes {
		addStr(id)
		inc := node.inc
		addStr(inc.kind)
		addStr(inc.closedAt)
		addStr(inc.handedOffAt)
		addStr(inc.parentKind)
		addStr(inc.parentID)
		addStr(inc.backend)
		addStr(inc.profile)
		addStr(inc.label)
		addStr(inc.state)
		size += 96
	}
	for parent, set := range plan.children {
		addStr(parent)
		size += 64
		for cid := range set {
			addStr(cid)
			size += 24
		}
	}
	return size
}

// railCloseStoredCopy drops the caller's preview DTO (including the raw plan
// token) and all runtime pointers; only scalar admission metadata and ordering
// survive in memory.
func railCloseStoredCopy(plan *railClosePlan) *railClosePlan {
	if plan == nil {
		return nil
	}
	cp := &railClosePlan{
		complete:    plan.complete,
		targetID:    plan.targetID,
		managedMini: plan.managedMini,
		miniID:      plan.miniID,
		silent:      plan.silent,
		order:       slices.Clone(plan.order),
		targetOrder: slices.Clone(plan.targetOrder),
		miniOrder:   slices.Clone(plan.miniOrder),
		roots:       slices.Clone(plan.roots),
	}
	if plan.nodes != nil {
		cp.nodes = make(map[string]railClosePlanNode, len(plan.nodes))
		for id, node := range plan.nodes {
			inc := node.inc
			inc.label, inc.state = "", ""
			cp.nodes[id] = railClosePlanNode{inc: inc}
		}
	}
	if plan.children != nil {
		cp.children = make(map[string]map[string]bool, len(plan.children))
		for parent, set := range plan.children {
			if set == nil {
				continue
			}
			cloned := make(map[string]bool, len(set))
			for cid := range set {
				cloned[cid] = true
			}
			cp.children[parent] = cloned
		}
	}
	return cp
}

func (s *railClosePlanStore) put(now time.Time, token string, caller [32]byte, plan *railClosePlan) bool {
	if plan == nil {
		return false
	}
	size := railClosePlanSize(plan)
	if size > railClosePlanMaxBytes {
		return false
	}
	key := sha256.Sum256([]byte(token))
	stored := railCloseStoredCopy(plan)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.entries == nil {
		s.entries = map[[32]byte]*railCloseStoredPlan{}
	}
	if s.order == nil {
		s.order = list.New()
	}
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
		targetID:  stored.targetID,
		plan:      stored,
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
	if s.closed || s.entries == nil {
		return railCloseConsumedPlan{}, railClosePlanMissing
	}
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
	if s.closed || s.entries == nil {
		return
	}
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
	if s.closed || s.entries == nil {
		return railCloseOutcome{}, railClosePlanMissing
	}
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
		// Unsubmitted or in-flight outcomes are unavailable; never fabricate
		// unattempted success.
		return railCloseOutcome{}, railClosePlanMissing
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
	s.closed = true
	s.entries = nil
	s.order = nil
	s.bytes = 0
}
