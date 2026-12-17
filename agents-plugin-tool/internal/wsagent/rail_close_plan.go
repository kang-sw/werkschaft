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
	gen         uint64 // runner convGen for live/parked incarnations
	open        bool
	silent      bool
	closedAt    string
	handedOffAt string
	openGen     uint64
	parked      bool
	hasParent   bool
	parentKind  string
	parentID    string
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

func railCloseSetParent(inc *railCloseIncarnation, p *ParentRef) {
	if p == nil {
		return
	}
	inc.hasParent = true
	inc.parentKind, inc.parentID = p.Kind, p.ReplyID
}

func railCloseParentMatches(inc railCloseIncarnation, p *ParentRef) bool {
	if !inc.hasParent {
		return p == nil
	}
	return p != nil && inc.parentKind == p.Kind && inc.parentID == p.ReplyID
}

func railCloseDescends(inc railCloseIncarnation) bool {
	if !inc.hasParent {
		return false
	}
	return descendsFrom(&ParentRef{Kind: inc.parentKind, ReplyID: inc.parentID}, inc.backend, inc.profile)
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

// railCloseLiveStateLocked projects the live row state from conversation
// state under c.mu: holding and pending approval/action waits must never look
// idle, and a hidden idle lead is reported as archived.
func railCloseLiveStateLocked(c *conv) string {
	rec := &c.rec
	switch {
	case c.closed || c.parkedOut || rec.ClosedAt != "" || rec.handedOff():
		if rec.ClosedAt == "" && rec.handedOff() {
			return StatusHandedOff
		}
		return StatusClosed
	case len(c.approvals) > 0 || len(c.foldedApprovals) > 0 || c.actionNeeded != "":
		return "permission"
	case c.cmpActive:
		return "compacting"
	case c.turn:
		return StatusRunning
	case c.holding || c.holdingShell:
		return "holding"
	case c.hidden:
		return "archived"
	default:
		return StatusIdle
	}
}

func (r *Runner) railCloseLiveMeta(c *conv, rawGen uint64) railCloseIncarnation {
	c.mu.Lock()
	rec := c.rec
	inc := railCloseIncarnation{
		kind: "live", gen: rawGen, open: !c.closed && !c.parkedOut && rec.ClosedAt == "" && !rec.handedOff(),
		silent: c.silent != nil, closedAt: rec.ClosedAt, handedOffAt: rec.HandedOffAt, openGen: rec.OpenGen,
		backend: rec.Backend, profile: rec.Profile, state: railCloseLiveStateLocked(c), hasRecord: true,
	}
	railCloseSetParent(&inc, rec.Parent)
	c.mu.Unlock()
	inc.label = r.railCloseLabelOf(rec, c.id)
	return inc
}

func (r *Runner) railCloseLabelOf(rec Record, fallbackID string) string {
	if r != nil && r.opts.CachedSessionLabel != nil && rec.ReplyID != "" {
		if label := r.opts.CachedSessionLabel(rec.ReplyID); label != "" {
			return label
		}
	}
	return r.leadLabelFallback(rec, fallbackID)
}

func (r *Runner) railCloseRecordMeta(raw railCloseRaw) railCloseIncarnation {
	rec := raw.rec
	inc := railCloseIncarnation{
		gen: raw.gen, closedAt: rec.ClosedAt, handedOffAt: rec.HandedOffAt, openGen: rec.OpenGen,
		parked: raw.parked, backend: rec.Backend, profile: rec.Profile, hasRecord: true,
	}
	railCloseSetParent(&inc, rec.Parent)
	inc.label = r.railCloseLabelOf(rec, rec.ReplyID)
	if raw.parked {
		if rec.ClosedAt == "" && !rec.handedOff() {
			inc.kind, inc.open, inc.state = "parked", true, "parked"
			return inc
		}
		inc.kind = "closed"
		if rec.ClosedAt != "" {
			inc.state = StatusClosed
		} else if rec.handedOff() {
			inc.state = StatusHandedOff
		} else {
			inc.state = StatusClosed
		}
		return inc
	}
	inc.kind = "closed"
	state := raw.stateHint
	if rec.ClosedAt != "" {
		state = StatusClosed
	} else if rec.handedOff() {
		state = StatusHandedOff
	} else if state == "" || state == StatusIdle || state == StatusRunning {
		state = StatusClosed
	}
	inc.state = state
	return inc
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
	incomplete := !miniComplete || !r.startupReady()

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
			metas[nodeID] = railCloseIncarnation{kind: "missing", label: nodeID, state: "unknown"}
		case raw.live:
			metas[nodeID] = r.railCloseLiveMeta(raw.conv, raw.gen)
		case raw.hasRec:
			metas[nodeID] = r.railCloseRecordMeta(raw)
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
			edgeOK := meta.hasParent && meta.parentID == parent &&
				(meta.parentKind == ParentLead || meta.parentKind == ParentConversation)
			if !edgeOK {
				incomplete = true
			}
			cascade := reachable && edgeOK && meta.open && railCloseDescends(meta)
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
				walk(miniID, true, &miniAffected, &excluded, &miniOrder)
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
	if !silent {
		targetOrder = append(targetOrder, id)
	} else {
		targetOrder = []string{id}
	}
	if miniOrder == nil {
		miniOrder = []string{}
	}
	nodes := make(map[string]railClosePlanNode, len(metas))
	for nodeID, meta := range metas {
		nodes[nodeID] = railClosePlanNode{inc: meta}
	}
	children := trav.children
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
	pinned map[*conv]bool
	once   sync.Once
}

func (a *railCloseAdmission) pinLocked(c *conv) {
	if c == nil || a.pinned[c] {
		return
	}
	a.pinned[c] = true
	c.noPark++
}

func (a *railCloseAdmission) release() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		a.r.mu.Lock()
		for _, id := range a.plan.order {
			if a.r.expiring[id] == a.done {
				delete(a.r.expiring, id)
			}
		}
		a.r.mu.Unlock()
		for c := range a.pinned {
			c.mu.Lock()
			if c.noPark > 0 {
				c.noPark--
			}
			c.mu.Unlock()
		}
		close(a.done)
	})
}

func (r *Runner) admitRailClosePlan(plan *railClosePlan) (*railCloseAdmission, bool) {
	if r == nil || plan == nil || !plan.complete || plan.targetID == "" || !r.startupReady() {
		return nil, false
	}
	const maxAttempts = 16
	for attempt := 0; attempt < maxAttempts; attempt++ {
		adm, ok, contended := r.admitRailClosePlanOnce(plan, nil)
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

func (r *Runner) revalidateRailClosePlan(plan *railClosePlan, adm *railCloseAdmission) bool {
	if r == nil || plan == nil || adm == nil || !r.startupReady() {
		return false
	}
	const maxAttempts = 16
	for attempt := 0; attempt < maxAttempts; attempt++ {
		_, ok, contended := r.admitRailClosePlanOnce(plan, adm)
		if !contended {
			return ok
		}
		if attempt < 8 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	return false
}

func (r *Runner) admitRailClosePlanOnce(plan *railClosePlan, prior *railCloseAdmission) (*railCloseAdmission, bool, bool) {
	r.mu.Lock()
	var locked []*conv
	defer func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].mu.Unlock()
		}
		r.mu.Unlock()
	}()
	if r.closing || !r.startupReady() {
		return nil, false, false
	}
	r.ensureChildrenIndexLocked()

	ownDone := (<-chan struct{})(nil)
	if prior != nil {
		ownDone = prior.done
	}
	for nodeID := range plan.nodes {
		if r.unparking[nodeID] != nil {
			return nil, false, false
		}
		if ch := r.expiring[nodeID]; ch != nil && (ownDone == nil || ch != ownDone) {
			return nil, false, false
		}
		for _, kind := range parentKinds {
			if r.pendingSpawns[ParentRef{Kind: kind, ReplyID: nodeID}] > 0 {
				return nil, false, false
			}
		}
	}

	// Every ownership edge under any planned node must still match the
	// previewed membership exactly (no added or removed children), including
	// the actual ParentRef kind/ID for each node. Counting the indexed edges
	// avoids building a temporary union map on every admission check.
	for parentID := range plan.nodes {
		expected := plan.children[parentID]
		total := 0
		for _, kind := range parentKinds {
			total += len(r.childrenIndex[ParentRef{Kind: kind, ReplyID: parentID}])
		}
		if total != len(expected) {
			return nil, false, false
		}
		for cid := range expected {
			node, ok := plan.nodes[cid]
			if !ok {
				return nil, false, false
			}
			inc := node.inc
			if !inc.hasParent || inc.parentID != parentID ||
				(inc.parentKind != ParentLead && inc.parentKind != ParentConversation) {
				return nil, false, false
			}
			if !r.childrenIndex[ParentRef{Kind: inc.parentKind, ReplyID: parentID}][cid] {
				return nil, false, false
			}
		}
	}

	for nodeID, node := range plan.nodes {
		if node.inc.kind != "live" {
			continue
		}
		c := r.convs[nodeID]
		if c == nil || r.convGen[nodeID] != node.inc.gen {
			return nil, false, false
		}
		if !c.mu.TryLock() {
			return nil, false, true
		}
		locked = append(locked, c)
	}

	if !railsClosePlanEligible(plan) {
		return nil, false, false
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
			if c == nil || r.convGen[nodeID] != inc.gen || !railCloseLiveMatchesLocked(c, inc) {
				return nil, false, false
			}
		case "parked":
			if r.convs[nodeID] != nil || !r.parked[nodeID] || r.convGen[nodeID] != inc.gen || !inc.open || !inc.parked {
				return nil, false, false
			}
			rec, ok := r.closedRecordLocked(nodeID)
			if !ok || rec.ClosedAt != "" || rec.handedOff() || !railCloseRecordMatches(rec, inc) {
				return nil, false, false
			}
		case "closed":
			if r.convs[nodeID] != nil || r.parked[nodeID] != inc.parked {
				return nil, false, false
			}
			rec, ok := r.closedRecordLocked(nodeID)
			if !ok || !railCloseRecordMatches(rec, inc) {
				return nil, false, false
			}
		default:
			return nil, false, false
		}
	}

	var adm *railCloseAdmission
	if prior == nil {
		done := make(chan struct{})
		adm = &railCloseAdmission{r: r, plan: plan, done: done, pinned: map[*conv]bool{}}
		if r.expiring == nil {
			r.expiring = map[string]chan struct{}{}
		}
		for _, id := range plan.order {
			if id != "" {
				r.expiring[id] = done
			}
		}
	} else {
		adm = prior
	}
	for _, id := range plan.order {
		node, ok := plan.nodes[id]
		if !ok || node.inc.kind != "live" {
			continue
		}
		adm.pinLocked(r.convs[id])
	}
	return adm, true, false
}

func railsClosePlanEligible(plan *railClosePlan) bool {
	if plan == nil || !plan.complete || plan.targetID == "" || len(plan.nodes) == 0 || len(plan.order) == 0 {
		return false
	}
	if plan.order[len(plan.order)-1] != plan.targetID {
		return false
	}
	target, ok := plan.nodes[plan.targetID]
	if !ok || !target.inc.open || target.inc.kind == "missing" || target.inc.kind == "closed" {
		return false
	}
	if plan.silent && (target.inc.kind != "live" || !target.inc.silent) {
		return false
	}
	for _, id := range plan.order {
		if id == plan.targetID {
			continue
		}
		node, ok := plan.nodes[id]
		if !ok || !node.inc.open || node.inc.kind == "missing" || node.inc.kind == "closed" {
			return false
		}
		if !slices.Contains(plan.roots, id) && !railCloseDescends(node.inc) {
			return false
		}
	}
	return true
}

func railCloseRecordMatches(rec Record, inc railCloseIncarnation) bool {
	return rec.OpenGen == inc.openGen && rec.ClosedAt == inc.closedAt && rec.HandedOffAt == inc.handedOffAt &&
		rec.Backend == inc.backend && rec.Profile == inc.profile && railCloseParentMatches(inc, rec.Parent)
}

func railCloseLiveMatchesLocked(c *conv, inc railCloseIncarnation) bool {
	if c == nil || inc.kind != "live" {
		return false
	}
	rec := c.rec
	open := !c.closed && !c.parkedOut && rec.ClosedAt == "" && !rec.handedOff()
	if open != inc.open || (c.silent != nil) != inc.silent {
		return false
	}
	return railCloseRecordMatches(rec, inc)
}

func (r *Runner) railCloseSilentTargetOK(plan *railClosePlan) (*conv, bool) {
	if r == nil || plan == nil || !plan.complete || !plan.silent || plan.targetID == "" || !r.startupReady() {
		return nil, false
	}
	node, ok := plan.nodes[plan.targetID]
	if !ok {
		return nil, false
	}
	inc := node.inc
	if inc.kind != "live" || !inc.open || !inc.silent {
		return nil, false
	}
	const maxAttempts = 16
	for attempt := 0; attempt < maxAttempts; attempt++ {
		r.mu.Lock()
		if r.closing {
			r.mu.Unlock()
			return nil, false
		}
		c := r.convs[plan.targetID]
		if c == nil || r.convGen[plan.targetID] != inc.gen || r.unparking[plan.targetID] != nil || r.expiring[plan.targetID] != nil {
			r.mu.Unlock()
			return nil, false
		}
		if !c.mu.TryLock() {
			r.mu.Unlock()
			if attempt < 8 {
				runtime.Gosched()
			} else {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		ok = railCloseLiveMatchesLocked(c, inc)
		c.mu.Unlock()
		r.mu.Unlock()
		return c, ok
	}
	return nil, false
}

// unparkRailClosePlanned rehydrates only the admitted affected/target parked
// nodes at their exact previewed generation, in target-first then execution
// order. Excluded parked nodes are never touched.
func (r *Runner) unparkRailClosePlanned(plan *railClosePlan) bool {
	unparkOne := func(id string) bool {
		node, ok := plan.nodes[id]
		if !ok || node.inc.kind != "parked" {
			return true
		}
		gen := node.inc.gen
		c := r.unparkIfGen(id, gen)
		if c == nil {
			return false
		}
		r.mu.Lock()
		ok = r.convs[id] == c && r.convGen[id] == gen+1
		r.mu.Unlock()
		if !ok {
			return false
		}
		node.inc.kind = "live"
		node.inc.gen = gen + 1
		node.inc.parked = false
		plan.nodes[id] = node
		return true
	}
	if !unparkOne(plan.targetID) {
		return false
	}
	for _, id := range plan.order {
		if id == plan.targetID {
			continue
		}
		if !unparkOne(id) {
			return false
		}
	}
	return true
}

var errRailCloseStale = &requestError{status: 409, msg: "the close preview is stale; preview again before closing"}
var errRailCloseCaller = &requestError{status: 403, msg: "this close preview belongs to another caller"}
var errRailCloseNotFound = &requestError{status: 404, msg: "close preview not found or expired"}
var errRailMiniCloseStale = errors.New("mini-assistant ownership changed")
var errMiniRailCloseInProgress = errors.New("mini-assistant close is in progress")
