package wsdashboard

import (
	"fmt"
	"net/http"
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
			pages.streamingReplies.generation = snap.Gen
			pages.streamingReplies.theme = theme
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
