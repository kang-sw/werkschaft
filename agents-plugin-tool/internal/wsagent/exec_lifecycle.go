// exec_lifecycle.go joins the daemon's hosted exec jobs to the session
// lifecycle: a conversation's live jobs keep it awake (the one sleep
// predicate, awakeLocked and idleNow), keep an idle non-lead worker holding
// until they end, and end with an explicit close, deepest descendant first.
package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// ExecJobs is the hosted exec jobs as the runner reads them.
type ExecJobs interface {
	// RunningOwners counts the running jobs by owning conversation,
	// including running jobs a predecessor left that are not settled yet.
	// Memory only.
	RunningOwners() map[string]int
	// StopOwner stops every running job of conversation owner (its whole
	// process group) and returns once they ended; its end sends no
	// completion notice. An error means a job may still run.
	StopOwner(owner string) error
	// FenceOwner refuses owner's new jobs from now on (a close in
	// progress); UnfenceOwner lifts that for a revival.
	FenceOwner(owner string)
	UnfenceOwner(owner string)
}

type modelExecRecovery interface {
	RecoverModelJob(owner string, gen uint64, id string) (string, error)
}

func (r *Runner) recoverModelExec(owner string, gen uint64) func(context.Context, string) (string, error) {
	return func(ctx context.Context, jobID string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		src, ok := r.execJobs().(modelExecRecovery)
		if !ok {
			return "", errors.New("hosted exec recovery is unavailable")
		}
		return src.RecoverModelJob(owner, gen, jobID)
	}
}

// agentExecJobs is an optional extension of ExecJobs that counts only
// agent-origin running jobs (excluding user-origin composer `!` commands).
type agentExecJobs interface {
	RunningAgentOwners() map[string]int
}

func agentExecCounts(src ExecJobs, fallback map[string]int) map[string]int {
	if a, ok := src.(agentExecJobs); ok {
		return a.RunningAgentOwners()
	}
	return fallback
}

// userExecJobs is an optional extension of ExecJobs that counts only
// user-origin running jobs (excluding agent-origin jobs and web research).
type userExecJobs interface {
	RunningUserOwners() map[string]int
}

func userExecCounts(src ExecJobs) map[string]int {
	if u, ok := src.(userExecJobs); ok {
		if m := u.RunningUserOwners(); m != nil {
			return maps.Clone(m)
		}
	}
	return map[string]int{}
}

// execState is the runner's view of the hosted exec jobs: the source once
// the daemon binds it, and the running-job counts by owner its last change
// signal read. Until BindExecJobs runs on a runner that expects jobs
// (ExpectExecJobs), every conversation counts as owning a live job: derived
// holding stays active for non-lead children, and no session sleeps, before
// the jobs a predecessor left are known.
type execState struct {
	// mu orders each read of the counts with its store, so a slower
	// reader never stores an older snapshot over a newer one; the source's
	// own lock is taken under it, never the other way round.
	mu        sync.Mutex
	src       atomic.Pointer[ExecJobs]
	live      atomic.Pointer[map[string]int]
	liveAgent atomic.Pointer[map[string]int]
	liveUser  atomic.Pointer[map[string]int]
	bound     atomic.Bool
	deferred  atomic.Bool
	// boundC, under boundMu, is closed when the jobs bind: an explicit
	// close that arrives before waits on it (awaitExecBound).
	boundMu sync.Mutex
	boundC  chan struct{}

	// fenceMu serializes paired fence writes with reopen, which runs outside
	// resumeMu. Take it after resumeMu when held, independently of exec.mu,
	// and release webResearch.mu before calling the hosted store.
	fenceMu sync.Mutex
}

// execBindWait bounds how long an explicit close waits for the hosted exec
// jobs to bind (a test seam).
var execBindWait = 30 * time.Second

// errExecUnbound refuses an explicit close that arrived before the daemon
// bound the exec jobs a predecessor left and did not see them bind in
// time: it cannot stop jobs it does not know yet.
var errExecUnbound = errors.New("the daemon has not restored its exec jobs yet, so the session's jobs cannot be stopped; retry the close shortly")

// errExecUnscanned refuses an explicit close on a daemon whose hosted exec
// jobs did not open, before its first holder scan or while its last scan
// was incomplete (wsholder.Listing.Incomplete): the exec holders a
// predecessor left may not be listed, so the close could not stop them.
var errExecUnscanned = errors.New("the daemon has not found the exec job holders it was left yet, so the session's jobs cannot be stopped; retry the close shortly")

// awaitExecBound returns once the hosted exec jobs are bound, or when the
// runner expects none; errExecUnbound after execBindWait. When the jobs
// bound without a store (BindExecJobs(nil)), it also waits for the first
// holder scan, whose listing the close's holder stops read
// (errExecUnscanned in time).
func (r *Runner) awaitExecBound() error {
	if !r.exec.deferred.Load() {
		return nil
	}
	timer := time.NewTimer(execBindWait)
	defer timer.Stop()
	if !r.exec.bound.Load() {
		r.exec.boundMu.Lock()
		var wait chan struct{}
		if !r.exec.bound.Load() {
			if r.exec.boundC == nil {
				r.exec.boundC = make(chan struct{})
			}
			wait = r.exec.boundC
		}
		r.exec.boundMu.Unlock()
		if wait != nil {
			select {
			case <-wait:
			case <-timer.C:
				return errExecUnbound
			}
		}
	}
	if r.execJobs() != nil || r.opts.Holders == nil {
		return nil
	}
	select {
	case <-r.scanned:
		return nil
	case <-timer.C:
		return errExecUnscanned
	}
}

// ExpectExecJobs marks a runner whose hosted exec jobs the daemon binds
// after Start (BindExecJobs). Call it before Start.
func (r *Runner) ExpectExecJobs() { r.exec.deferred.Store(true) }

// BindExecJobs binds the daemon's hosted exec jobs (nil when it has none)
// and reads their counts. Run it once the jobs settled what a predecessor
// left (execjob.Hosted.Start). The counts are read before they replace the
// unbound hold, so no conversation reads zero in between; then every
// conversation reconsiders what the hold kept, whatever change signals the
// source raised while it settled.
func (r *Runner) BindExecJobs(src ExecJobs) {
	r.exec.mu.Lock()
	next := map[string]int{}
	nextAgent := map[string]int{}
	nextUser := map[string]int{}
	if src != nil {
		r.exec.src.Store(&src)
		next = src.RunningOwners()
		nextAgent = agentExecCounts(src, next)
		nextUser = userExecCounts(src)
	}
	next, nextAgent = r.mergeWebResearchCounts(next, nextAgent)
	r.addCurlJobCounts(next, nextAgent)
	r.addApprovalCounts(next, nextAgent)
	r.exec.live.Store(&next)
	r.exec.liveAgent.Store(&nextAgent)
	r.exec.liveUser.Store(&nextUser)
	r.exec.bound.Store(true)
	r.exec.mu.Unlock()
	r.exec.boundMu.Lock()
	if r.exec.boundC != nil {
		close(r.exec.boundC)
		r.exec.boundC = nil
	}
	r.exec.boundMu.Unlock()
	r.mu.Lock()
	all := make(map[string]bool, len(r.convs))
	for id := range r.convs {
		all[id] = true
	}
	// A cold start parks quiet children from their records alone, before
	// the jobs bind: one owning a surviving job must serve again, or its
	// completion wakes and its parent's rows have no loop to reach.
	var revive []string
	for id := range r.parked {
		if next[id] > 0 && r.convs[id] == nil {
			revive = append(revive, id)
		}
	}
	r.mu.Unlock()
	slices.Sort(revive)
	for _, id := range r.unparkExecOwners(revive) {
		all[id] = true
	}
	r.execReconsider(all)
	for id := range all {
		// A durable conversation held its kick until now; any other may hold
		// a start execNotBound refused (execReconsider above runs the
		// deferred restart, this the deferred start).
		if c := r.resident(id); c != nil {
			c.signalInbox()
		}
	}
}

// unparkExecOwners rehydrates parked children that own live exec jobs, and
// their parked conversation ancestors: coldParkable keeps a parent resident
// while a child is, and the resident parent's spawn rows must refresh when
// the child's liveness changes. It runs without r.mu or r.exec.mu (unpark
// takes r.mu itself and starts the conversation loop) and returns the ids it
// made resident.
func (r *Runner) unparkExecOwners(ids []string) []string {
	var out []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		for id != "" && !seen[id] {
			seen[id] = true
			if !r.isParked(id) {
				break
			}
			if r.unpark(id) == nil {
				break
			}
			out = append(out, id)
			rec, ok := r.memoryRecordOf(id)
			if !ok || rec.Parent == nil || rec.Parent.Kind != ParentConversation {
				break
			}
			id = rec.Parent.ReplyID
		}
	}
	return out
}

func (r *Runner) execJobs() ExecJobs {
	if p := r.exec.src.Load(); p != nil {
		return *p
	}
	return nil
}

// ExecJobsChanged rereads the running-job counts after a job started or
// ended, and has every conversation whose count changed reconsider its
// holding state, its sleep, and its ancestors' live bg exec badge counts.
// It never waits on a conversation's loop.
func (r *Runner) ExecJobsChanged() {
	r.exec.mu.Lock()
	next := map[string]int{}
	nextAgent := map[string]int{}
	nextUser := map[string]int{}
	if src := r.execJobs(); src != nil {
		next = src.RunningOwners()
		nextAgent = agentExecCounts(src, next)
		nextUser = userExecCounts(src)
	}
	next, nextAgent = r.mergeWebResearchCounts(next, nextAgent)
	r.addCurlJobCounts(next, nextAgent)
	r.addApprovalCounts(next, nextAgent)
	var prev, prevAgent map[string]int
	if p := r.exec.live.Swap(&next); p != nil {
		prev = *p
	}
	if p := r.exec.liveAgent.Swap(&nextAgent); p != nil {
		prevAgent = *p
	}
	r.exec.liveUser.Store(&nextUser)
	r.exec.mu.Unlock()
	changed := map[string]bool{}
	for id, n := range next {
		if prev[id] != n {
			changed[id] = true
		}
	}
	for id := range prev {
		if _, ok := next[id]; !ok {
			changed[id] = true
		}
	}
	for id, n := range nextAgent {
		if prevAgent[id] != n {
			changed[id] = true
		}
	}
	for id := range prevAgent {
		if _, ok := nextAgent[id]; !ok {
			changed[id] = true
		}
	}
	r.execReconsider(changed)
}

// execReconsider wakes affected conversations to refresh holding state,
// sleep and watchdog guards, and wakes their spawn parents.
func (r *Runner) execReconsider(ids map[string]bool) {
	for id := range ids {
		c := r.resident(id)
		var parent *ParentRef
		if c != nil {
			// Exec start and finish can share one wake. Invalidate the old
			// deadline even if the loop next sees zero running jobs.
			c.modelWaitExecChanged.Store(true)
			c.signalSpawn()
			c.mu.Lock()
			parent = c.rec.Parent
			c.mu.Unlock()
		} else if rec, ok := r.memoryRecordOf(id); ok {
			parent = rec.Parent
		}
		if parent != nil {
			r.wakeSpawnParents(State{ID: id, Parent: parent})
		}
	}
}

// SubtreeNode describes one conversation in a session's in-memory subtree
// (depth 0 = root itself, 1 = direct child, 2+ = deeper descendant).
type SubtreeNode struct {
	ID    string
	Label string
	Depth int
	// Path holds display labels from the direct child down to this node;
	// nil/empty for depth 0 (self).
	Path []string
}

var parentKinds = [2]string{ParentLead, ParentConversation}

const maxDescendantCacheEntries = 1024

type childEdge struct {
	parent ParentRef
	id     string
}

// ensureChildrenIndexLocked lazily populates childrenIndex for
// direct-constructed runners without acquiring c.mu under r.mu or cloning
// Records. Caller holds r.mu.
func (r *Runner) ensureChildrenIndexLocked() {
	if r.childrenIndex != nil || r.childrenIndexed {
		return
	}
	var convs []*conv
	if len(r.convs) > 0 {
		convs = make([]*conv, 0, len(r.convs))
		for _, c := range r.convs {
			if c != nil {
				convs = append(convs, c)
			}
		}
	}
	var edges []childEdge
	if len(convs) > 0 {
		r.mu.Unlock()
		edges = make([]childEdge, 0, len(convs))
		for _, c := range convs {
			c.mu.Lock()
			id := c.rec.ReplyID
			var parent ParentRef
			hasParent := c.rec.Parent != nil
			if hasParent {
				parent = *c.rec.Parent
			}
			c.mu.Unlock()
			if hasParent && id != "" {
				edges = append(edges, childEdge{parent: parent, id: id})
			}
		}
		r.mu.Lock()
	}
	if r.childrenIndexed {
		return
	}
	if r.childrenIndex == nil {
		r.childrenIndex = map[ParentRef]map[string]bool{}
	}
	for i := range edges {
		r.indexChildEdgeLocked(&edges[i].parent, edges[i].id)
	}
	for _, summary := range r.closedIndex {
		r.indexChildEdgeLocked(summary.state.Parent, summary.state.ID)
	}
	for _, rec := range r.closed {
		r.indexChildEdgeLocked(rec.Parent, rec.ReplyID)
	}
	r.childrenIndexed = true
}

// DescendantRevision returns a monotonic revision keyed only on spawn-tree
// edge additions and removals (indexChildLocked / unindexChildLocked).
// Cold closed-record eviction keeps childrenIndex edges and does not bump it.
// Memory only.
func (r *Runner) DescendantRevision() uint64 {
	if r == nil {
		return 0
	}
	return r.descendantRev.Load()
}

// DescendantIDs returns all recursive in-memory descendant conversation IDs
// under rootID (excluding rootID itself), cycle-safe and in deterministic BFS
// order. Retained historical closed and cold-evicted IDs remain included so
// background task snapshots and late hosted exec jobs keep exact ownership.
// Memory only: never reads disk, clones Records/labels/paths, or acquires
// conversation locks under r.mu.
func (r *Runner) DescendantIDs(rootID string) []string {
	if r == nil || rootID == "" {
		return nil
	}
	r.mu.Lock()
	r.ensureChildrenIndexLocked()
	if cached, ok := r.descendantCache[rootID]; ok {
		if len(cached) == 0 {
			r.mu.Unlock()
			return nil
		}
		out := slices.Clone(cached)
		r.mu.Unlock()
		return out
	}
	if len(r.childrenIndex[ParentRef{Kind: ParentLead, ReplyID: rootID}]) == 0 &&
		len(r.childrenIndex[ParentRef{Kind: ParentConversation, ReplyID: rootID}]) == 0 {
		r.mu.Unlock()
		return nil
	}
	seen := map[string]bool{rootID: true}
	var out []string
	var level []string
	for i := -1; i < len(out); i++ {
		parentID := rootID
		if i >= 0 {
			parentID = out[i]
		}
		level = level[:0]
		for _, kind := range parentKinds {
			for cid := range r.childrenIndex[ParentRef{Kind: kind, ReplyID: parentID}] {
				if cid == "" || seen[cid] {
					continue
				}
				seen[cid] = true
				level = append(level, cid)
			}
		}
		if len(level) > 1 {
			slices.Sort(level)
		}
		out = append(out, level...)
	}
	if r.descendantCache == nil {
		r.descendantCache = make(map[string][]string)
	} else if len(r.descendantCache) >= maxDescendantCacheEntries {
		for k := range r.descendantCache {
			delete(r.descendantCache, k)
			break
		}
	}
	r.descendantCache[rootID] = out
	if len(out) == 0 {
		r.mu.Unlock()
		return nil
	}
	res := slices.Clone(out)
	r.mu.Unlock()
	return res
}

// Subtree returns rootID (depth 0) and all of its recursive in-memory
// descendants (open or closed), cycle-safe and in deterministic BFS order.
// Memory only: never reads disk. On the lazy childrenIndex == nil fallback it
// snapshots live conversations outside r.mu (so no wsagent path acquires c.mu
// while holding r.mu).
func (r *Runner) Subtree(rootID string) []SubtreeNode {
	if r == nil || rootID == "" {
		return nil
	}
	type rawEdge struct {
		id       string
		conv     *conv
		label    string
		parentID string
		depth    int
	}
	r.mu.Lock()
	r.ensureChildrenIndexLocked()
	seen := map[string]bool{rootID: true}
	rootNode := rawEdge{id: rootID}
	if c := r.convs[rootID]; c != nil {
		rootNode.conv = c
	} else {
		rootNode.label = r.closedExecLabelLocked(rootID)
	}
	ordered := []rawEdge{rootNode}
	for i := 0; i < len(ordered); i++ {
		cur := ordered[i]
		var childIDs []string
		for _, kind := range []string{ParentLead, ParentConversation} {
			for cid := range r.childrenIndex[ParentRef{Kind: kind, ReplyID: cur.id}] {
				if seen[cid] {
					continue
				}
				seen[cid] = true
				childIDs = append(childIDs, cid)
			}
		}
		sort.Strings(childIDs)
		for _, cid := range childIDs {
			e := rawEdge{id: cid, parentID: cur.id, depth: cur.depth + 1}
			if c := r.convs[cid]; c != nil {
				e.conv = c
			} else {
				e.label = r.closedExecLabelLocked(cid)
			}
			ordered = append(ordered, e)
		}
	}
	r.mu.Unlock()

	pathByID := make(map[string][]string, len(ordered))
	out := make([]SubtreeNode, 0, len(ordered))
	for _, e := range ordered {
		label := e.label
		if e.conv != nil {
			e.conv.mu.Lock()
			label = e.conv.rec.Label
			e.conv.mu.Unlock()
		}
		if label == "" {
			label = e.id
		}
		var path []string
		if e.depth > 0 {
			parentPath := pathByID[e.parentID]
			path = make([]string, len(parentPath)+1)
			copy(path, parentPath)
			path[len(parentPath)] = label
			pathByID[e.id] = path
		}
		out = append(out, SubtreeNode{
			ID:    e.id,
			Label: label,
			Depth: e.depth,
			Path:  slices.Clone(path),
		})
	}
	return out
}

// BgExecCounts returns the running agent-origin hosted ws/exec job counts for
// rootID itself and for all of its recursive descendants. Memory only.
func (r *Runner) BgExecCounts(rootID string) (self, desc int) {
	if r == nil || rootID == "" {
		return 0, 0
	}
	p := r.exec.liveAgent.Load()
	if p == nil || len(*p) == 0 {
		return 0, 0
	}
	counts := *p
	self = counts[rootID]
	if len(counts) == 1 && self > 0 {
		return self, 0
	}
	for _, id := range r.DescendantIDs(rootID) {
		desc += counts[id]
	}
	return self, desc
}

// execLive counts conversation id's live exec jobs; before the daemon
// binds the jobs of a runner that expects them, it counts one for every
// conversation (execState).
func (r *Runner) execLive(id string) int {
	if r.exec.deferred.Load() && !r.exec.bound.Load() {
		return 1
	}
	if p := r.exec.live.Load(); p != nil {
		return (*p)[id]
	}
	return 0
}

// observedExecLive counts conversation id's live exec jobs as the last
// bound or changed read observed them. Unlike execLive it never counts the
// pre-bind sentinel, so read-only liveness projections do not flicker alive
// for every conversation before BindExecJobs. Memory only (one atomic load).
func (r *Runner) observedExecLive(id string) int {
	if r == nil {
		return 0
	}
	if p := r.exec.live.Load(); p != nil {
		return (*p)[id]
	}
	return 0
}

// ExecLiveCounts is a copy of the running-job counts by owner.
func (r *Runner) ExecLiveCounts() map[string]int {
	if p := r.exec.live.Load(); p != nil {
		return maps.Clone(*p)
	}
	return map[string]int{}
}

// ExecLiveAgentCounts is a copy of the running agent-origin job counts by owner.
func (r *Runner) ExecLiveAgentCounts() map[string]int {
	if r != nil {
		if p := r.exec.liveAgent.Load(); p != nil && *p != nil {
			return maps.Clone(*p)
		}
	}
	return map[string]int{}
}

// ExecLiveUserCounts is a copy of the running user-origin job counts by owner.
func (r *Runner) ExecLiveUserCounts() map[string]int {
	if r != nil {
		if p := r.exec.liveUser.Load(); p != nil && *p != nil {
			return maps.Clone(*p)
		}
	}
	return map[string]int{}
}

// ownsLiveExec reports whether c owns a live exec job. Safe without c.mu
// because c.id is immutable after startConvWith.
func (c *conv) ownsLiveExec() bool {
	if c.r == nil {
		return false
	}
	id := c.id
	if id == "" {
		id = c.rec.ReplyID
	}
	return c.r.execLive(id) > 0
}

// runningRowsSource is an optional extension of ExecJobs (execjob.Hosted)
// listing the non-terminal job rows with their owner and holder. Memory only.
type runningRowsSource interface {
	RunningRows() []execjob.HostedJobRow
}

var _ runningRowsSource = (*execjob.Hosted)(nil)

// holderCoreStateHost is optionally implemented by the session holder host
// (holderhub.Hub.HolderCoreState): known is true only for an entry of a
// current Core generation, superseded applies HolderSuperseded's predicate.
// Memory only, no RPC.
type holderCoreStateHost interface {
	HolderCoreState(id string) (known, superseded bool)
}

// supersededExecPin is the superseded-Core recycle's holder-scoped view of
// c's live exec work (decisions 9200/9208/9210/9211): pinned reports whether
// a live exec job keeps c's process on its superseded Core, jobs names the
// pinning rows' job ids, and n counts the pinning jobs (rows plus ended jobs
// still counted by RunningOwners but no longer listed as rows).
//
// It pins on a running row of c whose HolderID is empty (a launch still
// starting), unknown to the holder host, or on a superseded Core, and when
// the bound source's raw RunningOwners count for c exceeds c's row count.
// A row on a known, current-hash Core does not pin, and in-daemon web
// research (merged only into execLive) never does. It fails closed to
// ownsLiveExec (pre-bind sentinel and web research included) while the
// jobs are unbound or have no source, or when the bound source or the
// holder host lacks its optional extension.
//
// Memory only (Hosted.mu, Hub.mu); call it with no runner or conversation
// lock held. Only the superseded path reads it: ordinary idle holding keeps
// ownsLiveExec.
func (c *conv) supersededExecPin() (pinned bool, n int, jobs []string) {
	if c.r == nil {
		return false, 0, nil
	}
	r := c.r
	id := c.id
	if id == "" {
		id = c.rec.ReplyID
	}
	if r.execUnbound() {
		return supersededExecFallback(r, id)
	}
	src := r.execJobs()
	if src == nil {
		return supersededExecFallback(r, id)
	}
	rowsSrc, okRows := src.(runningRowsSource)
	host, okHost := r.opts.Holders.(holderCoreStateHost)
	if !okRows || !okHost {
		return supersededExecFallback(r, id)
	}
	// Rows first, then counts: a job starting in between raises the count
	// above the rows (pins), and one ending in between stays a row; both
	// orders of a race resolve conservatively.
	owned := 0
	for _, row := range rowsSrc.RunningRows() {
		if row.Owner != id {
			continue
		}
		owned++
		if row.HolderID != "" {
			if known, superseded := host.HolderCoreState(row.HolderID); known && !superseded {
				continue
			}
		}
		jobs = append(jobs, row.ID)
	}
	n = len(jobs)
	if extra := src.RunningOwners()[id] - owned; extra > 0 {
		n += extra
	}
	return n > 0, n, jobs
}

// supersededExecFallback is supersededExecPin's fail-closed reading:
// today's ownsLiveExec (execLive of the same owner id), with no job ids.
func supersededExecFallback(r *Runner, id string) (bool, int, []string) {
	n := r.execLive(id)
	return n > 0, n, nil
}

// execFence belongs to one operation under resumeMu. Keep the incarnation
// here only: a queued deletion can retire it before the operation rolls back.
type execFence struct {
	incarnation *conv
	acquired    bool
}

// fenceExec blocks new jobs and records which paired fences this operation
// installed. A prior fence survives even if its owner already left liveOwners.
func (r *Runner) fenceExec(ids []string) map[string]execFence {
	r.exec.fenceMu.Lock()
	defer r.exec.fenceMu.Unlock()
	fences := r.fenceWebResearch(ids)
	r.fenceCurlJobs(ids)
	if src := r.execJobs(); src != nil {
		for _, id := range ids {
			src.FenceOwner(id)
		}
	}
	return fences
}

// rollbackExec runs before releasing resumeMu. Parking can replace a loop
// without changing ownership of the temporary fence. Committed deletion
// permanently pins its incarnation and both fences until a genuine reopen.
func (r *Runner) rollbackExec(fences map[string]execFence, ids ...string) {
	for _, id := range ids {
		f := fences[id]
		if f.acquired && (f.incarnation == nil || !f.incarnation.deletionReleased.Load()) {
			r.unfenceExec(id)
		}
	}
}

// unfenceExec unconditionally lifts both fences for a genuine reopen or
// after rollbackExec has verified ownership.
func (r *Runner) unfenceExec(id string) {
	r.exec.fenceMu.Lock()
	defer r.exec.fenceMu.Unlock()
	r.webResearch.mu.Lock()
	delete(r.webResearch.fenced, id)
	r.webResearch.mu.Unlock()
	r.unfenceCurlJobs(id)
	if src := r.execJobs(); src != nil {
		src.UnfenceOwner(id)
	}
}

// stopExec ends conversation id's live exec jobs, each one's whole process
// group; an error means one may still run.
func (r *Runner) stopExec(id string) error {
	r.stopWebResearch(id, false)
	r.stopCurlJobs(id)
	src := r.execJobs()
	if src != nil {
		return src.StopOwner(id)
	}
	if !r.exec.deferred.Load() {
		// A runner with no hosted exec jobs.
		return nil
	}
	return r.stopExecHolders(id)
}

// execHolderSession is the part of a hosted exec job holder's session
// (execjob's hostedHolderSession) that names its owning conversation.
type execHolderSession struct {
	Kind  string `json:"kind"`
	Owner string `json:"owner"`
}

// stopExecHolders stops the exec job holders conversation id owns, for a
// daemon whose hosted exec jobs did not open (BindExecJobs(nil) after
// ExpectExecJobs): a job id started before the restart may still run under
// its holder, and nothing else would end it. A holder that does not stop
// is an error, so the close is refused rather than reported done over it.
func (r *Runner) stopExecHolders(id string) error {
	if r.opts.Holders == nil {
		return nil
	}
	select {
	case <-r.scanned:
	default:
		// The listing does not name a predecessor's holders yet.
		return errExecUnscanned
	}
	listing := r.opts.Holders.List()
	if listing.Incomplete {
		// The last scan could not read every holder's registration: one
		// of this conversation's may run unlisted.
		return errExecUnscanned
	}
	var errs []error
	for _, info := range listing.Holders {
		var s execHolderSession
		if json.Unmarshal(info.Session, &s) != nil || s.Kind != "exec" || s.Owner != id {
			continue
		}
		if err := r.opts.Holders.Stop(info.ID); err != nil && !exitAckPending(err) && !errors.Is(err, wsholder.ErrUnknownHolder) {
			errs = append(errs, fmt.Errorf("the hosted exec jobs did not open, and exec holder %s of %s did not stop: %w", info.ID, id, err))
		}
	}
	return errors.Join(errs...)
}
