package mcp

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswake"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const whiteboardReconcileInterval = 30 * time.Second

// Ticket status and external or interrupted writes are not fully represented by
// the session metadata stamp. Periodically revisit even unchanged boards.
const whiteboardNudgeRecoveryInterval = 5 * time.Minute

type WhiteboardNudgeAgents interface {
	Get(string) (wsagent.State, error)
}
type nudgeTarget struct{ key, root string }

// WhiteboardNudges belongs to the daemon's single cache-root lock, not to its
// pages or MCP connections. It never ensures/touches keys or converts absent
// boards. Direct key/row reads are also the bounded under-folder-lock gate.
type WhiteboardNudges struct {
	records            *SessionRecordCaches
	registrationLookup func(string) (wsdashboard.Registration, bool)
	rosterReady        <-chan struct{}
	rosterMemberIDs    func() []string
	registrationReader func(string) (wsdashboard.Registration, error)
	cache, dir         string
	agents             WhiteboardNudgeAgents
	log                io.Writer
	now                func() time.Time
	alive              func(int) bool
	tickets            func(root string) wswhiteboard.TicketResolver
	interval           time.Duration
	start, close       sync.Once
	stop, exited       chan struct{}
	changed            chan struct{}
	mu                 sync.Mutex
	pending            map[nudgeTarget]bool
	hygienePending     map[string]bool // reply IDs poked by PokeHygiene
	refresh            bool
	// Discovery is serialized by run; deliveryGate deliberately never uses it.
	known       map[string]nudgeKeyIdentity // collision evidence retained between recovery scans
	stores      *WhiteboardStores
	ownStores   bool
	storesClose sync.Once
	// Scheduler-owned evidence from the last successful board check. Recovery
	// retains exact deadlines unless content changed or tickets need refreshing.
	checks map[nudgeTarget]nudgeBoardCheck
	// Scheduler-owned: when a hygiene notice was mailed without its receipt.
	hygieneUnrecorded map[nudgeTarget]time.Time
	// mailer resolves the mail store, outside the board lock, and returns the
	// enqueue that runs under it.
	mailer func() func(replyID, message string, at time.Time) error
}

type nudgeBoardCheck struct {
	revision uint64
	hygiene  uint64 // BoardDB.HygieneRevision
	tickets  bool
}

type nudgeKeyIdentity struct{ Root, Scope, Parent string }

func NewWhiteboardNudges(dir string, agents WhiteboardNudgeAgents, log io.Writer, stores ...*WhiteboardStores) *WhiteboardNudges {
	if log == nil {
		log = io.Discard
	}
	n := &WhiteboardNudges{cache: filepath.Dir(dir), dir: dir, agents: agents, log: log, now: time.Now, alive: wsstate.ProcessAlive, tickets: func(root string) wswhiteboard.TicketResolver { return &whiteboardTickets{root: root} }, interval: whiteboardReconcileInterval, stop: make(chan struct{}), exited: make(chan struct{}), changed: make(chan struct{}, 1), pending: map[nudgeTarget]bool{}}
	n.mailer = func() func(string, string, time.Time) error {
		store := (wsmailbox.Paths{State: wsstate.Options{CacheHome: n.cache}}).Store()
		return func(replyID, message string, at time.Time) error {
			return store.PostSystem(replyID, wsmailbox.SystemLabel, message, at)
		}
	}
	if len(stores) > 0 && stores[0] != nil {
		n.stores = stores[0]
	} else {
		n.stores, n.ownStores = NewWhiteboardStores(dir, log), true
	}
	return n
}

// Poke is called only after a successful board transaction. A caller attached
// to another cache root cannot cause discovery or delivery in this daemon.
func (n *WhiteboardNudges) Poke(cacheHome, root, key string) {
	if !sessionKeyFilenamePattern.MatchString(key) || !filepath.IsAbs(root) {
		return
	}
	// The daemon already has the scheduler's cache path. Other callers may
	// spell it with a symlinked parent, which can only resolve once it exists.
	if cacheHome != n.cache {
		cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
		ownCache, ownErr := wsstate.CacheRoot(wsstate.Options{CacheHome: n.cache})
		if err != nil || ownErr != nil || cache != ownCache {
			return
		}
	}
	n.mu.Lock()
	n.pending[nudgeTarget{key, root}] = true
	n.mu.Unlock()
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

// RefreshSessions asynchronously signals the nudge scheduler to run a
// sessions.db discovery pass after background legacy import completes.
func (n *WhiteboardNudges) RefreshSessions() {
	if n == nil {
		return
	}
	select {
	case <-n.stop:
		return
	default:
	}
	n.mu.Lock()
	n.refresh = true
	n.mu.Unlock()
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

func (n *WhiteboardNudges) Start() { n.start.Do(func() { go n.run() }) }
func (n *WhiteboardNudges) Close() {
	n.close.Do(func() { close(n.stop) })
	n.start.Do(func() { close(n.exited) })
	<-n.exited
	if n.ownStores {
		n.storesClose.Do(func() { _ = n.stores.Close() })
	}
}

func (n *WhiteboardNudges) dirs() sessionDirs {
	return sessionDirs{sessions: filepath.Join(n.cache, sessionsDirName), legacy: filepath.Join(n.cache, legacyKeysDirName)}
}

func (n *WhiteboardNudges) identity(t nudgeTarget) (sessionRecord, bool) {
	r, err := n.readIdentityRecord(t.key)
	return r, err == nil && isLeadNudgeIdentity(r, t.root)
}

// SetSessionRoster binds the daemon's initial-refresh barrier and current
// registration reply-ID roster before Start. When set, recovery scans only
// those reply IDs (plus pending pokes) instead of scanning historical leads.
func (n *WhiteboardNudges) SetSessionRoster(ready <-chan struct{}, memberIDs func() []string) {
	if n == nil {
		return
	}
	n.rosterReady = ready
	n.rosterMemberIDs = memberIDs
}

// discover queries sessions.db via the shared SessionRecordCaches handle
// without scanning legacy directories or creating missing cache roots.
func (n *WhiteboardNudges) discover() map[nudgeTarget]time.Time {
	return n.discoverSessionRecords(nil)
}

func (n *WhiteboardNudges) discoverForPending(pending map[nudgeTarget]bool) map[nudgeTarget]time.Time {
	return n.discoverSessionRecords(pending)
}

// ReplyID is intentionally readable, not collision-free. Conflicting key
// associations are unknown process evidence, never a reason to pick a lead.
func nudgeSuppressCollisions(out map[nudgeTarget]time.Time, associations map[string]int) {
	for t := range out {
		if associations[wsmailbox.ReplyID(t.key)] != 1 {
			delete(out, t)
		}
	}
}

// discoverTarget checks only a poked identity. Collision checks use
// the in-memory discovery evidence plus a targeted reply-ID index lookup,
// never an enumeration of unrelated keys.
func (n *WhiteboardNudges) discoverTarget(t nudgeTarget) bool {
	r, ok := n.pokedRecord(t)
	if !ok {
		delete(n.known, t.key)
		return false
	}
	if n.known == nil {
		n.known = map[string]nudgeKeyIdentity{}
	}
	n.known[t.key] = r
	if r.Scope != string(roleLead) || r.Parent != "" || r.Root != t.root || !filepath.IsAbs(r.Root) {
		return false
	}
	if !n.refreshReplyCollisionEvidence(t.key, wsmailbox.ReplyID(t.key)) {
		return false
	}
	if !n.uniqueTarget(t) {
		return false
	}
	return true
}

func (n *WhiteboardNudges) uniqueTarget(t nudgeTarget) bool {
	return nudgeIdentityUnique(t.key, n.known, wsmailbox.ReplyID)
}

func nudgeAssociationCounts(known map[string]nudgeKeyIdentity, replyID func(string) string) map[string]int {
	counts := map[string]int{}
	for key, identity := range known {
		if identity.Scope == string(roleLead) && identity.Parent == "" {
			counts[replyID(key)]++
		}
	}
	return counts
}

func nudgeIdentityUnique(target string, known map[string]nudgeKeyIdentity, replyID func(string) string) bool {
	targetID := replyID(target)
	for key, other := range known {
		if key != target && other.Scope == string(roleLead) && other.Parent == "" && replyID(key) == targetID {
			return false
		}
	}
	return true
}

// hostedProcessRunning checks raw registrations. Their on-disk heartbeat
// does not advance while the runner owns them. OwnsLive is the same lock-free
// heartbeat used by the dashboard index, safe even under the board lock.
func (n *WhiteboardNudges) hostedProcessRunning(r wsdashboard.Registration) bool {
	if r.HostStopped || r.EndedAt != "" || r.HostPID <= 0 || r.HarnessPID != 0 {
		return false
	}
	if r.SharedHolderID != "" {
		if owner, ok := n.agents.(interface{ OwnsLive(string) bool }); ok {
			if !owner.OwnsLive(r.ReplyID) {
				return false
			}
		} else if !r.Live(n.now()) {
			return false
		}
	}
	return n.alive(r.HostPID)
}

// deliveryGate returns the check run under the board lock right before a send.
// Each extra condition also sees the fresh registration there, so it must be
// lock-free.
func (n *WhiteboardNudges) deliveryGate(t nudgeTarget, extra ...func(wsdashboard.Registration) bool) func() bool {
	initial, ok := n.initialIdentity(t)
	if !ok {
		return func() bool { return false }
	}
	id := wsmailbox.ReplyID(t.key)
	reg, err := n.initialRegistration(id)
	if err != nil {
		return func() bool { return false }
	}
	var st wsagent.State
	var rec wsagent.Record
	var recFound bool
	if reg.Hosted {
		if n.agents == nil {
			return func() bool { return false }
		}
		st, err = n.agents.Get(id) // runner/inbox access happens BEFORE the board lock
		if err != nil {
			return func() bool { return false }
		}
		if reader, ok := n.agents.(AgentRecordReader); ok {
			rec, recFound = reader.RecordByReplyID(id)
		}
	}
	return func() bool {
		r, ok := n.identity(t)
		if !ok || r.Harness != initial.Harness || r.HarnessSession != initial.HarnessSession || r.HarnessCwd != initial.HarnessCwd {
			return false
		}
		current, err := wsdashboard.ReadRegistrationFresh(n.dir, id)
		if err != nil || current.SchemaVersion != 1 || current.Project != t.root || current.Agent || current.Hosted != reg.Hosted || current.Harness != reg.Harness {
			return false
		}
		for _, allowed := range extra {
			if !allowed(current) {
				return false
			}
		}
		if current.Hosted {
			if !st.Lead || !st.Process || st.ID != id || st.Root != t.root || st.Parent != nil || st.ClosedAt != "" || st.HandedOffAt != "" || st.Status != wsagent.StatusIdle && st.Status != wsagent.StatusRunning {
				return false
			}
			return recFound && rec.WSKey == t.key && rec.Root == t.root && rec.Lead && rec.Parent == nil &&
				rec.ClosedAt == "" && rec.HandedOffAt == "" && rec.HostPID == current.HostPID && rec.HolderID != "" &&
				reg.SharedHolderID == current.SharedHolderID && rec.SharedHolderID() == current.SharedHolderID &&
				rec.Backend == current.Harness && st.Backend == rec.Backend && n.hostedProcessRunning(current)
		}
		// EndedAt/heartbeat describe the MCP connection, not harness death. An
		// idle live terminal remains eligible, but a missing registration (e.g.
		// dashboard-disabled login) supplies no process proof and is suppressed.
		return r.Harness != "" && r.HarnessSession != "" && r.Harness == current.Harness && current.HostPID == 0 && !current.HostStopped && current.HarnessPID > 0 && current.HarnessPID == reg.HarnessPID && n.alive(current.HarnessPID)
	}
}

func (n *WhiteboardNudges) process(t nudgeTarget, now time.Time) time.Time {
	next, _ := n.processBoard(t, now)
	return next
}

type nudgePresence uint8

const (
	nudgeUnknown nudgePresence = iota
	nudgeAbsent
	nudgePresent
)

type memoTicketStatus struct {
	status string
	ok     bool
}

// memoTicketResolver is populated outside both board locks, then read-only
// throughout PeekNotify and Notify, or PeekHygiene and NotifyHygiene. A new,
// unprefetched dependency fails closed.
type memoTicketResolver struct {
	seen map[string]memoTicketStatus
}

func (m *memoTicketResolver) TicketStatus(stem string) (string, bool) {
	cached := m.seen[stem]
	return cached.status, cached.ok
}

// registrationEligible is only a necessary-condition preflight. It never
// loads runner state or grants delivery authority. deliveryGate still checks
// identity, owning runner and fresh process evidence immediately before send.
func (n *WhiteboardNudges) registrationEligible(t nudgeTarget) bool {
	r, err := n.initialRegistration(wsmailbox.ReplyID(t.key))
	if err != nil || r.SchemaVersion != 1 || r.Project != t.root || r.Agent || r.HostStopped {
		return false
	}
	if r.Hosted {
		if !n.hostedProcessRunning(r) {
			return false
		}
	} else if r.HostPID != 0 || r.HarnessPID <= 0 || !n.alive(r.HarnessPID) {
		return false
	}
	_, ok := n.initialIdentity(t)
	return ok
}

// processNotices delivers the hourly, overdue and unblocked notices and returns
// their next deadline. It leaves the statuses it resolved in tickets.
func (n *WhiteboardNudges) processNotices(t nudgeTarget, now time.Time, inner wswhiteboard.TicketResolver, tickets *memoTicketResolver) (time.Time, nudgePresence) {
	replyID := wsmailbox.ReplyID(t.key)
	if n.stores.isClosed() {
		return now.Add(n.interval), nudgeUnknown
	}
	if !n.registrationEligible(t) {
		// A dead, expired or unregistered lead cannot deliver. Do not open its
		// board or keep reacquiring two board locks on the 30-second retry.
		return now.Add(whiteboardNudgeRecoveryInterval), nudgeUnknown
	}
	var next time.Time
	var due bool
	var stems []string
	var instance, revision, hygiene uint64
	presence := nudgeAbsent
	err := n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		presence = nudgePresent
		instance, revision, hygiene = slot.board.Instance(), slot.board.Revision(), slot.board.HygieneRevision()
		var err error
		stems, err = slot.board.NotifyTicketStems()
		if err == nil && (inner == nil || len(stems) == 0) {
			next, due, err = slot.board.PeekNotify(replyID, now, tickets)
		}
		return err
	})
	if err == nil && presence == nudgePresent && inner != nil && len(stems) > 0 {
		for _, stem := range stems {
			status, ok := inner.TicketStatus(stem)
			tickets.seen[stem] = memoTicketStatus{status, ok}
		}
		err = n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil || slot.board.Instance() != instance || slot.board.Revision() != revision {
				return errNudgeBoardChanged
			}
			var err error
			next, due, err = slot.board.PeekNotify(replyID, now, tickets)
			return err
		})
	}
	if err == nil && presence == nudgePresent {
		if n.checks == nil {
			n.checks = map[nudgeTarget]nudgeBoardCheck{}
		}
		n.checks[t] = nudgeBoardCheck{revision, hygiene, len(stems) > 0}
	}
	if err == nil && (presence == nudgeAbsent || !due) {
		if !next.IsZero() && !next.After(now) {
			return now.Add(n.interval), presence
		}
		return next, presence
	}
	if err == nil {
		// Construct the delivery gate outside the board lock so agents.Get runs
		// before acquiring board locks; eligible() re-validates under the board
		// lock immediately before enqueue.
		gate := n.deliveryGate(t)
		if !gate() {
			return now.Add(whiteboardNudgeRecoveryInterval), presence
		}
		mail := n.mailer()
		presence = nudgeAbsent
		err = n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return nil
			}
			presence = nudgePresent
			if slot.board.Instance() != instance || slot.board.Revision() != revision {
				return errNudgeBoardChanged
			}
			var notifyErr error
			next, notifyErr = slot.board.Notify(replyID, now, gate, func(message string) error {
				return mail(replyID, message, now)
			}, wswake.Mailbox.Wake, tickets)
			if notifyErr == nil {
				n.checks[t] = nudgeBoardCheck{slot.board.Revision(), hygiene, len(stems) > 0}
			}
			return notifyErr
		})
	}
	if err != nil {
		fmt.Fprintf(n.log, "whiteboard nudges: %s: %v\n", replyID, err)
	}
	// Delivery failures and concurrent changes use a bounded retry, never a
	// zero timer or an advanced receipt. Precise future deadlines stay exact.
	if err != nil || !next.IsZero() && !next.After(now) {
		if err != nil {
			presence = nudgeUnknown
		}
		return now.Add(n.interval), presence
	}
	return next, presence
}

var errNudgeBoardChanged = errors.New("whiteboard changed during nudge preflight; retry")

// recoverSchedule merges discovery's identities with existing deadlines. An
// unchanged no-ticket board needs no admission at all; ticket dependencies get
// a separate recovery check even when their next clock deadline is later.
func (n *WhiteboardNudges) recoverSchedule(found, boards map[nudgeTarget]time.Time, presence map[nudgeTarget]nudgePresence, pending map[nudgeTarget]bool) map[nudgeTarget]bool {
	refresh := map[nudgeTarget]bool{}
	for t := range presence {
		if _, ok := found[t]; !ok {
			delete(presence, t)
			delete(n.checks, t)
		}
	}
	for t := range found {
		if presence[t] == nudgeAbsent && !pending[t] {
			delete(found, t)
			continue
		}
		if deadline, ok := boards[t]; ok {
			found[t] = deadline
			checked, known := n.checks[t]
			if !known || checked.revision != n.stores.Revision(t.root, t.key) || checked.hygiene != n.stores.HygieneRevision(t.root, t.key) || checked.tickets {
				refresh[t] = true
			}
		}
	}
	return refresh
}

func (n *WhiteboardNudges) run() {
	defer close(n.exited)
	if n.rosterReady != nil {
		select {
		case <-n.stop:
			return
		default:
		}
		select {
		case <-n.stop:
			return
		case <-n.rosterReady:
		}
		select {
		case <-n.stop:
			return
		default:
		}
	}
	scan := n.now()
	boards := map[nudgeTarget]time.Time{}
	presence := map[nudgeTarget]nudgePresence{}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-n.stop:
			return
		case <-n.changed:
		case <-timer.C:
		}
		select {
		case <-n.stop:
			return
		default:
		}
		now := n.now()
		// Take only work that predates this discovery. A poke arriving while
		// keys are being enumerated remains queued for a later, fresh scan.
		n.mu.Lock()
		pending := n.pending
		n.pending = map[nudgeTarget]bool{}
		hygienePending := n.hygienePending
		n.hygienePending = nil
		refreshRequested := n.refresh
		n.refresh = false
		n.mu.Unlock()
		recovery := refreshRequested || !now.Before(scan)
		var refresh map[nudgeTarget]bool
		if recovery {
			found := n.discoverForPending(pending)
			refresh = n.recoverSchedule(found, boards, presence, pending)
			boards = found
			scan = now.Add(whiteboardNudgeRecoveryInterval)
		}
		for t := range pending {
			if recovery {
				if _, ok := boards[t]; ok {
					boards[t] = time.Time{}
				}
				continue
			}
			if n.discoverTarget(t) {
				boards[t] = time.Time{}
			} else {
				delete(boards, t)
				delete(presence, t)
				delete(n.checks, t)
			}
		}
		rearmHygiene(boards, hygienePending)
		// Hash each known identity once, not once for every scheduled board.
		associations := nudgeAssociationCounts(n.known, wsmailbox.ReplyID)
		targets := make([]nudgeTarget, 0, len(boards))
		for t, due := range boards {
			// Discovering a conflicting key suppresses the existing target
			// too, not just the newly poked one. Uniqueness is RAM-only.
			if associations[wsmailbox.ReplyID(t.key)] > 1 {
				delete(boards, t)
				delete(presence, t)
				delete(n.checks, t)
				continue
			}
			if refresh[t] || due.IsZero() || !now.Before(due) {
				targets = append(targets, t)
			}
		}
		sort.Slice(targets, func(i, j int) bool {
			if targets[i].root == targets[j].root {
				return targets[i].key < targets[j].key
			}
			return targets[i].root < targets[j].root
		})
		for _, t := range targets {
			select {
			case <-n.stop:
				return
			default:
			}
			due, state := n.processBoard(t, now)
			presence[t] = state
			if state == nudgeAbsent {
				delete(boards, t)
				delete(n.checks, t)
				continue
			}
			if due.IsZero() {
				// Zero means no deadline, not "process again on every wake".
				due = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
			}
			boards[t] = due
		}
		next := scan
		for _, due := range boards {
			if !due.IsZero() && due.Before(next) {
				next = due
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(max(time.Millisecond, next.Sub(n.now())))
	}
}
