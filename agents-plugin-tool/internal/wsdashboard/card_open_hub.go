package wsdashboard

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const (
	// cardOpenQueueMax bounds a session's queue and each page's mailbox.
	cardOpenQueueMax = 16
	cardOpenQueueTTL = 30 * time.Minute
)

// Why a request was discarded, for the daemon log.
const (
	cardOpenExpired  = "expired"
	cardOpenOverflow = "queue overflow"
	cardOpenReplaced = "replaced by a newer request"
	cardOpenClosed   = "session closed"
)

// cardOpenItem is one accepted request. The hub's lock guards holds and
// written; the rest never changes once published.
type cardOpenItem struct {
	id    string
	seq   uint64
	at    time.Time
	kind  CardOpenKind
	path  string
	line  int
	focus bool
	// outside is non-nil only for a retained owner confirmation.
	outside *cardOpenOutside
	// holds counts the queue and mailboxes that still hold the item, written
	// that a page received it. An item that leaves its last holder unwritten
	// is discarded or queued again, never lost silently.
	holds   int
	written bool
}

func (i *cardOpenItem) sameCard(o *cardOpenItem) bool {
	if i.outside != nil || o.outside != nil {
		return i.id == o.id
	}
	return i.kind == o.kind && i.path == o.path && i.line == o.line
}

// cardOpenDiscard names a request that will never open and why. Hub calls
// return them for the caller to log without the lock.
type cardOpenDiscard struct{ id, reason string }

// drop releases one hold on i; the last one discards an unwritten item.
func (i *cardOpenItem) drop(reason string, out *[]cardOpenDiscard) {
	if i.holds--; i.holds == 0 && !i.written {
		*out = append(*out, cardOpenDiscard{i.id, reason})
	}
}

// cardOpenHub holds every session's card opens in memory, keyed by reply ID.
// No call into the agent runner or the file system happens under its lock:
// a session's close clears it from the runner's own loop.
type cardOpenHub struct {
	mu sync.Mutex
	// now is a fixture clock; nil is time.Now.
	now func() time.Time
	seq uint64
	// closes counts cleared sessions, so a request checked before a close
	// cannot be queued after it.
	closes   uint64
	sessions map[string]*cardOpenSession
	// confirmations is a direct request-ID index, separate from delivery.
	confirmations map[string]*cardOpenItem
}

// cardOpenSession is one session's queue, used while no page can take a
// request, and its subscribed pages.
type cardOpenSession struct {
	pending       []*cardOpenItem
	confirmations []*cardOpenItem
	subs          []*cardOpenSub
}

// cardOpenSub is one page stream's subscription.
type cardOpenSub struct {
	replyID string
	owner   bool
	// snap is the asset snapshot the page runs. Once the daemon's moved on,
	// the page is about to reload and takes nothing.
	snap *wsdevassets.Snapshot
	box  []*cardOpenItem
	// writing is the item the stream is sending; it is not replaced or
	// evicted meanwhile.
	writing *cardOpenItem
	wake    chan struct{}
}

func (s *cardOpenSub) live() bool { return s.snap == wsdevassets.Current() }

func (s *cardOpenSub) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (h *cardOpenHub) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *cardOpenHub) sessionLocked(replyID string) *cardOpenSession {
	s := h.sessions[replyID]
	if s == nil {
		if h.sessions == nil {
			h.sessions = map[string]*cardOpenSession{}
		}
		s = &cardOpenSession{}
		h.sessions[replyID] = s
	}
	return s
}

func (h *cardOpenHub) forgetIdleLocked(replyID string) {
	if s := h.sessions[replyID]; s != nil && len(s.pending) == 0 && len(s.confirmations) == 0 && len(s.subs) == 0 {
		delete(h.sessions, replyID)
	}
}

// expireLocked drops the items of box past their time to live.
func (h *cardOpenHub) expireLocked(box []*cardOpenItem, out *[]cardOpenDiscard) []*cardOpenItem {
	now := h.clock()
	return slices.DeleteFunc(box, func(i *cardOpenItem) bool {
		expired := now.Sub(i.at) >= cardOpenQueueTTL
		if expired {
			i.drop(cardOpenExpired, out)
		}
		return expired
	})
}

// putCardOpens adds items to box in request order. A newer request for the
// same card replaces the older one, then the oldest leave a full box; keep,
// the item being written, does neither.
func putCardOpens(box []*cardOpenItem, keep *cardOpenItem, out *[]cardOpenDiscard, items ...*cardOpenItem) []*cardOpenItem {
	for _, i := range items {
		i.holds++
	}
	box = append(box, items...)
	slices.SortStableFunc(box, func(a, b *cardOpenItem) int { return cmp.Compare(a.seq, b.seq) })
	for n := 0; n < len(box); {
		if old := box[n]; old != keep && slices.ContainsFunc(box[n+1:], old.sameCard) {
			old.drop(cardOpenReplaced, out)
			box = slices.Delete(box, n, n+1)
			continue
		}
		n++
	}
	for len(box) > cardOpenQueueMax {
		n := 0
		if box[n] == keep {
			n++
		}
		box[n].drop(cardOpenOverflow, out)
		box = slices.Delete(box, n, n+1)
	}
	return box
}

func (h *cardOpenHub) closeCount() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closes
}

// publish hands item to every page that can take it, or queues it when none
// can, and returns how many took it. It refuses (ok false) when a session
// closed since closes was read: the caller checks again.
func (h *cardOpenHub) publish(replyID, boot string, closes uint64, item *cardOpenItem) (live int, drops []cardOpenDiscard, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closes != closes {
		return 0, nil, false
	}
	h.seq++
	item.seq, item.at = h.seq, h.clock()
	item.id = fmt.Sprintf("%s-%d", boot, item.seq)
	s := h.sessionLocked(replyID)
	h.expireConfirmationsLocked(s, &drops)
	if item.outside != nil {
		if h.confirmations == nil {
			h.confirmations = make(map[string]*cardOpenItem)
		}
		for len(s.confirmations) >= cardOpenQueueMax {
			h.removeConfirmationLocked(s.confirmations[0], cardOpenOverflow, &drops)
		}
		h.confirmations[item.id] = item
		s.confirmations = append(s.confirmations, item)
		item.holds++ // The pending decision survives delivery and page detach.
	}
	for _, sub := range s.subs {
		if sub.live() && (item.outside == nil || sub.owner) {
			live++
			sub.box = putCardOpens(sub.box, sub.writing, &drops, item)
			sub.signal()
		}
	}
	if live == 0 && item.outside == nil {
		s.pending = putCardOpens(h.expireLocked(s.pending, &drops), nil, &drops, item)
	}
	return live, drops, true
}

// attach subscribes a page that runs snap; it takes the whole queue.
func (h *cardOpenHub) attach(replyID string, snap *wsdevassets.Snapshot, owner ...bool) (*cardOpenSub, []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub := &cardOpenSub{replyID: replyID, snap: snap, owner: len(owner) > 0 && owner[0], wake: make(chan struct{}, 1)}
	s := h.sessionLocked(replyID)
	s.subs = append(s.subs, sub)
	return sub, h.claimLocked(s, sub)
}

// refresh moves sub to snap, a new snapshot with the same asset ID.
func (h *cardOpenHub) refresh(sub *cardOpenSub, snap *wsdevassets.Snapshot) []cardOpenDiscard {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub.snap = snap
	return h.claimLocked(h.sessionLocked(sub.replyID), sub)
}

func (h *cardOpenHub) claimLocked(s *cardOpenSession, sub *cardOpenSub) (drops []cardOpenDiscard) {
	if !sub.live() {
		return nil
	}
	h.expireConfirmationsLocked(s, &drops)
	if sub.owner {
		sub.box = putCardOpens(sub.box, sub.writing, &drops, s.confirmations...)
	}
	queued := h.expireLocked(s.pending, &drops)
	s.pending = nil
	for _, i := range queued {
		i.holds--
	}
	sub.box = putCardOpens(sub.box, sub.writing, &drops, queued...)
	return drops
}

// next marks sub's oldest item as being written and returns it, nil for none.
// The stream then settles it.
func (h *cardOpenHub) next(sub *cardOpenSub) (*cardOpenItem, []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var drops []cardOpenDiscard
	if s := h.sessions[sub.replyID]; s != nil {
		h.expireConfirmationsLocked(s, &drops)
	}
	sub.box = h.expireLocked(sub.box, &drops)
	if len(sub.box) == 0 {
		return nil, drops
	}
	sub.writing = sub.box[0]
	return sub.writing, drops
}

// wrote takes item, which sub's page received, out of its mailbox.
func (h *cardOpenHub) wrote(sub *cardOpenSub, item *cardOpenItem) {
	h.mu.Lock()
	defer h.mu.Unlock()
	item.written = true
	h.settleLocked(sub, item, "", nil)
}

// reject takes item out of sub's mailbox unwritten.
func (h *cardOpenHub) reject(sub *cardOpenSub, item *cardOpenItem, reason string) (drops []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if item.outside != nil {
		h.removeConfirmationLocked(item, reason, &drops)
	} else {
		h.settleLocked(sub, item, reason, &drops)
	}
	return drops
}

// settleLocked is a no-op for an item a session close already took.
func (h *cardOpenHub) settleLocked(sub *cardOpenSub, item *cardOpenItem, reason string, out *[]cardOpenDiscard) {
	if sub.writing == item {
		sub.writing = nil
	}
	if n := slices.Index(sub.box, item); n >= 0 {
		sub.box = slices.Delete(sub.box, n, n+1)
		item.drop(reason, out)
	}
}

// postpone leaves the item being written in sub's mailbox.
func (h *cardOpenHub) postpone(sub *cardOpenSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub.writing = nil
}

// detach ends sub. Items no other page holds or received go to one other live
// page, else back to the queue, with their IDs, order and age.
func (h *cardOpenHub) detach(sub *cardOpenSub) (drops []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessionLocked(sub.replyID)
	defer h.forgetIdleLocked(sub.replyID)
	s.subs = slices.DeleteFunc(s.subs, func(o *cardOpenSub) bool { return o == sub })
	var left []*cardOpenItem
	for _, i := range sub.box {
		if i.holds--; i.holds == 0 && !i.written {
			left = append(left, i)
		}
	}
	sub.box, sub.writing = nil, nil
	if len(left) == 0 {
		return nil
	}
	if n := slices.IndexFunc(s.subs, (*cardOpenSub).live); n >= 0 {
		o := s.subs[n]
		o.box = putCardOpens(o.box, o.writing, &drops, left...)
		o.signal()
		return drops
	}
	s.pending = h.expireLocked(putCardOpens(s.pending, nil, &drops, left...), &drops)
	return drops
}

// clear discards every request of a closed session; its pages stay subscribed
// for a reopen.
func (h *cardOpenHub) clear(replyID string) (drops []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closes++
	s := h.sessions[replyID]
	if s == nil {
		return nil
	}
	for len(s.confirmations) > 0 {
		h.removeConfirmationLocked(s.confirmations[0], cardOpenClosed, &drops)
	}
	for _, i := range s.pending {
		i.drop(cardOpenClosed, &drops)
	}
	s.pending = nil
	for _, sub := range s.subs {
		for _, i := range sub.box {
			i.drop(cardOpenClosed, &drops)
		}
		sub.box, sub.writing = nil, nil
	}
	h.forgetIdleLocked(replyID)
	return drops
}

// Only a session's bounded (at most 16) pending decisions are inspected.
// Metadata/decision lookup uses the direct index, never a scan of all leads.
func (h *cardOpenHub) expireConfirmationsLocked(s *cardOpenSession, out *[]cardOpenDiscard) {
	for n := 0; n < len(s.confirmations); {
		item := s.confirmations[n]
		if h.clock().Sub(item.at) >= cardOpenQueueTTL {
			h.removeConfirmationLocked(item, cardOpenExpired, out)
		} else {
			n++
		}
	}
}

// removeConfirmationLocked releases the retained decision and all delivery
// copies. In-flight readers still must atomically consume before approval.
func (h *cardOpenHub) removeConfirmationLocked(item *cardOpenItem, reason string, out *[]cardOpenDiscard) {
	if h.confirmations[item.id] != item {
		return
	}
	delete(h.confirmations, item.id)
	s := h.sessions[item.outside.replyID]
	s.confirmations = slices.DeleteFunc(s.confirmations, func(i *cardOpenItem) bool { return i == item })
	for _, sub := range s.subs {
		h.settleLocked(sub, item, reason, out)
	}
	item.drop(reason, out)
}

// confirmation reads or consumes one pending decision under the same lock.
// Path and runner checks belong to the caller, outside this critical section.
func (h *cardOpenHub) confirmation(id string, consume bool) (*cardOpenItem, []cardOpenDiscard) {
	h.mu.Lock()
	defer h.mu.Unlock()
	item := h.confirmations[id]
	if item == nil {
		return nil, nil
	}
	var drops []cardOpenDiscard
	if h.clock().Sub(item.at) >= cardOpenQueueTTL {
		h.removeConfirmationLocked(item, cardOpenExpired, &drops)
		h.forgetIdleLocked(item.outside.replyID)
		return nil, drops
	}
	if consume {
		item.written = true // A decision is consumption, not a delivery discard.
		h.removeConfirmationLocked(item, "", &drops)
		h.forgetIdleLocked(item.outside.replyID)
	}
	return item, drops
}
