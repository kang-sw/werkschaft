package wsmailbox

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswake"
)

// memstore.go is the memory-first mailbox store
// (261117-feat-ws-mailbox-memory-first-store). Every scope tier's presence
// records and queues, the machine reply-id registry, each session's history
// window, and the armed-wait listening markers live in one in-memory state
// per cache root. The only steady-state file write is one JSONL record
// appended to the restore ring (ring.go) per committed change: a send, a
// recv, a presence heartbeat. The legacy per-scope mailbox.json files, the
// reply registry file, and the history entry files are read once at start
// and written once at a graceful daemon shutdown, for a daemon downgrade
// (legacy.go).
//
// The scope files' resolved paths stay the keys of the named stores, so the
// callers' path resolution is unchanged, and the path is what the export
// writes back to.
//
// Two lifetimes share one implementation. The dashboard daemon holds a
// persistent instance per cache root: the ring lock and the newest
// segment's descriptor stay open for its life, and the state is served from
// memory. Any other process (a direct binary run, a test without
// OpenPersistent) gets a transient instance per call: it takes the ring
// lock, loads the ring, runs the call, and releases everything, so the
// process holds no descriptor between calls. A transient call made while
// the daemon holds the ring lock fails after LockTimeout: direct-binary
// mailbox access while the daemon runs is unsupported.

// Store is the mailbox store of one cache root. The zero value is not
// usable; obtain one with Paths.Store.
type Store struct {
	paths   Paths
	ringDir string
	err     error
}

// settledRoots holds the cache roots this process has seen exist.
var settledRoots sync.Map

// Store resolves p's mailbox store. Resolution errors surface from every
// call.
func (p Paths) Store() Store {
	root, err := wsstate.CacheRoot(p.State)
	if err != nil {
		return Store{paths: p, err: err}
	}
	if _, ok := settledRoots.Load(root); !ok {
		// wsstate resolves a cache root that does not exist yet without its
		// symlinks, and the canonical form once it does: create it first,
		// so every call of this process names one ring and one registry
		// entry.
		if err := os.MkdirAll(root, 0o755); err != nil {
			return Store{paths: p, err: fmt.Errorf("create cache root: %w", err)}
		}
		if root, err = wsstate.CacheRoot(p.State); err != nil {
			return Store{paths: p, err: err}
		}
		settledRoots.Store(root, true)
	}
	return Store{paths: p, ringDir: filepath.Join(root, RingDirName)}
}

// RingIdentity is the canonical identity of s: its restore ring's directory
// under the resolved cache root, the one key by which every caller of that
// cache root reaches the same named queues, reply-id registry, and queue
// ownership. Two stores with different identities never share a queue,
// whatever the queue's name. Empty when s did not resolve.
func (s Store) RingIdentity() string {
	if s.err != nil {
		return ""
	}
	return s.ringDir
}

// rawCacheRoot is p's cache root as configured, before symlink resolution:
// a scope path resolved while the root did not exist yet starts with it.
func rawCacheRoot(p Paths) string {
	raw := p.State.CacheHome
	if raw == "" {
		raw = os.Getenv(wsstate.EnvCacheHome)
	}
	if raw == "" {
		return ""
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return ""
	}
	return abs
}

var (
	registryMu sync.Mutex
	registry   = map[string]*instance{}
	// transientMu serializes this process's transient calls per ring before
	// the cross-process ring lock, so they queue instead of polling it.
	transientMu = map[string]*sync.Mutex{}
	// openings holds each cache root's persistent open in flight, or its
	// failure for persistentRetryAfter, so the ring lock wait runs outside
	// registryMu and a held ring costs each later call no wait of its own.
	openings = map[string]*opening{}
	// persistentMode makes Paths.Store open persistent instances for any
	// cache root (EnablePersistent).
	persistentMode atomic.Bool
)

// persistentRetryAfter is how long a failed persistent open answers later
// calls with its error before one of them tries again.
const persistentRetryAfter = 5 * time.Second

type opening struct {
	done     chan struct{}
	in       *instance
	err      error
	failedAt time.Time
}

// EnablePersistent makes every later store call in this process hold a
// persistent instance for its cache root, opened on first use. The
// dashboard daemon enables it at start and closes the instances with
// ClosePersistent at shutdown.
func EnablePersistent() { persistentMode.Store(true) }

// OpenPersistent opens and registers p's persistent instance (or returns
// the registered one): the ring lock and descriptor stay held until Close.
func OpenPersistent(p Paths) (*Persistent, error) {
	s := p.Store()
	if s.err != nil {
		return nil, s.err
	}
	in, err := registeredInstance(s, true)
	if err != nil {
		return nil, err
	}
	return &Persistent{in: in}, nil
}

// ClosePersistent ends persistent mode and closes every registered
// persistent instance (Close), and returns their errors joined. A later
// store call in this process runs transient: a call that outlives a daemon
// shutdown takes the ring lock for itself, and fails once a successor
// holds it.
func ClosePersistent() error {
	registryMu.Lock()
	// Under registryMu: an open in flight sees the mode off when it
	// finishes and closes its instance instead of registering it.
	persistentMode.Store(false)
	list := make([]*instance, 0, len(registry))
	for _, in := range registry {
		list = append(list, in)
	}
	registryMu.Unlock()
	var errs []error
	for _, in := range list {
		errs = append(errs, (&Persistent{in: in}).Close())
	}
	return errors.Join(errs...)
}

// Persistent is a registered persistent instance.
type Persistent struct{ in *instance }

// Close exports the live state to the legacy files a previous version reads
// (legacy.go), appends the export record, and releases the ring lock and
// descriptor. The next call for this cache root opens the ring again.
func (p *Persistent) Close() error {
	in := p.in
	registryMu.Lock()
	if registry[in.ringDir] == in {
		delete(registry, in.ringDir)
	}
	registryMu.Unlock()
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return nil
	}
	err := in.export()
	in.closed = true
	return errors.Join(err, in.release())
}

// registeredInstance returns s's registered instance, opening a persistent
// one when none is registered. One open per cache root runs at a time, its
// ring lock wait outside registryMu; concurrent callers wait for its
// outcome, and a failure answers later callers until persistentRetryAfter
// (explicit, an OpenPersistent, always tries). An open that finishes after
// ClosePersistent ended persistent mode is closed again, not registered:
// the returned instance is then closed, and the caller goes transient.
func registeredInstance(s Store, explicit bool) (*instance, error) {
	registryMu.Lock()
	if in := registry[s.ringDir]; in != nil {
		registryMu.Unlock()
		return in, nil
	}
	if op := openings[s.ringDir]; op != nil {
		select {
		case <-op.done:
			if !explicit && storeNow().Sub(op.failedAt) < persistentRetryAfter {
				registryMu.Unlock()
				return nil, op.err
			}
		default:
			registryMu.Unlock()
			<-op.done
			if op.err != nil {
				return nil, op.err
			}
			return op.in, nil
		}
	}
	op := &opening{done: make(chan struct{})}
	openings[s.ringDir] = op
	registryMu.Unlock()

	in, err := openInstance(s.paths, s.ringDir, true, false)

	registryMu.Lock()
	op.in, op.err = in, err
	discard := false
	if err != nil {
		op.failedAt = storeNow()
	} else {
		delete(openings, s.ringDir)
		if explicit || persistentMode.Load() {
			registry[s.ringDir] = in
		} else {
			discard = true
		}
	}
	close(op.done)
	registryMu.Unlock()
	if discard {
		_ = (&Persistent{in: in}).Close()
	}
	return in, err
}

// with runs fn against s's instance under its lock: the registered
// persistent one, a new persistent one under EnablePersistent, or a
// transient one opened for this call alone.
func (s Store) with(fn func(*instance) error) error { return s.run(false, fn) }

// read is with for a call that changes nothing. A transient read that finds
// the ring lock held by another process (the daemon) reads the ring without
// it (openView) instead of failing.
func (s Store) read(fn func(*instance) error) error { return s.run(true, fn) }

func (s Store) run(readOnly bool, fn func(*instance) error) error {
	if s.err != nil {
		return s.err
	}
	for {
		registryMu.Lock()
		in := registry[s.ringDir]
		registryMu.Unlock()
		if in == nil && persistentMode.Load() {
			var err error
			if in, err = registeredInstance(s, false); err != nil {
				return err
			}
		}
		if in == nil {
			break
		}
		in.mu.Lock()
		if in.closed {
			in.mu.Unlock()
			continue
		}
		err := fn(in)
		in.mu.Unlock()
		return err
	}
	registryMu.Lock()
	mu := transientMu[s.ringDir]
	if mu == nil {
		mu = &sync.Mutex{}
		transientMu[s.ringDir] = mu
	}
	registryMu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	in, err := openInstance(s.paths, s.ringDir, false, readOnly)
	if errors.Is(err, errRingHeld) && readOnly {
		in, err = openView(s.paths, s.ringDir)
	}
	if err != nil {
		return err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	return errors.Join(fn(in), in.release())
}

// Update runs fn as one transaction and, when it changed anything, appends
// one record to the ring before committing it to memory. fn's error
// discards every change. op labels the record. A queue change wakes the
// mailbox waits' store subscribers with the changed store's path.
func (s Store) Update(op string, fn func(*Tx) error) error {
	var changed []string
	err := s.with(func(in *instance) error {
		var err error
		changed, err = in.update(op, fn)
		return err
	})
	for _, path := range changed {
		wswake.Mailbox.StoreChanged(path)
	}
	return err
}

// updateReplyQueues stages only the reply queues an admission changes.
// A nil queue deletes that key. The private Tx stages holds and Move charges.
// Like Update, publish callbacks after the append and notify after unlocking.
func (s Store) updateReplyQueues(op string, stage func(*Tx, map[string][]Envelope) error) error {
	var changed string
	err := s.with(func(in *instance) error {
		tx := &Tx{in: in}
		next := make(map[string][]Envelope)
		if err := stage(tx, next); err != nil {
			return err
		}
		if len(next) == 0 {
			return nil
		}
		live := in.st.Reply.Queues
		d := &replyDelta{Queues: make(map[string]queueDelta, len(next))}
		for id, queue := range next {
			if delta, ok := diffQueue(live[id], queue); ok {
				d.Queues[id] = delta
			}
		}
		if len(d.Queues) > 0 {
			rec := &record{Kind: recordTx, Op: op, At: storeNow().Format(time.RFC3339Nano), Reply: d}
			if err := in.ring.append(rec); err != nil {
				return err
			}
			// The instance owns the map. Readers get copies and staged queues
			// replace whole slices, so no previous snapshot is mutated.
			for id := range d.Queues {
				if len(next[id]) == 0 {
					delete(live, id)
				} else {
					live[id] = next[id]
				}
			}
			in.st.lowerReplyExpiryForDelta(d)
			in.st.revs.bumpReply(d)
			in.maybeRotate()
			changed = in.replyPath
		}
		tx.commitHolds()
		return nil
	})
	if changed != "" {
		wswake.Mailbox.StoreChanged(changed)
	}
	return err
}

// WithLock is Update over the one named store at path.
func (s Store) WithLock(path string, fn func(*StoreFile) error) error {
	return s.Update("named", func(tx *Tx) error {
		store, err := tx.Named(path)
		if err != nil {
			return err
		}
		return fn(store)
	})
}

// WithReplyLock is Update over the reply-id registry.
func (s Store) WithReplyLock(fn func(*ReplyStore) error) error {
	return s.Update("reply", func(tx *Tx) error { return fn(tx.Reply()) })
}

// PostSystem appends a system message to reply-id replyID's queue: one the
// ws runtime itself sends (a spawned agent's turn report), from no session,
// so it carries neither From nor ReplyTo and has no address to answer.
// label is display-only (empty is valid). The caller wakes the waits.
func (s Store) PostSystem(replyID, label, content string, sentAt time.Time) error {
	return s.PostSystemWithHold(replyID, label, content, sentAt, nil)
}

// PostSystemWithHold attaches a live queue hold in the same transaction.
func (s Store) PostSystemWithHold(replyID, label, content string, sentAt time.Time, hold QueueHold) error {
	if replyID == "" {
		return fmt.Errorf("post system message: empty reply-id")
	}
	return s.Update("system", func(tx *Tx) error {
		return tx.Enqueue("", replyID, Envelope{Label: label, Content: content, SentAt: sentAt.UTC().Format(time.RFC3339)}, hold)
	})
}

// Load returns a copy of the named store at path (empty when it holds
// nothing).
func (s Store) Load(path string) (StoreFile, error) {
	var out StoreFile
	err := s.read(func(in *instance) error {
		store, err := in.named(path)
		if err != nil {
			return err
		}
		out = cloneStore(store, true)
		return nil
	})
	return out, err
}

// LoadReply returns a copy of the reply-id registry.
func (s Store) LoadReply() (ReplyStore, error) {
	var out ReplyStore
	err := s.read(func(in *instance) error {
		out = cloneReply(in.st.Reply)
		return nil
	})
	return out, err
}

// History returns sessionKey's history window, newest first.
func (s Store) History(sessionKey string) ([]HistoryEntry, error) {
	var out []HistoryEntry
	err := s.read(func(in *instance) error {
		window := in.st.History[sessionKey]
		out = make([]HistoryEntry, 0, len(window))
		for i := len(window) - 1; i >= 0; i-- {
			out = append(out, window[i])
		}
		return nil
	})
	return out, err
}

// Listening returns sessionKey's armed-wait marker; false when none.
func (s Store) Listening(sessionKey string) (ListeningMarker, bool, error) {
	var (
		out ListeningMarker
		ok  bool
	)
	err := s.read(func(in *instance) error {
		out, ok = in.st.Listening[sessionKey]
		return nil
	})
	return out, ok, err
}

// QueuePaths lists the store paths the state holds: every named store and
// the reply registry's path, for the undelivered-mail sweep's discovery.
func (s Store) QueuePaths() (reply string, named []string, err error) {
	err = s.read(func(in *instance) error {
		reply = in.replyPath
		named = slices.Sorted(maps.Keys(in.st.Named))
		return nil
	})
	return reply, named, err
}

// Tx is one Update's working view. The stores it hands out are private
// copies until the transaction commits.
type Tx struct {
	in    *instance
	named map[string]*StoreFile
	reply *ReplyStore
	// replyQueues stages queue-only edits (copyQueues of the committed
	// queues) until Reply() adopts it; replyQueuesStaged distinguishes
	// unstaged from a staged map replaced with nil through the pointer.
	replyQueues       map[string][]Envelope
	replyQueuesStaged bool
	// replyEntries overlays only accessed entries; nil stages deletion.
	// Reply adopts it, and update clears it on commit or abort.
	replyEntries map[string]*ReplyEntry
	// A due expiry scan publishes its bound only after a successful append.
	replyExpiryBound   time.Time
	replyExpiryStaged  bool
	replyExpiryInvalid bool
	replyExpiryQueues  []string // scan-time protection by uncommitted queues
	history            map[string][]HistoryEntry
	listening          map[string]*ListeningMarker
	queueHolds         map[queueSlot][]QueueHold
	queueCallbacks     []func()
	charges            map[*moveGuard]int
	visibility         queueVisibility
}

// Named returns the working copy of the named store at path.
func (tx *Tx) Named(path string) (*StoreFile, error) {
	path = tx.in.key(path)
	if store, ok := tx.named[path]; ok {
		return store, nil
	}
	current, err := tx.in.named(path)
	if err != nil {
		return nil, err
	}
	working := cloneStore(current, false)
	tx.named[path] = &working
	return &working, nil
}

// Reply returns the working copy of the reply-id registry, adopting
// *stagedReplyQueues() as its queues so queue edits made before or after
// Reply() in one Tx share a single map. Entries are deep-cloned and adopt
// any earlier targeted edits.
func (tx *Tx) Reply() *ReplyStore {
	if tx.reply == nil {
		queues := tx.stagedReplyQueues()
		working := ReplyStore{
			SchemaVersion: tx.in.st.Reply.SchemaVersion,
			Entries:       cloneReplyEntries(tx.in.st.Reply),
			Queues:        *queues,
		}
		if working.SchemaVersion == 0 {
			working.SchemaVersion = schemaVersion
		}
		if working.Queues == nil {
			working.Queues = map[string][]Envelope{}
		}
		for id, entry := range tx.replyEntries {
			if entry == nil {
				delete(working.Entries, id)
			} else {
				working.Entries[id] = *entry
			}
		}
		tx.reply = &working
		tx.replyEntries = nil
		tx.replyQueues = nil
		tx.replyQueuesStaged = false
	}
	return tx.reply
}

// stagedReplyQueues returns the one queue map this Tx edits:
// &tx.reply.Queues once Reply() exists, otherwise &tx.replyQueues,
// created via copyQueues on first use. Replacing *ptr (nil included)
// updates the same field record()/Reply() read. A pointer obtained
// before Reply() adopts the staged map is stale afterwards; re-call.
func (tx *Tx) stagedReplyQueues() *map[string][]Envelope {
	if tx.reply != nil {
		return &tx.reply.Queues
	}
	if !tx.replyQueuesStaged {
		tx.replyQueues = copyQueues(tx.in.st.Reply.Queues)
		tx.replyQueuesStaged = true
	}
	return &tx.replyQueues
}

// AppendHistory appends entries to sessionKey's window, stamped at (each
// later than the last stamp this store issued), and returns their names.
func (tx *Tx) AppendHistory(sessionKey string, at time.Time, entries ...HistoryEntry) ([]string, error) {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		at = tx.in.nextStamp(at)
		name, err := newHistoryName(at)
		if err != nil {
			return names, err
		}
		e.Name = name
		tx.history[sessionKey] = append(tx.history[sessionKey], e)
		names = append(names, name)
	}
	return names, nil
}

// SetListening records m as its session's armed-wait marker.
func (tx *Tx) SetListening(m ListeningMarker) {
	tx.listening[m.SessionKey] = &m
}

// ClearListening removes sessionKey's marker when it belongs to ownerPID
// (see Paths.ClearListeningMarker).
func (tx *Tx) ClearListening(sessionKey string, ownerPID int) {
	current, ok := tx.in.st.Listening[sessionKey]
	if pending, set := tx.listening[sessionKey]; set {
		ok = pending != nil
		if ok {
			current = *pending
		}
	}
	if ok && current.PID == ownerPID {
		tx.listening[sessionKey] = nil
	}
}
