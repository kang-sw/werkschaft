package mcp

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// whiteboard_staged.go applies the board changes a user staged with messages
// (wsinbox's staged-action journal) to the session's held board. Every replay
// of one inbox runs under that board's admission lock: one replay when the
// board is opened, before anyone sees it, and one for each delivery.

var _ wsdashboard.StagedActionSource = (*DashboardSessionSource)(nil)

const (
	// stagedFailuresMax bounds the failures one session's page shows.
	stagedFailuresMax = 16
	// stagedInboxesMax bounds the sessions with kept state. One that is pending
	// is never dropped for it.
	stagedInboxesMax = 256

	// Reason codes beside the ones BoardDB.ApplyStagedActions reports.
	stagedReasonStore   = "store"
	stagedReasonMissing = "missing"
)

// errStagedPending asks the caller for another replay: an accepted revocation
// is in force, but not in the journal yet.
var errStagedPending = errors.New("an accepted staged action still waits for its durable marker")

// stagedBatch is what one delivery hands to the replay of its admission.
type stagedBatch struct {
	accepted   []string
	unprepared []wsinbox.StagedDelivery
}

// stagedInbox is the memory one session's replays share. It outlives the
// session's board slot.
type stagedInbox struct {
	// mu serializes the replays and guards fallbacks and accepted. It is taken
	// after whiteboardSlot.mu and before any board lock.
	mu        sync.Mutex
	fallbacks wsinbox.StagedFallbacks
	// accepted holds, sorted, the delivered entries whose prepared marker could
	// not be moved to the accepted ones yet. Every replay tries again.
	accepted []string

	// Guarded by stagedInboxes.mu.
	users    int
	used     uint64 // stagedInboxes.clock at the last use
	pending  bool   // the last replay left what only this memory knows
	retry    bool   // the last replay left something to repeat
	failures []wsinbox.StagedActionFailure
}

// stagedInboxes holds a stagedInbox for each session that needs one, by reply
// ID. Its mu is a leaf lock.
type stagedInboxes struct {
	mu    sync.Mutex
	clock uint64
	byID  map[string]*stagedInbox
}

func (t *stagedInboxes) acquire(replyID string) *stagedInbox {
	t.mu.Lock()
	defer t.mu.Unlock()
	in := t.byID[replyID]
	if in == nil {
		if t.byID == nil {
			t.byID = map[string]*stagedInbox{}
		}
		in = new(stagedInbox)
		t.byID[replyID] = in
	}
	t.clock++
	in.users, in.used = in.users+1, t.clock
	return in
}

// release ends one use and drops what no longer has to be kept.
func (t *stagedInboxes) release(replyID string, in *stagedInbox) {
	t.mu.Lock()
	defer t.mu.Unlock()
	in.users--
	if in.users == 0 && !in.pending && !in.retry && len(in.failures) == 0 {
		t.dropLocked(replyID, in)
		return
	}
	for len(t.byID) > stagedInboxesMax {
		oldestID, oldest := "", (*stagedInbox)(nil)
		for id, other := range t.byID {
			if other.users == 0 && !other.pending && (oldest == nil || other.used < oldest.used) {
				oldestID, oldest = id, other
			}
		}
		if oldest == nil {
			return
		}
		delete(t.byID, oldestID)
	}
}

func (t *stagedInboxes) dropLocked(replyID string, in *stagedInbox) {
	if t.byID[replyID] == in {
		delete(t.byID, replyID)
	}
}

// forget drops a session that left the index, unless it is pending.
func (t *stagedInboxes) forget(replyID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if in := t.byID[replyID]; in != nil && in.users == 0 && !in.pending {
		delete(t.byID, replyID)
	}
}

func (t *stagedInboxes) failures(replyID string) []wsinbox.StagedActionFailure {
	t.mu.Lock()
	defer t.mu.Unlock()
	if in := t.byID[replyID]; in != nil {
		return slices.Clone(in.failures)
	}
	return nil
}

func (t *stagedInboxes) needsRetry(replyID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	in := t.byID[replyID]
	return in != nil && (in.retry || in.pending)
}

// record publishes one replay's outcome and reports whether the shown failures
// changed. settled holds, by topic, the newest entry whose action took effect:
// it makes that topic's older failures moot. complete says the replay saw every
// accepted action and met no error, so a retrying failure it did not repeat is
// over.
func (t *stagedInboxes) record(in *stagedInbox, reported []wsinbox.StagedActionFailure, settled map[string]string, complete bool) bool {
	pending := in.fallbacks.Pending() || len(in.accepted) > 0
	t.mu.Lock()
	defer t.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(in.failures), func(f wsinbox.StagedActionFailure) bool {
		return complete && f.Retrying || f.EntryID <= settled[f.Topic]
	})
	retry := !complete
	for _, f := range reported {
		retry = retry || f.Retrying
		next = slices.DeleteFunc(next, func(old wsinbox.StagedActionFailure) bool {
			return old.EntryID == f.EntryID && old.Topic == f.Topic
		})
		next = append(next, f)
	}
	slices.SortStableFunc(next, func(a, b wsinbox.StagedActionFailure) int {
		return strings.Compare(a.EntryID+"\x00"+a.Topic, b.EntryID+"\x00"+b.Topic)
	})
	if extra := len(next) - stagedFailuresMax; extra > 0 {
		next = slices.Clone(next[extra:])
	}
	changed := !slices.Equal(in.failures, next)
	in.failures, in.pending, in.retry = next, pending, retry
	return changed
}

// SetStagedChanged installs the daemon's notification for a replay that changed
// what a session's page shows: a topic's approval mode or a failure. Neither
// moves the board revision. It is separate from SetChanged, whose callback also
// schedules agent nudges, and runs outside the board lock.
func (s *WhiteboardStores) SetStagedChanged(fn func(replyID string)) { s.stagedChanged = fn }

// DeliverStagedActions applies the staged actions of messages the harness took
// (wsagent.Options.StagedActions). accepted names the entries with a prepared
// marker, unprepared holds the actions of those without one. It owns
// unprepared from here on, also when it returns an error; it keeps the entries
// of accepted it could not mark, so repeating them is harmless but not needed.
// With neither it only replays what an earlier call left. It returns
// an error while such a replay is still needed that the journal cannot name.
func (s *WhiteboardStores) DeliverStagedActions(replyID string, accepted []string, unprepared []wsinbox.StagedDelivery) error {
	return s.deliverStaged("", replyID, accepted, unprepared)
}

func (s *WhiteboardStores) deliverStaged(root, replyID string, accepted []string, unprepared []wsinbox.StagedDelivery) error {
	if s == nil {
		return errWhiteboardOwner
	}
	dir := s.boardDirForReplyID(replyID)
	if s.stagedReplyID(dir) == "" {
		return fmt.Errorf("staged actions: malformed reply ID %.200q", replyID)
	}
	batch := &stagedBatch{accepted: accepted, unprepared: unprepared}
	activity := len(accepted)+len(unprepared) != 0
	err := s.admit(dir, root, "", nil, activity, false, batch, func(*whiteboardSlot) error { return nil })
	if !errors.Is(err, errWhiteboardDraining) {
		return err
	}
	// The stores are closing: no board opens any more. A marker is enough for
	// the next daemon. Only what has no marker must be replayed to get one.
	inbox := s.stagedInboxDir(replyID)
	if len(unprepared) == 0 && !s.staged.needsRetry(replyID) {
		return errors.Join(err, wsinbox.AcceptStagedActions(inbox, accepted))
	}
	_, replayErr := s.replayStaged(dir, nil, err, batch)
	return errors.Join(err, replayErr)
}

// retryStaged repeats a replay that an earlier one asked for. It costs no file
// access when none did.
func (s *WhiteboardStores) retryStaged(replyID string) error {
	if s == nil || !s.staged.needsRetry(replyID) {
		return nil
	}
	return s.DeliverStagedActions(replyID, nil, nil)
}

// stagedReplyID names the session whose board dir holds, "" for a directory
// that is no session's cache board.
func (s *WhiteboardStores) stagedReplyID(dir string) string {
	boards := s.boardsRoot()
	replyID := filepath.Base(dir)
	if dir == "" || boards == "" || filepath.Dir(dir) != boards || !wsdashboard.ValidReplyID(replyID) {
		return ""
	}
	return replyID
}

func (s *WhiteboardStores) stagedInboxDir(replyID string) string {
	return wsinbox.Dir(wsdashboard.SessionDir(s.dashboardDir, replyID))
}

// replayStaged accepts batch, which may be nil, and replays the session's
// journal against board. The caller holds the slot's lock, unless the stores
// are closing. A nil board with a nil openErr is a session without a board.
// moved reports whether the page shows something else now.
//
// While an accepted action exists whose content is unknown, the board withholds
// every stamp from the lead: the action may be an OFF. Only a replay that saw
// them all and met no error ends that. A failed board write is no reason, as
// the board then knows which topics to withhold.
func (s *WhiteboardStores) replayStaged(dir string, board *wswhiteboard.BoardDB, openErr error, batch *stagedBatch) (moved bool, err error) {
	replyID := s.stagedReplyID(dir)
	if replyID == "" {
		return false, nil
	}
	in := s.staged.acquire(replyID)
	defer s.staged.release(replyID, in)
	in.mu.Lock()
	defer in.mu.Unlock()

	inbox := s.stagedInboxDir(replyID)
	before := rubberStampPrint(board)
	accepted := in.accepted
	var unprepared []wsinbox.StagedDelivery
	if batch != nil {
		accepted = slices.Concat(accepted, batch.accepted)
		slices.Sort(accepted)
		accepted = slices.Compact(accepted)
		unprepared = batch.unprepared
	}
	in.accepted, err = wsinbox.AcceptStagedActionsWithRetry(inbox, accepted)
	unknown := len(in.accepted) > 0
	settled := map[string]string{}
	apply := func(d wsinbox.StagedDelivery) []wsinbox.StagedActionFailure {
		if len(d.Actions) == 0 {
			// An unreadable marker matters while a stamp it may have revoked
			// stands. The user ends that by setting such topics again.
			if board == nil && openErr == nil || board != nil && !board.HasRubberStampBefore(d.EntryID) {
				return nil
			}
			unknown = true
			return []wsinbox.StagedActionFailure{{EntryID: d.EntryID, Reason: stagedReasonStore, Retrying: true}}
		}
		if board == nil {
			return stagedUnavailable(d, openErr != nil)
		}
		failures, applyErr := board.ApplyStagedActions(d)
		if applyErr != nil {
			s.logStaged(replyID, "apply", applyErr)
		}
		for _, a := range d.Actions {
			if !slices.ContainsFunc(failures, func(f wsinbox.StagedActionFailure) bool { return f.Topic == a.Topic }) {
				settled[a.Topic] = max(settled[a.Topic], d.EntryID)
			}
		}
		return failures
	}
	verify := func(entryID string, a wsinbox.StagedAction) (committed, available bool) {
		if board == nil {
			return false, openErr == nil
		}
		return board.HasStagedReceipt(entryID, a)
	}
	failures, replayErr := in.fallbacks.Replay(inbox, unprepared, apply, verify)
	unknown = unknown || errors.Is(replayErr, wsinbox.ErrStagedUnreadable)
	if board != nil && (unknown || replayErr == nil) {
		board.MaskRubberStamps(unknown)
	}
	moved = s.staged.record(in, failures, settled, replayErr == nil && !unknown)
	err = errors.Join(err, replayErr)
	if in.fallbacks.Pending() {
		err = errors.Join(err, errStagedPending)
	}
	return moved || rubberStampPrint(board) != before, err
}

// stagedUnavailable fails every action of d: for good when the session has no
// board, and as a store failure, which keeps an OFF, when it did not open.
func stagedUnavailable(d wsinbox.StagedDelivery, closed bool) []wsinbox.StagedActionFailure {
	out := make([]wsinbox.StagedActionFailure, 0, len(d.Actions))
	for _, a := range d.Actions {
		f := wsinbox.StagedActionFailure{EntryID: d.EntryID, Topic: a.Topic, On: a.On != nil && *a.On, Reason: stagedReasonMissing}
		if closed {
			f.Reason, f.Retrying = stagedReasonStore, !f.On
		}
		out = append(out, f)
	}
	return out
}

func (s *WhiteboardStores) logStaged(replyID, what string, err error) {
	if err != nil && s.options.Logf != nil {
		s.options.Logf("whiteboard: %s staged actions of %s: %v", what, replyID, err)
	}
}

// StagedFailures returns the staged actions of a session that did not take
// effect, oldest first.
func (s *WhiteboardStores) StagedFailures(replyID string) []wsinbox.StagedActionFailure {
	if s == nil {
		return nil
	}
	return s.staged.failures(replyID)
}

// rubberStampPrint identifies the approval modes the page shows, "" when none
// is on. Quotes and what is withheld from the lead are not on the page.
func rubberStampPrint(board *wswhiteboard.BoardDB) string {
	if board == nil {
		return ""
	}
	topics := board.RubberStampTopics()
	if len(topics) == 0 {
		return ""
	}
	return fmt.Sprintf("%q", topics)
}

// stagedPrint folds into h what a replay changes on the session page without
// moving the board revision. It writes nothing for a session that has none of
// it, and only reads memory.
func (s *WhiteboardStores) stagedPrint(h io.Writer, replyID string) {
	if s == nil {
		return
	}
	print := ""
	s.peekHeldByReplyID(replyID, func(board *wswhiteboard.BoardDB) { print = rubberStampPrint(board) })
	failures := s.staged.failures(replyID)
	if print == "" && len(failures) == 0 {
		return
	}
	fmt.Fprintf(h, "\x00staged\x00%s\x00%+q", print, fmt.Sprintf("%+v", failures))
}

// ReplayStagedActions implements wsdashboard.StagedActionSource.
func (src *DashboardSessionSource) ReplayStagedActions(reg wsdashboard.Registration) error {
	if src.store == nil || src.store.boards == nil {
		return errWhiteboardOwner
	}
	return src.store.boards.deliverStaged(reg.Project, reg.ReplyID, nil, nil)
}

// prepareDrainedStaged journals the actions of records a drain claimed, before
// their text goes into the response. The returned commit is for right before
// that response returns. Without the board owner in this process, commit only
// marks the actions as accepted for the daemon's next replay.
func (s *Server) prepareDrainedStaged(replyID, inbox string, records []wsinbox.Record) (commit func()) {
	boards := s.sessions.boards
	var ids []string
	for _, r := range records {
		if len(r.Entry.StagedActions) != 0 {
			ids = append(ids, r.ID())
		}
	}
	if len(ids) == 0 {
		return func() { s.noteDrainedStaged("retry", boards.retryStaged(replyID)) }
	}
	unprepared, err := wsinbox.PrepareStagedActionsWithFallback(inbox, records)
	s.noteDrainedStaged("prepare", err)
	ids = slices.DeleteFunc(ids, func(id string) bool {
		return slices.ContainsFunc(unprepared, func(d wsinbox.StagedDelivery) bool { return d.EntryID == id })
	})
	return func() {
		if boards != nil {
			s.noteDrainedStaged("deliver", boards.DeliverStagedActions(replyID, ids, unprepared))
			return
		}
		s.noteDrainedStaged("accept", wsinbox.AcceptStagedActions(inbox, ids))
		if len(unprepared) != 0 {
			s.noteDrainedStaged("deliver", errWhiteboardOwner)
		}
	}
}

// noteDrainedStaged logs a failure beside the drain: the claimed text must
// reach the adapter all the same.
func (s *Server) noteDrainedStaged(what string, err error) {
	if err != nil {
		appendDebugEvent("dashboard.inbox_staged_failed", map[string]any{"step": what, "error": err.Error()})
	}
}
