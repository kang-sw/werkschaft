package wsmailbox

import (
	"maps"
	"slices"
	"strings"
	"sync/atomic"
)

// nextStoreIncarnation mints a process-unique non-zero identity for every
// opened store instance (persistent, transient, or view). Reopening a ring or
// switching cache roots always produces a fresh incarnation, so runtime memos
// keyed on (RingDir, Incarnation, Rev) never serve stale data across closes.
var nextStoreIncarnation atomic.Uint64

// maxTrackedRevKeys caps per-key revision maps against unbounded growth in
// long-lived daemons; exceeding it compacts inactive keys into the domain's
// monotonic epoch floor without losing monotonicity.
const maxTrackedRevKeys = 4096

// stateRevs tracks memory-only monotonic revisions for one live instance.
// It is unexported on state so JSON encoding/decoding ignores it completely
// (T0: zero on-disk schema change).
type stateRevs struct {
	state          uint64
	reply          uint64
	replyIDEpoch   uint64
	replyID        map[string]uint64
	named          uint64
	namedEpoch     uint64
	namedPath      map[string]uint64
	history        uint64
	historyEpoch   uint64
	historyKey     map[string]uint64
	listening      uint64
	listeningEpoch uint64
	listeningKey   map[string]uint64
}

func (r *stateRevs) ensureOpen() {
	if r.state == 0 {
		r.state = 1
	}
}

func (r *stateRevs) bumpNamed(deltas map[string]*namedDelta, live map[string]StoreFile) {
	if len(deltas) == 0 {
		return
	}
	r.state++
	r.named++
	if r.namedPath == nil {
		r.namedPath = make(map[string]uint64, len(deltas))
	}
	for path := range deltas {
		r.namedPath[path] = r.named
	}
	if len(r.namedPath) > maxTrackedRevKeys {
		r.namedEpoch = r.named
		for path := range r.namedPath {
			if _, ok := live[path]; !ok {
				delete(r.namedPath, path)
			}
		}
	}
}

func (r *stateRevs) bumpReply(d *replyDelta) {
	if d == nil {
		return
	}
	r.state++
	r.reply++
	if r.replyID == nil {
		r.replyID = make(map[string]uint64, len(d.Entries)+len(d.Queues))
	}
	for id := range d.Entries {
		r.replyID[id] = r.reply
	}
	for id := range d.Queues {
		r.replyID[id] = r.reply
	}
	if len(r.replyID) > maxTrackedRevKeys {
		// The epoch already supersedes every tracked revision. Discard the
		// map at once so a large live registry never forces a sweep per write.
		r.replyIDEpoch = r.reply
		r.replyID = nil
	}
}

func (r *stateRevs) bumpReplyReap(reaped []string) {
	if len(reaped) == 0 {
		return
	}
	r.state++
	r.reply++
	r.replyIDEpoch = r.reply
	if len(r.replyID) > 0 {
		next := maps.Clone(r.replyID)
		for _, id := range reaped {
			delete(next, id)
		}
		r.replyID = next
	}
}

func (r *stateRevs) bumpHistory(added map[string][]HistoryEntry, live map[string][]HistoryEntry) {
	if len(added) == 0 {
		return
	}
	r.state++
	r.history++
	if r.historyKey == nil {
		r.historyKey = make(map[string]uint64, len(added))
	}
	for key := range added {
		r.historyKey[key] = r.history
	}
	if len(r.historyKey) > maxTrackedRevKeys {
		r.historyEpoch = r.history
		for key := range r.historyKey {
			if len(live[key]) == 0 {
				delete(r.historyKey, key)
			}
		}
	}
}

func (r *stateRevs) bumpHistoryReap(reaped []string) {
	if len(reaped) == 0 {
		return
	}
	r.state++
	r.history++
	r.historyEpoch = r.history
	if len(r.historyKey) > 0 {
		next := maps.Clone(r.historyKey)
		for _, key := range reaped {
			delete(next, key)
		}
		r.historyKey = next
	}
}

func (r *stateRevs) bumpListening(deltas map[string]*ListeningMarker, live map[string]ListeningMarker) {
	if len(deltas) == 0 {
		return
	}
	r.state++
	r.listening++
	if r.listeningKey == nil {
		r.listeningKey = make(map[string]uint64, len(deltas))
	}
	for key := range deltas {
		r.listeningKey[key] = r.listening
	}
	if len(r.listeningKey) > maxTrackedRevKeys {
		r.listeningEpoch = r.listening
		for key := range r.listeningKey {
			if _, ok := live[key]; !ok {
				delete(r.listeningKey, key)
			}
		}
	}
}

func (r *stateRevs) bumpBaselineOnly() {
	r.state++
}

func (r *stateRevs) namedPathRev(path string) uint64 {
	return max(r.namedPath[path], r.namedEpoch)
}

func (r *stateRevs) replyIDRev(id string) uint64 {
	return max(r.replyID[id], r.replyIDEpoch)
}

func (r *stateRevs) historyKeyRev(key string) uint64 {
	return max(r.historyKey[key], r.historyEpoch)
}

func (r *stateRevs) listeningKeyRev(key string) uint64 {
	return max(r.listeningKey[key], r.listeningEpoch)
}

// StateRevisions reports a runtime snapshot of a mailbox store instance's
// incarnation and monotonic revision counters. Revisions are memory-only and
// never serialized; a zero Incarnation never matches a live instance.
type StateRevisions struct {
	RingDir     string
	Incarnation uint64
	State       uint64
	Reply       uint64
	Named       uint64
	History     uint64
	Listening   uint64
}

// Revisions returns the store instance's current runtime incarnation and
// domain revisions without cloning any mailbox state.
func (s Store) Revisions() (StateRevisions, error) {
	var out StateRevisions
	err := s.read(func(in *instance) error {
		out = StateRevisions{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			State:       in.st.revs.state,
			Reply:       in.st.revs.reply,
			Named:       in.st.revs.named,
			History:     in.st.revs.history,
			Listening:   in.st.revs.listening,
		}
		return nil
	})
	return out, err
}

// ReplyRevision identifies one committed version of the reply-id registry
// within one runtime store instance.
type ReplyRevision struct {
	RingDir     string
	Incarnation uint64
	Rev         uint64
}

// LoadReplyIfChanged returns a copy of the reply-id registry only when its
// runtime identity or revision differs from since. On a match, changed is
// false and no copy is allocated.
func (s Store) LoadReplyIfChanged(since ReplyRevision) (ReplyStore, ReplyRevision, bool, error) {
	var (
		out     ReplyStore
		rev     ReplyRevision
		changed bool
	)
	err := s.read(func(in *instance) error {
		rev = ReplyRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			Rev:         in.st.revs.reply,
		}
		if since.Incarnation != 0 && since == rev {
			return nil
		}
		out = cloneReply(in.st.Reply)
		changed = true
		return nil
	})
	return out, rev, changed, err
}

// NamedRevision identifies one committed version of a canonical named store
// path within one runtime store instance.
type NamedRevision struct {
	RingDir     string
	Incarnation uint64
	Path        string
	Rev         uint64
}

// LoadIfChanged returns a copy of the named store at path only when its
// runtime identity or canonical-path revision differs from since. On a match,
// changed is false and no copy is allocated.
func (s Store) LoadIfChanged(path string, since NamedRevision) (StoreFile, NamedRevision, bool, error) {
	var (
		out     StoreFile
		rev     NamedRevision
		changed bool
	)
	err := s.read(func(in *instance) error {
		store, err := in.named(path)
		if err != nil {
			return err
		}
		key := in.key(path)
		rev = NamedRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			Path:        key,
			Rev:         in.st.revs.namedPathRev(key),
		}
		if since.Incarnation != 0 && since == rev {
			return nil
		}
		out = cloneStore(store, true)
		changed = true
		return nil
	})
	return out, rev, changed, err
}

// HistoryRevision identifies one committed version of sessionKey's history
// window within one runtime store instance.
type HistoryRevision struct {
	RingDir     string
	Incarnation uint64
	SessionKey  string
	Rev         uint64
}

// HistoryIfChanged returns sessionKey's history window (newest first) only
// when its runtime identity or key revision differs from since. On a match,
// changed is false and no slice is allocated.
func (s Store) HistoryIfChanged(sessionKey string, since HistoryRevision) ([]HistoryEntry, HistoryRevision, bool, error) {
	var (
		out     []HistoryEntry
		rev     HistoryRevision
		changed bool
	)
	err := s.read(func(in *instance) error {
		rev = HistoryRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			SessionKey:  sessionKey,
			Rev:         in.st.revs.historyKeyRev(sessionKey),
		}
		if since.Incarnation != 0 && since == rev {
			return nil
		}
		window := in.st.History[sessionKey]
		out = make([]HistoryEntry, 0, len(window))
		for i := len(window) - 1; i >= 0; i-- {
			out = append(out, window[i])
		}
		changed = true
		return nil
	})
	return out, rev, changed, err
}

// ListeningRevision identifies one committed version of sessionKey's armed-wait
// marker within one runtime store instance.
type ListeningRevision struct {
	RingDir     string
	Incarnation uint64
	SessionKey  string
	Rev         uint64
}

// ListeningIfChanged returns sessionKey's armed-wait marker only when its
// runtime identity or key revision differs from since.
func (s Store) ListeningIfChanged(sessionKey string, since ListeningRevision) (ListeningMarker, bool, ListeningRevision, bool, error) {
	var (
		out     ListeningMarker
		ok      bool
		rev     ListeningRevision
		changed bool
	)
	err := s.read(func(in *instance) error {
		rev = ListeningRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			SessionKey:  sessionKey,
			Rev:         in.st.revs.listeningKeyRev(sessionKey),
		}
		if since.Incarnation != 0 && since == rev {
			return nil
		}
		out, ok = in.st.Listening[sessionKey]
		changed = true
		return nil
	})
	return out, ok, rev, changed, err
}

// SessionMailKeyRevision records the history and listening revisions of one
// session key inside SessionMailRevision.
type SessionMailKeyRevision struct {
	SessionKey   string
	HistoryRev   uint64
	ListeningRev uint64
}

// SessionMailRevision identifies the exact mailbox state backing a session's
// MailPrint: its own reply-id entry/queue revision plus each session key's
// history and listening revisions.
type SessionMailRevision struct {
	RingDir     string
	Incarnation uint64
	ReplyID     string
	ReplyIDRev  uint64
	Keys        []SessionMailKeyRevision
}

// SessionMailKeySnapshot holds the per-key mail state needed for MailPrint
// and listening-marker rendering without copying full history bodies.
type SessionMailKeySnapshot struct {
	SessionKey   string
	HistoryNames []string // newest first
	Listening    ListeningMarker
	HasListening bool
}

// SessionMailSnapshot holds the narrow slice of mailbox state needed to
// compute MailPrint for replyID and keys.
type SessionMailSnapshot struct {
	Contacts      map[string]Contact
	ReplyQueueLen int
	Keys          []SessionMailKeySnapshot
}

func (in *instance) sessionMailMatches(replyID string, keys []string, since SessionMailRevision) bool {
	if since.Incarnation == 0 || since.RingDir != in.ringDir || since.Incarnation != in.incarnation ||
		since.ReplyID != replyID || since.ReplyIDRev != in.st.revs.replyIDRev(replyID) ||
		len(since.Keys) != len(keys) {
		return false
	}
	for i, key := range keys {
		kr := since.Keys[i]
		if kr.SessionKey != key || kr.HistoryRev != in.st.revs.historyKeyRev(key) || kr.ListeningRev != in.st.revs.listeningKeyRev(key) {
			return false
		}
	}
	return true
}

// SessionMailSnapshotIfChanged returns the narrow mail state of replyID and
// keys only when its runtime identity or per-session revisions differ from
// since. On a match, changed is false and no maps or slices are allocated.
func (s Store) SessionMailSnapshotIfChanged(replyID string, keys []string, since SessionMailRevision) (SessionMailSnapshot, SessionMailRevision, bool, error) {
	var (
		snap    SessionMailSnapshot
		rev     SessionMailRevision
		changed bool
	)
	err := s.read(func(in *instance) error {
		if in.sessionMailMatches(replyID, keys, since) {
			rev = since
			return nil
		}
		keyRevs := make([]SessionMailKeyRevision, len(keys))
		keySnaps := make([]SessionMailKeySnapshot, len(keys))
		for i, key := range keys {
			keyRevs[i] = SessionMailKeyRevision{
				SessionKey:   key,
				HistoryRev:   in.st.revs.historyKeyRev(key),
				ListeningRev: in.st.revs.listeningKeyRev(key),
			}
			ks := SessionMailKeySnapshot{SessionKey: key}
			if key != "" {
				window := in.st.History[key]
				if len(window) > 0 {
					names := make([]string, 0, len(window))
					for j := len(window) - 1; j >= 0; j-- {
						names = append(names, window[j].Name)
					}
					ks.HistoryNames = names
				}
				ks.Listening, ks.HasListening = in.st.Listening[key]
			}
			keySnaps[i] = ks
		}
		rev = SessionMailRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			ReplyID:     replyID,
			ReplyIDRev:  in.st.revs.replyIDRev(replyID),
			Keys:        keyRevs,
		}
		snap = SessionMailSnapshot{
			Contacts:      maps.Clone(in.st.Reply.Entries[replyID].Contacts),
			ReplyQueueLen: len(in.st.Reply.Queues[replyID]),
			Keys:          keySnaps,
		}
		changed = true
		return nil
	})
	return snap, rev, changed, err
}

// ReplyIDRevision pairs one reply-id with its per-id runtime revision.
type ReplyIDRevision struct {
	ReplyID string
	Rev     uint64
}

// NamedPathRevision pairs one canonical named store path with its runtime
// revision.
type NamedPathRevision struct {
	Path string
	Rev  uint64
}

// ContactsRevision captures the exact runtime revisions that a session's
// contacts projection depends on: its own reply-id, every referenced id: peer
// reply-id, and every referenced canonical named store path.
type ContactsRevision struct {
	RingDir     string
	Incarnation uint64
	ReplyID     string
	ReplyIDs    []ReplyIDRevision
	Named       []NamedPathRevision
}

// ContactsPeerReply holds the scalar metadata of an id: contact's reply entry.
type ContactsPeerReply struct {
	Present  bool
	Hidden   bool
	LastSeen string
	Cwd      string
}

// ContactsReplySnapshot holds replyID's contacts plus the metadata of any id:
// peers they reference, without cloning unrelated sessions or queues.
type ContactsReplySnapshot struct {
	Contacts map[string]Contact
	Peers    map[string]ContactsPeerReply
}

// ContactsSnapshot holds all store data needed to project replyID's contacts
// consistently under a single store lock.
type ContactsSnapshot struct {
	Contacts      map[string]Contact
	Peers         map[string]ContactsPeerReply
	NamedPresence map[Scope]map[string]Presence
	ScopeFailed   bool
}

// ContactsRevisionMatches reports whether rev still matches the live store
// instance's incarnation and per-entry/per-path revisions, without resolving
// scope paths or cloning any store data.
func (s Store) ContactsRevisionMatches(rev ContactsRevision) (bool, error) {
	if rev.Incarnation == 0 {
		return false, nil
	}
	matched := false
	err := s.read(func(in *instance) error {
		if in.ringDir != rev.RingDir || in.incarnation != rev.Incarnation {
			return nil
		}
		for _, rr := range rev.ReplyIDs {
			if in.st.revs.replyIDRev(rr.ReplyID) != rr.Rev {
				return nil
			}
		}
		for _, nr := range rev.Named {
			canon := in.key(nr.Path)
			if !in.loaded[canon] && !in.view {
				return nil
			}
			if in.st.revs.namedPathRev(canon) != nr.Rev {
				return nil
			}
		}
		matched = true
		return nil
	})
	return matched, err
}

// contactsAndPeers is the pure contacts/peers read shared by
// collectContactsReply and LoadReplyEntryWithPeers: a clone of
// replyID's Contacts plus, per id: contact, that peer's metadata.
func contactsAndPeers(entries map[string]ReplyEntry, replyID string) (map[string]Contact, map[string]ContactsPeerReply) {
	contacts := maps.Clone(entries[replyID].Contacts)
	var peers map[string]ContactsPeerReply
	for addr := range contacts {
		peerID, ok := strings.CutPrefix(addr, ReplyIDPrefix)
		if !ok {
			continue
		}
		if peers == nil {
			peers = map[string]ContactsPeerReply{}
		}
		if entry, exists := entries[peerID]; exists {
			peers[peerID] = ContactsPeerReply{
				Present:  true,
				Hidden:   entry.Hidden,
				LastSeen: entry.LastSeen,
				Cwd:      entry.Cwd,
			}
		} else {
			peers[peerID] = ContactsPeerReply{}
		}
	}
	return contacts, peers
}

func (in *instance) collectContactsReply(replyID string) (ContactsReplySnapshot, []ReplyIDRevision) {
	contacts, peers := contactsAndPeers(in.st.Reply.Entries, replyID)
	idSet := map[string]struct{}{replyID: {}}
	for peerID := range peers {
		idSet[peerID] = struct{}{}
	}
	ids := slices.Sorted(maps.Keys(idSet))
	replyRevs := make([]ReplyIDRevision, len(ids))
	for i, id := range ids {
		replyRevs[i] = ReplyIDRevision{ReplyID: id, Rev: in.st.revs.replyIDRev(id)}
	}
	return ContactsReplySnapshot{Contacts: contacts, Peers: peers}, replyRevs
}

// LoadReplyEntry returns a private copy of reply-id id's entry and, under
// the same lock, its queue length. A missing id returns the zero entry.
// The entry's Contacts map is cloned (a nil map stays nil, an empty map
// stays empty); no other entry is copied.
func (s Store) LoadReplyEntry(id string) (ReplyEntry, int, error) {
	var (
		out      ReplyEntry
		queueLen int
	)
	err := s.read(func(in *instance) error {
		out = in.st.Reply.Entries[id]
		out.Contacts = maps.Clone(out.Contacts)
		queueLen = len(in.st.Reply.Queues[id])
		return nil
	})
	return out, queueLen, err
}

// LoadReplyEntryWithPeers returns a private copy of reply-id id's entry
// plus peer metadata per contactsAndPeers. Unrelated entries are never
// cloned and no revision slice is built (and discarded). A missing id
// returns the zero entry and no peers.
func (s Store) LoadReplyEntryWithPeers(id string) (ReplyEntry, map[string]ContactsPeerReply, error) {
	var (
		out   ReplyEntry
		peers map[string]ContactsPeerReply
	)
	err := s.read(func(in *instance) error {
		out = in.st.Reply.Entries[id]
		out.Contacts, peers = contactsAndPeers(in.st.Reply.Entries, id)
		return nil
	})
	return out, peers, err
}

// LoadContactsReply reads replyID's contacts and any id: peer metadata without
// cloning unrelated sessions or queues.
func (s Store) LoadContactsReply(replyID string) (ContactsReplySnapshot, ContactsRevision, error) {
	var (
		snap ContactsReplySnapshot
		rev  ContactsRevision
	)
	err := s.read(func(in *instance) error {
		var replyRevs []ReplyIDRevision
		snap, replyRevs = in.collectContactsReply(replyID)
		rev = ContactsRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			ReplyID:     replyID,
			ReplyIDs:    replyRevs,
		}
		return nil
	})
	return snap, rev, err
}

// LoadContactsSnapshot reads replyID's contacts, id: peer metadata, and the
// presence entries for named contacts in scopePaths under one lock. If
// replyID's current contacts reference a scope absent from scopePaths,
// missingScope is true (so the caller may resolve the new scope and retry)
// while snap still carries every contact resolvable from scopePaths.
func (s Store) LoadContactsSnapshot(replyID string, scopePaths map[Scope]string) (ContactsSnapshot, ContactsRevision, bool, error) {
	var (
		snap         ContactsSnapshot
		rev          ContactsRevision
		missingScope bool
	)
	err := s.read(func(in *instance) error {
		replySnap, replyRevs := in.collectContactsReply(replyID)
		snap.Contacts = replySnap.Contacts
		snap.Peers = replySnap.Peers
		namedRevsByPath := map[string]uint64{}
		loadedScopes := map[Scope]*StoreFile{}
		for _, scope := range slices.Sorted(maps.Keys(scopePaths)) {
			path := scopePaths[scope]
			if path == "" {
				snap.ScopeFailed = true
				continue
			}
			store, err := in.named(path)
			if err != nil {
				snap.ScopeFailed = true
				continue
			}
			canon := in.key(path)
			namedRevsByPath[canon] = in.st.revs.namedPathRev(canon)
			storeCopy := store
			loadedScopes[scope] = &storeCopy
		}
		for addr := range replySnap.Contacts {
			if strings.HasPrefix(addr, ReplyIDPrefix) {
				continue
			}
			name, scope, err := ParseSlugScope(addr)
			if err != nil {
				continue
			}
			if _, provided := scopePaths[scope]; !provided {
				missingScope = true
				continue
			}
			store := loadedScopes[scope]
			if store == nil {
				continue
			}
			if p, ok := store.Presence[name]; ok {
				if snap.NamedPresence == nil {
					snap.NamedPresence = map[Scope]map[string]Presence{}
				}
				if snap.NamedPresence[scope] == nil {
					snap.NamedPresence[scope] = map[string]Presence{}
				}
				snap.NamedPresence[scope][name] = p
			}
		}
		namedPaths := slices.Sorted(maps.Keys(namedRevsByPath))
		namedRevs := make([]NamedPathRevision, len(namedPaths))
		for i, p := range namedPaths {
			namedRevs[i] = NamedPathRevision{Path: p, Rev: namedRevsByPath[p]}
		}
		rev = ContactsRevision{
			RingDir:     in.ringDir,
			Incarnation: in.incarnation,
			ReplyID:     replyID,
			ReplyIDs:    replyRevs,
			Named:       namedRevs,
		}
		return nil
	})
	return snap, rev, missingScope, err
}
