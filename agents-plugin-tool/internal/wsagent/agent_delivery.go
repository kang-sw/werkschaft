// agent_delivery.go holds child delivery, expiry, retention, and token routing.
package wsagent

import (
	"errors"
	"fmt"
	"iter"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Delivery is one message for the delivery seam: its text and the sender's
// reply-id, told when the wake it asks is refused ("" tells no one).
// SystemNotice marks a daemon notice (a capability grant change): it is
// stored steered (Entry.Steer) so a running turn takes it at its next steer,
// and as Entry.SystemNotice so it is never a worker instruction and never
// wakes a worker fenced after a compaction rotation-cap abort.
type Delivery struct {
	From         string
	Text         string
	SystemNotice bool
}

type pendingDelivery struct {
	name   string
	sender string
}

// Deliver hands d to conversation id as its next input, waking it when it
// sleeps; the width cap does not apply. When it sleeps and its admission
// is refused now, the message still queues, it stays asleep, and the
// sender gets one notice (Options.WakeRefused).
func (r *Runner) Deliver(id string, d Delivery) (State, error) {
	if d.From != "" && r.IsRouterExplore(d.From) {
		return State{}, errClosed
	}
	target, err := r.open(id)
	if err != nil {
		return State{}, err
	}
	if target.boardReplace.Load() != nil {
		// A replacement reservation holds the predecessor idle until
		// its binding CAS retires it; the enqueue below refuses under
		// the write locks as the authoritative backstop.
		return State{}, ErrConversationBusy
	}
	checkout, dead, refusal := r.deliveryAdmission(target)
	sender := d.From
	if refusal != nil {
		// The notice below owns this send, even if close wins immediately
		// after enqueue. A later close only tells senders still owed notice.
		sender = ""
	}
	st, err := r.sendFrom(id, d.Text, false, sender, d.SystemNotice)
	if err != nil {
		return st, err
	}
	if refusal != nil {
		if dead != nil {
			r.tellUndeliverable(d.From, id, dead)
		} else {
			r.tellRefused(d.From, id, checkout, refusal.Error())
		}
	}
	return st, nil
}

// errNoticeWithdrawn: the notice was no longer due when it reached the inbox.
var errNoticeWithdrawn = errors.New("the notice was withdrawn")

// deliverSystemNotice is Deliver for a daemon notice (Delivery.SystemNotice)
// bound to open generation gen. It answers what Deliver hides: with mustWake, a
// conversation that cannot start on the notice now is an error, and nothing is
// queued. due is asked under the inbox write's locks, so it must take only leaf
// locks; false drops the notice.
func (r *Runner) deliverSystemNotice(id string, gen uint64, text string, mustWake bool, due func() bool) error {
	for {
		c, err := r.open(id)
		if err != nil {
			return err
		}
		if mustWake {
			if c.hiddenMirror.Load() {
				return errors.New("the session is hidden, so it takes no input")
			}
			if _, _, refusal := r.deliveryAdmission(c); refusal != nil {
				return refusal
			}
		}
		releaseInput, err := r.enterMigrationInput(id)
		if err != nil {
			return err
		}
		c.wmu.Lock()
		c.mu.Lock()
		if c.parkedOut {
			// Parked after open returned: open rehydrates it.
			c.mu.Unlock()
			c.wmu.Unlock()
			releaseInput()
			continue
		}
		switch {
		case c.closed || c.rec.OpenGen != gen:
			c.mu.Unlock()
			err = errClosed
		case !due():
			c.mu.Unlock()
			err = errNoticeWithdrawn
		default:
			_, err = c.enqueueInputLocked(text, false, false, "", true)
		}
		c.wmu.Unlock()
		releaseInput()
		return err
	}
}

// deliveryAdmission checks a wake before enqueue. Ordinary mail queues on
// refusal. An owned follow-up must instead fail without leaving input behind.
func (r *Runner) deliveryAdmission(c *conv) (string, *admissionRefusal, error) {
	var refusal error
	var dead *admissionRefusal
	checkout := ""
	c.mu.Lock()
	asleep := c.proc == nil && !c.turn
	rec := c.rec
	// A running process is checked from memory: its checkouts were
	// settled when it was loaded, and a release's notice updates them.
	// A sleeping one is about to start, a cold path, so its markers are
	// read: a release whose notice never reached this daemon still
	// refuses the wake and tells the sender.
	if asleep {
		checkout = c.releasedOnDiskLocked()
	} else {
		checkout = c.releasedLocked()
	}
	c.mu.Unlock()
	if err := r.checkStoredHarness(rec.Backend); err != nil {
		return checkout, dead, err
	}
	dead = r.deadBindingRefusal(rec, checkout)
	switch {
	case checkout != "":
		// Its checkout was released after it was bound: no launch, wake
		// or resume there, live process or not.
		refusal = checkoutReleasedRefusal(checkout)
	case asleep:
		// Ahead of the profile: its edits never mask a cross-harness refusal.
		if refusal = r.admitWorkerRecord(rec); refusal == nil {
			if rp, resolveErr := r.resolve(rec.Profile, rec.Root); resolveErr != nil {
				refusal = resolveErr
			} else {
				_, _, refusal = r.childAdmission(rec, rp.Definition)
			}
		}
	}
	return checkout, dead, refusal
}

// mailRelation is how sender, a reply-id, relates to rec through the
// Runner spawn lineage (Record.Parent): "parent" for rec's parent, "child"
// for a conversation rec spawned, else "peer"; "" for no sender (system
// mail). It is computed at each delivery, never stored.
func (r *Runner) mailRelation(rec Record, sender string) string {
	switch {
	case isRemoteSender(sender):
		return "remote"
	case sender == "":
		return ""
	case rec.Parent != nil && rec.Parent.ReplyID == sender:
		return "parent"
	}
	r.mu.Lock()
	child := r.childrenIndex[safeStopParent(rec.ReplyID, rec.Lead)][sender]
	r.mu.Unlock()
	if child {
		return "child"
	}
	if s, ok := r.memoryRecordOf(sender); ok && s.Parent != nil && s.Parent.ReplyID == rec.ReplyID {
		return "child"
	}
	return "peer"
}

// SpawnLabel is the label its spawner gave the spawned conversation whose
// reply-id is replyID (Record.Label of a conversation with a Parent), ""
// for a conversation the runner does not know or one nobody spawned. Mail
// delivery reads it for the sender legend; it reads memory only.
func (r *Runner) SpawnLabel(replyID string) string {
	rec, ok := r.memoryRecordOf(replyID)
	if !ok || rec.Parent == nil {
		return ""
	}
	return rec.Label
}

// childWaitingExpiry is how long a child may wait before it is deleted:
// agent.child_waiting_days, read once per runner.
func (r *Runner) childWaitingExpiry() time.Duration {
	r.expiryOnce.Do(func() {
		days := DefaultChildWaitingDays
		if r.opts.ChildWaitingDays > 0 {
			days = r.opts.ChildWaitingDays
		} else {
			resolver := wsconfig.NewResolver(r.opts.Config, map[string]string{wsconfig.ItemAgentChildWaitingDays: strconv.Itoa(DefaultChildWaitingDays)}, nil, nil)
			if rv, err := resolver.Get("", wsconfig.ItemAgentChildWaitingDays); err == nil {
				if n, err := strconv.Atoi(strings.TrimSpace(rv.Value)); err == nil && n > 0 {
					days = n
				}
			}
		}
		r.expiry = time.Duration(days) * 24 * time.Hour
	})
	return r.expiry
}

// childWaitingLocked reports a spawned child asleep with no turn and no
// input or claimed mail about to start one (a refused wake's does not
// count). Under mu.
func (c *conv) childWaitingLocked() bool {
	return !c.closed && !c.rec.Lead && c.rec.Parent != nil && c.proc == nil && !c.turn && !c.spawnPending &&
		(c.wakeRefused || c.sends <= max(c.settled.mark, c.voided) && len(c.rec.Mail) == 0)
}

// lastActive is a spawned record's expiry clock start.
func lastActive(rec Record) time.Time {
	for _, v := range []string{rec.LastActiveAt, rec.CreatedAt} {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

// expireIfDue has the runner delete a child waiting past its expiry
// (expireLater). It runs in the loop, on the heartbeat: no file is read.
func (c *conv) expireIfDue() {
	c.mu.Lock()
	due := !c.expiring && c.childWaitingLocked()
	rec := c.rec
	c.mu.Unlock()
	if !due {
		return
	}
	at := lastActive(rec)
	if at.IsZero() || c.r.opts.Now().Sub(at) < c.r.childWaitingExpiry() {
		return
	}
	// The expiry walk needs every open descendant registered before it can
	// decide whether closing the ancestor is safe.
	if !c.r.startupReady() {
		return
	}
	c.mu.Lock()
	c.expiring = true
	c.mu.Unlock()
	c.r.expireLaterFrom(c, rec.ReplyID)
}

// expireLater deletes waiting child id and its descendants, deepest first,
// off the caller's goroutine, unless a descendant is awake or id woke
// meanwhile.
func (r *Runner) expireLater(id string) {
	r.expireLaterFrom(nil, id)
}

// expireLaterFrom is expireLater for a conv's own heartbeat (expireIfDue):
// owner is the conv that set its expiring flag and runs this on its own
// loop. An early abort clears owner.expiring so a later heartbeat can retry;
// nil owner (the parked sweep) clears nothing.
func (r *Runner) expireLaterFrom(owner *conv, id string) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		if owner != nil {
			// Already on owner's loop: owner.do would block forever on the
			// unbuffered reqs channel, so clear the flag directly.
			owner.mu.Lock()
			owner.expiring = false
			owner.mu.Unlock()
		}
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		r.expireCheckedFrom(owner, id, true)
	}()
}

// expire is expireLater's body; it reports whether id was retired.
func (r *Runner) expire(id string) bool {
	return r.expireChecked(id, false)
}

func (r *Runner) expireChecked(id string, checkAge bool) bool {
	return r.expireCheckedFrom(nil, id, checkAge)
}

// expireCheckedFrom runs off owner's loop (expireLaterFrom's goroutine); a
// non-nil owner whose id is no longer known gets its expiring flag cleared
// through owner.do, a no-op once owner's loop has ended.
func (r *Runner) expireCheckedFrom(owner *conv, id string, checkAge bool) bool {
	c := r.convKnown(id) // rehydrates a parked child: its own loop closes it
	if c == nil {
		if owner != nil {
			owner.do(func() {
				owner.mu.Lock()
				owner.expiring = false
				owner.mu.Unlock()
			})
		}
		return false
	}
	c.mu.Lock()
	c.expiring = true // not parked again meanwhile
	c.mu.Unlock()
	if hook := r.opts.beforeExpiryClose; hook != nil {
		hook()
	}
	_, order, err := r.closeConversationExpiry(id, checkAge)
	if err != nil {
		if errors.Is(err, errClosed) {
			// Someone closed it meanwhile (a dashboard close): what they
			// closed is theirs to delete, not the expiry's.
			return false
		}
		fmt.Fprintf(r.opts.Log, "agent %s: expire: %v\n", id, err)
	}
	if len(order) == 0 {
		// A later heartbeat tries again.
		c.do(func() {
			c.mu.Lock()
			c.expiring = false
			c.mu.Unlock()
		})
		return false
	}
	for _, d := range order {
		wslive.DropRing(wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, d)))
		if rec, ok := r.memoryRecordOf(d); ok {
			r.notify(d, rec.Root)
		}
	}
	return true
}

var errExpiryAborted = errors.New("expiry aborted: conversation active")

type expiryIncarnation struct {
	conv         *conv
	parked       bool
	gen          uint64
	sends        uint64
	pageInputs   uint64
	settledN     uint64
	lastTurnMark uint64
}

func lastTurnMark(rec Record) uint64 {
	if rec.LastTurn == nil {
		return 0
	}
	return rec.LastTurn.Mark
}

func parkedSettledN(rec Record) uint64 {
	if rec.LastTurn != nil {
		return 1
	}
	return 0
}

// hasFreshDiskHeldLocked checks c.inbox on disk for any readable non-interrupt
// entry not yet reflected in c.held (for example, an out-of-band inbox write
// before InboxChanged reached the loop). Caller holds c.mu (and c.wmu in close
// paths). Only invoked on the rare expiry-commit path.
func (c *conv) hasFreshDiskHeldLocked() bool {
	names, err := wsinbox.Names(c.inbox)
	if err != nil {
		return false
	}
	for _, name := range names {
		if kind, known := c.heldKinds[name]; known {
			if kind.message {
				return true
			}
			continue
		}
		entry, err := wsinbox.ReadHeld(c.inbox, name)
		if err != nil {
			continue
		}
		if !entry.Interrupt {
			return true
		}
	}
	return false
}

// expiryPermittedLocked reports whether c still matches its snapshotted quiet
// incarnation and expiry age under c.wmu+c.mu.
func (c *conv) expiryPermittedLocked(isRoot bool, snap expiryIncarnation, checkAge bool, rootLastActive time.Time) bool {
	if c.closed || c.parkedOut || c.boardReplace.Load() != nil {
		return false
	}
	if len(c.inboxC) != 0 || c.mailWaitingLocked() || c.r.execLive(c.id) > 0 {
		return false
	}
	if !c.wakeRefused && (c.held > 0 || c.hasFreshDiskHeldLocked()) {
		return false
	}
	if c.sends != snap.sends || c.pageInputs != snap.pageInputs || c.settled.n != snap.settledN || lastTurnMark(c.rec) != snap.lastTurnMark {
		return false
	}
	if isRoot {
		at := lastActive(c.rec)
		return c.childWaitingLocked() && at.Equal(rootLastActive) && (!checkAge || (!at.IsZero() && c.r.opts.Now().Sub(at) >= c.r.childWaitingExpiry()))
	}
	return !c.awakeNoExecLocked()
}

type expiryPlan struct {
	root           string
	order          []string
	incarnations   map[string]expiryIncarnation
	treeNodes      map[string]bool
	checkAge       bool
	rootLastActive time.Time
}

func (c *conv) hasHeldInbox() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.held > 0 || len(c.heldKinds) > 0
}

func (r *Runner) planExpiry(id string, checkAge bool) (expiryPlan, bool) {
	root := safeStopParent(id, false)
	type snapNode struct {
		conv   *conv
		closed Record
		hasRec bool
		parked bool
		gen    uint64
	}
	// Snapshot the reachable subtree structure and incarnation generations under
	// r.mu without acquiring any conversation lock, then evaluate waiting/awake
	// state outside r.mu.
	r.mu.Lock()
	rootConv := r.convs[id]
	if rootConv == nil || r.unparking[id] != nil || r.pendingSpawns[root] > 0 {
		r.mu.Unlock()
		return expiryPlan{}, false
	}
	rootGen := r.convGen[id]
	edges := map[ParentRef][]string{}
	nodes := map[string]snapNode{}
	seen := map[string]bool{id: true}
	queue := []ParentRef{root}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		if r.pendingSpawns[parent] > 0 {
			r.mu.Unlock()
			return expiryPlan{}, false
		}
		children := r.childrenIndex[parent]
		if len(children) == 0 {
			continue
		}
		list := make([]string, 0, len(children))
		for cid := range children {
			list = append(list, cid)
			if seen[cid] {
				continue
			}
			if r.unparking[cid] != nil {
				r.mu.Unlock()
				return expiryPlan{}, false
			}
			seen[cid] = true
			if child := r.convs[cid]; child != nil {
				nodes[cid] = snapNode{conv: child, gen: r.convGen[cid]}
				// Enqueue both parent kinds so snapshot traversal never reads
				// child.rec.Lead under r.mu.
				queue = append(queue, ParentRef{Kind: ParentConversation, ReplyID: cid}, ParentRef{Kind: ParentLead, ReplyID: cid})
			} else if rec, ok := r.closedRecordLocked(cid); ok {
				nodes[cid] = snapNode{closed: rec, hasRec: true, parked: r.parked[cid], gen: r.convGen[cid]}
				queue = append(queue, safeStopParent(cid, rec.Lead))
			}
		}
		edges[parent] = list
	}
	r.mu.Unlock()

	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	rootConv.mu.Lock()
	at := lastActive(rootConv.rec)
	rootSends := rootConv.sends
	rootPageInputs := rootConv.pageInputs
	rootSettledN := rootConv.settled.n
	rootLastTurnMark := lastTurnMark(rootConv.rec)
	waiting := rootConv.childWaitingLocked() &&
		(rootConv.wakeRefused || rootConv.held == 0) &&
		len(rootConv.inboxC) == 0 && !rootConv.mailWaitingLocked() &&
		(!checkAge || (!at.IsZero() && now.Sub(at) >= expiry))
	rootConv.mu.Unlock()
	if !waiting || r.execLive(id) > 0 {
		return expiryPlan{}, false
	}
	type liveMark struct {
		sends        uint64
		pageInputs   uint64
		settledN     uint64
		lastTurnMark uint64
	}
	liveMarks := map[string]liveMark{}
	descendants, ok := expiryDescendants(root, func(parent ParentRef) iter.Seq[string] {
		return slices.Values(edges[parent])
	}, func(cid string) expiryNode {
		node, ok := nodes[cid]
		if !ok {
			return expiryNode{}
		}
		if node.conv != nil {
			node.conv.mu.Lock()
			defer node.conv.mu.Unlock()
			liveMarks[cid] = liveMark{
				sends:        node.conv.sends,
				pageInputs:   node.conv.pageInputs,
				settledN:     node.conv.settled.n,
				lastTurnMark: lastTurnMark(node.conv.rec),
			}
			quiet := !node.conv.parkedOut && !node.conv.awakeLocked() &&
				(node.conv.wakeRefused || node.conv.held == 0) &&
				len(node.conv.inboxC) == 0 && !node.conv.mailWaitingLocked()
			return expiryNode{
				parent: safeStopParent(cid, node.conv.rec.Lead),
				closed: node.conv.closed,
				quiet:  quiet,
			}
		}
		if node.hasRec {
			if node.parked {
				// Revalidated under admitsExpiryTree and on rehydration before any close.
				return expiryNode{parent: safeStopParent(cid, node.closed.Lead), quiet: r.execLive(cid) == 0}
			}
			return expiryNode{parent: safeStopParent(cid, node.closed.Lead), closed: true}
		}
		return expiryNode{}
	})
	if !ok {
		return expiryPlan{}, false
	}
	order := append(descendants, id)
	inc := make(map[string]expiryIncarnation, len(order))
	inc[id] = expiryIncarnation{
		conv:         rootConv,
		gen:          rootGen,
		sends:        rootSends,
		pageInputs:   rootPageInputs,
		settledN:     rootSettledN,
		lastTurnMark: rootLastTurnMark,
	}
	for _, cid := range descendants {
		n := nodes[cid]
		if n.conv != nil {
			m := liveMarks[cid]
			inc[cid] = expiryIncarnation{
				conv:         n.conv,
				gen:          n.gen,
				sends:        m.sends,
				pageInputs:   m.pageInputs,
				settledN:     m.settledN,
				lastTurnMark: m.lastTurnMark,
			}
		} else {
			inc[cid] = expiryIncarnation{
				parked:       n.parked,
				gen:          n.gen,
				sends:        n.closed.Sends,
				settledN:     parkedSettledN(n.closed),
				lastTurnMark: lastTurnMark(n.closed),
			}
		}
	}
	return expiryPlan{
		root:           id,
		order:          order,
		incarnations:   inc,
		treeNodes:      seen,
		checkAge:       checkAge,
		rootLastActive: at,
	}, true
}

// admitsExpiryTree revalidates the entire remaining expiry tree together under
// r.mu without blocking on any conversation lock (TryLock only, mirroring
// admitsSafeStop, retrying briefly on transient contention). Any new child,
// pending spawn, unpark, generation change, fresh root activity, pending
// inbox/mail signal, or live exec aborts expiry. missingRoot is true when the
// root vanished from both convs/parked and closed unexpectedly.
func (r *Runner) admitsExpiryTree(plan expiryPlan, remaining []string) (ok bool, missingRoot bool) {
	_, _, ok, missingRoot = r.admitsExpiryTreeWithFence(plan, remaining, false)
	return ok, missingRoot
}

// admitsAndFenceExpiryTree validates the full expiry tree and atomically
// installs the runner-level expiring barrier (r.expiring) and per-conv
// expiring flags under the same r.mu + TryLock(c.mu) hold, so no concurrent
// spawn can reserve or register a child under any node in the cascade.
func (r *Runner) admitsAndFenceExpiryTree(plan expiryPlan) (expiringDone chan struct{}, marked []*conv, ok bool, missingRoot bool) {
	return r.admitsExpiryTreeWithFence(plan, plan.order, true)
}

func (r *Runner) admitsExpiryTreeWithFence(plan expiryPlan, remaining []string, installFence bool) (expiringDone chan struct{}, marked []*conv, ok bool, missingRoot bool) {
	const maxTryLockRetries = 16
	for attempt := 0; attempt < maxTryLockRetries; attempt++ {
		fence, m, res, contended, missing := r.admitsExpiryTreeOnce(plan, remaining, installFence)
		if !contended {
			return fence, m, res, missing
		}
		if attempt < 8 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	return nil, nil, false, false
}

func (r *Runner) admitsExpiryTreeOnce(plan expiryPlan, remaining []string, installFence bool) (expiringDone chan struct{}, marked []*conv, ok bool, contended bool, missingRoot bool) {
	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	r.mu.Lock()
	var locked []*conv
	defer func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].mu.Unlock()
		}
		r.mu.Unlock()
	}()

	if r.convs[plan.root] == nil && !r.parked[plan.root] {
		if _, closed := r.closedRecordLocked(plan.root); !closed {
			return nil, nil, false, false, true
		}
		return nil, nil, false, false, false
	}

	root := safeStopParent(plan.root, false)
	queue := []ParentRef{root}
	visited := map[string]bool{plan.root: true}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		if r.pendingSpawns[parent] > 0 {
			return nil, nil, false, false, false
		}
		for cid := range r.childrenIndex[parent] {
			if !plan.treeNodes[cid] || r.unparking[cid] != nil {
				return nil, nil, false, false, false
			}
			if visited[cid] {
				continue
			}
			visited[cid] = true
			queue = append(queue, ParentRef{Kind: ParentConversation, ReplyID: cid}, ParentRef{Kind: ParentLead, ReplyID: cid})
		}
	}

	for _, nid := range remaining {
		snap, ok := plan.incarnations[nid]
		if !ok || r.unparking[nid] != nil || r.convGen[nid] != snap.gen {
			return nil, nil, false, false, false
		}
		if snap.parked {
			if !r.parked[nid] || r.convs[nid] != nil {
				return nil, nil, false, false, false
			}
			continue
		}
		c := r.convs[nid]
		if c == nil || c != snap.conv {
			return nil, nil, false, false, false
		}
		if !c.mu.TryLock() {
			return nil, nil, false, true, false
		}
		locked = append(locked, c)
		if c.closed || c.parkedOut || len(c.inboxC) != 0 || c.mailWaitingLocked() {
			return nil, nil, false, false, false
		}
		if !c.wakeRefused && c.held > 0 {
			return nil, nil, false, false, false
		}
		if c.sends != snap.sends || c.pageInputs != snap.pageInputs || c.settled.n != snap.settledN || lastTurnMark(c.rec) != snap.lastTurnMark {
			return nil, nil, false, false, false
		}
		if nid == plan.root {
			at := lastActive(c.rec)
			if !c.childWaitingLocked() || !at.Equal(plan.rootLastActive) || (plan.checkAge && (at.IsZero() || now.Sub(at) < expiry)) {
				return nil, nil, false, false, false
			}
		} else if c.awakeNoExecLocked() {
			return nil, nil, false, false, false
		}
	}

	if exec := r.exec.live.Load(); exec != nil {
		for _, nid := range remaining {
			if (*exec)[nid] > 0 {
				return nil, nil, false, false, false
			}
		}
	}
	if installFence {
		expiringDone = make(chan struct{})
		if r.expiring == nil {
			r.expiring = map[string]chan struct{}{}
		}
		for nid := range plan.treeNodes {
			r.expiring[nid] = expiringDone
		}
		for _, c := range locked {
			if !c.expiring {
				c.expiring = true
				marked = append(marked, c)
			}
		}
	}
	return expiringDone, marked, true, false, false
}

type expiryNode struct {
	parent ParentRef
	closed bool
	quiet  bool
}

// expiryDescendants collects the open descendants of a quiet expiry
// candidate, deepest first. A closed record can carry ancestry but breaks
// the cascade: every open record beyond it must meet its own expiry.
func expiryDescendants(root ParentRef, children func(ParentRef) iter.Seq[string], lookup func(string) expiryNode) ([]string, bool) {
	seen := map[string]bool{root.ReplyID: true}
	var out []string
	var walk func(ParentRef, bool) bool
	walk = func(parent ParentRef, throughClosed bool) bool {
		for id := range children(parent) {
			if seen[id] {
				return false
			}
			seen[id] = true
			child := lookup(id)
			if child.parent.ReplyID == "" {
				continue
			}
			if !child.closed && (throughClosed || !child.quiet) {
				return false
			}
			if !walk(child.parent, throughClosed || child.closed) {
				return false
			}
			if !child.closed {
				out = append(out, id)
			}
		}
		return true
	}
	ok := walk(root, false)
	return out, ok
}

var (
	_ wsdashboard.AgentForgetter     = (*Runner)(nil)
	_ wsdashboard.AgentForgetChecker = (*Runner)(nil)
)

// CanForgetClosed reports whether ForgetClosed would allow removing id's
// session directory, without evicting runner, durable, or SQLite state.
func (r *Runner) CanForgetClosed(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _, ok := r.canDropClosedLocked(id)
	return ok
}

func (r *Runner) removeWebResearchScratchOnPurge(rec Record) {
	if rec.WebResearchOnly && rec.Cwd != "" {
		if err := removeOwnedWebResearchScratchDir(r.opts.Dir, rec.Cwd); err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: delete scratch: %v\n", rec.ReplyID, err)
		}
	}
}

// ForgetClosed drops a closed or handed-off conversation and any private
// record. It returns whether the caller may remove the session directory.
func (r *Runner) ForgetClosed(id string) bool {
	if err := r.closeOwnedMini(id); err != nil {
		return false
	}
	rec, purge := r.forgetClosed(id)
	if purge && !r.CronKnown(id) {
		if rec.ReplyID != "" {
			r.removeWebResearchScratchOnPurge(rec)
			r.deleteDurableRecord(rec)
		}
		r.deleteMetaSession(id)
	}
	return purge
}

func (r *Runner) forgetClosed(id string) (Record, bool) {
	rec, purge := r.dropClosed(id)
	// Gone from the runner for good (not merely closed, and not open under
	// the same id): its scheduled prompts go with it.
	if purge && !r.CronKnown(id) {
		r.cronGone(id)
	}
	return rec, purge
}

func (r *Runner) canDropClosedLocked(id string) (Record, bool, bool) {
	rec, ok := r.closedRecordLocked(id)
	if ok && r.hasLiveDescendantsLocked(safeStopParent(id, rec.Lead), nil) {
		return Record{}, ok, false
	}
	// An ended dashboard row can become visible before its conversation
	// moves from convs to closed. Check both parent kinds without taking a
	// conversation lock under the registry lock.
	if r.convs[id] != nil &&
		(r.hasLiveDescendantsLocked(safeStopParent(id, false), nil) ||
			r.hasLiveDescendantsLocked(safeStopParent(id, true), nil)) {
		return Record{}, ok, false
	}
	return rec, ok, true
}

func (r *Runner) dropClosed(id string) (Record, bool) {
	r.mu.Lock()
	defer r.pruneClosedBase()
	defer r.mu.Unlock()
	rec, ok, canDrop := r.canDropClosedLocked(id)
	if !canDrop {
		return Record{}, false
	}
	r.removeClosedLocked(id)
	delete(r.deadRefusals, id)
	delete(r.mcpNamespaces, id)
	r.dropParkedLocked(id)
	if ok {
		r.unindexChildLocked(rec)
	}
	return rec, true
}

func (r *Runner) unindexChildLocked(rec Record) {
	if rec.Parent == nil {
		return
	}
	ids := r.childrenIndex[*rec.Parent]
	if !ids[rec.ReplyID] {
		return
	}
	delete(ids, rec.ReplyID)
	if len(ids) == 0 {
		delete(r.childrenIndex, *rec.Parent)
	}
	r.descendantRev.Add(1)
	r.descendantCache = nil
	r.execPresentationChangedLocked()
}

// hasLiveDescendantsLocked follows retained closed ancestry under r.mu.
// Either an open descendant or a reserved spawn still needs this record.
func (r *Runner) hasLiveDescendantsLocked(root ParentRef, startupOpen map[string]Record) bool {
	queue := []ParentRef{root}
	visited := map[string]bool{root.ReplyID: true}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		if r.pendingSpawns[parent] > 0 {
			return true
		}
		for id := range r.childrenIndex[parent] {
			if visited[id] {
				continue
			}
			visited[id] = true
			if _, pending := startupOpen[id]; pending || r.convs[id] != nil || r.parked[id] {
				return true
			}
			if child, ok := r.closedRecordLocked(id); ok {
				queue = append(queue, safeStopParent(id, child.Lead))
			}
		}
	}
	return false
}

// forget drops closed conversation id from the runner and deletes its
// session directory.
func (r *Runner) forget(id string) {
	rec, purge := r.forgetClosed(id)
	if !purge || rec.ReplyID == "" {
		return
	}
	r.deleteSessionRecord(rec)
	r.notify(id, rec.Root)
}

func (r *Runner) deleteSessionRecord(rec Record) bool {
	id := rec.ReplyID
	sessionDir := wsdashboard.SessionDir(r.opts.Dir, id)
	wslive.DropRing(wslive.RingDir(sessionDir))
	if !rec.Lead && rec.HolderID == "" && !rec.nativeDiscardedForClose() {
		r.discardChildNativeSession(&rec, r.opts.Now())
	}
	if err := os.RemoveAll(sessionDir); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: delete: %v\n", id, err)
		return false
	}
	r.removeWebResearchScratchOnPurge(rec)
	r.deleteDurableRecord(rec)
	r.deleteMetaSession(id)
	return true
}

// expiredAtStart picks the open spawned children a daemon start retires
// instead of serving, deepest first: each quiet (no turn open, no pending
// input, mail, or steer) past its expiry whose descendants are all quiet,
// with those descendants. An open descendant beyond a closed bridge blocks
// the cascade and is evaluated separately against its own expiry. A child
// whose input waits on a refused wake is not quiet here; its loop's
// heartbeat retires it once its start is refused again.
func (r *Runner) expiredAtStart(open []Record, dead map[string]*admissionRefusal) []string {
	return r.expiredAtStartProtected(open, dead, nil)
}

// The first len(open) nodes index open directly. Append only closed bridges
// reached from an open record, so unrelated history costs no startup work.
type startupExpiryNode struct {
	parent       int
	children     []int
	blocked, due bool
	expiryRoot   int // nearest independently expired ancestor, including self
}

func (r *Runner) startupExpiryTree(open []Record) ([]startupExpiryNode, map[ParentRef]int) {
	nodes := make([]startupExpiryNode, len(open))
	byRef := make(map[ParentRef]int, len(open))
	for i := range open {
		nodes[i].parent = -1
		byRef[safeStopParent(open[i].ReplyID, open[i].Lead)] = i
	}

	r.mu.Lock()
	for i := range open {
		child := i
		for ref := open[i].Parent; ref != nil; {
			if parent, ok := byRef[*ref]; ok {
				nodes[child].parent = parent
				break
			}
			summary, ok := r.closedIndex[ref.ReplyID]
			if !ok || *ref != safeStopParent(ref.ReplyID, summary.state.Lead) {
				break
			}
			// Index before following the next link, including on cycles.
			parent := len(nodes)
			byRef[*ref] = parent
			nodes[child].parent = parent
			nodes = append(nodes, startupExpiryNode{parent: -1})
			child, ref = parent, summary.state.Parent
		}
	}
	r.mu.Unlock()

	for i := range nodes {
		if parent := nodes[i].parent; parent >= 0 {
			nodes[parent].children = append(nodes[parent].children, i)
		}
	}
	return nodes, byRef
}

func (r *Runner) expiredAtStartProtected(open []Record, dead map[string]*admissionRefusal, protected map[string]bool) []string {
	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	nodes, byRef := r.startupExpiryTree(open)
	quiet := func(rec *Record) bool {
		mark := rec.Voided
		if rec.LastTurn != nil {
			mark = max(mark, rec.LastTurn.Mark)
		}
		holderOK := rec.HolderID == ""
		legacyOK := !hasLegacyChildMailKeys(rec.unknown)
		if rec.historicalAssociation {
			// Only a durably proven settled historical association may retire
			// with its retained holder identity; ordinary open children with a
			// holder stay on the genuine recovery/reattach path. Retired legacy
			// bookkeeping is inert, while still-owed or undecodable payload
			// protects the record from expiry.
			holderOK = true
			legacyOK = legacyMailSettledQuiet(*rec)
		}
		return !protected[rec.ReplyID] && rec.BoardSidecarRequest == "" &&
			(rec.PendingCompaction == nil || !rec.PendingCompaction.Resume) &&
			rec.DurableTurn == nil && len(rec.DurableSteers)+len(rec.DurableInboxClaims) == 0 &&
			legacyOK && dead[rec.ReplyID] == nil && !rec.Lead && rec.Parent != nil && holderOK && !rec.TurnOpen &&
			rec.Sends <= mark && len(rec.Queued)+len(rec.Mail)+len(rec.Reports)+len(rec.Steered) == 0
	}
	// Each link propagates protection at most once. Every closed node in
	// this tree has an open descendant, so it always breaks a cascade.
	protect := func(i int) {
		for i >= 0 && !nodes[i].blocked {
			nodes[i].blocked = true
			i = nodes[i].parent
		}
	}
	for i := range nodes {
		if i >= len(open) || !quiet(&open[i]) {
			protect(i)
		} else if at := lastActive(open[i]); !at.IsZero() && now.Sub(at) >= expiry {
			nodes[i].due = true
		}
	}

	// Only rooted components are safe to expire. Remember which expiry
	// lets each young child retire, even under another expired ancestor.
	var candidates []string
	var visit func(int, int)
	visit = func(i, root int) {
		n := &nodes[i]
		if n.blocked {
			root = -1
		} else if n.due {
			root = i
		}
		n.expiryRoot = root
		for _, child := range n.children {
			visit(child, root)
		}
		if root >= 0 {
			candidates = append(candidates, open[i].ReplyID)
		}
	}
	for i := range nodes {
		if nodes[i].parent < 0 {
			visit(i, -1)
		}
	}

	peeker, ok := r.opts.Mail.(MailPeeker)
	if !ok || len(candidates) == 0 {
		return candidates
	}
	// Peek only the proposed retirements, outside the runner lock.
	changed := false
	for _, id := range candidates {
		i := byRef[safeStopParent(id, false)]
		rec := &open[i]
		senders, err := peeker.PeekMailSenders(rec.Root, rec.WSKey)
		if err != nil || len(senders) > 0 {
			if protected != nil {
				protected[id] = true
			}
			protect(i)
			changed = true
		}
	}
	if !changed {
		return candidates
	}
	// When mail blocks an ancestor, young siblings lose its cascade.
	// Independently expired branches still qualify with their young.
	return slices.DeleteFunc(candidates, func(id string) bool {
		i := byRef[safeStopParent(id, false)]
		return nodes[nodes[i].expiryRoot].blocked
	})
}

// agentTokenRequest is the token route's body for the agent.* ops.
type agentTokenRequest struct {
	AgentSpawnRequest
	Address string `json:"address"`
}

// serveAgentToken serves a token holder's agent.* op (serveToken).
func (r *Runner) serveAgentToken(w http.ResponseWriter, req *http.Request, caller *conv, op, allowedTools string) {
	if op == "agent.grant" {
		var body AgentGrantRequest
		if !decode(w, req, &body) {
			return
		}
		result, err := r.AgentGrant(req.Context(), r.holderCaller(caller.record()), body)
		writeAnswer(w, http.StatusOK, result, err)
		return
	}
	if op == "agent.revoke" {
		var body AgentRevokeRequest
		if !decode(w, req, &body) {
			return
		}
		result, err := r.AgentRevoke(r.holderCaller(caller.record()), body)
		writeAnswer(w, http.StatusOK, result, err)
		return
	}
	if op == AgentSpawnBatchTool {
		var body AgentBatchRequest
		if !decode(w, req, &body) {
			return
		}
		ac := r.holderCaller(caller.record())
		ac.AllowedTools = allowedTools
		res, err := r.AgentSpawnBatch(ac, body, nil)
		writeAnswer(w, http.StatusCreated, res, err)
		return
	}
	if op == AgentCollectionReleaseTool {
		var body struct {
			ID string `json:"id"`
		}
		if !decode(w, req, &body) {
			return
		}
		err := r.AgentCollectionRelease(r.holderCaller(caller.record()), body.ID)
		writeAnswer(w, http.StatusOK, map[string]string{"id": body.ID}, err)
		return
	}
	if op == AgentSpawnPlaybookTool {
		var body AgentPlaybookSpawnRequest
		if !decode(w, req, &body) {
			return
		}
		ac := r.holderCaller(caller.record())
		ac.AllowedTools = allowedTools
		res, err := r.AgentSpawnPlaybook(ac, body, nil)
		writeAnswer(w, http.StatusCreated, res, err)
		return
	}
	var body agentTokenRequest
	if !decode(w, req, &body) {
		return
	}
	ac := r.holderCaller(caller.record())
	switch op {
	case "agent.spawn":
		res, err := r.AgentSpawn(ac, body.AgentSpawnRequest)
		writeAnswer(w, http.StatusCreated, res, err)
	case "agent.interrupt":
		res, err := r.AgentInterrupt(ac, body.Address)
		writeAnswer(w, http.StatusOK, res, err)
	case "agent.list":
		writeAnswer(w, http.StatusOK, map[string]any{"agents": r.AgentList(ac)}, nil)
	case "agent.tiers":
		res, err := r.AgentTiers(ac)
		writeAnswer(w, http.StatusOK, res, err)
	default:
		http.Error(w, "unknown agent route", http.StatusNotFound)
	}
}
