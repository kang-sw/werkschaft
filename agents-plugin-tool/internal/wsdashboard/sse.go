package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Live page updates over SSE, or over WebSocket with the same events
// (stream_ws.go). A stream re-renders its page when a change its page can
// show is reported (a session's own change, or a change of a session its
// page looks up: a peer, a delegate; the sessions index shows every session)
// and sends only the regions whose HTML hash differs from what that browser
// holds, so an unchanged region is never resent. The streams of one page
// share one render per change (stream_cache.go).
//
// The browser names the hashes it holds in the stream URL (?h=name.hash,...),
// so a stream that opens after the page was rendered, or that reconnects,
// sends exactly the regions that changed in between. Every event is
// idempotent: the page skips a region whose hash it already shows.
//
// Protocol: "event: region" with data {"name", "hash", "html"}; for the
// session page, the pseudo-region "mode" carries the page mode as its html,
// and a change means the layout no longer fits; "event: gone" when the
// session left the index. A daemon with a tracker host also sends
// "event: tracker" with data {"rev": N} on both pages' streams whenever the
// tracker revision (TrackerChanged) differs from what that stream last
// sent, including once right after connect; the page then re-reads the
// tracker routes. A daemon without one never sends it. A session stream
// to a viewer on this machine also sends "event: usercmd" with data {"rev":
// "<opaque>"} when the lead's user commands' revision differs from what that
// stream last sent (and once on connect): the page refetches its command list.
// Such a stream likewise sends "event: cron" with data {"rev": "<opaque>"}
// when the lead's scheduled prompts' revision (cronRev) differs from what it
// last sent, and once on connect; the schedules themselves are read from the
// localhost-only cron route, never carried on a stream. The local "router"
// event follows the same pattern, including a change of open generation.
// Every stream first sends "event: assets" with data {"id"}: the page assets
// the daemon serves now (assetID), which a page compares with the one it was
// rendered with, so a tab opened before a daemon replacement learns on
// reconnect that it runs other assets than the daemon serves.
//
// A session stream may name the regions it wants (?regions=entries,convlive):
// it then sends only those, no mode pseudo-region unless named, and watches
// no git root unless git is named. The tracker drawer's store chat follows
// a support conversation's entries this way.

const (
	// sseMinInterval coalesces bursts (a streamed reply nudges about ten times
	// a second) into at most one render per shared page per interval.
	sseMinInterval = 250 * time.Millisecond
	// sseRefreshInterval is the refresh tick: liveness (a peer or session
	// reaching its live window's end) follows the clock, and a page source
	// reads files no wake reports, so each tick re-renders unless the page's
	// refresh stamp shows nothing changed (stream_cache.go). The stamp looks
	// at those files only once per foreign look (foreign_schedule.go).
	sseRefreshInterval = 15 * time.Second
	// sseKeepAlive is the idle-frame period: the SSE comment line that keeps
	// an idle stream open through proxies and lets the server notice a closed
	// one, and the WebSocket ping the page answers (stream_ws.go).
	sseKeepAlive = 25 * time.Second
)

// broker routes change wakes to the streams whose page can show the
// change, and numbers every wake so a shared render can tell whether it is
// still current (pageCache).
//
// A wake names one dependency token: a session's reply-id (its own change,
// which every page that looks it up also shows) or a git root's (gitDep).
// A stream hears the wakes its last render depends on (follow); before its
// first render, and for the sessions index (nil deps), it hears every wake.
// A wake naming no token ("") reaches every stream and leaves every render
// stale.
type broker struct {
	mu    sync.Mutex
	subs  map[*subscription]struct{}
	stats *streamStats
	// seq numbers the wakes. changed holds each token's last wake, anyWake
	// the last wake of any token, and allWake the last wake that named none.
	seq              uint64
	changed          map[string]uint64
	anyWake, allWake uint64
	// waking holds the first sequence in each token's short notification
	// window. Every wake still invalidates reads; repeated notifications are
	// folded into one trailing signal, so a last change is never dropped.
	waking map[string]uint64
	after  func(time.Duration, func())
}

// subscription is one stream's wake channel and the tokens it hears.
type subscription struct {
	ch chan struct{}
	// router is the local session stream's private history subscription.
	router string
	// notified is the sequence of its last notification (including one
	// already pending). A subscriber joining an open wake window must hear
	// its first subsequent change immediately, not wait for its trailing edge.
	notified uint64
	// deps are the tokens its page depends on; nil hears every wake.
	deps map[string]bool
}

func newBroker(stats *streamStats) *broker {
	return &broker{
		subs: map[*subscription]struct{}{}, stats: stats, changed: map[string]uint64{},
		waking: map[string]uint64{},
		after:  func(delay time.Duration, f func()) { time.AfterFunc(delay, f) },
	}
}

// subscribe returns a subscription that hears every wake until follow
// narrows it, and its cancel function.
func (b *broker) subscribe() (*subscription, func()) {
	sub := &subscription{ch: make(chan struct{}, 1)}
	b.mu.Lock()
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	return sub, func() {
		b.mu.Lock()
		delete(b.subs, sub)
		b.mu.Unlock()
	}
}

// wake records every change immediately. Notifications have a leading and
// (only if repeated) trailing edge per token per sseMinInterval. In particular,
// an agent write and its index re-read share a session's notification window.
func (b *broker) wake(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	if token == "" {
		b.allWake = b.seq
	} else {
		b.changed[token] = b.seq
	}
	b.anyWake = b.seq
	if first, pending := b.waking[token]; pending {
		for sub := range b.subs {
			if sub.notified < first && (token == "" || sub.deps == nil || sub.deps[token]) {
				b.signal(sub)
			}
		}
		return
	}
	b.waking[token] = b.seq
	b.signalTokenLocked(token)
	b.after(sseMinInterval, func() { b.flushWake(token) })
}

// flushWake closes one notification window. The trailing signal is needed
// even when a subscriber consumed the leading edge during a render.
func (b *broker) flushWake(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	first, pending := b.waking[token]
	if !pending {
		return
	}
	delete(b.waking, token)
	latest := b.changed[token]
	if token == "" {
		latest = b.allWake
	}
	if latest > first {
		b.signalTokenLocked(token)
	}
}

func (b *broker) signalTokenLocked(token string) {
	for sub := range b.subs {
		if token == "" || sub.deps == nil || sub.deps[token] {
			b.signal(sub)
		}
	}
}

// signalAll signals every stream and records no change: what it reports
// (the tracker revision) is sent beside the regions, never in one, so no
// render goes stale.
func (b *broker) signalAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs {
		b.signal(sub)
	}
}

func (b *broker) signal(sub *subscription) {
	sub.notified = b.seq
	select {
	case sub.ch <- struct{}{}:
		b.stats.Signals.Add(1)
	default:
	}
}

// current is the sequence of the latest wake.
func (b *broker) current() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// unchangedSince reports that no wake after sequence at named one of deps
// (any token, for nil deps) or named none.
func (b *broker) unchangedSince(deps []string, at uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.unchangedLocked(deps, at)
}

func (b *broker) unchangedLocked(deps []string, at uint64) bool {
	if b.allWake > at {
		return false
	}
	if deps == nil {
		return b.anyWake <= at
	}
	for _, token := range deps {
		if b.changed[token] > at {
			return false
		}
	}
	return true
}

// liveOnlySince reports that wakes after sequence at named deps' live-only
// tokens alone (liveToken): no other token of deps and no wake naming none.
// A page with nil deps (every wake) is never live-only.
func (b *broker) liveOnlySince(deps []string, at uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if deps == nil || b.allWake > at {
		return false
	}
	for _, token := range deps {
		if !liveToken(token) && b.changed[token] > at {
			return false
		}
	}
	return true
}

// follow narrows sub to the tokens of the render it just sent, taken at
// sequence at (nil hears every wake). A wake that landed after at for one of
// them, which sub may not have heard under its old tokens, signals it now.
func (b *broker) follow(sub *subscription, deps []string, at uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if deps == nil {
		sub.deps = nil
	} else {
		sub.deps = make(map[string]bool, len(deps))
		for _, token := range deps {
			sub.deps[token] = true
		}
	}
	if !b.unchangedLocked(deps, at) {
		b.signal(sub)
	}
}

// gitDep is the wake token of a git root's handle reads (gitWatcher). A
// reply-id never holds a colon, so it never collides with one.
func gitDep(root string) string { return "git:" + gitKey(root) }

// regionEvent is an "event: region" payload.
type regionEvent struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
	HTML string `json:"html"`
}

// assetsEvent is an "event: assets" payload.
type assetsEvent struct {
	ID      string `json:"id"`
	BootID  string `json:"bootId,omitempty"`
	Version string `json:"version,omitempty"`
}

// parseHeld reads the ?h= list of region hashes a page holds.
func parseHeld(raw string) map[string]string {
	held := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		if name, hash, ok := strings.Cut(part, "."); ok && name != "" {
			held[name] = hash
		}
	}
	return held
}

func (d *Daemon) handleSessionEvents(w http.ResponseWriter, r *http.Request, replyID string) {
	if !streamMethod(w, r) {
		return
	}
	var s Session
	ok := d.index != nil && ValidReplyID(replyID)
	if ok {
		if err := d.index.hydratePending(replyID); err != nil {
			http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		s, ok = d.index.Session(replyID)
	}
	if !ok {
		if d.index != nil && ValidReplyID(replyID) && d.index.readError(replyID) != nil {
			http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	lang, _ := requestLang(r)
	only := parseRegionFilter(r.URL.Query().Get("regions"))
	if only != nil && only[regionRail] {
		only[railHistorySeqRegion] = true
	}
	gitWatch := d.git != nil && s.Project != "" && only.has(regionGit)
	initialVisibleGitWatch := r.URL.Query().Get("display") == "1"
	initialVisibleGitWatchUsed := false
	// The session rail is a render of its own, shared by every session
	// page, sent over the same stream; its worktree lists are read while
	// some stream shows it. A page the shell frames (?frame=1) shows no
	// rail: the shell's own stream carries it (handleRailEvents).
	var side *pageSource
	railWatch := (only.has(regionRail) || only.has(railHistorySeqRegion)) && !framedRequest(r)
	if railWatch {
		rail := d.railPageSource(lang, requestTheme(r))
		side = &rail
	}
	src := d.sessionPageSource(replyID, lang, requestTheme(r))
	if r.URL.Query().Get(wswhiteboard.BoardJSONQuery) == "1" && only.has(regionBoard) {
		if supportsBoardJSON(d.source) {
			src = d.sessionPageSourceModeFor(nil, nil, replyID, lang, requestTheme(r), false, true)
		}
	}
	d.stream(w, r, src, only, side, func(fresh bool) func() {
		var releases []func()
		if gitWatch {
			if fresh && initialVisibleGitWatch && !initialVisibleGitWatchUsed {
				// stream_ws reports the initial visible WebSocket acquisition as
				// fresh too; restore the retained gate for that first display=1
				// acquisition, while later visible resumes stay forced.
				initialVisibleGitWatchUsed = true
				releases = append(releases, d.git.watch(s.Project))
			} else if fresh {
				releases = append(releases, d.git.watchFresh(s.Project))
			} else {
				releases = append(releases, d.git.watch(s.Project))
			}
		}
		if railWatch {
			if fresh {
				releases = append(releases, d.rail.watchFresh())
			} else {
				releases = append(releases, d.rail.watch())
			}
		}
		return func() {
			for _, release := range releases {
				release()
			}
		}
	})
}

// handleRailEvents serves GET /rail/events: the iframe shell's stream, the
// session rail alone (railPageSource), whose worktree lists are read while
// some stream shows it. The pages the shell frames stream their own
// regions.
func (d *Daemon) handleRailEvents(w http.ResponseWriter, r *http.Request) {
	if !streamMethod(w, r) {
		return
	}
	lang, _ := requestLang(r)
	d.stream(w, r, d.railPageSource(lang, requestTheme(r)), nil, nil, func(fresh bool) func() {
		if fresh {
			return d.rail.watchFresh()
		}
		return d.rail.watch()
	})
}

// sessionPageSource renders replyID's session page in lang and theme for
// the streams that share it.
func (d *Daemon) sessionPageSource(replyID, lang, theme string) pageSource {
	return d.sessionPageSourceWith(replyID, lang, theme, false)
}

// sessionPageSourceWith is sessionPageSource; fresh reads snapshots as an
// initial document read does (pageReader.freshSnapshots).
func (d *Daemon) sessionPageSourceWith(replyID, lang, theme string, fresh bool, timings ...*ServerTiming) pageSource {
	return d.sessionPageSourceWithFor(nil, replyID, lang, theme, fresh, timings...)
}

// A request supplies its captured snapshot. Streams pass nil so every later
// render captures the current generation instead of pinning it for their life.
func (d *Daemon) sessionPageSourceWithFor(captured *wsdevassets.Snapshot, replyID, lang, theme string, fresh bool, timings ...*ServerTiming) pageSource {
	return d.sessionPageSourceWithAssetsFor(captured, nil, replyID, lang, theme, fresh, timings...)
}

func (d *Daemon) sessionPageSourceWithAssetsFor(captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, lang, theme string, fresh bool, timings ...*ServerTiming) pageSource {
	return d.sessionPageSourceModeFor(captured, assets, replyID, lang, theme, fresh, false, timings...)
}

func (d *Daemon) sessionPageSourceModeFor(captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, lang, theme string, fresh, boardJSON bool, timings ...*ServerTiming) pageSource {
	pages := d.pagesIn(lang)
	pages.freshSnapshots = fresh
	pages.boardJSON = boardJSON
	var timing *ServerTiming
	if len(timings) > 0 {
		timing = timings[0]
	}
	pages.timing = timing
	return d.sessionPageSourceForReader(captured, assets, replyID, theme, pages)
}

func (d *Daemon) sessionPageSourceForReader(captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, theme string, pages pageReader) pageSource {
	lang, timing := pages.lang, pages.timing
	// One identity slot for this source's lifetime: recurring renders of a
	// stable project reuse its resolved identity (RAM only), while a new
	// source (stream or fragment) resolves cold off-lock once.
	slot := &gitBadgeSlot{}
	return pageSource{
		timing: timing,
		key:    pageKey{replyID: replyID, lang: lang, theme: theme, boardJSON: pages.boardJSON},
		render: func(live *liveRender) pageRender {
			snap := captured
			if snap == nil {
				snap = wsdevassets.Current()
			}
			var prev *sessionReads
			ringChanged, inboxChanged := true, true
			if live != nil {
				prev, _ = live.prev.reads.(*sessionReads)
				ringChanged = live.changed(ringDep(replyID))
				inboxChanged = live.changed(inboxDep(replyID))
			}
			var row fragmentRow
			if prev != nil {
				row = live.prev.row
			} else if pages.index != nil && pages.coldID == "" {
				row = pages.index.fragmentRow(replyID)
			}
			pages := pages.forFragmentRead(replyID)
			view, inputs, reads, ok, err := pages.readSessionWith(replyID, prev, ringChanged, inboxChanged)
			if err != nil || !ok {
				return pageRender{deps: []string{replyID}, err: err}
			}
			d.stats.SessionRenders.Add(1)
			if prev != nil {
				d.stats.LiveRenders.Add(1)
			}
			// Each looked-up session's live-only token beside its own: a
			// hosted session's snapshot hand-off wakes the pages that show it
			// without a store re-read (live_hosted.go).
			deps := make([]string, 0, 2*len(inputs.ids)+2)
			for _, id := range inputs.ids {
				deps = append(deps, id, liveDep(id))
			}
			deps = append(deps, ringDep(replyID), inboxDep(replyID))
			for _, id := range inputs.boardAgents {
				deps = append(deps, id, liveDep(id))
			}
			if d.git != nil && view.Project != "" {
				deps = append(deps, gitDep(view.Project))
				view.Git = slot.badge(d.git, view.Project)
			} else {
				view.Git = d.git.badge(view.Project)
			}
			pr := pageRender{row: row, ok: true, deps: deps, inputs: inputs, reads: reads}
			view.Lang, view.Theme = lang, theme
			pr.view = &view
			// The snapshot's repo figures come from the session's ws-mcp;
			// the handle reads again when they changed (follow).
			if view.Band.Repo != nil {
				d.git.follow(view.Project, replyID, *view.Band.Repo)
			}
			a := assets
			if a == nil {
				a, err = loadDashboardAssetsFor(snap)
			}
			var regions regionSet
			var board *boardTopics
			if err == nil {
				regions, board, err = renderSessionRegionsWithAssets(a, view, pages.entryCacheFor(replyID, d.entries), timing)
			}
			if err != nil {
				recordLiveBuildError(snap, err)
				pr.assetErr = err
				fmt.Fprintf(d.log, "dashboard: render session %s: %v\n", replyID, err)
				return pr
			}
			pr.regions = regions
			started := timing.Start()
			pr.tree = splitTreeRows(string(regions[regionTree].HTML))
			pr.entries = splitEntryRows(string(regions[regionEntries].HTML))
			pr.panels = splitPanelRows(string(regions[regionPanels].HTML))
			pr.boardJSON = view.BoardProjection
			pr.board = board
			if pr.board == nil && pr.boardJSON == nil {
				pr.board = splitBoardTopics(string(regions[regionBoard].HTML))
			}
			timing.End("split", started, "")
			return pr
		},
		stamp: func(in refreshInputs) (string, bool) { return pages.sessionStamp(replyID, in) },
	}
}

// regionFilter is the region set a stream asked for; nil is every region.
type regionFilter map[string]bool

// parseRegionFilter reads a ?regions= list; empty asks for every region.
func parseRegionFilter(raw string) regionFilter {
	var f regionFilter
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			if f == nil {
				f = regionFilter{}
			}
			f[name] = true
		}
	}
	return f
}

func (f regionFilter) has(name string) bool { return f == nil || f[name] }

// apply returns the regions f names, in a new set: the set it is given is
// a shared render that other streams read.
func (f regionFilter) apply(regions regionSet) regionSet {
	if f == nil {
		return regions
	}
	kept := regionSet{}
	for name, region := range regions {
		if f[name] {
			kept[name] = region
		}
	}
	return kept
}

// streamMethod admits GET only: a stream has no headers-only form, and a
// HEAD would hold the connection until the client left.
func streamMethod(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

func (d *Daemon) handleIndexEvents(w http.ResponseWriter, r *http.Request) {
	if !streamMethod(w, r) {
		return
	}
	lang, _ := requestLang(r)
	pages := d.pagesIn(lang)
	d.stream(w, r, pageSource{
		key: pageKey{lang: lang},
		render: func(*liveRender) pageRender {
			d.stats.IndexRenders.Add(1)
			view := pages.indexView()
			view.Lang = lang
			regions, err := renderIndexRegions(view)
			if err != nil {
				fmt.Fprintf(d.log, "dashboard: render index: %v\n", err)
				return pageRender{ok: true}
			}
			return pageRender{regions: regions, ok: true}
		},
		stamp: func(refreshInputs) (string, bool) { return pages.indexStamp() },
	}, nil, nil)
}

// stream runs one stream connection: it sends the regions of src's shared
// page that differ from the held hashes, then, on every wake the page depends
// on and every refresh tick, at most once per sseMinInterval, takes the page's
// current render and sends what changed, until the client leaves or the
// daemon stops. A page gone before the first render answers 404 (before a
// WebSocket upgrade, too); one gone later sends "gone". A WebSocket handshake
// upgrades (stream_ws.go) and every other request is served SSE: the events
// and their data are the same, only the framing differs.
//
// side, when not nil, is a further shared page whose regions the stream
// sends too (the session rail on a session page): it has its own
// subscription and is re-rendered only on a wake it hears or a refresh
// tick, so a change that reaches one page never re-renders the other. Only
// src decides that the page is gone.
func (d *Daemon) stream(w http.ResponseWriter, r *http.Request, src pageSource, only regionFilter, side *pageSource, watches ...func(bool) func()) {
	upgrade := wsUpgrade(r)
	if upgrade && !wsOriginAllowed(r) {
		http.Error(w, "cross-origin stream refused", http.StatusForbidden)
		return
	}
	flusher, canFlush := w.(http.Flusher)
	_, canHijack := w.(http.Hijacker)
	if (upgrade && !canHijack) || (!upgrade && !canFlush) {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// Subscribe before the initial response so connected streams retain commands
	// published while they send the initial page.
	var commandWake <-chan struct{}
	var commandSeq uint64
	if src.key.kind == regionRail {
		commandSeq, _, commandWake = d.companionCommands.current()
	}
	var watch func(bool) func()
	if len(watches) > 0 {
		watch = watches[0]
	}
	display := r.URL.Query().Get("display")
	optIn := upgrade && (display == "0" || display == "1")
	if watch != nil && !optIn {
		release := watch(false)
		defer release()
	}
	page := d.cache.acquire(src.key)
	defer d.cache.release(src.key, page)
	// Subscribed before the first render, so a change it misses still wakes
	// the stream.
	sub, cancel := d.broker.subscribe()
	defer cancel()
	first, at := d.cache.get(page, src, false)
	if first.err != nil {
		http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if !first.ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	query := r.URL.Query()
	held := parseHeld(query.Get("h"))
	resumeRequested := query.Has("rowresume") || src.key.boardJSON
	resumeNames := strings.Split(query.Get("rowresume"), ",")
	resumed := []string{}
	delta2 := query.Get("rowdelta") == "2"
	var boardJSON *boardJSONState
	if src.key.boardJSON {
		boardJSON = &boardJSONState{initial: true, resumeRev: query.Get(wswhiteboard.BoardJSONRevQuery)}
		delete(held, regionBoard)
	}
	var topics *boardTopicState
	if r.URL.Query().Get("topics") == "1" && only.has(regionBoard) && src.key.replyID != "" {
		topics = &boardTopicState{}
	}
	var rail *keyedRowState
	if query.Get("railrows") == "1" && only.has(regionRail) {
		rail = &keyedRowState{name: regionRail}
	}
	var tree *keyedRowState
	if query.Get("treerows") == "1" && only.has(regionTree) && src.key.replyID != "" {
		tree = &keyedRowState{name: regionTree, delta2: delta2}
	}
	var entries *keyedRowState
	if query.Get("entryrows") == "1" && only.has(regionEntries) && src.key.replyID != "" {
		entries = &keyedRowState{name: regionEntries, delta2: delta2}
	}
	var panels *keyedRowState
	if query.Get("panelrows") == "1" && only.has(regionPanels) && src.key.replyID != "" {
		panels = &keyedRowState{name: regionPanels}
	}
	rowStates := []*keyedRowState{rail, tree, entries, panels}
	for _, state := range rowStates {
		if state != nil && slices.Contains(resumeNames, state.name) {
			state.resume, state.resumed = true, &resumed
		}
	}
	var parts []sidePart
	if side != nil {
		part := sidePart{src: *side, page: d.cache.acquire(side.key)}
		defer d.cache.release(side.key, part.page)
		var cancelSide func()
		part.sub, cancelSide = d.broker.subscribe()
		defer cancelSide()
		parts = append(parts, part)
	}
	var bridgeStream *daemonBridgeStream
	if upgrade && localViewer(r) && src.key.kind == regionRail {
		bridgeOptIn := r.URL.Query().Get("bridge") == "1"
		initialTabID := r.URL.Query().Get("tab_id")
		bridgeStream = d.daemonBridge.newStream(initialTabID, display != "0", bridgeOptIn)
		defer bridgeStream.close()
	}

	run := func(sink streamSink) {
		// sentRev is the tracker revision this stream last sent; the
		// sentinel -1 sends revision 0 on connect too.
		sentRev := int64(-1)
		// sentExecRev is the same for the hosted exec job set's revision,
		// which a session page's stream sends whether or not a tracker is
		// bound (sentinel -1: on connect too).
		sentExecRev := int64(-1)
		// sentUserRev is the user commands' revision this stream last sent (see
		// userCommandRev); only a page on this machine is sent one.
		sentUserRev := ""
		// sentCronRev is the same for the lead's scheduled prompts (cronRev).
		sentCronRev := ""
		var sentRouterGen string
		var sentRouterRev uint64
		sentAlarmRev := int64(0)
		// sentAccountRev tracks account/slot mutations; initialized to the
		// current revision so connect sends no unsolicited event.
		sentAccountRev := d.accountRev.Load()
		localStream := localViewer(r)
		if localStream && src.key.replyID != "" {
			d.broker.mu.Lock()
			sub.router = src.key.replyID
			d.broker.mu.Unlock()
		}
		// Capture the current memos hub wake before writing initial events so a
		// concurrent mutation published right after connect headers flush is not missed.
		var memoWake <-chan struct{}
		var memoSeq uint64
		if src.key.kind == regionRail || !framedRequest(r) {
			memoSeq, _, memoWake = d.memosHub.current()
		}
		// Subscribe all streams (including framed ?frame=1 session iframes) so
		// #bgal receives live global pinned panel and preset updates everywhere.
		globalPanelsSeq, _, globalPanelsWake := d.globalPanelsHub.current()
		// The assets identity goes first, before any region of a new
		// daemon's markup reaches a page that may run an old script.
		assetSnapshot := wsdevassets.Current()
		assetWake := assetSnapshot.Changed()
		if a, err := loadDashboardAssetsFor(assetSnapshot); err == nil {
			payload, _ := json.Marshal(d.assetsEvent(a.data.ID))
			if sink.event("assets", payload) != nil || sink.flush() != nil {
				return
			}
		}
		var historyWake <-chan struct{}
		if localStream && (src.key.kind == regionRail || !framedRequest(r)) && r.URL.Query().Get("regions") == "" {
			var ok bool
			historyWake, ok = d.sendAlertHistory(sink)
			if !ok {
				return
			}
		}
		var alertWake <-chan struct{}
		var alertSeq uint64
		alertSink := d.LocalAlertSink()
		if src.key.kind == regionRail || !framedRequest(r) {
			var pending []UserAlert
			var unsubscribe func()
			alertSeq, pending, alertWake, unsubscribe = alertSink.subscribe()
			defer unsubscribe()
			for _, alert := range pending {
				payload, _ := json.Marshal(alert)
				if sink.event(userAlertEvent, payload) != nil {
					return
				}
			}
			if len(pending) > 0 && sink.flush() != nil {
				return
			}
		}
		sendAlerts := func() bool {
			seq, events, wake := alertSink.since(alertSeq)
			alertSeq, alertWake = seq, wake
			for _, event := range events {
				if sink.event(event.event, event.payload) != nil {
					return false
				}
			}
			return len(events) == 0 || sink.flush() == nil
		}
		var consentWake <-chan struct{}
		consent, hasCredentials := d.credentials.(interface {
			OpenAIConsentPrompt() (uint64, <-chan struct{})
		})
		sendConsent := func() bool {
			prompt, wake := consent.OpenAIConsentPrompt()
			consentWake = wake
			// LAN viewers need only the same prompt signal and a local-viewer
			// flag. Account state is served by the local-only status route.
			payload := fmt.Appendf(nil, `{"prompt":%d,"local":%t}`, prompt, localStream)
			return sink.event("openai-consent", payload) == nil && sink.flush() == nil
		}
		if hasCredentials && (src.key.kind == regionRail || !framedRequest(r)) && !sendConsent() {
			return
		}
		var companionWake <-chan struct{}
		sendCompanion := func() bool {
			snapshot := d.companion.current()
			companionWake = snapshot.wake
			payload, _ := json.Marshal(snapshot.config)
			return sink.event("companion", payload) == nil && sink.flush() == nil
		}
		if src.key.kind == regionRail && !sendCompanion() {
			return
		}
		// A shell's rail stream hands it the token its companion focus
		// reports carry (companion_director.go); the report ends with it.
		if src.key.kind == regionRail {
			token := d.director.openStream()
			defer d.director.closeStream(token)
			payload, _ := json.Marshal(companionFocusEventPayload{Token: token})
			if token != "" && (sink.event(companionFocusEvent, payload) != nil || sink.flush() != nil) {
				return
			}
		}
		sendCommand := func() bool {
			seq, payloads, wake := d.companionCommands.since(commandSeq)
			commandSeq, commandWake = seq, wake
			for _, payload := range payloads {
				if sink.event(companionCommandEvent, payload) != nil {
					return false
				}
			}
			return len(payloads) == 0 || sink.flush() == nil
		}
		var revealWake <-chan struct{}
		var revealSeq uint64
		if src.key.kind == regionRail {
			revealSeq, revealWake = d.convReveals.current()
		}
		sendReveal := func() bool {
			seq, payloads, wake := d.convReveals.since(revealSeq)
			revealWake = wake
			if seq == revealSeq || len(payloads) == 0 {
				return true
			}
			revealSeq = seq
			for _, payload := range payloads {
				if sink.event(convRevealEvent, payload) != nil {
					return false
				}
			}
			return sink.flush() == nil
		}
		sendMemos := func() bool {
			seq, payload, wake := d.memosHub.current()
			memoWake = wake
			if seq == memoSeq || payload == nil {
				return true
			}
			memoSeq = seq
			return sink.event(memoEvent, payload) == nil && sink.flush() == nil
		}
		sendGlobalPanels := func() bool {
			seq, payload, wake := d.globalPanelsHub.current()
			globalPanelsWake = wake
			if seq == globalPanelsSeq || payload == nil {
				return true
			}
			globalPanelsSeq = seq
			return sink.event(globalPanelsEvent, payload) == nil && sink.flush() == nil
		}
		var brainStateWake <-chan struct{}
		var brainStateSeq int64
		if src.key.kind == regionRail {
			var initial []byte
			brainStateSeq, initial, brainStateWake = d.companionBrainStates.initial(d.companionEpoch(), d.companionMoodPayload())
			if len(initial) > 0 && (sink.event(companionBrainEvent, initial) != nil || sink.flush() != nil) {
				return
			}
		}
		sendBrainState := func() bool {
			seq, payloads, wake := d.companionBrainStates.drainSince(brainStateSeq)
			brainStateWake = wake
			if seq == brainStateSeq || len(payloads) == 0 {
				return true
			}
			brainStateSeq = seq
			for _, payload := range payloads {
				if sink.event(companionBrainEvent, payload) != nil {
					return false
				}
			}
			return sink.flush() == nil
		}
		var phoneWake <-chan struct{}
		var phoneSeq uint64
		sendPhone := func() bool {
			d.companionPhone.SetMoodProviderIfNil(d.companionMoodPayload)
			seq, payload, wake := d.companionPhone.Current()
			phoneWake = wake
			if payload == nil {
				return true
			}
			phoneSeq = seq
			return sink.event(companionPhoneEvent, payload) == nil && sink.flush() == nil
		}
		if src.key.kind == regionRail {
			if !sendPhone() {
				return
			}
		}
		var brainUnreadWake <-chan struct{}
		var brainUnreadSeq uint64
		sendBrainUnread := func(initial bool) bool {
			seq, payload, wake := d.companionBrainUnread.current()
			brainUnreadWake = wake
			if !initial && seq == brainUnreadSeq {
				return true
			}
			brainUnreadSeq = seq
			return sink.event(companionBrainUnreadEvent, payload) == nil && sink.flush() == nil
		}
		if src.key.kind == regionRail && !sendBrainUnread(true) {
			return
		}
		locks := d.newLockStream(localStream && src.key.kind == regionRail)
		if !locks.send(sink) {
			return
		}
		var ephemeralWake <-chan struct{}
		var ephemeralSent bool
		var ephemeralRev uint64
		sendEphemeral := func() bool {
			if !localStream || src.key.kind != regionRail || d.ephemeralCalls == nil {
				return true
			}
			rev, on, errCount, wake := d.ephemeralCalls.Status()
			ephemeralWake = wake
			if ephemeralSent && rev == ephemeralRev {
				return true
			}
			ephemeralSent = true
			ephemeralRev = rev
			return sink.event(ephemeralCallsEvent, fmt.Appendf(nil, `{"rev":%d,"on":%d,"err":%d}`, rev, on, errCount)) == nil && sink.flush() == nil
		}
		if !sendEphemeral() {
			return
		}
		var boardAuditWake <-chan struct{}
		var boardAuditSeq uint64
		var boardAuditSent bool
		sendBoardAudit := func() bool {
			if src.key.replyID == "" || d.boardAuditBackend == nil {
				return true
			}
			seq, payload, wake := d.boardAudits.current(src.key.replyID)
			boardAuditWake = wake
			if boardAuditSent && seq == boardAuditSeq {
				return true
			}
			boardAuditSent, boardAuditSeq = true, seq
			return sink.event("board-audit", payload) == nil && sink.flush() == nil
		}
		if !sendBoardAudit() {
			return
		}
		var itemState boardItemStream
		send := func(pr pageRender, at uint64) bool {
			d.broker.follow(sub, pr.deps, at)
			if pr.err != nil {
				return true // keep the page and retry on the existing refresh tick
			}
			if !pr.ok {
				_ = sink.event("gone", []byte("{}"))
				_ = sink.flush()
				return false
			}
			itemSent := false
			if r.URL.Query().Get("itemstates") == "1" && only.has(regionBoard) && pr.view != nil {
				if payload := itemState.delta(pr.view.BoardItemStates); payload != nil {
					if sink.event("wb-items", payload) != nil {
						return false
					}
					itemSent = true
				}
			}
			regions := only.apply(pr.regions)
			board := pr.board
			topicState := topics
			jsonSent := false
			if boardJSON != nil {
				if pr.boardJSON == nil {
					boardJSON.disabled = true
				}
				if !boardJSON.disabled {
					var ok bool
					jsonSent, ok = boardJSON.send(sink, pr.boardJSON, src.key.theme, &resumed)
					if !ok {
						return false
					}
					if jsonSent {
						d.stats.Sends.Add(1)
					}
					// Copy even when the filter is nil; shared regions are immutable.
					regions = maps.Clone(regions)
					delete(regions, regionBoard)
					topicState = nil
				} else if pr.boardJSON != nil {
					// A connection that already accepted legacy fallback stays legacy.
					regions = maps.Clone(regions)
					regions[regionBoard] = boardJSONLegacyRegion(pr.boardJSON, src.key.theme)
					board = splitBoardTopics(string(regions[regionBoard].content()))
				}
			}
			sent := false
			sent, ok := d.sendRegions(sink, regions, held, topicState, board, []rowRegion{
				{state: rail, next: pr.rail}, {state: tree, next: pr.tree},
				{state: entries, next: pr.entries}, {state: panels, next: pr.panels},
			})
			if !ok {
				return false
			}
			sent = sent || itemSent || jsonSent
			if d.tracker != nil {
				if rev := d.trackerRev.Load(); rev != sentRev {
					if sink.event("tracker", fmt.Appendf(nil, `{"rev":%d}`, rev)) != nil {
						return false
					}
					sentRev = rev
					sent = true
				}
			}
			if src.key.replyID != "" {
				if rev := d.execRev.Load(); rev != sentExecRev {
					// A revision only: the list is read from the
					// localhost-only exec route, never carried here.
					if sink.event("execjobs", fmt.Appendf(nil, `{"rev":%d}`, rev)) != nil {
						return false
					}
					sentExecRev = rev
					sent = true
				}
			}
			if localStream && src.key.replyID != "" {
				if gen, rev := d.routerRevision(src.key.replyID, pr.view); gen != sentRouterGen || rev != sentRouterRev {
					payload, _ := json.Marshal(map[string]string{"rev": fmt.Sprintf("%s-%d", gen, rev)})
					if sink.event("router", payload) != nil {
						return false
					}
					sentRouterGen, sentRouterRev = gen, rev
					sent = true
				}
				if rev := d.userAlarmRev(src.key.replyID); rev != sentAlarmRev {
					if sink.event("user-alarms", fmt.Appendf(nil, `{"rev":%d}`, rev)) != nil {
						return false
					}
					sentAlarmRev = rev
					sent = true
				}
				if rev := d.userCommandRev(src.key.replyID); rev != "" && rev != sentUserRev {
					if sink.event("usercmd", fmt.Appendf(nil, `{"rev":%q}`, rev)) != nil {
						return false
					}
					sentUserRev = rev
					sent = true
				}
				if rev := d.cronRev(src.key.replyID); rev != "" && rev != sentCronRev {
					// A revision only: the schedules and their prompts are read
					// from the localhost-only cron route.
					if sink.event("cron", fmt.Appendf(nil, `{"rev":%q}`, rev)) != nil {
						return false
					}
					sentCronRev = rev
					sent = true
				}
			}
			if localStream && (src.key.kind == regionRail || !framedRequest(r)) {
				if rev := d.accountRev.Load(); rev != sentAccountRev {
					if sink.event("account-changed", fmt.Appendf(nil, `{"rev":%d}`, rev)) != nil {
						return false
					}
					sentAccountRev = rev
					sent = true
				}
			}
			return !sent || sink.flush() == nil
		}
		// sendSide sends a side page's render, which never ends the page.
		sendSide := func(part sidePart, pr pageRender, at uint64) bool {
			d.broker.follow(part.sub, pr.deps, at)
			if !pr.ok {
				return true
			}
			sent, ok := d.sendRegions(sink, only.apply(pr.regions), held, nil, nil, []rowRegion{{state: rail, next: pr.rail}})
			return ok && (!sent || sink.flush() == nil)
		}
		if !send(first, at) {
			return
		}
		for _, part := range parts {
			pr, at := d.cache.get(part.page, part.src, false)
			if !sendSide(part, pr, at) {
				return
			}
		}
		for _, state := range rowStates {
			if state != nil {
				state.resume, state.resumed = false, nil
			}
		}
		if resumeRequested {
			payload, _ := json.Marshal(struct {
				Regions []string `json:"regions"`
			}{Regions: resumed})
			if sink.event("resumed", payload) != nil || sink.flush() != nil {
				return
			}
		}
		// sideWake is the side page's wake channel; nil (never ready)
		// without one.
		var sideWake <-chan struct{}
		if len(parts) > 0 {
			sideWake = parts[0].sub.ch
		}
		var bridgePush <-chan bridgePushEvent
		if bridgeStream != nil {
			bridgePush = bridgeStream.pushCh
		}
		refresh := time.NewTicker(d.refreshInterval)
		defer refresh.Stop()
		keepAlive := time.NewTicker(d.keepAlive)
		defer keepAlive.Stop()
		var last time.Time
		for {
			tick, primary, sideWoken := false, false, false
			select {
			case <-sink.gone():
				return
			case <-d.stop:
				return
			case <-assetWake:
				var record generationAssetRecord
				assetSnapshot, record = generationAssets()
				assetWake = assetSnapshot.Changed()
				payload, _ := json.Marshal(d.assetsEvent(record.id))
				if sink.event("assets", payload) != nil || sink.flush() != nil {
					return
				}
				continue
			case ev := <-bridgePush:
				if sink.event(ev.Event, ev.Data) != nil || sink.flush() != nil {
					return
				}
				continue
			case <-boardAuditWake:
				if !sendBoardAudit() {
					return
				}
				continue
			case <-consentWake:
				if !sendConsent() {
					return
				}
				continue
			case <-companionWake:
				if !sendCompanion() {
					return
				}
				continue
			case <-commandWake:
				if !sendCommand() {
					return
				}
				continue
			case <-revealWake:
				if !sendReveal() {
					return
				}
				continue
			case <-memoWake:
				if !sendMemos() {
					return
				}
				continue
			case <-globalPanelsWake:
				if !sendGlobalPanels() {
					return
				}
				continue
			case <-historyWake:
				var ok bool
				historyWake, ok = d.sendAlertHistory(sink)
				if !ok {
					return
				}
				continue
			case <-alertWake:
				if !sendAlerts() {
					return
				}
				continue
			case <-brainStateWake:
				if !sendBrainState() {
					return
				}
				continue
			case <-brainUnreadWake:
				if !sendBrainUnread(false) {
					return
				}
				continue
			case <-locks.wake():
				if !locks.send(sink) {
					return
				}
				continue
			case <-ephemeralWake:
				if !sendEphemeral() {
					return
				}
				continue
			case <-phoneWake:
				seq, payload, wake := d.companionPhone.Current()
				phoneWake = wake
				if seq != phoneSeq && payload != nil {
					phoneSeq = seq
					if sink.event(companionPhoneEvent, payload) != nil || sink.flush() != nil {
						return
					}
				}
				continue
			case <-keepAlive.C:
				if sink.keepAlive() != nil {
					return
				}
				continue
			case <-refresh.C:
				tick = true
			case <-sub.ch:
				primary = true
			case <-sideWake:
				sideWoken = true
			}
			if wait := sseMinInterval - time.Since(last); wait > 0 {
				select {
				case <-sink.gone():
					return
				case <-d.stop:
					return
				case <-time.After(wait):
				}
			}
			// Wakes that arrived while waiting are folded into this render,
			// and so is the other part's signal of the same wake (the broker
			// signals every subscription under one lock): the page renders
			// first, so a page that is gone never sends a side render first.
			select {
			case <-sub.ch:
				primary = true
			default:
			}
			select {
			case <-sideWake:
				sideWoken = true
			default:
			}
			last = time.Now()
			if primary || tick {
				pr, at := d.cache.get(page, src, tick)
				if !send(pr, at) {
					return
				}
			}
			if sideWoken || tick {
				for _, part := range parts {
					pr, at := d.cache.get(part.page, part.src, tick)
					if !sendSide(part, pr, at) {
						return
					}
				}
			}
		}
	}
	if upgrade {
		var onFrame func(string)
		if bridgeStream != nil {
			onFrame = bridgeStream.handleFrame
		}
		if optIn {
			d.serveWebSocketWithFrame(w, r, run, watch, onFrame)
		} else {
			d.serveWebSocketWithFrame(w, r, run, nil, onFrame)
		}
		return
	}
	sink := newSSESink(w, r, flusher)
	// A deadline left on the connection would cut the next response of a
	// reused keep-alive connection: the server sets none of its own.
	defer func() { _ = sink.rc.SetWriteDeadline(time.Time{}) }()
	sink.arm()
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	if sink.flush() != nil {
		return
	}
	run(sink)
}

// sidePart is one side page of a stream (see stream): its source, its
// shared page, and its own subscription.
type sidePart struct {
	src  pageSource
	page *sharedPage
	sub  *subscription
}

// sendRegions writes the regions whose hash differs from what the browser
// holds, recording each sent hash in held; sent reports that one was
// written, ok false that the connection failed.
func (d *Daemon) sendRegions(sink streamSink, regions regionSet, held map[string]string, topics *boardTopicState, board *boardTopics, rows []rowRegion) (sent, ok bool) {
	for _, name := range sortedRegionNames(regions) {
		region := regions[name]
		isBoard := name == regionBoard && topics != nil
		var row rowRegion
		for _, candidate := range rows {
			if candidate.state != nil && candidate.state.name == name {
				row = candidate
				break
			}
		}
		if row.state != nil && !row.state.initialized && row.state.resume && held[name] == region.Hash {
			row.state.previous, row.state.initialized = row.next, true
			if row.state.resumed != nil {
				*row.state.resumed = append(*row.state.resumed, name)
			}
			continue
		}
		if held[name] == region.Hash && !(row.state != nil && !row.state.initialized) {
			if isBoard {
				topics.previous = board
			}
			continue
		}
		event, data := "region", any(nil)
		if isBoard {
			event, data = topics.event(region, board)
		} else if row.state != nil {
			event, data = row.state.event(region, row.next)
		} else {
			data = regionEvent{Name: name, Hash: region.Hash, HTML: string(region.content())}
		}
		payload, _ := json.Marshal(data)
		if sink.event(event, payload) != nil {
			return sent, false
		}
		if isBoard {
			topics.previous = board
		}
		if row.state != nil {
			row.state.previous, row.state.initialized = row.next, true
		}
		d.stats.Sends.Add(1)
		held[name] = region.Hash
		sent = true
	}
	return sent, true
}

// streamSink is one stream connection's framing.
type streamSink interface {
	// event writes one event: its name and its JSON data.
	event(name string, data []byte) error
	// flush pushes the events written so far to the peer.
	flush() error
	// keepAlive writes the idle frame that keeps the connection open and
	// lets a dead peer be noticed.
	keepAlive() error
	// gone is closed once the peer left.
	gone() <-chan struct{}
}

// sseSink frames events as SSE ("event: name\ndata: json\n\n"). Every write
// and flush runs under a fresh write deadline of timeout, as the WebSocket
// sink's frames do (wsWriteTimeout): a peer that stopped reading fills the
// socket buffer, the blocked write fails at the deadline, and the stream ends
// instead of holding its goroutine and subscriptions forever.
type sseSink struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	flusher http.Flusher
	timeout time.Duration
	done    <-chan struct{}
}

func newSSESink(w http.ResponseWriter, r *http.Request, flusher http.Flusher) *sseSink {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	return &sseSink{w: w, rc: http.NewResponseController(w), flusher: flusher, timeout: wsWriteTimeout, done: r.Context().Done()}
}

// arm sets the write deadline for the next write. A writer without deadline
// support keeps the former unbounded write.
func (s *sseSink) arm() { _ = s.rc.SetWriteDeadline(time.Now().Add(s.timeout)) }

func (s *sseSink) event(name string, data []byte) error {
	s.arm()
	_, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, data)
	return err
}

func (s *sseSink) flush() error {
	s.arm()
	err := s.rc.Flush()
	if errors.Is(err, http.ErrNotSupported) {
		s.flusher.Flush()
		return nil
	}
	return err
}

func (s *sseSink) keepAlive() error {
	s.arm()
	if _, err := fmt.Fprint(s.w, ": keep-alive\n\n"); err != nil {
		return err
	}
	return s.flush()
}

func (s *sseSink) gone() <-chan struct{} { return s.done }

// sortedRegionNames orders the mode pseudo-region first, so a page learns
// that its layout changed before it applies regions of the new layout.
func sortedRegionNames(regions regionSet) []string {
	names := make([]string, 0, len(regions))
	if _, ok := regions[regionMode]; ok {
		names = append(names, regionMode)
	}
	for _, name := range append(sessionRegions(modeLive), regionSessions, regionRail, railHistorySeqRegion) {
		if _, ok := regions[name]; ok {
			names = append(names, name)
		}
	}
	return names
}

// newDaemonBootID uses the OS random source without files or subprocesses.
func newDaemonBootID() string {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(nonce[:])
}

func (d *Daemon) assetsEvent(id string) assetsEvent {
	return assetsEvent{ID: id, BootID: d.bootID, Version: d.endpoint.Version}
}
