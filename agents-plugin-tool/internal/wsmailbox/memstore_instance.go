package wsmailbox

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// --- instance ---------------------------------------------------------

// instance is one opened ring and its state.
type instance struct {
	mu          sync.Mutex
	incarnation uint64
	paths       Paths
	cacheRoot   string
	rawRoot     string // set when it differs from cacheRoot
	ringDir     string
	replyPath   string
	persistent  bool
	view        bool // openView: no lock, read only
	closed      bool

	ring ring
	st   state
	// loaded holds the named store paths this instance reconciled with
	// their legacy files (legacy.go): each once per open.
	loaded     map[string]bool
	lastStamp  time.Time
	queueHolds map[queueSlot][]QueueHold
	moves      map[string]map[moveKey]*moveGuard
}

// state is the whole mailbox state of one cache root, and the body of a
// ring snapshot record.
type state struct {
	Named     map[string]StoreFile       `json:"named,omitempty"`
	Reply     ReplyStore                 `json:"reply"`
	History   map[string][]HistoryEntry  `json:"history,omitempty"`
	Listening map[string]ListeningMarker `json:"listening,omitempty"`
	// Baseline is what the legacy files held when this state last read or
	// wrote them (legacy.go).
	Baseline baseline `json:"baseline"`
	// revs holds memory-only runtime revisions updated on every committed
	// state change (apply and reap). Unexported so JSON ignores it (T0).
	revs              stateRevs
	historyBytes      map[string]int64
	totalHistoryBytes int64
	// Reply expiry bound (reply_expiry.go), runtime-only (T0):
	// replyExpiryValid=false means unknown (or a malformed candidate
	// forced a recompute) and the next reap scans; valid with a zero
	// bound means no empty-queue candidate; otherwise bound is the
	// earliest candidate expiry, only ever lowered by committed deltas.
	replyExpiryBound time.Time
	replyExpiryValid bool
}

func emptyState() state {
	st := state{
		Named:     map[string]StoreFile{},
		Reply:     emptyReplyStore(),
		History:   map[string][]HistoryEntry{},
		Listening: map[string]ListeningMarker{},
		Baseline:  emptyBaseline(),
	}
	st.recomputeHistoryBytes()
	return st
}

// storeNow is the store's clock (a test seam).
var storeNow = func() time.Time { return time.Now().UTC() }

// newInstance is an instance of p's cache root with nothing loaded.
func newInstance(p Paths, ringDir string, persistent bool) (*instance, error) {
	cacheRoot, err := wsstate.CacheRoot(p.State)
	if err != nil {
		return nil, err
	}
	replyPath, err := p.ReplyRegistry()
	if err != nil {
		return nil, err
	}
	in := &instance{incarnation: nextStoreIncarnation.Add(1), paths: p, cacheRoot: cacheRoot, ringDir: ringDir, replyPath: filepath.Clean(replyPath),
		persistent: persistent, loaded: map[string]bool{}, st: emptyState()}
	if raw := rawCacheRoot(p); raw != cacheRoot {
		in.rawRoot = raw
	}
	return in, nil
}

// openInstance locks and loads the ring and reconciles the legacy files.
// noWait tries the ring lock once (a read that can fall back to openView).
func openInstance(p Paths, ringDir string, persistent, noWait bool) (*instance, error) {
	in, err := newInstance(p, ringDir, persistent)
	if err != nil {
		return nil, err
	}
	wait := LockTimeout
	switch {
	case persistent:
		wait = persistentLockWait
	case noWait:
		wait = 0
	}
	if err := in.ring.open(ringDir, persistent, wait, &in.st); err != nil {
		return nil, err
	}
	// A legacy file that does not reconcile (unreadable, or a failed clear)
	// is left as is: it must not take the store down with it.
	if err := in.reconcileAll(); err != nil {
		ringWarn("reconcile legacy mailbox files: %v", err)
	}
	in.st.revs.ensureOpen()
	// History stamps keep rising across opens (and across the transient
	// instances of one process), so one session's entries keep their order
	// even when the clock does not advance between them.
	for _, window := range in.st.History {
		if len(window) == 0 {
			continue
		}
		if at, ok := HistoryTime(window[len(window)-1].Name); ok && at.After(in.lastStamp) {
			in.lastStamp = at
		}
	}
	return in, nil
}

func (in *instance) release() error { return in.ring.close() }

// openView is a read-only instance loaded from the ring without its lock:
// every committed call appended its record before it returned, so the
// newest segment holds the committed state. It reconciles no legacy file
// (the lock holder did at its open) and writes nothing.
func openView(p Paths, ringDir string) (*instance, error) {
	in, err := newInstance(p, ringDir, false)
	if err != nil {
		return nil, err
	}
	in.view = true
	if err := loadView(ringDir, &in.st); err != nil {
		return nil, err
	}
	in.st.revs.ensureOpen()
	return in, nil
}

// key is the named store key of path: cleaned, and with the cache root's
// unresolved form (rawCacheRoot) replaced by the canonical one.
func (in *instance) key(path string) string {
	path = filepath.Clean(path)
	if in.rawRoot != "" && strings.HasPrefix(path, in.rawRoot+string(filepath.Separator)) {
		return in.cacheRoot + path[len(in.rawRoot):]
	}
	return path
}

// named returns the committed named store at path, reconciling it with its
// legacy file on first use (once per open, failed or not).
func (in *instance) named(path string) (StoreFile, error) {
	path = in.key(path)
	if path == in.replyPath {
		return StoreFile{}, fmt.Errorf("wsmailbox: %s is the reply registry, not a named store", path)
	}
	if !in.loaded[path] && !in.view {
		if err := in.reconcileNamedPaths([]string{path}); err != nil {
			ringWarn("reconcile legacy mailbox file: %v", err)
		}
	}
	store, ok := in.st.Named[path]
	if !ok {
		return emptyStore(), nil
	}
	return store, nil
}

func (in *instance) nextStamp(at time.Time) time.Time {
	at = at.UTC()
	if !at.After(in.lastStamp) {
		at = in.lastStamp.Add(time.Nanosecond)
	}
	in.lastStamp = at
	return at
}

func (in *instance) update(op string, fn func(*Tx) error) ([]string, error) {
	tx := &Tx{in: in, named: map[string]*StoreFile{}, history: map[string][]HistoryEntry{}, listening: map[string]*ListeningMarker{}}
	defer tx.clearReplyEdits()
	if err := fn(tx); err != nil {
		return nil, err
	}
	rec, changed := tx.record(op)
	if !rec.empty() {
		if err := in.ring.append(rec); err != nil {
			return nil, err
		}
		tx.installReplyExpiry()
		in.st.apply(rec)
		in.maybeRotate()
	} else {
		tx.installReplyExpiry()
	}
	tx.commitHolds()
	return changed, nil
}

// record builds tx's delta record and the store paths whose queues changed.
func (tx *Tx) record(op string) (*record, []string) {
	rec := &record{Kind: recordTx, Op: op, At: storeNow().Format(time.RFC3339Nano)}
	var changed []string
	for path, working := range tx.named {
		normalizeQueues(working.Queues)
		d := diffNamed(tx.in.st.Named[path], *working)
		if d == nil {
			continue
		}
		if rec.Named == nil {
			rec.Named = map[string]*namedDelta{}
		}
		rec.Named[path] = d
		if len(d.Queues) > 0 {
			changed = append(changed, path)
		}
	}
	if tx.reply != nil {
		normalizeQueues(tx.reply.Queues)
		if d := tx.diffFullReply(); d != nil {
			rec.Reply = d
			if len(d.Queues) > 0 {
				changed = append(changed, tx.in.replyPath)
			}
		}
	} else {
		// Targeted entries and queue-only edits use the existing delta
		// shape, without comparing a partial registry via diffReply.
		d := &replyDelta{Entries: tx.diffReplyEntries()}
		if tx.replyQueuesStaged {
			normalizeQueues(tx.replyQueues)
			d.Queues = diffQueues(tx.in.st.Reply.Queues, tx.replyQueues)
		}
		if d.Entries != nil || d.Queues != nil {
			rec.Reply = d
			if len(d.Queues) > 0 {
				changed = append(changed, tx.in.replyPath)
			}
		}
	}
	if len(tx.history) > 0 {
		rec.History = tx.history
	}
	if len(tx.listening) > 0 {
		rec.Listening = tx.listening
	}
	slices.Sort(changed)
	return rec, changed
}

// --- copies, diffs, and replay -----------------------------------------

// cloneStore copies s: a fresh presence map and queue slices. deep is
// unused for named stores (presence values hold no references); it keeps
// the signature parallel to cloneReply.
func cloneStore(s StoreFile, _ bool) StoreFile {
	out := StoreFile{SchemaVersion: s.SchemaVersion, Presence: maps.Clone(s.Presence), Queues: copyQueues(s.Queues)}
	if out.SchemaVersion == 0 {
		out.SchemaVersion = schemaVersion
	}
	if out.Presence == nil {
		out.Presence = map[string]Presence{}
	}
	return out
}

// cloneReply copies r, each entry's Contacts map included: a transaction's
// fn may write a contact in place, and a shared map would change the
// committed state behind the diff, so the change would never reach the
// ring.
func cloneReply(r ReplyStore) ReplyStore {
	out := ReplyStore{SchemaVersion: r.SchemaVersion, Entries: cloneReplyEntries(r), Queues: copyQueues(r.Queues)}
	if out.SchemaVersion == 0 {
		out.SchemaVersion = schemaVersion
	}
	return out
}

// cloneReplyEntries deep-clones only the entries map (each entry's
// Contacts map included), sharing no map with r.
func cloneReplyEntries(r ReplyStore) map[string]ReplyEntry {
	out := maps.Clone(r.Entries)
	if out == nil {
		out = map[string]ReplyEntry{}
	}
	for id, e := range out {
		e.Contacts = maps.Clone(e.Contacts)
		out[id] = e
	}
	return out
}

// normalizeQueues drops empty queues: an empty queue and an absent one are
// the same state.
func normalizeQueues(queues map[string][]Envelope) {
	for name, q := range queues {
		if len(q) == 0 {
			delete(queues, name)
		}
	}
}

// queueDelta turns a queue's previous value into its next: drop Drop
// envelopes from the front, then append Add.
type queueDelta struct {
	Drop int        `json:"drop,omitempty"`
	Add  []Envelope `json:"add,omitempty"`
}

// diffQueue finds the smallest front drop after which before's remainder
// opens after, so an append, a trim, and a drain each record only what
// changed; a change in place (a flag) falls back to a longer drop.
func diffQueue(before, after []Envelope) (queueDelta, bool) {
	for k := 0; k <= len(before); k++ {
		rest := before[k:]
		if len(rest) <= len(after) && slices.Equal(rest, after[:len(rest)]) {
			add := after[len(rest):]
			if k == 0 && len(add) == 0 {
				return queueDelta{}, false
			}
			return queueDelta{Drop: k, Add: slices.Clone(add)}, true
		}
	}
	return queueDelta{}, false // unreachable: k == len(before) always matches
}

func diffQueues(before, after map[string][]Envelope) map[string]queueDelta {
	var out map[string]queueDelta
	for name, a := range after {
		if d, ok := diffQueue(before[name], a); ok {
			if out == nil {
				out = map[string]queueDelta{}
			}
			out[name] = d
		}
	}
	for name, b := range before {
		if _, ok := after[name]; !ok && len(b) > 0 {
			if out == nil {
				out = map[string]queueDelta{}
			}
			out[name] = queueDelta{Drop: len(b)}
		}
	}
	return out
}

func applyQueues(queues map[string][]Envelope, deltas map[string]queueDelta) map[string][]Envelope {
	if len(deltas) == 0 {
		return queues
	}
	out := copyQueues(queues)
	for name, d := range deltas {
		q := out[name]
		q = append(q[min(d.Drop, len(q)):], d.Add...)
		if len(q) == 0 {
			delete(out, name)
		} else {
			out[name] = q
		}
	}
	return out
}

// namedDelta is one named store's change; a nil presence deletes it.
type namedDelta struct {
	Presence map[string]*Presence  `json:"presence,omitempty"`
	Queues   map[string]queueDelta `json:"queues,omitempty"`
}

func diffNamed(before, after StoreFile) *namedDelta {
	d := &namedDelta{Queues: diffQueues(before.Queues, after.Queues)}
	for name, p := range after.Presence {
		if b, ok := before.Presence[name]; !ok || b != p {
			if d.Presence == nil {
				d.Presence = map[string]*Presence{}
			}
			d.Presence[name] = &p
		}
	}
	for name := range before.Presence {
		if _, ok := after.Presence[name]; !ok {
			if d.Presence == nil {
				d.Presence = map[string]*Presence{}
			}
			d.Presence[name] = nil
		}
	}
	if d.Presence == nil && d.Queues == nil {
		return nil
	}
	return d
}

func applyNamed(s StoreFile, d *namedDelta) StoreFile {
	out := StoreFile{SchemaVersion: s.SchemaVersion, Presence: maps.Clone(s.Presence), Queues: applyQueues(s.Queues, d.Queues)}
	if out.SchemaVersion == 0 {
		out.SchemaVersion = schemaVersion
	}
	if out.Presence == nil {
		out.Presence = map[string]Presence{}
	}
	if out.Queues == nil {
		out.Queues = map[string][]Envelope{}
	}
	for name, p := range d.Presence {
		if p == nil {
			delete(out.Presence, name)
		} else {
			out.Presence[name] = *p
		}
	}
	return out
}

// replyDelta is the reply registry's change; a nil entry deletes it.
type replyDelta struct {
	Entries map[string]*ReplyEntry `json:"entries,omitempty"`
	Queues  map[string]queueDelta  `json:"queues,omitempty"`
}

func entryEqual(a, b ReplyEntry) bool {
	return a.LastSeen == b.LastSeen && a.Harness == b.Harness && a.Cwd == b.Cwd && a.Hidden == b.Hidden && maps.Equal(a.Contacts, b.Contacts)
}

func diffReply(before, after ReplyStore) *replyDelta {
	return diffReplyWithExpiry(before, after, nil)
}

// diffReplyWithExpiry optionally folds the final view into a scanned expiry
// bound during the existing diff traversal. Legacy imports use diffReply.
func diffReplyWithExpiry(before, after ReplyStore, expiry *state) *replyDelta {
	d := &replyDelta{Queues: diffQueues(before.Queues, after.Queues)}
	for id, e := range after.Entries {
		if expiry != nil {
			expiry.lowerReplyExpiryEntry(e, len(after.Queues[id]))
		}
		if b, ok := before.Entries[id]; !ok || !entryEqual(b, e) {
			if d.Entries == nil {
				d.Entries = map[string]*ReplyEntry{}
			}
			d.Entries[id] = &e
		}
	}
	for id := range before.Entries {
		if _, ok := after.Entries[id]; !ok {
			if d.Entries == nil {
				d.Entries = map[string]*ReplyEntry{}
			}
			d.Entries[id] = nil
		}
	}
	if d.Entries == nil && d.Queues == nil {
		return nil
	}
	return d
}

func applyReply(r ReplyStore, d *replyDelta) ReplyStore {
	// Queue-only deltas share r.Entries: committed entries maps are
	// never mutated in place (entry changes clone here; reap clones
	// before deleting), so sharing cannot leak into handed-out copies.
	entries := r.Entries
	if len(d.Entries) > 0 {
		entries = maps.Clone(r.Entries)
		if entries == nil {
			entries = map[string]ReplyEntry{}
		}
		for id, e := range d.Entries {
			if e == nil {
				delete(entries, id)
			} else {
				entries[id] = *e
			}
		}
	}
	out := ReplyStore{SchemaVersion: r.SchemaVersion, Entries: entries, Queues: applyQueues(r.Queues, d.Queues)}
	if out.SchemaVersion == 0 {
		out.SchemaVersion = schemaVersion
	}
	if out.Entries == nil {
		out.Entries = map[string]ReplyEntry{}
	}
	if out.Queues == nil {
		out.Queues = map[string][]Envelope{}
	}
	return out
}

// apply replays a tx record onto st, replacing (never writing into) every
// value it changes, so copies already handed out stay unchanged, and advances
// runtime revisions for every committed domain change.
func (st *state) apply(rec *record) {
	bumped := false
	if len(rec.Named) > 0 {
		named := maps.Clone(st.Named)
		for path, d := range rec.Named {
			named[path] = applyNamed(named[path], d)
		}
		st.Named = named
		st.revs.bumpNamed(rec.Named, st.Named)
		bumped = true
	}
	if rec.Reply != nil {
		st.Reply = applyReply(st.Reply, rec.Reply)
		st.lowerReplyExpiryForDelta(rec.Reply)
		st.revs.bumpReply(rec.Reply)
		bumped = true
	}
	if len(rec.History) > 0 {
		history := maps.Clone(st.History)
		for key, entries := range rec.History {
			window := append(slices.Clone(history[key]), entries...)
			// Names lead with their stamp: an imported older entry sorts
			// into its place.
			sort.SliceStable(window, func(i, j int) bool { return window[i].Name < window[j].Name })
			history[key] = trimHistory(window)
			nextBytes := historyWindowBytes(history[key])
			st.totalHistoryBytes += nextBytes - st.historyBytes[key]
			st.historyBytes[key] = nextBytes
		}
		st.History = history
		st.revs.bumpHistory(rec.History, st.History)
		bumped = true
	}
	if len(rec.Listening) > 0 {
		listening := maps.Clone(st.Listening)
		for key, m := range rec.Listening {
			if m == nil {
				delete(listening, key)
			} else {
				listening[key] = *m
			}
		}
		st.Listening = listening
		st.revs.bumpListening(rec.Listening, st.Listening)
		bumped = true
	}
	if rec.Baseline != nil {
		st.Baseline = st.Baseline.merge(*rec.Baseline)
		if !bumped {
			st.revs.bumpBaselineOnly()
		}
	}
}

// reap applies the lifetimes a rotation carries forward: a session's
// history window idle past HistoryRetention goes, and a reply entry expires
// as ReapReplyEntries rules (see reply_expiry.go for the bounded scan).
// Queues, presence, and markers keep theirs.
// Runtime revisions advance whenever reaping removes any state.
func (st *state) reap(now time.Time) { st.reapAt(now, "") }

// NamedQueue returns name's presence (ok false when none) and a copy of its
// queue in the named store at path.
func (s Store) NamedQueue(path, name string) (Presence, bool, []Envelope, error) {
	return s.namedQueue(path, name, false)
}

// NamedQueueAutomatic is NamedQueue as an automatic claim (ClaimQueue with
// automatic set) would take it: entries a queue hold keeps back are left
// out. It claims and writes nothing; in a process that hosts the store it
// reads memory only.
func (s Store) NamedQueueAutomatic(path, name string) (Presence, bool, []Envelope, error) {
	return s.namedQueue(path, name, true)
}

func (s Store) namedQueue(path, name string, automatic bool) (presence Presence, ok bool, queue []Envelope, err error) {
	err = s.read(func(in *instance) error {
		store, err := in.named(path)
		if err != nil {
			return err
		}
		presence, ok = store.Presence[name]
		queue, err = in.migrationView(queueSlot{in.key(path), name}, store.Queues, automatic)
		return err
	})
	return presence, ok, queue, err
}

// ReplyQueue returns a copy of reply-id id's queue.
func (s Store) ReplyQueue(id string) ([]Envelope, error) {
	return s.replyQueue(id, false)
}

// ReplyQueueAutomatic is ReplyQueue as an automatic claim would take it:
// entries a queue hold keeps back are left out. It claims and writes
// nothing; in a process that hosts the store it reads memory only.
func (s Store) ReplyQueueAutomatic(id string) ([]Envelope, error) {
	return s.replyQueue(id, true)
}

func (s Store) replyQueue(id string, automatic bool) ([]Envelope, error) {
	var queue []Envelope
	err := s.read(func(in *instance) error {
		var err error
		queue, err = in.migrationView(queueSlot{name: id}, in.st.Reply.Queues, automatic)
		return err
	})
	return queue, err
}
