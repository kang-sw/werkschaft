package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"
)

type railCloseIncarnation struct {
	kind        string // live, parked, closed, missing
	conv        *conv
	gen         uint64
	open        bool
	silent      bool
	closedAt    string
	handedOffAt string
	openGen     uint64
	parked      bool
	parent      *ParentRef
	backend     string
	profile     string
	label       string
	state       string
	hasRecord   bool
}

type railClosePlan struct {
	preview     railClosePreview
	complete    bool
	targetID    string
	managedMini bool
	miniID      string
	silent      bool
	order       []string
	targetOrder []string
	miniOrder   []string
	nodes       map[string]railClosePlanNode
	children    map[string]map[string]bool
	roots       []string
}

type railClosePlanNode struct {
	inc railCloseIncarnation
}

type railCloseRaw struct {
	live      bool
	conv      *conv
	gen       uint64
	parked    bool
	hasRec    bool
	rec       Record
	stateHint string
	missing   bool
}

func copyParentRef(p *ParentRef) *ParentRef {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func (r *Runner) railCloseRawLocked(id string) railCloseRaw {
	if c := r.convs[id]; c != nil {
		return railCloseRaw{live: true, conv: c, gen: r.convGen[id]}
	}
	if rec, ok := r.closedRecordLocked(id); ok {
		hint := ""
		if s, ok := r.closedIndex[id]; ok && !r.parked[id] {
			hint = s.state.Status
		}
		return railCloseRaw{hasRec: true, rec: rec, parked: r.parked[id], gen: r.convGen[id], stateHint: hint}
	}
	return railCloseRaw{missing: true}
}

func railCloseLiveMeta(c *conv, rawGen uint64) railCloseIncarnation {
	c.mu.Lock()
	rec := c.rec
	parent := copyParentRef(rec.Parent)
	backend, profile, label := rec.Backend, rec.Profile, rec.Label
	closed, parkedOut := c.closed, c.parkedOut
	silent, turn := c.silent != nil, c.turn
	closedAt, handedOffAt, openGen := rec.ClosedAt, rec.HandedOffAt, rec.OpenGen
	open := !closed && !parkedOut && closedAt == "" && !rec.handedOff()
	c.mu.Unlock()
	state := StatusIdle
	if turn {
		state = StatusRunning
	}
	if closed || parkedOut || closedAt != "" || rec.handedOff() {
		state = StatusClosed
		if closedAt == "" && rec.handedOff() {
			state = StatusHandedOff
		}
	}
	if label == "" {
		label = c.id
	}
	return railCloseIncarnation{
		kind: "live", conv: c, gen: rawGen, open: open, silent: silent,
		closedAt: closedAt, handedOffAt: handedOffAt, openGen: openGen,
		parent: parent, backend: backend, profile: profile, label: label, state: state,
		hasRecord: true,
	}
}

func railCloseRecordMeta(raw railCloseRaw) railCloseIncarnation {
	rec := raw.rec
	label := rec.Label
	if label == "" {
		label = rec.ReplyID
	}
	state := raw.stateHint
	if raw.parked {
		if rec.ClosedAt == "" && !rec.handedOff() {
			return railCloseIncarnation{
				kind: "parked", gen: raw.gen, open: true, parked: true,
				closedAt: rec.ClosedAt, handedOffAt: rec.HandedOffAt, openGen: rec.OpenGen,
				parent: copyParentRef(rec.Parent), backend: rec.Backend, profile: rec.Profile,
				label: label, state: "parked", hasRecord: true,
			}
		}
		if rec.ClosedAt != "" {
			state = StatusClosed
		} else if rec.handedOff() {
			state = StatusHandedOff
		} else {
			state = StatusClosed
		}
		return railCloseIncarnation{
			kind: "closed", gen: raw.gen, open: false, parked: true,
			closedAt: rec.ClosedAt, handedOffAt: rec.HandedOffAt, openGen: rec.OpenGen,
			parent: copyParentRef(rec.Parent), backend: rec.Backend, profile: rec.Profile,
			label: label, state: state, hasRecord: true,
		}
	}
	if rec.ClosedAt != "" {
		state = StatusClosed
	} else if rec.handedOff() {
		state = StatusHandedOff
	} else if state == "" || state == StatusIdle || state == StatusRunning {
		state = StatusClosed
	}
	return railCloseIncarnation{
		kind: "closed", gen: raw.gen, open: false,
		closedAt: rec.ClosedAt, handedOffAt: rec.HandedOffAt, openGen: rec.OpenGen,
		parent: copyParentRef(rec.Parent), backend: rec.Backend, profile: rec.Profile,
		label: label, state: state, hasRecord: true,
	}
}

func (r *Runner) buildRailClosePlan(id string) (*railClosePlan, error) {
	if id == "" {
		return nil, errUnknown
	}
	r.mu.Lock()
	if r.convs[id] == nil {
		if _, ok := r.closedRecordLocked(id); !ok {
			r.mu.Unlock()
			return nil, errUnknown
		}
	}
	r.mu.Unlock()
	managedMini, miniID, miniComplete := r.railCloseMiniInfo(id)

	type rawTraversal struct {
		raw      map[string]railCloseRaw
		children map[string]map[string]bool
		roots    []string
	}
	trav := rawTraversal{raw: map[string]railCloseRaw{}, children: map[string]map[string]bool{}}
	incomplete := !miniComplete

	r.mu.Lock()
	r.ensureChildrenIndexLocked()
	trav.raw[id] = r.railCloseRawLocked(id)
	trav.roots = []string{id}
	queue := []string{id}
	if managedMini && miniID != "" && miniID != id {
		trav.raw[miniID] = r.railCloseRawLocked(miniID)
		trav.roots = append(trav.roots, miniID)
		queue = append(queue, miniID)
	}
	seen := map[string]bool{}
	for _, root := range trav.roots {
		seen[root] = true
	}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		if r.unparking[parent] != nil {
			incomplete = true
		}
		for _, kind := range parentKinds {
			ref := ParentRef{Kind: kind, ReplyID: parent}
			if r.pendingSpawns[ref] > 0 {
				incomplete = true
			}
			for cid := range r.childrenIndex[ref] {
				if cid == "" {
					continue
				}
				if trav.children[parent] == nil {
					trav.children[parent] = map[string]bool{}
				}
				trav.children[parent][cid] = true
				if seen[cid] {
					continue
				}
				seen[cid] = true
				trav.raw[cid] = r.railCloseRawLocked(cid)
				queue = append(queue, cid)
			}
		}
	}
	r.mu.Unlock()

	metas := make(map[string]railCloseIncarnation, len(trav.raw))
	for nodeID, raw := range trav.raw {
		switch {
		case raw.missing:
			label := nodeID
			metas[nodeID] = railCloseIncarnation{kind: "missing", label: label, state: "unknown"}
		case raw.live:
			metas[nodeID] = railCloseLiveMeta(raw.conv, raw.gen)
		case raw.hasRec:
			metas[nodeID] = railCloseRecordMeta(raw)
		default:
			metas[nodeID] = railCloseIncarnation{kind: "missing", label: nodeID, state: "unknown"}
		}
	}

	var affected, excluded []railCloseNode
	var miniAffected, targetAffected []railCloseNode
	var miniOrder, targetOrder []string
	walkVisited := map[string]bool{id: true}
	if managedMini && miniID != "" {
		walkVisited[miniID] = true
	}
	var walk func(parent string, reachable bool, aff, exc *[]railCloseNode, ord *[]string)
	walk = func(parent string, reachable bool, aff, exc *[]railCloseNode, ord *[]string) {
		childIDs := make([]string, 0, len(trav.children[parent]))
		for cid := range trav.children[parent] {
			childIDs = append(childIDs, cid)
		}
		sort.Strings(childIDs)
		for _, cid := range childIDs {
			if walkVisited[cid] {
				continue
			}
			walkVisited[cid] = true
			meta, ok := metas[cid]
			if !ok {
				meta = railCloseIncarnation{kind: "missing", label: cid, state: "unknown"}
				incomplete = true
			}
			cascade := reachable && meta.open && descendsFrom(meta.parent, meta.backend, meta.profile)
			walk(cid, cascade, aff, exc, ord)
			n := railCloseNode{ID: cid, Label: meta.label, State: meta.state}
			if n.Label == "" {
				n.Label = cid
			}
			if cascade {
				*aff = append(*aff, n)
				if ord != nil {
					*ord = append(*ord, cid)
				}
			} else {
				*exc = append(*exc, n)
			}
		}
	}

	targetMeta := metas[id]
	targetNode := railCloseNode{ID: id, Label: targetMeta.label, State: targetMeta.state}
	if targetNode.Label == "" {
		targetNode.Label = id
	}
	silent := targetMeta.kind == "live" && targetMeta.silent && targetMeta.open
	if silent {
		// Legacy closeConversation answers a silent router directly, without
		// a cascade or owned-mini teardown.
		walk(id, false, &targetAffected, &excluded, nil)
	} else {
		if !targetMeta.open {
			incomplete = true
		}
		if managedMini && miniID != "" && miniID != id {
			miniMeta, ok := metas[miniID]
			if !ok {
				miniMeta = railCloseIncarnation{kind: "missing", label: miniID, state: "unknown"}
				incomplete = true
			}
			miniNode := railCloseNode{ID: miniID, Label: miniMeta.label, State: miniMeta.state}
			if miniNode.Label == "" {
				miniNode.Label = miniID
			}
			if miniMeta.open {
				miniReachable := true
				// Mini closes as its own cascade root before the owner tree.
				walkMiniChildren := func() {
					childIDs := make([]string, 0, len(trav.children[miniID]))
					for cid := range trav.children[miniID] {
						childIDs = append(childIDs, cid)
					}
					sort.Strings(childIDs)
					for _, cid := range childIDs {
						if walkVisited[cid] {
							continue
						}
						walkVisited[cid] = true
						meta, ok := metas[cid]
						if !ok {
							meta = railCloseIncarnation{kind: "missing", label: cid, state: "unknown"}
							incomplete = true
						}
						cascade := miniReachable && meta.open && descendsFrom(meta.parent, meta.backend, meta.profile)
						walk(cid, cascade, &miniAffected, &excluded, &miniOrder)
						n := railCloseNode{ID: cid, Label: meta.label, State: meta.state}
						if n.Label == "" {
							n.Label = cid
						}
						if cascade {
							miniAffected = append(miniAffected, n)
							miniOrder = append(miniOrder, cid)
						} else {
							excluded = append(excluded, n)
						}
					}
				}
				walkMiniChildren()
				miniAffected = append(miniAffected, miniNode)
				miniOrder = append(miniOrder, miniID)
			} else {
				walk(miniID, false, &miniAffected, &excluded, nil)
				excluded = append(excluded, miniNode)
			}
		}
		walk(id, targetMeta.open, &targetAffected, &excluded, &targetOrder)
		affected = append(affected, miniAffected...)
		affected = append(affected, targetAffected...)
	}
	if affected == nil {
		affected = []railCloseNode{}
	}
	if excluded == nil {
		excluded = []railCloseNode{}
	}
	for _, n := range affected {
		if n.State == "unknown" {
			incomplete = true
		}
	}
	for _, n := range excluded {
		if n.State == "unknown" {
			incomplete = true
		}
	}
	complete := !incomplete && (silent || targetMeta.open)
	order := make([]string, 0, len(affected)+1)
	for _, n := range affected {
		order = append(order, n.ID)
	}
	order = append(order, id)
	if targetOrder == nil {
		targetOrder = []string{}
	}
	targetOrder = append(targetOrder, id)
	if miniOrder == nil {
		miniOrder = []string{}
	}
	nodes := make(map[string]railClosePlanNode, len(metas))
	for nodeID, meta := range metas {
		nodes[nodeID] = railClosePlanNode{inc: meta}
	}
	children := make(map[string]map[string]bool, len(trav.children))
	for parent, set := range trav.children {
		cp := make(map[string]bool, len(set))
		for cid := range set {
			cp[cid] = true
		}
		children[parent] = cp
	}
	plan := &railClosePlan{
		preview: railClosePreview{
			Complete: complete,
			Target:   targetNode,
			Affected: affected,
			Excluded: excluded,
		},
		complete:    complete,
		targetID:    id,
		managedMini: managedMini,
		miniID:      miniID,
		silent:      silent,
		order:       order,
		targetOrder: targetOrder,
		miniOrder:   miniOrder,
		nodes:       nodes,
		children:    children,
		roots:       trav.roots,
	}
	return plan, nil
}

func railNewCloseToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type railCloseAdmission struct {
	r      *Runner
	plan   *railClosePlan
	done   chan struct{}
	marked []*conv
	once   sync.Once
}

func (a *railCloseAdmission) release() {
	a.once.Do(func() {
		a.r.mu.Lock()
		for id := range a.plan.nodes {
			if a.r.expiring[id] == a.done {
				delete(a.r.expiring, id)
			}
		}
		a.r.mu.Unlock()
		for _, c := range a.marked {
			c.mu.Lock()
			if c.expiring {
				c.expiring = false
			}
			c.mu.Unlock()
		}
		close(a.done)
	})
}

func (r *Runner) admitRailClosePlan(plan *railClosePlan) (*railCloseAdmission, bool) {
	const maxAttempts = 16
	for attempt := 0; attempt < maxAttempts; attempt++ {
		adm, ok, contended := r.admitRailClosePlanOnce(plan)
		if !contended {
			return adm, ok
		}
		if attempt < 8 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	return nil, false
}

func (r *Runner) admitRailClosePlanOnce(plan *railClosePlan) (*railCloseAdmission, bool, bool) {
	r.mu.Lock()
	var locked []*conv
	defer func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].mu.Unlock()
		}
		r.mu.Unlock()
	}()

	// Every ownership edge under any planned node must still match the
	// previewed membership exactly (no added or removed children).
	for parentID := range plan.nodes {
		expected := plan.children[parentID]
		current := map[string]bool{}
		for _, kind := range parentKinds {
			for cid := range r.childrenIndex[ParentRef{Kind: kind, ReplyID: parentID}] {
				current[cid] = true
			}
		}
		if len(current) != len(expected) {
			return nil, false, false
		}
		for cid := range expected {
			if !current[cid] {
				return nil, false, false
			}
		}
		for cid := range current {
			if !expected[cid] {
				return nil, false, false
			}
		}
		if r.unparking[parentID] != nil {
			return nil, false, false
		}
		for _, kind := range parentKinds {
			if r.pendingSpawns[ParentRef{Kind: kind, ReplyID: parentID}] > 0 {
				return nil, false, false
			}
		}
		if r.expiring[parentID] != nil {
			return nil, false, false
		}
	}

	for nodeID, node := range plan.nodes {
		inc := node.inc
		switch inc.kind {
		case "missing":
			if !r.railCloseRawLocked(nodeID).missing {
				return nil, false, false
			}
		case "live":
			c := r.convs[nodeID]
			if c == nil || c != inc.conv || r.convGen[nodeID] != inc.gen {
				return nil, false, false
			}
			if !c.mu.TryLock() {
				return nil, false, true
			}
			locked = append(locked, c)
			if c.expiring {
				return nil, false, false
			}
			open := !c.closed && !c.parkedOut && c.rec.ClosedAt == "" && !c.rec.handedOff()
			silent := c.silent != nil
			if open != inc.open || silent != inc.silent {
				return nil, false, false
			}
		case "parked":
			if r.convs[nodeID] != nil || !r.parked[nodeID] || r.convGen[nodeID] != inc.gen {
				return nil, false, false
			}
			rec, ok := r.closedRecordLocked(nodeID)
			if !ok || rec.ClosedAt != "" || rec.handedOff() {
				return nil, false, false
			}
		case "closed":
			if r.convs[nodeID] != nil || r.parked[nodeID] {
				return nil, false, false
			}
			rec, ok := r.closedRecordLocked(nodeID)
			if !ok || rec.ClosedAt != inc.closedAt || rec.HandedOffAt != inc.handedOffAt || rec.OpenGen != inc.openGen {
				return nil, false, false
			}
		default:
			return nil, false, false
		}
	}

	done := make(chan struct{})
	if r.expiring == nil {
		r.expiring = map[string]chan struct{}{}
	}
	var marked []*conv
	for _, c := range locked {
		if c.expiring {
			return nil, false, false
		}
	}
	for _, c := range locked {
		c.expiring = true
		marked = append(marked, c)
	}
	for nodeID := range plan.nodes {
		r.expiring[nodeID] = done
	}
	return &railCloseAdmission{r: r, plan: plan, done: done, marked: marked}, true, false
}

func railCloseStaleOutcome(plan *railClosePlan) railCloseOutcome {
	return railCloseOutcome{
		Closed:      []string{},
		Failed:      []string{},
		Unattempted: railCloseNonNilStrings(slices.Clone(plan.order)),
		Stale:       true,
	}
}

func railClosePreCascadeOutcome(plan *railClosePlan) railCloseOutcome {
	return railCloseOutcome{
		Closed:            []string{},
		Failed:            []string{},
		Unattempted:       railCloseNonNilStrings(slices.Clone(plan.order)),
		PreCascadeFailure: true,
	}
}

var errRailCloseStale = &requestError{status: 409, msg: "the close preview is stale; preview again before closing"}
var errRailCloseCaller = &requestError{status: 403, msg: "this close preview belongs to another caller"}
var errRailCloseNotFound = &requestError{status: 404, msg: "close preview not found or expired"}
var errRailMiniCloseStale = errors.New("mini-assistant ownership changed")
