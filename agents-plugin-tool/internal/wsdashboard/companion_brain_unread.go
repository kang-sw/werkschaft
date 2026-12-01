package wsdashboard

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wslive"
)

// The Companion Brain's unread normal replies live in daemon RAM only: the
// count is derived from the pinned in-RAM ring the observer already reads
// (companionRing), it is never persisted (like the messenger's unread
// markers, companion_messenger_ring.go), and a daemon restart starts at 0.
// The rail stream carries it as an additive T0 event an older page ignores;
// POST companionBrainReadRoute zeroes it, and an older daemon answers that
// route 404, which the page ignores.
const (
	companionBrainUnreadEvent = "companion-brain-unread"
	companionBrainReadRoute   = "/api/companion/brain/read"
	companionBrainReadLimit   = 4 << 10
)

// CompanionBrainUnreadEvent is the companion-brain-unread rail payload and
// the mark-read route's answer.
type CompanionBrainUnreadEvent struct {
	Epoch   string `json:"epoch,omitempty"`
	ReplyID string `json:"replyId"`
	Unread  int    `json:"unread"`
	Seq     uint64 `json:"seq"`
}

// companionBrainUnreadHub is the unread tracker and its latest-value hub: a
// rail stream sends only the newest payload, never a backlog.
type companionBrainUnreadHub struct {
	mu       sync.Mutex
	replyID  string
	seeded   bool
	lastRing string
	unread   int
	seq      uint64
	payload  []byte
	wake     chan struct{}
}

// current returns the newest payload, its seq, and the channel the next
// publish closes. Before any publish it is a zero count, so every rail stream
// opens with one event: the page reads its presence as "this daemon tracks
// Brain unread" and stops falling back to the legacy phone count.
func (h *companionBrainUnreadHub) current() (uint64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	payload := h.payload
	if payload == nil {
		payload, _ = json.Marshal(CompanionBrainUnreadEvent{ReplyID: h.replyID})
	}
	return h.seq, payload, h.wake
}

// count returns the unread count of replyID; 0 for any other session.
func (h *companionBrainUnreadHub) count(replyID string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if replyID == "" || replyID != h.replyID {
		return 0
	}
	return h.unread
}

// publishLocked builds and broadcasts the current state. h.mu is held.
func (h *companionBrainUnreadHub) publishLocked(epoch string) CompanionBrainUnreadEvent {
	h.seq++
	ev := CompanionBrainUnreadEvent{Epoch: epoch, ReplyID: h.replyID, Unread: h.unread, Seq: h.seq}
	payload, err := json.Marshal(ev)
	if err != nil {
		return ev
	}
	h.payload = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
	return ev
}

// reset rebinds the tracker to replyID with nothing unread and publishes
// when the session or the count changed.
func (h *companionBrainUnreadHub) reset(epoch, replyID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := h.replyID != replyID || h.unread != 0 || h.payload == nil
	h.replyID, h.seeded, h.lastRing, h.unread = replyID, false, "", 0
	if changed {
		h.publishLocked(epoch)
	}
}

// markRead zeroes the count when replyID is empty or names the tracked
// session, publishing only on a change; it returns the current state.
func (h *companionBrainUnreadHub) markRead(epoch, replyID string) CompanionBrainUnreadEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	if (replyID == "" || replyID == h.replyID) && h.unread != 0 {
		h.unread = 0
		return h.publishLocked(epoch)
	}
	return CompanionBrainUnreadEvent{Epoch: epoch, ReplyID: h.replyID, Unread: h.unread, Seq: h.seq}
}

// observe folds the ring records newer than the cursor into the count. It
// mirrors observeBrainRing's seeding: a quiet (notify) first look only sets
// the cursor, since its newest record may be old; a RingAppended first look
// inspects only the newest record so history never counts.
func (h *companionBrainUnreadHub) observe(epoch, replyID string, ring []wslive.RingRecord, quiet bool) {
	if len(ring) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.replyID != replyID {
		h.replyID, h.seeded, h.lastRing, h.unread = replyID, false, "", 0
	}
	var fresh []wslive.RingRecord
	switch {
	case !h.seeded && quiet:
		h.seeded = true
	case !h.seeded:
		h.seeded = true
		fresh = ring[len(ring)-1:]
	default:
		start := 0
		for i := len(ring) - 1; i >= 0; i-- {
			if ring[i].Name == h.lastRing {
				start = i + 1
				break
			}
		}
		fresh = ring[start:]
	}
	h.lastRing = ring[len(ring)-1].Name
	prev := h.unread
	for _, rec := range fresh {
		switch {
		case isPuppeteerSelfRing(rec):
		case rec.Kind == wslive.RingUser:
			// The owner wrote to the Brain, so they read what came before.
			h.unread = 0
		case companionBrainUnreadReply(rec):
			h.unread++
		}
	}
	if h.unread != prev || h.payload == nil {
		h.publishLocked(epoch)
	}
}

// seed sets the ring cursor from a pinned ring before the first append, as
// directorObserveBrainSnapshot does for the Puppeteer watch, so the first live
// append counts every record after it. It never publishes and keeps an
// existing cursor for replyID.
func (h *companionBrainUnreadHub) seed(replyID string, ring []wslive.RingRecord) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.replyID != replyID {
		h.replyID, h.seeded, h.lastRing, h.unread = replyID, false, "", 0
	}
	if h.seeded {
		return
	}
	h.seeded = true
	if len(ring) > 0 {
		h.lastRing = ring[len(ring)-1].Name
	}
}

// seededFor reports whether the tracker already holds a ring cursor for
// replyID, so the per-Publish seed hook skips the ring read once seeded.
func (h *companionBrainUnreadHub) seededFor(replyID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.replyID == replyID && h.seeded
}

// companionBrainUnreadReply reports whether rec is a normal assistant reply:
// a non-empty reply row. Tool rows (calls and results), turn summaries, mail,
// wakes, commands, notices, and compactions never count.
func companionBrainUnreadReply(rec wslive.RingRecord) bool {
	return rec.Kind == wslive.RingReply && strings.TrimSpace(rec.Text) != ""
}

// observeBrainUnread updates the Brain unread count from the pinned RAM ring
// (no file read: companionRing skips an unpinned ring). It runs whatever the
// avatar state, so the count is right when the avatar turns on later.
func (d *Daemon) observeBrainUnread(replyID string, quiet bool) {
	if d == nil || replyID == "" || replyID != d.CompanionBrainReplyID() {
		return
	}
	ring := d.companionRing(replyID)
	d.companionBrainUnread.observe(d.companionEpoch(), replyID, ring, quiet)
}

// seedBrainUnread runs on a Brain snapshot: once per Brain session it takes
// the ring cursor from the pinned RAM ring (an unpinned ring is left to the
// first append's newest-record rule; nothing is read from disk).
func (d *Daemon) seedBrainUnread(replyID string) {
	if d == nil || replyID == "" || d.companionBrainUnread.seededFor(replyID) {
		return
	}
	if !wslive.RingPinned(wslive.RingDir(SessionDir(d.dir, replyID))) {
		return
	}
	d.companionBrainUnread.seed(replyID, d.companionRing(replyID))
}

// CompanionBrainUnread returns the unread normal-reply count of the active
// Brain session.
func (d *Daemon) CompanionBrainUnread() int {
	if d == nil {
		return 0
	}
	return d.companionBrainUnread.count(d.CompanionBrainReplyID())
}

// handleCompanionBrainRead zeroes the in-RAM unread count. The body may name
// the replyId the page saw; a stale one (after a handoff) changes nothing.
// It touches no file and needs the Brain viewer's checks plus the daemon's
// own Origin, since it is a write.
func (d *Daemon) handleCompanionBrainRead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if _, ok := d.companionBrainViewer(r); !ok || !sameOrigin(r) {
		writeConfigError(w, configForbidden)
		return
	}
	var body struct {
		ReplyID string `json:"replyId"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		r.Body = http.MaxBytesReader(w, r.Body, companionBrainReadLimit)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid companion brain read payload", http.StatusBadRequest)
			return
		}
	}
	replyID := strings.TrimSpace(body.ReplyID)
	if replyID == "" {
		replyID = d.CompanionBrainReplyID()
	}
	if replyID == "" || replyID != d.CompanionBrainReplyID() {
		writeJSON(w, http.StatusOK, CompanionBrainUnreadEvent{Epoch: d.companionEpoch(), ReplyID: d.CompanionBrainReplyID(), Unread: d.CompanionBrainUnread()})
		return
	}
	writeJSON(w, http.StatusOK, d.companionBrainUnread.markRead(d.companionEpoch(), replyID))
}
