package mcp

import (
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The served board's lazy history (ReadTopicHistory) answers from memory
// while nothing it shows changed. Each session and language keeps one view
// record: the board it was built from (identity and content revision), the
// ticket statuses its build resolved, the topic names it held, and every
// topic fragment rendered from it with that fragment's complete revision
// and the image versions it embedded.
//
//   - Fast path: the board is unchanged, every recorded ticket status and
//     image version still reads the same, and each named topic was rendered
//     or revalidated under this record: the stored fragments answer. No view
//     is built, nothing renders, and the only file reads are the ticket
//     directory listings and image stats, each shared for historyValidation.
//   - Slow path: the view is built again (with the same shared ticket and
//     image reads), and each named topic whose revision and image versions
//     still match its stored fragment reuses it; only changed topics render.
//
// Invalidation: any board write moves the board key; a ticket move or an
// image edit is seen within historyValidation (at once after a session
// nudge, invalidateSession); ForgetSession drops the session's records; the
// memo holds at most topicHistoryMaxViews records and topicHistoryMaxBytes
// of conservatively charged retained data, evicting the least recently used
// session first. A stored record is never mutated after publication; readers use it
// outside the lock.

var _ wsdashboard.TopicHistorySource = (*DashboardSessionSource)(nil)

// historyValidation is how long one ticket listing or image stat serves
// history reads, matching the board watch stamps' window
// (wsdashboard.StampWatched).
const historyValidation = time.Second

const (
	topicHistoryMaxViews = 64
	topicHistoryMaxBytes = 48 << 20
	ticketDirRootsMax    = 64
	imageStatMax         = 4096
)

// ReadTopicHistory renders the named topics, or the one topic holding
// target, with their complete history (wswhiteboard.RenderTopicFragments)
// under the served page's link rule: what the served board's lazy history
// leaves out, fetched when the viewer expands it. false when the session is
// gone or has no board.
func (src *DashboardSessionSource) ReadTopicHistory(reg wsdashboard.Registration, lang string, names []string, target string) ([]wswhiteboard.TopicFragment, bool) {
	return src.readTopicRequest(reg, lang, topicReadRequest{Mode: "full", Names: names, Target: target})
}

// topicHistoryBoard keys the board a history render reads: its root, the
// open board instance (wswhiteboard.BoardDB.Instance: a reopened or
// recreated board gets a new one), its content revision, and its sorted
// held item IDs and rubber-stamp topics (neither write advances the board
// revision).
func topicHistoryBoard(root string, instance, revision uint64, held []int, stamped []string) string {
	key := fmt.Sprintf("%s\x00%d\x00%d", root, instance, revision)
	if len(held) > 0 {
		key += fmt.Sprintf("\x00%v", held)
	}
	if len(stamped) > 0 {
		key += fmt.Sprintf("\x00stamped\x00%q", stamped)
	}
	return key
}

// peekHistoryBoard resolves reg's session as lookupRecord does (a known
// reply-id whose key record is a top-level lead rooted at reg.Project) and
// keys its held board (topicHistoryBoard), renewing the board's idle lease,
// without reading the record's other parts or cloning the board. false
// sends the caller to lookupRecord, which also rescans keys, imports a
// legacy board, and reports a missing session.
func (src *DashboardSessionSource) peekHistoryBoard(reg wsdashboard.Registration) (root, board string, ok bool) {
	if src.store.boards == nil {
		return "", "", false
	}
	d, err := src.store.dirs()
	if err != nil {
		return "", "", false
	}
	keys, err := src.keysFor(d, reg.ReplyID, false)
	if err != nil || len(keys) != 1 {
		return "", "", false
	}
	identity, err := src.store.loadRecordWithBoard(d, keys[0], partKey, nil, nil)
	if err != nil || identity.Root != reg.Project || identity.Scope != string(roleLead) || identity.Parent != "" {
		return "", "", false
	}
	var instance, revision uint64
	var held []int
	var stamped []string
	if !src.store.boards.peekHeld(identity.Root, keys[0], func(b *wswhiteboard.BoardDB) {
		instance, revision, held = b.Instance(), b.Revision(), b.HeldIDs()
		stamped = b.RubberStampTopics()
	}) {
		return "", "", false
	}
	return identity.Root, topicHistoryBoard(identity.Root, instance, revision, held, stamped), true
}

// historyImageSrc is servedViewInput's ImageSrc with the file's version read
// through the source's image stat cache.
func (src *DashboardSessionSource) historyImageSrc(root, replyID string) func(string) string {
	return func(path string) string {
		s := wsdashboard.ImageSrc(root, replyID, path)
		if s == "" {
			return ""
		}
		if v, ok := src.images.version(docImagePath(root, path)); ok {
			s += "&v=" + v
		}
		return s
	}
}

type topicHistoryMemo struct {
	topicFlightSet
	mu             sync.Mutex
	views          map[string]*topicHistoryView
	lru            map[string]*topicHistoryLRU
	oldest, newest *topicHistoryLRU
	bytes          int // sum of resident view charges, guarded by mu
	maxBytes       int // zero selects topicHistoryMaxBytes; set before use
	// builds counts view builds and hits fast-path answers (test probes);
	// renders, when not nil, counts fragment renders by topic.
	builds, hits int
	renders      map[string]int
}

type topicHistoryLRU struct {
	key        string
	prev, next *topicHistoryLRU
}

// topicHistoryView is immutable once published.
type topicHistoryView struct {
	board      string
	gen        uint64
	agents     []string
	agentStamp string
	tickets    map[string]ticketDep
	known      map[string]bool
	topics     map[string]topicHistoryEntry
	bytes      int
}

type topicHistoryEntry struct {
	// gen is the record generation the fragment was rendered or
	// revalidated under; the fast path uses only the current one.
	gen      uint64
	revision string
	html     template.HTML
	images   []imageDep
}

type imageDep struct{ path, src string }

type ticketDep struct {
	status string
	ok     bool
}

// lookup answers names from the record for key when the board, the
// recorded ticket statuses, and each named fragment's image versions are
// unchanged; false sends the caller to the slow path.
func (m *topicHistoryMemo) lookup(key, board string, names []string, tickets func(string) (string, bool), imageSrc func(string) string, agentStamp func([]string) string) ([]wswhiteboard.TopicFragment, bool) {
	m.mu.Lock()
	v := m.views[key]
	m.touch(m.lru[key])
	m.mu.Unlock()
	if v == nil || v.board != board || agentStamp(v.agents) != v.agentStamp {
		return nil, false
	}
	var out []wswhiteboard.TopicFragment
	var entries []topicHistoryEntry
	seen := map[string]bool{}
	for _, name := range names {
		// RenderTopicFragments skips repeated and unknown names.
		if seen[name] || !v.known[name] {
			continue
		}
		seen[name] = true
		e, ok := v.topics[name]
		if !ok || e.gen != v.gen {
			return nil, false
		}
		entries = append(entries, e)
		out = append(out, wswhiteboard.TopicFragment{Name: name, HTML: e.html})
	}
	for stem, dep := range v.tickets {
		if status, ok := tickets(stem); status != dep.status || ok != dep.ok {
			return nil, false
		}
	}
	for _, e := range entries {
		if !imagesCurrent(e.images, imageSrc) {
			return nil, false
		}
	}
	m.mu.Lock()
	m.hits++
	m.mu.Unlock()
	return out, true
}

// built returns the current record for key, if any, and counts a build.
func (m *topicHistoryMemo) built(key string) *topicHistoryView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.builds++
	return m.views[key]
}

func (m *topicHistoryMemo) rendered(name string) {
	m.mu.Lock()
	if m.renders != nil {
		m.renders[name]++
	}
	m.mu.Unlock()
}

// store publishes a new record for key: the previous record's fragments
// carry over for revision reuse, and the ones this read rendered or
// revalidated join it under the record's generation, which moves when the
// board or the resolved ticket statuses differ from the previous record's.
func (m *topicHistoryMemo) store(key, board string, tickets map[string]ticketDep, known map[string]bool, rendered map[string]topicHistoryEntry, agents []string, agentStamp string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.views == nil {
		m.views = map[string]*topicHistoryView{}
		m.lru = map[string]*topicHistoryLRU{}
	}
	old := m.views[key]
	next := &topicHistoryView{board: board, gen: 1, tickets: tickets, known: known, topics: map[string]topicHistoryEntry{}, agents: agents, agentStamp: agentStamp}
	if old != nil {
		next.gen = old.gen
		if old.board != board || old.agentStamp != agentStamp || !maps.Equal(old.tickets, tickets) {
			next.gen++
		}
		maps.Copy(next.topics, old.topics)
	}
	for name, e := range rendered {
		e.gen = next.gen
		next.topics[name] = e
	}
	// Charge the assembled view before disturbing unrelated residents. Only
	// stale generations may be dropped; the flight and caller keep their own
	// complete rendered answer independently of memo admission.
	next.measure(key)
	if next.bytes > m.byteLimit() {
		current := make(map[string]topicHistoryEntry)
		for name, e := range next.topics {
			if e.gen == next.gen {
				current[name] = e
			}
		}
		next.topics = current
		next.measure(key)
	}
	m.remove(key)
	if next.bytes > m.byteLimit() {
		// Persistently oversized keys rebuild on later requests. Identical
		// concurrent requests still share the existing flight's answer.
		return
	}
	m.views[key] = next
	m.bytes += next.bytes
	node := &topicHistoryLRU{key: key}
	m.lru[key] = node
	m.touch(node)
	m.bound()
}

// measure charges a whole keyed view, not just fragment HTML. This is a
// deterministic conservative allowance, not a runtime heap measurement:
//   - 1024 bytes per resident covers the view, LRU node, both memo map slots,
//     and their amortized container/allocation overhead.
//   - Each nested map costs 256 bytes plus 256 per live entry, covering map
//     headers, spare bucket slots, keys and inline values (including entries).
//     These maps are assembled afresh, never grown then pruned in place.
//   - Slice storage costs 64 bytes plus twice the 64-bit element size per
//     capacity slot (32 for agents, 64 for image dependencies), including spare
//     slots. Live strings are charged separately, even when shared.
//   - Each nonempty string costs twice its length plus 16 bytes to allow for
//     allocation rounding; this includes revisions, rendered markup/JSON and
//     all keys/dependencies. Shared strings are deliberately double charged.
//
// Flights, reader-held snapshots, and the separate ticket/image caches are not
// resident views and have separate lifetimes. No links live on a snapshot.
func (v *topicHistoryView) measure(key string) {
	str := func(s string) int {
		if s == "" {
			return 0
		}
		return 2*len(s) + 16
	}
	v.bytes = 1024 + str(key) + str(v.board) + str(v.agentStamp)
	v.bytes += 64 + 32*cap(v.agents)
	for _, id := range v.agents {
		v.bytes += str(id)
	}
	v.bytes += 3*256 + 256*(len(v.tickets)+len(v.known)+len(v.topics))
	for stem, dep := range v.tickets {
		v.bytes += str(stem) + str(dep.status)
	}
	for name := range v.known {
		v.bytes += str(name)
	}
	for name, e := range v.topics {
		v.bytes += str(name) + str(e.revision) + str(string(e.html))
		v.bytes += 64 + 64*cap(e.images)
		for _, dep := range e.images {
			v.bytes += str(dep.path) + str(dep.src)
		}
	}
}

func (m *topicHistoryMemo) byteLimit() int {
	if m.maxBytes > 0 {
		return m.maxBytes
	}
	return topicHistoryMaxBytes
}

// touch, unlink, remove and bound run only under mu. LRU metadata is owned by
// the memo so immutable snapshots cannot retain evicted neighbours.
func (m *topicHistoryMemo) touch(n *topicHistoryLRU) {
	if n == nil || m.newest == n {
		return
	}
	m.unlink(n)
	n.prev = m.newest
	if m.newest != nil {
		m.newest.next = n
	} else {
		m.oldest = n
	}
	m.newest = n
}

func (m *topicHistoryMemo) unlink(n *topicHistoryLRU) {
	if n.prev != nil {
		n.prev.next = n.next
	} else if m.oldest == n {
		m.oldest = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else if m.newest == n {
		m.newest = n.prev
	}
	n.prev, n.next = nil, nil
}

func (m *topicHistoryMemo) remove(key string) {
	if v := m.views[key]; v != nil {
		m.bytes -= v.bytes
		delete(m.views, key)
	}
	if n := m.lru[key]; n != nil {
		m.unlink(n)
		delete(m.lru, key)
		n.key = ""
	}
}

// bound selects each victim and adjusts aggregate bytes in O(1).
func (m *topicHistoryMemo) bound() {
	for m.bytes > m.byteLimit() || len(m.views) > topicHistoryMaxViews {
		m.remove(m.oldest.key)
	}
}

// forget drops the records of session replyID, in every language.
func (m *topicHistoryMemo) forget(replyID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.views {
		if strings.HasPrefix(k, replyID+"\x00") {
			m.remove(k)
		}
	}
}

func imagesCurrent(deps []imageDep, imageSrc func(string) string) bool {
	for _, d := range deps {
		if imageSrc(d.path) != d.src {
			return false
		}
	}
	return true
}

// recordedTickets resolves ticket statuses for one view build through the
// shared listing cache, recording each answer: the record validates them,
// and one build sees one answer per stem.
type recordedTickets struct {
	status func(string) (string, bool)
	seen   map[string]ticketDep
}

func (r *recordedTickets) TicketStatus(stem string) (string, bool) {
	if dep, ok := r.seen[stem]; ok {
		return dep.status, dep.ok
	}
	status, ok := r.status(stem)
	r.seen[stem] = ticketDep{status: status, ok: ok}
	return status, ok
}

// ticketDirCache answers wsdoc.TicketStatus from one listing of each ticket
// status directory per root, reused for historyValidation: a board with N
// linked stems costs five directory listings, not up to 5N stats.
type ticketDirCache struct {
	mu    sync.Mutex
	roots map[string]ticketListing
	// lists counts listing passes (a test probe).
	lists int
}

type ticketListing struct {
	at     time.Time
	status map[string]string
}

// status is wsdoc.TicketStatus over the cached listing: the first status
// directory, in wsdoc.TicketStatusDirs order, holding a non-directory
// <stem>.md.
func (c *ticketDirCache) status(root, stem string) (string, bool) {
	if !wsdoc.ValidTicketStem(stem) {
		return "", false
	}
	c.mu.Lock()
	l, ok := c.roots[root]
	c.mu.Unlock()
	if !ok || time.Since(l.at) >= historyValidation {
		// Taken before the listing, so a move during it is looked at again.
		l = ticketListing{at: time.Now(), status: listTicketStatuses(root)}
		c.mu.Lock()
		c.lists++
		if _, had := c.roots[root]; c.roots == nil || !had && len(c.roots) >= ticketDirRootsMax {
			c.roots = map[string]ticketListing{}
		}
		c.roots[root] = l
		c.mu.Unlock()
	}
	status, found := l.status[ticketNameKey(stem)]
	return status, found
}

func (c *ticketDirCache) invalidate(root string) {
	c.mu.Lock()
	delete(c.roots, root)
	c.mu.Unlock()
}

// ticketNameKey folds case where the filesystem's stat does, so the
// listing resolves a stem as wsdoc.TicketStatus's stat would.
func ticketNameKey(name string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(name)
	}
	return name
}

func listTicketStatuses(root string) map[string]string {
	out := map[string]string{}
	for _, dir := range wsdoc.TicketStatusDirs {
		path := filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), dir)
		entries, err := wsstate.ReadDir(path)
		if err != nil {
			continue
		}
		status := strings.TrimPrefix(dir, ".")
		for _, e := range entries {
			stem, md := strings.CutSuffix(ticketNameKey(e.Name()), ".md")
			if !md || stem == "" {
				continue
			}
			if _, taken := out[stem]; taken {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 {
				// TicketStatus's stat follows the link.
				if info, err := wsstate.Stat(filepath.Join(path, e.Name())); err != nil || info.IsDir() {
					continue
				}
			} else if e.IsDir() {
				continue
			}
			out[stem] = status
		}
	}
	return out
}

// imageStatCache serves an image's version (wsdashboard.ImageVersion) to
// history reads, one stat per path per historyValidation.
type imageStatCache struct {
	mu      sync.Mutex
	entries map[string]imageStat
	// stats counts the stats taken (a test probe).
	stats int
}

type imageStat struct {
	at      time.Time
	version string
	ok      bool
}

func (c *imageStatCache) version(path string) (string, bool) {
	c.mu.Lock()
	e, found := c.entries[path]
	c.mu.Unlock()
	if found && time.Since(e.at) < historyValidation {
		return e.version, e.ok
	}
	e = imageStat{at: time.Now()}
	if info, err := wsstate.Stat(path); err == nil {
		e.version, e.ok = wsdashboard.ImageVersion(info), true
	}
	c.mu.Lock()
	c.stats++
	if _, had := c.entries[path]; c.entries == nil || !had && len(c.entries) >= imageStatMax {
		c.entries = map[string]imageStat{}
	}
	c.entries[path] = e
	c.mu.Unlock()
	return e.version, e.ok
}

// invalidateUnder drops the versions of the files under root.
func (c *imageStatCache) invalidateUnder(root string) {
	if root == "" {
		return
	}
	prefix := filepath.Clean(root) + string(filepath.Separator)
	c.mu.Lock()
	defer c.mu.Unlock()
	for path := range c.entries {
		if strings.HasPrefix(path, prefix) {
			delete(c.entries, path)
		}
	}
}
