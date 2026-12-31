package mcp

import (
	"container/list"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const whiteboardBoardIdle = 30 * time.Minute

// WhiteboardStores shares held boards across the daemon's MCP connections,
// dashboard and nudge scheduler. Each board has its own admission lock.
type WhiteboardStores struct {
	dashboardDir             string
	mu                       sync.Mutex
	slots                    map[string]*whiteboardSlot
	closedMirrors            map[string]*list.Element
	closedLRU                list.List
	idleLRU                  list.List
	trimming                 bool
	changeSeq                uint64
	hygieneSeq               uint64
	evictedMutationHighWater uint64
	openBoards               int64
	fullBoards               int64
	evictions                int64
	reopens                  int64
	executions               map[string]*boardExecution         // keyed by owner session, under mu
	pendingReplacements      map[string]*boardReplacementWaiter // replace_executor successors awaiting takeover, under mu
	pendingModeSlots         int                                // pending successors waiting on a mode slot, counted toward the executions cap, under mu
	executionReplies         map[string]int                     // active reservations by reply ID, under mu
	executionReleased        func(replyID string)               // copied under mu, invoked after unlock
	routerWorkers            map[string]*boardExecution         // private keys, only while bound and unsealed
	modeChanges              map[string]bool                    // reservations only, never pending applies
	agentRelations           map[string]map[string]bool
	agentBoards              map[string]map[string]whiteboardAgentDestination
	closed                   bool
	once                     sync.Once
	err                      error

	search  boardSearchCache
	idle    time.Duration
	options wswhiteboard.BoardDBOptions
	changed func(root, key string)
	// hygieneChanged reports a hold, snooze or dashboard-activity commit that
	// left the board revision alone, so changed stays silent.
	hygieneChanged func(replyID string)
	// stagedChanged reports a staged-action replay that changed the session
	// page without a new board revision.
	stagedChanged func(replyID string)
	staged        stagedInboxes
	onLoadArchive func(dir string)
	records       *SessionRecordCaches
}

type whiteboardSlot struct {
	mu    sync.Mutex
	board *wswhiteboard.BoardDB
	// rev mirrors board's revision (0 while no board is held), republished at
	// the end of every admitted use so Revision reads it without slot.mu or
	// any I/O.
	rev atomic.Uint64
	// hygieneRev mirrors HygieneRevision the same way.
	hygieneRev atomic.Uint64
	// The classifier reads only this immutable publication, never board or mu.
	routerIndex atomic.Pointer[whiteboardRouterIndex]
	// Guarded by slot.mu; retained across keyless dashboard admissions.
	routerIndexKey string

	// Guarded by mu. Exact JSON is retained for the persisted index fingerprint;
	// unchanged reads only compare the resident board generation.
	rawBoard         []byte
	rawBoardRevision uint64
	rawBoardMode     boardReadMode
	indexKey         string

	// Guarded by slot.mu: raw counters of this particular open instance.
	instance, observedRevision, observedHygiene uint64

	// Guarded by WhiteboardStores.mu, including while a caller waits on mu.
	resident                     whiteboardRecovery // guarded by WhiteboardStores.mu
	openPublished, fullPublished bool               // guarded by WhiteboardStores.mu
	idleElement                  *list.Element      // guarded by WhiteboardStores.mu
	users                        int
	due                          time.Time
	timer                        *time.Timer
}

func NewWhiteboardStores(dashboardDir string, log io.Writer) *WhiteboardStores {
	if strings.TrimSpace(dashboardDir) == "" {
		dashboardDir, _ = wsdashboard.Dir("")
	} else {
		dashboardDir = filepath.Clean(dashboardDir)
	}
	s := &WhiteboardStores{dashboardDir: dashboardDir, slots: make(map[string]*whiteboardSlot), idle: whiteboardBoardIdle}
	if log != nil {
		s.options.Logf = func(format string, args ...any) {
			fmt.Fprintf(log, format+"\n", args...)
		}
	}
	s.options.OnLoadArchive = func(dir string) {
		s.mu.Lock()
		fn := s.onLoadArchive
		s.mu.Unlock()
		if fn != nil {
			fn(dir)
		}
	}
	// Idle mockup retention drops the decoded-bundle cache the same way an
	// archive load does: the evictor is keyed by board directory.
	s.options.OnMockupPrune = s.options.OnLoadArchive
	return s
}

// holdsDir reports whether a board folder is open or in use in this process.
// It reads only the slot table, so the background sweep takes no board lock.
func (s *WhiteboardStores) holdsDir(dir string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots[dir] != nil
}

// trySweepDir runs fn - a deletion under dir - while no board can be admitted
// on dir: a reserved slot holds the admission lock, so useDirectory waits for fn
// to finish and then opens whatever is left (a vanished folder is a missing
// board, not an error). It reports false without running fn when dir is already
// held or the stores are closing.
func (s *WhiteboardStores) trySweepDir(dir string, fn func() error) (bool, error) {
	s.mu.Lock()
	if s.closed || s.slots[dir] != nil {
		s.mu.Unlock()
		return false, nil
	}
	slot := &whiteboardSlot{users: 1}
	slot.mu.Lock() // uncontended: nobody has seen the slot yet
	s.slots[dir] = slot
	s.mu.Unlock()
	defer func() {
		s.release(dir, slot, false)
		slot.mu.Unlock()
	}()
	err := fn()
	s.mu.Lock()
	s.invalidateDirLocked(dir)
	s.mu.Unlock()
	return true, err
}

// ShareSessionRecords binds the daemon's session record cache before boards are
// opened or retired.
func (s *WhiteboardStores) ShareSessionRecords(c *SessionRecordCaches) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.records = c
	s.mu.Unlock()
}

func (s *WhiteboardStores) sessionRecords() *SessionRecordCaches {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	c := s.records
	s.mu.Unlock()
	return c
}

// SetChanged installs the daemon's in-process notification before it starts
// serving. The callback runs outside the board lock.
func (s *WhiteboardStores) SetChanged(fn func(root, key string)) { s.changed = fn }

// SetHygieneChanged installs the scheduler's notification for a commit that
// advanced only HygieneRevision, before the daemon starts serving. It names the
// board by reply ID because dashboard writes carry no session key. The callback
// runs outside the board lock.
func (s *WhiteboardStores) SetHygieneChanged(fn func(replyID string)) { s.hygieneChanged = fn }

// SetOnLoadArchive installs a callback invoked after any board's LoadArchive
// commits, used by the dashboard to evict cached mockup bundles for that board.
func (s *WhiteboardStores) SetOnLoadArchive(fn func(dir string)) {
	s.mu.Lock()
	s.onLoadArchive = fn
	s.mu.Unlock()
}

// peekHeld runs fn on the board root/key already holds, renewing its idle
// lease as an active use does, and never opens, imports, or creates one:
// false when no board is held.
func (s *WhiteboardStores) peekHeld(root, key string, fn func(*wswhiteboard.BoardDB)) bool {
	dir := s.boardDirForKey(key)
	s.mu.Lock()
	slot := s.slots[dir]
	if s.closed || slot == nil {
		s.mu.Unlock()
		return false
	}
	s.takeSlotLocked(slot)
	s.mu.Unlock()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	board := slot.board
	if board != nil {
		slot.setRouterIndexKey(key)
		fn(board)
	}
	s.release(dir, slot, board != nil)
	return board != nil
}

// peekHeldByReplyID inspects an already-held board without resolving a
// session key, opening SQLite, or renewing the board's idle lease.
func (s *WhiteboardStores) peekHeldByReplyID(replyID string, fn func(*wswhiteboard.BoardDB)) bool {
	dir := s.boardDirForReplyID(replyID)
	s.mu.Lock()
	slot := s.slots[dir]
	if s.closed || slot == nil {
		s.mu.Unlock()
		return false
	}
	s.takeSlotLocked(slot)
	s.mu.Unlock()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	defer s.release(dir, slot, false)
	if slot.board == nil {
		return false
	}
	fn(slot.board)
	return true
}

func (s *WhiteboardStores) use(root, key string, legacy *wswhiteboard.State, activity bool, fn func(*whiteboardSlot) error) error {
	return s.useLegacy(root, key, func() (*wswhiteboard.State, error) { return legacy, nil }, activity, fn)
}

func (s *WhiteboardStores) useLegacy(root, key string, legacy func() (*wswhiteboard.State, error), activity bool, fn func(*whiteboardSlot) error) error {
	return s.useDirectory(s.boardDirForKey(key), root, key, legacy, activity, fn)
}

func (s *WhiteboardStores) useDirectory(dir, root, key string, legacy legacyBoardReader, activity bool, fn func(*whiteboardSlot) error) error {
	return s.useDirectoryNotify(dir, root, key, legacy, activity, true, fn)
}

// useDirectoryQuiet retains normal board admission and revision publication
// while leaving presentation refresh to the caller. Direct user changes must
// not invoke changed, whose daemon callback also schedules agent nudges.
func (s *WhiteboardStores) useDirectoryQuiet(dir, root, key string, legacy legacyBoardReader, activity bool, fn func(*whiteboardSlot) error) error {
	return s.useDirectoryNotify(dir, root, key, legacy, activity, false, fn)
}

func (s *WhiteboardStores) useDirectoryNotify(dir, root, key string, legacy legacyBoardReader, activity, notify bool, fn func(*whiteboardSlot) error) error {
	return s.admit(dir, root, key, legacy, activity, notify, nil, fn)
}

// admit runs fn with the board's admission lock held, opening the board first
// when none is held. A board just opened replays the session's accepted staged
// actions before fn or any later caller sees it. staged, when set, is accepted
// before that replay, so an old marker never runs ahead of a newer one, and is
// replayed even when the board does not open.
func (s *WhiteboardStores) admit(dir, root, key string, legacy legacyBoardReader, activity, notify bool, staged *stagedBatch, fn func(*whiteboardSlot) error) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errWhiteboardDraining
	}
	slot := s.slots[dir]
	if slot == nil {
		slot = new(whiteboardSlot)
		s.slots[dir] = slot
	}
	s.takeSlotLocked(slot)
	s.mu.Unlock()

	slot.mu.Lock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	var changed, hygieneOnly, stagedMoved bool
	defer func() {
		s.release(dir, slot, activity || changed)
		slot.mu.Unlock()
		if changed && notify && s.changed != nil {
			s.changed(root, key)
		}
		if hygieneOnly && s.hygieneChanged != nil {
			s.hygieneChanged(filepath.Base(dir))
		}
		if stagedMoved && s.stagedChanged != nil {
			s.stagedChanged(filepath.Base(dir))
		}
	}()
	if closed {
		return errWhiteboardDraining
	}
	slot.setRouterIndexKey(key)
	loaded := slot.board == nil
	var openErr, stagedErr error
	if loaded {
		changed, openErr = s.openSlot(slot, dir, root, legacy)
	}
	if staged != nil || loaded && slot.board != nil {
		stagedMoved, stagedErr = s.replayStaged(dir, slot.board, openErr, staged)
		if staged == nil {
			// The board itself is usable, and a revocation that could not be
			// stored is already in force in it.
			s.logStaged(filepath.Base(dir), "replay", stagedErr)
			stagedErr = nil
		}
	}
	if openErr != nil {
		return errors.Join(openErr, stagedErr)
	}
	s.publishSlot(dir, slot)
	instance := slot.instance
	revision, hygiene := slot.observedRevision, slot.observedHygiene
	err := fn(slot)
	// A replacement callback may have closed the old slot and cleared its key.
	slot.setRouterIndexKey(key)
	after, hygieneAfter := slot.revisions()
	if slot.board != nil && (loaded || slot.board.Instance() != instance || after != revision || slot.indexKey == "" && key != "") {
		s.indexRelatedAgents(dir, root, key, slot.board)
		if key != "" {
			slot.indexKey = key
		}
	}
	changed = changed || slot.board != nil && (slot.board.Instance() != instance || after != revision)
	hygieneOnly = !changed && slot.board != nil && hygieneAfter != hygiene
	if stagedErr != nil {
		return errors.Join(stagedErr, err)
	}
	return err
}

// openSlot opens the board at dir into slot, whose lock the caller holds. A
// missing board leaves the slot empty without an error. imported reports a
// board taken over from legacy.
func (s *WhiteboardStores) openSlot(slot *whiteboardSlot, dir, root string, legacy legacyBoardReader) (imported bool, err error) {
	if err := s.ensureMigratedFromLegacy(dir, root); err != nil {
		return false, err
	}
	fromLegacy := false
	if legacy != nil {
		read := legacy
		legacy = func() (*wswhiteboard.State, error) {
			state, err := read()
			fromLegacy = state != nil && err == nil
			return state, err
		}
	}
	board, err := wswhiteboard.OpenBoardDBLazy(dir, legacy, s.options)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	slot.board = board
	if board != nil {
		s.publishOpenedSlot(dir, slot, fromLegacy)
	}
	return fromLegacy && board != nil, nil
}

// revisions reads the held board's revision and hygiene revision, 0 for none.
func (s *whiteboardSlot) revisions() (revision, hygiene uint64) {
	if s.board == nil {
		return 0, 0
	}
	return s.board.Revision(), s.board.HygieneRevision()
}

// Revision is the revision of the board root/key already holds in memory, 0
// when none is held. It never opens, imports or creates a board, takes no
// board lock and does no I/O: it reads the mirror republished after each
// admitted use. A caller compares two reads to learn whether the board changed
// in between; a board opened in between also reads as changed.
func (s *WhiteboardStores) Revision(root, key string) uint64 {
	dir := s.boardDirForKey(key)
	s.mu.Lock()
	slot := s.slots[dir]
	s.mu.Unlock()
	if slot == nil {
		return 0
	}
	return slot.rev.Load()
}

// HygieneRevision is Revision for the held board's HygieneRevision.
func (s *WhiteboardStores) HygieneRevision(root, key string) uint64 {
	dir := s.boardDirForKey(key)
	s.mu.Lock()
	slot := s.slots[dir]
	s.mu.Unlock()
	if slot == nil {
		return 0
	}
	return slot.hygieneRev.Load()
}

var (
	errWhiteboardOwner      = errors.New("whiteboard calls require the ws dashboard daemon, which owns the board")
	errWhiteboardDraining   = errors.New("whiteboard board owner is draining")
	errWhiteboardLegacyBusy = errors.New("whiteboard legacy board directory is busy with retirement cleanup; retry")
)

func (s *WhiteboardStores) release(dir string, slot *whiteboardSlot, activity bool) {
	s.publishSlot(dir, slot)
	s.mu.Lock()
	defer s.mu.Unlock()
	slot.users--
	if s.closed {
		return
	}
	if slot.board == nil && slot.users == 0 {
		delete(s.slots, dir)
		s.removeIdleLocked(slot)
		if slot.timer != nil {
			slot.timer.Stop()
		}
		return
	}
	if activity || slot.due.IsZero() {
		slot.due = time.Now().Add(s.idle)
	}
	if slot.users != 0 {
		return
	}
	if slot.idleElement == nil {
		slot.idleElement = s.idleLRU.PushBack(whiteboardIdleEntry{dir, slot})
	} else {
		s.idleLRU.MoveToBack(slot.idleElement)
	}
	s.scheduleTrimLocked()
	delay := max(0, time.Until(slot.due))
	if slot.timer != nil {
		slot.timer.Reset(delay)
	} else {
		slot.timer = time.AfterFunc(delay, func() { s.expire(dir, slot) })
	}
}

func (s *WhiteboardStores) expire(dir string, slot *whiteboardSlot) {
	s.expireSlot(dir, slot, false)
}

func (s *WhiteboardStores) expireSlot(dir string, slot *whiteboardSlot, capacity bool) {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	s.mu.Lock()
	if s.closed || s.slots[dir] != slot || slot.users != 0 || slot.board == nil {
		s.mu.Unlock()
		return
	}
	if capacity {
		if slot.idleElement == nil || s.idleLRU.Front() != slot.idleElement || s.idleLRU.Len() <= whiteboardIdleSlotCap {
			s.mu.Unlock()
			return
		}
	} else if delay := time.Until(slot.due); delay > 0 {
		if slot.timer != nil {
			slot.timer.Reset(delay)
		}
		s.mu.Unlock()
		return
	}
	s.removeIdleLocked(slot)
	if slot.timer != nil {
		slot.timer.Stop()
	}
	s.mu.Unlock()

	// Projection work is confined to close, never every admitted read.
	s.publishSlot(dir, slot)
	state, _, held := slot.board.TopicMetadata()
	asks, acks := 0, 0
	if state != nil {
		asks, acks = state.OpenAskCountExcluding(held), state.OpenAckCountExcluding(held)
	}
	if err := slot.close(); err != nil && s.options.Logf != nil {
		s.options.Logf("whiteboard: idle close %s: %v", dir, err)
	}

	// Keep admission locked through close and mirror publication. A queued
	// caller can reopen only after the old SQLite handle has gone away.
	s.mu.Lock()
	if !s.closed {
		mirror := slot.resident
		mirror.asks, mirror.acks = asks, acks
		s.rememberClosedLocked(dir, mirror)
		s.evictions++
		if slot.users == 0 {
			delete(s.slots, dir)
		}
	}
	s.publishGaugesLocked(slot, false, false)
	slot.resident = whiteboardRecovery{}
	slot.due = time.Time{}
	s.mu.Unlock()
}

func (s *whiteboardSlot) close() error {
	s.routerIndex.Store(nil)
	s.routerIndexKey = ""
	if s.board == nil {
		return nil
	}
	err := s.board.Close()
	s.board = nil
	s.rawBoard = nil
	s.indexKey = ""
	s.rev.Store(0)
	s.hygieneRev.Store(0)
	return err
}

// Close refuses queued and future operations, finishes admitted operations,
// and releases every SQLite handle before the daemon releases its ownership.
func (s *WhiteboardStores) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.search.close()
		slots := s.slots
		s.slots = nil
		s.closedMirrors = nil
		s.closedLRU.Init()
		s.idleLRU.Init()
		s.agentRelations = nil
		s.agentBoards = nil
		for _, slot := range slots {
			if slot.timer != nil {
				slot.timer.Stop()
			}
		}
		s.mu.Unlock()
		for dir, slot := range slots {
			slot.mu.Lock()
			if err := slot.close(); err != nil {
				s.err = errors.Join(s.err, fmt.Errorf("close %s: %w", dir, err))
			}
			s.publishSlot(dir, slot)
			slot.mu.Unlock()
		}
		s.mu.Lock()
		s.agentRelations, s.agentBoards = nil, nil
		s.mu.Unlock()
	})
	return s.err
}

func (s *WhiteboardStores) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// ensureMigratedFromLegacy runs only on cold admission. Existing cache
// authority short-circuits all repository probes and can never be overwritten.
func (s *WhiteboardStores) ensureMigratedFromLegacy(dir, root string) error {
	if dir == "" {
		return nil
	}
	if _, err := os.Lstat(dir); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.TrimSpace(root) == "" {
		return nil
	}
	boardsRoot := s.boardsRoot()
	if boardsRoot == "" || filepath.Clean(filepath.Dir(dir)) != filepath.Clean(boardsRoot) {
		return nil
	}
	replyID := filepath.Base(filepath.Clean(dir))
	if live, listed := listLiveReplyIDsInCache(s.cacheRoot(), s.sessionRecords()); listed && !live[replyID] {
		return nil
	}
	legacyDir := legacyWhiteboardBoardDir(root, replyID)
	if s.options.Observe != nil {
		s.options.Observe("migrate-legacy-stat")
	}
	if _, err := os.Lstat(legacyDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// The cache slot is held, then the distinct legacy slot. Retirement takes
	// only the legacy slot; Close never holds two slot mutexes at once.
	ran, err := s.trySweepDir(legacyDir, func() error {
		_, err := wswhiteboard.MigrateLegacyBoardDir(legacyDir, dir, s.options)
		return err
	})
	if !ran {
		if s.isClosed() {
			return errWhiteboardDraining
		}
		return errWhiteboardLegacyBusy
	}
	return err
}
