package wsdashboard

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The session rail's daemon side: its region, its read, its shared stream
// render, and its refresh route. The view model and its rules are in
// pageview_rail.go.

// regionRail is the session rail's region. It is in every session page,
// live or board-first, but not in sessionRegions: its render is shared by
// every session page (railPageSource), not part of one session's.
const regionRail = "rail"

// railRoute is the rail's refresh route (POST): an immediate re-read of the
// worktree lists.
const railRoute = "/rail/refresh"

// railEventsRoute is the iframe shell's stream: the rail alone
// (handleRailEvents).
const railEventsRoute = "/rail/events"

// railOrderedView reads the full rail inventory before presentation
// partitioning: railBaseView ordered by the rail layout, archived splits,
// worktree admissions, and memo counts.
func (d *Daemon) railOrderedView(r pageReader) RailView {
	view := d.railBaseView(r)
	layout, gen := d.layout.current()
	d.railHiring(&view, layout)
	orderRailView(&view, layout, railFactsOf(view))
	splitRailArchived(&view)
	view.LayoutGen = gen
	squad := d.squadSnapshot()
	var badge func([]RailRow)
	badge = func(rows []RailRow) {
		for i := range rows {
			v, ok := squad.views[rows[i].ReplyID]
			rows[i].SquadEligible = ok
			rows[i].SquadLeader = ok && v.LeaderID == rows[i].ReplyID
			badge(rows[i].Children)
		}
	}
	for i := range view.Workspaces {
		w := &view.Workspaces[i]
		badge(w.Sessions)
		badge(w.Ended)
		badge(w.Archived)
		for j := range w.Worktrees {
			wt := &w.Worktrees[j]
			badge(wt.Sessions)
			badge(wt.Ended)
			badge(wt.Archived)
		}
	}
	classifyRailAdmissions(&view, layout)
	return view
}

// railView reads what the rail shows: railOrderedView partitioned into
// explicit Workspaces, PendingWorkspaces, and RejectedWorkspaces, then the
// presentation-only migration overlay and virtual-group projection.
func (d *Daemon) railView(r pageReader) RailView {
	view := d.railOrderedView(r)
	// Without a workspace store there is no admission route or explicit-add
	// path. Keep the original rail inventory visible in that mode.
	if d.workspaces != nil {
		partitionRailWorkspaces(&view, d.wsAdmission.rejected())
	}
	// Preparing migration rows are presentation-only: keep them out of the
	// indexed layout/admission/hiring inventory validated by railBaseView and
	// railOrderedView, but project them before virtual groups so grouping can
	// see and exclude the unindexed reserved destination row.
	d.overlaySessionMigrations(&view)
	projectRailVirtualGroups(&view, d.virtualGroups.current(), d.workspaces != nil)
	return view
}

// railBaseView reads the rail before its layout orders it: every listed
// session of the index, its snapshot (stale or not), its repository, and
// its last message, with the stored workspaces and the worktree lists read
// so far. A session's repository and a stored one join the lister's wanted
// set, so a render is what tells the lister which repositories to read.
// The layout route validates its ops against it (railFactsOf).
func (d *Daemon) railBaseView(r pageReader) RailView {
	if d.index == nil {
		v := RailView{}
		if d.archive != nil {
			v.HistoryEnabled = true
			v.ArchiveSeq = d.archive.seqHighValue()
		}
		return v
	}
	now := r.clock()
	badges := r.badgeSnapshot()
	var inputs []railInput
	wanted := map[string][]Registration{}
	// Read the revision before its owner snapshot: a concurrent job change
	// must leave this pass stamped old so the next render repairs it.
	execRev := d.execRev.Load()
	var jobs, owned, agentOwned, userOwned map[string]int
	if d.execJobs != nil {
		jobs = d.execJobs() // once per render, from memory
	}
	if d.hostedExecJobs != nil {
		owned = d.hostedExecJobs() // once per render, from memory
	}
	if d.hostedAgentExecJobs != nil {
		agentOwned = d.hostedAgentExecJobs() // once per render, from memory
	} else {
		agentOwned = owned
	}
	if d.hostedUserExecJobs != nil {
		userOwned = d.hostedUserExecJobs() // once per render, from memory
	}
	cronOwned := d.cronSummaries() // once per render, from memory
	d.railInputs.mu.Lock()
	defer d.railInputs.mu.Unlock()
	if d.railInputs.sessions == nil {
		d.railInputs.sessions = map[string]cachedRailInput{}
	}
	if d.railInputs.exec == nil {
		d.railInputs.exec = map[string]cachedRailExec{}
	}
	svc := d.execHUD.Load()
	var tree ExecDescendantService
	var treeRev uint64
	if svc != nil {
		tree, _ = (*svc).(ExecDescendantService)
		if tree != nil {
			treeRev = tree.DescendantRevision()
		}
	}
	seen := map[string]bool{}
	agentMeta, _ := d.agents.(AgentSessionMetaHost)
	for s := range d.index.sessionRows() {
		if s.Unlisted || d.isMiniSession(s.ReplyID) {
			continue
		}
		reg := s.Registration
		seen[reg.ReplyID] = true
		version := d.railInputVersion(s)
		cached, have := d.railInputs.sessions[reg.ReplyID]
		// Explicit current-state queries (the hiring roster) retain their
		// read-through contract; only presentation passes reuse these inputs.
		if r.freshRailSnapshots || !have || cached.retry || cached.version != version {
			if r.freshRailSnapshots {
				r.snapshots.Invalidate(r.dir, reg.ReplyID)
			}
			snap, err := r.snapshots.snapshotResult(r.dir, reg.ReplyID)
			retry := err != nil && !errors.Is(err, os.ErrNotExist)
			if retry && have && !r.freshRailSnapshots {
				snap = cached.input.Snapshot // retain last-good presentation
			}
			in := railInput{Snapshot: snap, Repo: railRepoRoot(reg)}
			if s.OpenAskIDs != "" || s.OpenAckIDs != "" {
				if src, ok := r.source.(BoardItemsSource); ok {
					if items, found := src.BoardItems(reg); found {
						in.AskContext.reasked, in.AskContext.held = items.Reasked, items.Held
					}
				}
				ring, _ := r.entries.readRing(reg.ReplyID, wslive.RingDir(SessionDir(r.dir, reg.ReplyID)))
				in.AskContext.settled = settledTurnStart(ring)
			}
			if in.Repo != "" {
				in.Linked = worktreeMain(reg.Project) != ""
			}
			var messageOK bool
			in.Message, messageOK = d.railMsgs.lastResult(reg.ReplyID, railRev(s.Rev, version.ring), wslive.RingDir(SessionDir(d.dir, reg.ReplyID)))
			cached = cachedRailInput{version: version, input: in, retry: retry || !messageOK}
			d.railInputs.sessions[reg.ReplyID] = cached
			if d.railInputs.onRead != nil {
				d.railInputs.onRead(reg.ReplyID)
			}
		} else if railSnapshotChanged(cached.input.Snapshot, r, reg.ReplyID, now) {
			// If a liveDep wake was missed, refresh only the snapshot from cache
			// without re-reading the ring or touching disk.
			snap, err := r.snapshots.snapshotResult(r.dir, reg.ReplyID)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				cached.input.Snapshot = snap
				d.railInputs.sessions[reg.ReplyID] = cached
			} else {
				cached.retry = true
				d.railInputs.sessions[reg.ReplyID] = cached
			}
		}
		in := cached.input
		in.Retention = d.sessionRetention()
		if d.archive != nil {
			in.ExpiryBasisAt = d.archive.hotExpiryBasis(reg.ReplyID)
		}
		// Heartbeat-only handoffs raise no revision or wake. Age the cached
		// snapshot using the index's latest in-memory clock, never a stat.
		if in.Snapshot != nil && !s.SnapshotUpdatedAt.IsZero() && s.SnapshotUpdatedAt.UnixMilli() > in.Snapshot.UpdatedAt {
			snap := *in.Snapshot
			snap.UpdatedAt = s.SnapshotUpdatedAt.UnixMilli()
			in.Snapshot = &snap
		}
		in.Session, in.CanRevive = s, d.agents != nil
		projected, complete := r.entries.railOpenAsksComplete(s, sessionInbox(r.dir, reg.ReplyID), in.AskContext)
		in.Session = projected
		cached.inboxRetry = !complete
		d.railInputs.sessions[reg.ReplyID] = cached
		in.Badges = badges
		in.AgentMeta = agentMeta
		in.Harnesses = d.harnesses
		in.ExecJobs = railExecJobs(jobs, reg.Project)
		in.OwnExecJobs = owned[reg.ReplyID]
		in.OwnAgentExecJobs = agentOwned[reg.ReplyID]
		in.OwnUserExecJobs = userOwned[reg.ReplyID]
		cronSummary := cronOwned[reg.ReplyID]
		in.OwnCronRecurring = cronSummary.Recurring
		in.OwnCronOnce = cronSummary.Once
		if tree != nil {
			rollup, have := d.railInputs.exec[reg.ReplyID]
			if !have || rollup.service != svc || rollup.execRev != execRev || rollup.treeRev != treeRev {
				ids := tree.DescendantIDs(reg.ReplyID)
				rollup = cachedRailExec{service: svc, execRev: execRev, treeRev: treeRev,
					count: railDescendantExecJobs(reg.ReplyID, ids, agentOwned), ids: strings.Join(ids, " ")}
				d.railInputs.exec[reg.ReplyID] = rollup
			}
			in.DescendantExecJobs, in.ExecDescendantIDs = rollup.count, rollup.ids
		}
		if in.Repo != "" {
			wanted[in.Repo] = append(wanted[in.Repo], reg)
		}
		inputs = append(inputs, in)
	}
	for id := range d.railInputs.sessions {
		if !seen[id] {
			delete(d.railInputs.sessions, id)
			delete(d.railInputs.exec, id)
		}
	}
	// A stored repository's worktrees are listed whether or not a session
	// runs in it.
	// A spelling of a root a session already names (case-folded on
	// Windows) is that list, read with the session's registrations.
	stored := d.workspaces.workspaces()
	named := make(map[string]bool, len(wanted))
	for p := range wanted {
		named[admissionPathKey(p)] = true
	}
	for _, w := range stored {
		if w.Repo && !named[admissionPathKey(w.Path)] {
			wanted[w.Path] = nil
			named[admissionPathKey(w.Path)] = true
		}
	}
	view := buildRailViewWith(inputs, d.rail.lists(wanted), stored, now, d.stateOptions())
	view.CanAdd = d.workspaces != nil
	view.CanSpawn = d.agents != nil
	if d.archive != nil {
		view.HistoryEnabled = true
		view.ArchiveSeq = d.archive.seqHighValue()
	}
	return view
}

func (d *Daemon) stateOptions() wsstate.Options {
	if d.dir != "" {
		return wsstate.Options{CacheHome: filepath.Dir(d.dir)}
	}
	return wsstate.Options{}
}

// railInputCache shares immutable store inputs across languages and streams.
// Only a session revision or a named session/snapshot/ring wake refreshes them;
// clock-derived rows are rebuilt from these inputs on every rail pass.
type railInputCache struct {
	mu       sync.Mutex
	sessions map[string]cachedRailInput
	exec     map[string]cachedRailExec
	onRead   func(string) // test-only counting hook, under mu
}

type cachedRailExec struct {
	service *ExecJobsService
	execRev int64
	treeRev uint64
	count   int
	ids     string
}

type cachedRailInput struct {
	version    railInputVersion
	input      railInput
	retry      bool
	inboxRetry bool
}

func (c *railInputCache) retryPending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, in := range c.sessions {
		if in.retry || in.inboxRetry {
			return true
		}
	}
	return false
}

type railInputVersion struct {
	rev, ring, snapshot, session uint64
}

func (d *Daemon) railInputVersion(s Session) railInputVersion {
	v := railInputVersion{rev: s.Rev, ring: d.live.ringGen(s.ReplyID)}
	if d.broker != nil {
		d.broker.mu.Lock()
		v.snapshot = d.broker.changed[liveDep(s.ReplyID)]
		v.session = d.broker.changed[s.ReplyID]
		// A ring notification can arrive before the index read raises Rev.
		v.ring = max(v.ring, d.broker.changed[ringDep(s.ReplyID)])
		d.broker.mu.Unlock()
	}
	return v
}

func railSnapshotChanged(cached *wslive.Snapshot, r pageReader, replyID string, now time.Time) bool {
	if r.snapshots == nil {
		return false
	}
	last := r.snapshots.lastKnown(r.dir, replyID)
	// Eviction discards validation state, not evidence of a snapshot change.
	// Keep the rail-owned value until the session revision changes.
	if last == nil || cached == last {
		return false
	}
	cp, ce := adapterStampOf(cached, now)
	lp, le := adapterStampOf(last, now)
	return cp != lp || ce != le
}

// renderRailRegion renders the rail region in lang.
func renderRailRegion(view RailView, lang string) (renderedRegion, error) {
	return renderRailRegionFor(wsdevassets.Current(), view, lang)
}

func renderRailRegionFor(snap *wsdevassets.Snapshot, view RailView, lang string) (renderedRegion, error) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return renderedRegion{}, err
	}
	return renderRailRegionWithAssets(a, view, lang)
}

func renderRailRegionWithAssets(a *dashboardAssets, view RailView, lang string) (renderedRegion, error) {
	var buf bytes.Buffer
	if err := a.templateFor(lang).ExecuteTemplate(&buf, "r-"+regionRail, view); err != nil {
		return renderedRegion{}, fmt.Errorf("dashboard region %s: %w", regionRail, err)
	}
	return newRegion(buf.String()), nil
}

func renderRailSeqRegion(view RailView, lang string) (renderedRegion, error) {
	return renderRailSeqRegionFor(wsdevassets.Current(), view, lang)
}

func renderRailSeqRegionFor(snap *wsdevassets.Snapshot, view RailView, lang string) (renderedRegion, error) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return renderedRegion{}, err
	}
	return renderRailSeqRegionWithAssets(a, view, lang)
}

func renderRailSeqRegionWithAssets(a *dashboardAssets, view RailView, lang string) (renderedRegion, error) {
	var buf bytes.Buffer
	if err := a.templateFor(lang).ExecuteTemplate(&buf, "r-"+railHistorySeqRegion, view); err != nil {
		return renderedRegion{}, fmt.Errorf("dashboard region %s: %w", railHistorySeqRegion, err)
	}
	return newRegion(buf.String()), nil
}

// railPageSource is the rail's shared render in lang and theme: one for
// every session page's stream, keyed without a reply-id. Wakes refresh only
// the named sessions' inputs, at most once a second with a trailing pass.
// Clock liveness, worktree lists and layout are recomputed from memory;
// only a changed view runs the template and row decomposition.
func (d *Daemon) railPageSource(lang, theme string) pageSource {
	return d.railSource(d.pagesIn(lang), lang, theme)
}

func (d *Daemon) railSource(pages pageReader, lang, theme string) pageSource {
	return pageSource{
		key:          pageKey{kind: regionRail, lang: lang, theme: theme},
		compareReads: true,
		minInterval:  time.Second,
		render: func(previous *liveRender) pageRender {
			view := d.railView(pages)
			if previous != nil {
				if prior, ok := previous.prev.reads.(RailView); ok && reflect.DeepEqual(prior, view) {
					return previous.prev
				}
			}
			seqRegion, err := renderRailSeqRegion(view, lang)
			if err != nil {
				fmt.Fprintf(d.log, "dashboard: render %s: %v\n", railHistorySeqRegion, err)
				return pageRender{ok: true}
			}
			// If only ArchiveSeq changed, keep the previous r-rail HTML and
			// keyed row split untouched so only the tiny rhseq region updates.
			if previous != nil {
				if prior, ok := previous.prev.reads.(RailView); ok {
					cmp := prior
					cmp.ArchiveSeq = view.ArchiveSeq
					if reflect.DeepEqual(cmp, view) {
						if prevRail, hasRail := previous.prev.regions[regionRail]; hasRail {
							return pageRender{
								regions: regionSet{regionRail: prevRail, railHistorySeqRegion: seqRegion},
								rail:    previous.prev.rail,
								reads:   view,
								ok:      true,
							}
						}
					}
				}
			}
			d.stats.RailRenders.Add(1)
			region, err := renderRailRegion(view, lang)
			if err != nil {
				fmt.Fprintf(d.log, "dashboard: render rail: %v\n", err)
				return pageRender{ok: true}
			}
			return pageRender{
				regions: regionSet{regionRail: region, railHistorySeqRegion: seqRegion},
				rail:    splitRailRows(string(region.HTML)),
				reads:   view,
				ok:      true,
			}
		},
		// The index's stamp covers every listed session's revision (its
		// snapshot and ring among what raises it), liveness, adapter
		// presence, and window; the lister's changes come by wake. The
		// layout's generation joins it, so a layout change is never skipped
		// as unchanged: this daemon's ops move it in memory, another
		// process's write shows at the next foreign look
		// (foreign_schedule.go). The archive high-water seq also joins it so
		// archive/promotion transitions wake rhseq even when hot rows are
		// otherwise unchanged.
		stamp: func(refreshInputs) (string, bool) {
			if d.railInputs.retryPending() {
				return "", false // a refresh must retry failed inputs, even at the same revision
			}
			stamp, ok := pages.indexStamp()
			gen := d.layout.generationSince(d.foreign.filesSince())
			admGen := d.wsAdmission.generation()
			migGen := d.migrationGen.Load()
			virtualGen := d.virtualGroups.generation()
			var archiveSeq int64
			if d.archive != nil {
				archiveSeq = d.archive.seqHighValue()
			}
			return stamp + "/" + strconv.FormatUint(gen, 10) + "/" + strconv.FormatUint(admGen, 10) + "/" + strconv.FormatInt(archiveSeq, 10) + "/" + strconv.FormatUint(migGen, 10) + "/" + strconv.FormatUint(virtualGen, 10), ok
		},
	}
}

// handleRailRefresh serves POST /rail/refresh: an immediate re-read of the
// rail's worktree lists. It needs the daemon's own Origin, as the other
// browser writes do, and answers 204 once the read is asked for (it lands
// on the pages through their streams), 409 when no page shows the rail.
func (d *Daemon) handleRailRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if !d.rail.refresh() {
		http.Error(w, "no open page shows the session rail", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// railDescendantExecJobs sums the agent-origin hosted owner snapshot.
// Identity-only traversal is memory-only; deduplication also excludes self.
func railDescendantExecJobs(self string, ids []string, owned map[string]int) int {
	seen := map[string]bool{self: true, "": true}
	total := 0
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			total += owned[id]
		}
	}
	return total
}
