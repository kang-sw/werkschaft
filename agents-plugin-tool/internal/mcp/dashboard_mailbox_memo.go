package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const dashboardMailboxMemoMax = 128

// Test seams for deterministic verification of warm-hit scope-path skipping
// and dynamic process liveness without sleeps or real subprocess churn.
var (
	contactsPathForScope = wsmailbox.PathForScope
	contactProcessAlive  = wsstate.ProcessAlive
)

type contactsMemoKey struct {
	replyID    string
	project    string
	ringDir    string
	configHome string
}

// contactProto holds immutable contact projection fields derived from the
// mailbox store. Dynamic liveness (clock, ProcessAlive, known companion IDs)
// is evaluated freshly on every return from projectContacts.
type contactProto struct {
	address      string
	cwd          string
	lastExchange time.Time
	replyID      string
	isReply      bool
	hasPresence  bool
	presencePID  int
	hasSeen      bool
	seenAt       time.Time
}

type contactsMemoEntry struct {
	rev    wsmailbox.ContactsRevision
	hasAny bool
	protos []contactProto
}

type mailBodiesMemoKey struct {
	ringDir    string
	sessionKey string
}

type mailBodiesMemoEntry struct {
	rev    wsmailbox.HistoryRevision
	bodies map[string]string
}

type mailPrintMemoKey struct {
	replyID    string
	ringDir    string
	singleKey  bool
	keyCount   int
	keysJoined string
}

type mailPrintMemoEntry struct {
	rev       wsmailbox.SessionMailRevision
	print     string
	marker    wsmailbox.ListeningMarker
	hasMarker bool
}

// dashboardMailboxMemo caches immutable contacts prototypes, scrubbed mail
// bodies, and MailPrint strings per DashboardSessionSource, validated against
// wsmailbox runtime incarnations and revisions before cloning store data.
type dashboardMailboxMemo struct {
	mu       sync.Mutex
	contacts map[contactsMemoKey]contactsMemoEntry
	bodies   map[mailBodiesMemoKey]mailBodiesMemoEntry
	prints   map[mailPrintMemoKey]mailPrintMemoEntry

	// Test probes for deterministic hit/miss verification.
	contactsHits    int
	contactsMisses  int
	bodiesHits      int
	bodiesMisses    int
	mailPrintHits   int
	mailPrintMisses int
}

func (m *dashboardMailboxMemo) forget(replyID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.contacts {
		if k.replyID == replyID {
			delete(m.contacts, k)
		}
	}
	for k := range m.prints {
		if k.replyID == replyID {
			delete(m.prints, k)
		}
	}
	for k := range m.bodies {
		if wsmailbox.ReplyID(k.sessionKey) == replyID {
			delete(m.bodies, k)
		}
	}
}

func (src *DashboardSessionSource) readContactsMemo(reg wsdashboard.Registration) ([]wsdashboard.Contact, string) {
	store := (wsmailbox.Paths{}).Store()
	ringDir := store.RingIdentity()
	if ringDir == "" {
		return nil, "miss"
	}
	configHome, _ := wsconfig.GlobalPath(wsconfig.Options{})
	key := contactsMemoKey{
		replyID:    reg.ReplyID,
		project:    reg.Project,
		ringDir:    ringDir,
		configHome: configHome,
	}
	m := &src.boards.mailbox
	m.mu.Lock()
	prev, had := m.contacts[key]
	m.mu.Unlock()
	if had {
		if matched, err := store.ContactsRevisionMatches(prev.rev); err == nil && matched {
			m.mu.Lock()
			m.contactsHits++
			m.mu.Unlock()
			return projectContacts(prev.hasAny, prev.protos, src.clock()), "hit"
		}
	}

	scopePaths := map[wsmailbox.Scope]string{}
	scopeErr := false
	for attempt := 0; attempt < 2; attempt++ {
		replySnap, replyRev, err := store.LoadContactsReply(reg.ReplyID)
		if err != nil {
			return nil, "miss"
		}
		if len(replySnap.Contacts) == 0 {
			m.storeContacts(key, contactsMemoEntry{rev: replyRev})
			return nil, "miss"
		}
		neededScopes := collectContactScopes(replySnap.Contacts)
		if len(neededScopes) == 0 {
			protos := buildContactProtos(replySnap.Contacts, replySnap.Peers, nil)
			m.storeContacts(key, contactsMemoEntry{rev: replyRev, hasAny: true, protos: protos})
			return projectContacts(true, protos, src.clock()), "miss"
		}
		for _, scope := range neededScopes {
			if _, resolved := scopePaths[scope]; resolved {
				continue
			}
			path, perr := contactsPathForScope(scope, reg.Project)
			if perr != nil {
				scopeErr = true
				scopePaths[scope] = ""
				continue
			}
			scopePaths[scope] = path
		}
		snap, fullRev, missingScope, err := store.LoadContactsSnapshot(reg.ReplyID, scopePaths)
		if err != nil {
			return nil, "miss"
		}
		if missingScope && attempt == 0 {
			continue
		}
		hasAny := len(snap.Contacts) > 0
		protos := buildContactProtos(snap.Contacts, snap.Peers, snap.NamedPresence)
		if !missingScope && !scopeErr && !snap.ScopeFailed {
			m.storeContacts(key, contactsMemoEntry{rev: fullRev, hasAny: hasAny, protos: protos})
		} else {
			m.mu.Lock()
			m.contactsMisses++
			m.mu.Unlock()
		}
		return projectContacts(hasAny, protos, src.clock()), "miss"
	}
	return nil, "miss"
}

func (m *dashboardMailboxMemo) storeContacts(key contactsMemoKey, entry contactsMemoEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contactsMisses++
	if _, replaces := m.contacts[key]; m.contacts == nil || (!replaces && len(m.contacts) >= dashboardMailboxMemoMax) {
		m.contacts = map[contactsMemoKey]contactsMemoEntry{}
	}
	m.contacts[key] = entry
}

func collectContactScopes(contacts map[string]wsmailbox.Contact) []wsmailbox.Scope {
	seen := map[wsmailbox.Scope]struct{}{}
	for addr := range contacts {
		if strings.HasPrefix(addr, wsmailbox.ReplyIDPrefix) {
			continue
		}
		if _, scope, err := wsmailbox.ParseSlugScope(addr); err == nil {
			seen[scope] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func buildContactProtos(contacts map[string]wsmailbox.Contact, peers map[string]wsmailbox.ContactsPeerReply, named map[wsmailbox.Scope]map[string]wsmailbox.Presence) []contactProto {
	sorted := wsmailbox.SortedContacts(contacts)
	if len(sorted) == 0 {
		return nil
	}
	protos := make([]contactProto, 0, len(sorted))
	for _, rec := range sorted {
		p := contactProto{address: rec.Address, cwd: rec.Cwd}
		if at, err := time.Parse(time.RFC3339, rec.LastExchange); err == nil {
			p.lastExchange = at
		}
		if id, isReply := strings.CutPrefix(rec.Address, wsmailbox.ReplyIDPrefix); isReply {
			peer := peers[id]
			if peer.Hidden {
				continue
			}
			p.isReply = true
			p.replyID = id
			if peer.Present {
				if seen, err := time.Parse(time.RFC3339, peer.LastSeen); err == nil {
					p.hasSeen = true
					p.seenAt = seen
				}
				if peer.Cwd != "" {
					p.cwd = peer.Cwd
				}
			}
		} else if name, scope, err := wsmailbox.ParseSlugScope(rec.Address); err == nil {
			if scopeMap := named[scope]; scopeMap != nil {
				if pr, ok := scopeMap[name]; ok {
					p.hasPresence = true
					if pr.Owner != "" {
						p.replyID = wsmailbox.ReplyID(pr.Owner)
					}
					p.presencePID = pr.PID
					if seen, err := time.Parse(time.RFC3339, pr.LastSeen); err == nil {
						p.hasSeen = true
						p.seenAt = seen
					}
					if pr.Cwd != "" {
						p.cwd = pr.Cwd
					}
				}
			}
		}
		protos = append(protos, p)
	}
	return protos
}

func projectContacts(hasAny bool, protos []contactProto, now time.Time) []wsdashboard.Contact {
	if !hasAny {
		return nil
	}
	out := make([]wsdashboard.Contact, 0, len(protos))
	for _, p := range protos {
		if p.isReply && isKnownCompanionReplyID(p.replyID) {
			continue
		}
		c := wsdashboard.Contact{
			Address:      p.address,
			ReplyID:      p.replyID,
			Cwd:          p.cwd,
			LastExchange: p.lastExchange,
		}
		if p.isReply {
			if p.hasSeen {
				c.PresenceLive = now.Sub(p.seenAt) < mailboxLivenessThreshold
				c.PresenceUntil = p.seenAt.Add(mailboxLivenessThreshold)
			}
		} else if p.hasPresence {
			c.PresencePID = p.presencePID
			if p.hasSeen {
				c.PresenceUntil = p.seenAt.Add(mailboxLivenessThreshold)
				c.PresenceLive = contactProcessAlive(p.presencePID) && now.Sub(p.seenAt) < mailboxLivenessThreshold
			}
		}
		out = append(out, c)
	}
	return out
}

// readMailBodiesMemo returns a shared immutable map of scrubbed mail bodies
// keyed by history entry name. Callers (wsdashboard page rendering and
// conversation lookup) treat PageContent.MailBodies as read-only and never
// mutate it, so warm hits return the memoized map directly with zero cloning
// or scrubbing.
func (src *DashboardSessionSource) readMailBodiesMemo(sessionKey string) (map[string]string, string) {
	if sessionKey == "" {
		return map[string]string{}, "miss"
	}
	records, rev, _, err := readMailboxHistoryWithRev("", sessionKey)
	if err != nil {
		return map[string]string{}, "miss"
	}
	m := &src.boards.mailbox
	if rev.RingDir != "" && rev.Incarnation != 0 {
		key := mailBodiesMemoKey{ringDir: rev.RingDir, sessionKey: sessionKey}
		m.mu.Lock()
		prev, had := m.bodies[key]
		if had && prev.rev == rev {
			m.bodiesHits++
			bodies := prev.bodies
			m.mu.Unlock()
			return bodies, "hit"
		}
		m.mu.Unlock()

		bodies := make(map[string]string, len(records))
		for _, r := range records {
			bodies[r.Name] = wslive.ScrubSessionKeys(r.Body, sessionKey)
		}
		m.mu.Lock()
		m.bodiesMisses++
		if _, replaces := m.bodies[key]; m.bodies == nil || (!replaces && len(m.bodies) >= dashboardMailboxMemoMax) {
			m.bodies = map[mailBodiesMemoKey]mailBodiesMemoEntry{}
		}
		m.bodies[key] = mailBodiesMemoEntry{rev: rev, bodies: bodies}
		m.mu.Unlock()
		return bodies, "miss"
	}
	bodies := make(map[string]string, len(records))
	for _, r := range records {
		bodies[r.Name] = wslive.ScrubSessionKeys(r.Body, sessionKey)
	}
	return bodies, "miss"
}

// contactsFrom keeps dashboard_sessions_sweep.go compatible while routing
// through the revision-validated contacts memo (skipping Ensure on warm hits).
func (src *DashboardSessionSource) contactsFrom(reg wsdashboard.Registration, _ wsmailbox.ReplyStore) []wsdashboard.Contact {
	return src.readContacts(reg)
}

func (src *DashboardSessionSource) sessionMailStateMemo(replyID, key string) (string, wsmailbox.ListeningMarker, bool, string) {
	var keys []string
	if key != "" {
		keys = []string{key}
	}
	return src.loadMailPrintMemo(replyID, keys, true)
}

func (src *DashboardSessionSource) mailPrintMemo(reg wsdashboard.Registration) (string, bool) {
	src.mu.Lock()
	keys := slices.Clone(src.byReply[reg.ReplyID])
	src.mu.Unlock()
	print, _, _, _ := src.loadMailPrintMemo(reg.ReplyID, keys, false)
	return print, true
}

func (src *DashboardSessionSource) loadMailPrintMemo(replyID string, keys []string, singleKey bool) (string, wsmailbox.ListeningMarker, bool, string) {
	store := (wsmailbox.Paths{}).Store()
	ringDir := store.RingIdentity()
	if ringDir == "" {
		return fallbackMailPrint(replyID, keys, singleKey), wsmailbox.ListeningMarker{}, false, "miss"
	}
	mKey := mailPrintMemoKey{
		replyID:    replyID,
		ringDir:    ringDir,
		singleKey:  singleKey,
		keyCount:   len(keys),
		keysJoined: strings.Join(keys, "\x00"),
	}
	m := &src.boards.mailbox
	m.mu.Lock()
	prev, had := m.prints[mKey]
	m.mu.Unlock()

	var since wsmailbox.SessionMailRevision
	if had {
		since = prev.rev
	}
	snap, rev, changed, err := store.SessionMailSnapshotIfChanged(replyID, keys, since)
	if err != nil {
		return fallbackMailPrint(replyID, keys, singleKey), wsmailbox.ListeningMarker{}, false, "miss"
	}
	if !changed && had {
		m.mu.Lock()
		m.mailPrintHits++
		m.mu.Unlock()
		return prev.print, prev.marker, prev.hasMarker, "hit"
	}
	print := formatSessionMailPrint(snap, singleKey)
	var marker wsmailbox.ListeningMarker
	var hasMarker bool
	if singleKey && len(snap.Keys) == 1 {
		marker = snap.Keys[0].Listening
		hasMarker = snap.Keys[0].HasListening
	}
	m.mu.Lock()
	m.mailPrintMisses++
	if _, replaces := m.prints[mKey]; m.prints == nil || (!replaces && len(m.prints) >= dashboardMailboxMemoMax) {
		m.prints = map[mailPrintMemoKey]mailPrintMemoEntry{}
	}
	m.prints[mKey] = mailPrintMemoEntry{
		rev:       rev,
		print:     print,
		marker:    marker,
		hasMarker: hasMarker,
	}
	m.mu.Unlock()
	return print, marker, hasMarker, "miss"
}

func formatSessionMailPrint(snap wsmailbox.SessionMailSnapshot, singleKey bool) string {
	contacts, _ := json.Marshal(snap.Contacts)
	replyPart := fmt.Sprintf("%s\x00%d", contacts, snap.ReplyQueueLen)
	if len(snap.Keys) == 0 {
		return replyPart
	}
	var b strings.Builder
	for _, ks := range snap.Keys {
		b.WriteString(replyPart)
		if ks.SessionKey != "" {
			b.WriteString("\x00history")
			for _, name := range ks.HistoryNames {
				if _, ok := wsmailbox.HistoryTime(name); ok {
					b.WriteString("\x00" + name)
				}
			}
			if ks.HasListening {
				fmt.Fprintf(&b, "\x00marker\x00%d", ks.Listening.PID)
			}
		}
		if !singleKey {
			b.WriteString("\x01")
		}
	}
	return b.String()
}

func fallbackMailPrint(replyID string, keys []string, singleKey bool) string {
	if len(keys) == 0 {
		return sessionMailPrint(wsmailbox.ReplyStore{}, false, replyID, "")
	}
	var b strings.Builder
	for _, key := range keys {
		b.WriteString(sessionMailPrint(wsmailbox.ReplyStore{}, false, replyID, key))
		if !singleKey {
			b.WriteString("\x01")
		}
	}
	return b.String()
}
