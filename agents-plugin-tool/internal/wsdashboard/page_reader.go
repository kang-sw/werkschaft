// Page readers assemble session and index data for rendering.

package wsdashboard

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// pageReader reads what the pages render from the index and disk. It holds
// no state of its own: every read re-reads, so a replacement daemon renders
// the same pages from the same files. (The streams share their renders in
// memory, and the daemon's caches serve unchanged files, which only skips
// reads; stream_cache.go, entry_files.go, file_cache.go.)
type pageReader struct {
	streamingReplies streamingReplyContext
	// Fragment demand is handled before reserving a render flight.
	fragment        bool
	archive         *sessionArchive
	archiveCopy     bool
	coldID, coldDir string
	planUsage       *planUsageStore
	miniSession     func(string) bool
	tiers           *hudTierCache
	badges          *tierBadgeCache
	tierOptions     wsconfig.Options
	timing          *ServerTiming
	// boardJSON selects the optional immutable projection reader.
	boardJSON bool
	// lang is the viewer's language, passed to a LangPageSource.
	lang    string
	dir     string
	index   *Index
	source  SessionSource
	version string
	now     func() time.Time
	// entries holds the ring and drained entries already read (nil reads
	// every entry each time).
	entries *entryFiles
	// snapshots holds the snapshots already parsed (nil reads each time).
	snapshots *SnapshotCache
	// Initial document/control reads must observe a preceding write immediately.
	// Stream renders leave this false and share the presentation validation TTL.
	freshSnapshots bool
	// freshRailSnapshots reads every rail session's snapshot through, for
	// explicit current-state queries over the whole rail (the hiring roster).
	freshRailSnapshots bool
	// foreign is the daemon's shared look at the inputs refresh stamps cannot
	// learn of from a wake (foreign_schedule.go); nil looks every time.
	foreign *foreignSchedule
	// harnesses is DaemonOptions.Harnesses.
	harnesses HarnessTraitSet
	// layout is the rail's stored nesting, read from memory for a head's
	// parent jump when the registration names no owner (nil: none).
	layout *railLayoutStore
	// agents supplies in-memory hosted/child settings metadata when present.
	agents AgentHost
	// cardBound reports subordinate card-bound sessions whose Record.Parent is nil.
	cardBound       func(replyID string) bool
	answerThrough   func(string) int64
	migrationNotice func(string) *SessionMigrationNotice
}

func (r pageReader) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// readSnapshot reads a session's live snapshot; nil when it has none. The
// snapshot may be shared with other readers (SnapshotCache): the caller
// only reads it.
func (r pageReader) readSnapshot(replyID string) *wslive.Snapshot {
	if r.coldID == replyID {
		return r.coldSnapshot(replyID)
	}
	if r.freshSnapshots {
		r.snapshots.Invalidate(r.dir, replyID)
	}
	return r.snapshots.Snapshot(r.dir, replyID)
}

// readSnapshotWithoutObserved serves consumers that do not render model history.
func (r pageReader) readSnapshotWithoutObserved(replyID string) *wslive.Snapshot {
	if r.coldID == replyID {
		return r.coldSnapshot(replyID)
	}
	return r.snapshots.snapshotWithoutObserved(r.dir, replyID)
}

// readFreshSnapshot bypasses presentation TTLs for decisions that write to a
// session. Hosted RAM remains authoritative when the daemon owns the session.
func (r pageReader) readFreshSnapshot(replyID string) *wslive.Snapshot {
	if r.coldID == replyID {
		return r.coldSnapshot(replyID)
	}
	return r.snapshots.FreshSnapshot(r.dir, replyID)
}

// Write-route admission keeps its read-through check. Refresh stamps use
// adapterStamp instead, so bounded presentation evidence is not authority.
func (r pageReader) adapterPresent(replyID string, now time.Time) bool {
	return adapterPresent(r.readFreshSnapshot(replyID), now)
}

// adapterStamp ages already-read evidence without probing disk. Include the
// evidence itself, not just its current presence: a render may load a new
// snapshot after the pre-render stamp, and it must not reuse that older stamp
// merely because both the old and new evidence later read as absent.
func (r pageReader) adapterStamp(replyID string, now time.Time) (bool, string) {
	return adapterStampOf(r.snapshots.lastKnown(r.dir, replyID), now)
}

func adapterStampOf(snap *wslive.Snapshot, now time.Time) (bool, string) {
	if snap == nil {
		return false, ""
	}
	if !adapterPresent(snap, now) {
		return false, fmt.Sprintf("%d/%d/%d/%s", snap.SchemaVersion, snap.UpdatedAt, snap.HeartbeatMs, snap.Adapter)
	}
	// A healthy heartbeat alone changes no visible stamp (omit UpdatedAt),
	// while rail-visible working, permission/approval, subagent, background,
	// and failure indicators must advance the stamp if a liveDep wake is
	// missed.
	running := 0
	for _, a := range snap.Agents {
		if activeChild(a) {
			running++
		}
	}
	subagents := levelOneRunning(snap.Agents)
	bg, mon := taskBadgeCounts(snap)
	var permTool, permArgs string
	var permStartedAt int64
	hasPerm := snap.Lead.Permission != nil
	if hasPerm {
		permTool = snap.Lead.Permission.ToolName
		permArgs = snap.Lead.Permission.ArgsPreview
		permStartedAt = snap.Lead.Permission.StartedAt
	}
	var failKind, failText string
	var failResetsAt int64
	if snap.Host != nil && snap.Host.Failure != nil {
		failKind = snap.Host.Failure.Kind
		failText = snap.Host.Failure.Text
		failResetsAt = snap.Host.Failure.ResetsAt
	}
	return true, fmt.Sprintf("%s\x00%s\x00%t\x00%s\x00%s\x00%d\x00%d\x00%d\x00%d\x00%d\x00%s\x00%s\x00%d",
		snap.Adapter, snap.Lead.Phase, hasPerm, permTool, permArgs, permStartedAt,
		subagents, running, bg, mon, failKind, failText, failResetsAt)
}

func (r pageReader) readPage(ctx context.Context, s Session) (PageContent, bool, error) {
	metaStart := r.timing.Start()
	r.bindBoardAgents()
	r.timing.End("meta", metaStart, "")
	if err := ctx.Err(); err != nil {
		return PageContent{}, false, err
	}
	if r.boardJSON {
		if src, ok := r.source.(BoardJSONPageSource); ok {
			page, found, err := src.ReadPageBoardJSON(s.Registration, r.lang, r.timing)
			if err == nil {
				return page, found, nil
			}
		}
	}
	if r.timing != nil {
		if src, ok := r.source.(interface {
			ReadPageLangTiming(Registration, string, *ServerTiming) (PageContent, bool, error)
		}); ok {
			return src.ReadPageLangTiming(s.Registration, r.lang, r.timing)
		}
	}
	started := r.timing.Start()
	defer func() { r.timing.End("board", started, "miss") }()
	if ls, ok := r.source.(LangPageSource); ok {
		return ls.ReadPageLang(s.Registration, r.lang)
	}
	if ps, ok := r.source.(PageSource); ok {
		return ps.ReadPage(s.Registration)
	}
	return PageContent{HasBoard: s.HasBoard}, true, nil
}

// served reads a session this daemon serves and its page content; false
// when it does not serve that reply-id.
func (r pageReader) served(replyID string) (Session, PageContent, bool) {
	s, page, ok, err := r.servedWithError(replyID)
	return s, page, ok && err == nil
}

func (r pageReader) servedWithError(replyID string) (Session, PageContent, bool, error) {
	return r.servedWithErrorContext(context.Background(), replyID)
}

func (r pageReader) servedWithErrorContext(ctx context.Context, replyID string) (Session, PageContent, bool, error) {
	r = r.coldReader(replyID)
	s, ok, err := r.servedSessionContext(ctx, replyID)
	if !ok || err != nil {
		return Session{}, PageContent{}, false, err
	}
	page, ok, err := r.readPage(ctx, s)
	return s, page, ok, err
}

// servedSessionContext keeps front-door checks shared with the kind preflight;
// absence and errors found only by ReadPage remain a full-read concern.
func (r pageReader) servedSessionContext(ctx context.Context, replyID string) (Session, bool, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, false, err
	}
	started := r.timing.Start()
	if r.index == nil || !ValidReplyID(replyID) {
		r.timing.End("meta", started, "")
		return Session{}, false, nil
	}
	if !r.fragment {
		if err := r.index.hydratePending(replyID); err != nil {
			r.timing.End("meta", started, "")
			return Session{}, false, err
		}
	}
	if err := ctx.Err(); err != nil {
		r.timing.End("meta", started, "")
		return Session{}, false, err
	}
	s, ok := r.sessionFor(replyID)
	if !ok {
		err := r.index.readError(replyID)
		r.timing.End("meta", started, "")
		return Session{}, false, err
	}
	r.timing.End("meta", started, "")
	if err := ctx.Err(); err != nil {
		return Session{}, false, err
	}
	return s, true, nil
}

// lookup resolves served sessions, reading a session's snapshot only when
// a caller asks for it, and once per lookup.
func (r pageReader) lookup() sessionLookup {
	snaps := map[string]*wslive.Snapshot{}
	observed := map[string]*wslive.Snapshot{}
	return sessionLookup{
		session: func(id string) (Session, bool) {
			if r.index == nil {
				return Session{}, false
			}
			return r.index.Session(id)
		},
		snapshot: func(id string) *wslive.Snapshot {
			snap, read := snaps[id]
			if !read {
				snap = r.readSnapshotWithoutObserved(id)
				snaps[id] = snap
			}
			return snap
		},
		harnesses: r.harnesses,
		observed: func(id string) *wslive.Snapshot {
			snap, read := observed[id]
			if !read {
				snap = r.readSnapshot(id)
				observed[id] = snap
			}
			return snap
		},
	}
}

// parentSource reads session's owners for a head: lookup serves the index
// (recording what the page names), the rail layout's stored nesting stands in
// for a session whose registration names no owner. The layout is read from
// memory (foreign look rules, as the rail's own stamp), and a parent counts
// only while the index serves it.
func (r pageReader) parentSource(lookup func(string) (Session, bool)) parentSource {
	return parentSource{session: lookup, layoutParent: func(id string) string {
		var since time.Time
		if r.foreign != nil {
			since = r.foreign.filesSince()
		}
		return layoutParentOf(r.layout.docSince(since), id, func(p string) bool {
			_, ok := lookup(p)
			return ok
		})
	}}
}

// session builds one session page's view; false when the daemon does not
// serve that reply-id.
func (r pageReader) session(replyID string) (SessionView, bool) {
	view, _, ok := r.readSession(replyID)
	return view, ok
}

// readSession is session with the page's refresh inputs: every session the
// view looked up (replyID first among them, sorted), the files its page
// source named and the attachments directory its conversation reads, and
// whether it shows contacts (live or saved conversation history).
func (r pageReader) readSession(replyID string) (SessionView, refreshInputs, bool) {
	view, inputs, _, ok, err := r.readSessionWith(replyID, nil, true, true)
	return view, inputs, ok && err == nil
}

// sessionReads are the store reads one session page read made, which a
// live render reuses (liveRender): the page source's content (the board
// panels, the contacts), the saved ring, and (only with an adapter) the
// board-answer inbox's held and drained entries.
type sessionReads struct {
	page                   PageContent
	conversation           bool
	ring                   []wslive.RingRecord
	held, claimed, drained []wsinbox.Record
}

// readSessionWith is readSession for a render that may reuse prev, the
// reads of the page's previous render (nil reads everything): the index
// entry and the snapshots are read again, every other store is taken from
// prev, the ring included unless ringChanged, and held/drained unless
// inboxChanged. An inbox prev did not read (no adapter showed then) is read
// when an adapter arrives. It returns the reads it used.
func (r pageReader) readSessionWith(replyID string, prev *sessionReads, ringChanged, inboxChanged bool) (SessionView, refreshInputs, *sessionReads, bool, error) {
	return r.readSessionWithContext(context.Background(), replyID, prev, ringChanged, inboxChanged)
}

func (r pageReader) readSessionWithContext(ctx context.Context, replyID string, prev *sessionReads, ringChanged, inboxChanged bool) (SessionView, refreshInputs, *sessionReads, bool, error) {
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	r = r.coldReader(replyID)
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	if !r.fragment && r.index != nil && ValidReplyID(replyID) {
		if err := r.index.hydratePending(replyID); err != nil {
			return SessionView{}, refreshInputs{}, nil, false, err
		}
	}

	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	var s Session
	var page PageContent
	var err error
	ok := false
	if prev != nil && r.index != nil && ValidReplyID(replyID) {
		metaStart := r.timing.Start()
		s, ok = r.sessionFor(replyID)
		page = prev.page
		agentsChanged := ok && r.boardAgentsChanged(replyID, page)
		r.timing.End("meta", metaStart, "")
		if agentsChanged {
			page, ok, err = r.readPage(ctx, s)
		}
	} else {
		s, page, ok, err = r.servedWithErrorContext(ctx, replyID)
	}
	// Page sources do not accept a context. Stop here before invalidating
	// a snapshot or opening conversation stores after a cancelled read.
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	if !ok || err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	started := r.timing.Start()
	span := "meta"
	defer func() { r.timing.End(span, started, "") }()
	reads := &sessionReads{page: page}
	in, err := r.sessionInputsContext(ctx, s)
	if err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	in.Page, in.Badges = page, r.badgeSnapshot()
	recordHost, hasRecordHost := r.agents.(AgentMetadataHost)
	looked := map[string]bool{replyID: true}
	in.Parents = r.parentSource(func(id string) (Session, bool) {
		looked[id] = true
		if r.index == nil {
			return Session{}, false
		}
		return r.index.Session(id)
	})
	inputs := refreshInputs{watch: slices.Clone(page.Watch), pids: slices.Clone(page.WatchPIDs), boardAgents: slices.Clone(page.BoardAgents)}
	if s.Hosted && s.HostPID > 0 && s.SharedHolderID == "" {
		inputs.pids = append(inputs.pids, s.HostPID)
	}
	r.timing.End(span, started, "")
	span, started = "conv", r.timing.Start()
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	present := adapterPresent(in.Snapshot, in.Now)
	if present || !s.Agent || r.coldID == replyID {
		inbox := r.inboxFor(replyID)
		if prev != nil && !ringChanged && (prev.conversation || !s.Agent) {
			reads.ring = prev.ring
		} else {
			reads.ring = r.sessionRing(replyID)
		}
		if err := ctx.Err(); err != nil {
			return SessionView{}, refreshInputs{}, nil, false, err
		}
		if present || r.coldID == replyID {
			reads.conversation = true
			if prev != nil && prev.conversation && !inboxChanged {
				reads.held, reads.claimed, reads.drained = prev.held, prev.claimed, prev.drained
			} else {
				if r.coldID == replyID {
					var body coldInboxBody
					_ = r.coldRead(replyID, "inbox", &body, func() (any, error) {
						if err := ctx.Err(); err != nil {
							return nil, err
						}
						held, err := r.entries.readHeld(replyID, inbox)
						if err != nil {
							return nil, err
						}
						if err := ctx.Err(); err != nil {
							return nil, err
						}
						claimed, err := r.entries.readClaimed(inbox)
						if err != nil {
							return nil, err
						}
						if err := ctx.Err(); err != nil {
							return nil, err
						}
						drained, err := r.entries.readDrained(replyID, inbox)
						return coldInboxBody{held, claimed, drained}, err
					})
					reads.held, reads.claimed, reads.drained = body.Held, body.Claimed, body.Drained
				} else {
					reads.held, _ = r.entries.readHeld(replyID, inbox)
					if err := ctx.Err(); err != nil {
						return SessionView{}, refreshInputs{}, nil, false, err
					}
					reads.claimed, _ = r.entries.readClaimed(inbox)
					if err := ctx.Err(); err != nil {
						return SessionView{}, refreshInputs{}, nil, false, err
					}
					reads.drained, _ = r.entries.readDrained(replyID, inbox)
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return SessionView{}, refreshInputs{}, nil, false, err
		}
		in.Ring, in.Held, in.Claimed, in.Drained = reads.ring, reads.held, reads.claimed, reads.drained
		var through int64
		if r.answerThrough != nil {
			through = r.answerThrough(replyID)
		}
		in.Drained, in.Claimed = queuedInboxMarks(in.Drained, in.Claimed, queuedInboxState(r.agents, replyID), through)
		in.AttachDir = wsinbox.AttachmentsDir(inbox)
		lookup := r.lookup()
		in.Lookup = sessionLookup{
			session: func(id string) (Session, bool) {
				looked[id] = true
				return lookup.get(id)
			},
			snapshot:  lookup.snap,
			observed:  lookup.observedSnap,
			harnesses: r.harnesses,
		}
		inputs.watch = append(inputs.watch, in.AttachDir)
		inputs.contacts = len(page.Contacts) > 0
	}
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	// After the ring read: a lazily pinned ring seeds its accumulator on load.
	var injectedPromptBytes int
	if hasRecordHost {
		if record, ok := recordHost.AgentRecord(replyID); ok {
			injectedPromptBytes = record.InjectedPromptBytes
		}
	}
	in.Snapshot = withCtxBreakdown(in.Snapshot, wslive.RingDir(r.sessionDirFor(replyID)), injectedPromptBytes)
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	view := buildSessionView(in)
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	r.finishSessionView(replyID, &view)
	projectHUDIdentity(view.Tree.HUD.Roots, recordHost)
	r.planUsage.projectContextUsage(view.Band.Context, replyID, r.clock().UnixMilli())
	r.planUsage.projectHUDUsage(view.Tree.HUD.Roots, r.clock().UnixMilli())
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	if r.tiers != nil {
		now := r.clock()
		if len(view.Tree.HUD.Roots) > 0 {
			r.tiers.project(view.Tree.HUD.Roots, s.Registration.Project, r.tierOptions, now, func(id string) string {
				if r.index != nil {
					if session, ok := r.index.Session(id); ok {
						return session.Registration.Project
					}
				}
				return ""
			})
		} else {
			r.tiers.get(s.Registration.Project, r.tierOptions, now)
		}
	}
	r.timing.End(span, started, "")
	span, started = "meta", r.timing.Start()
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	for id := range looked {
		if id != replyID {
			inputs.ids = append(inputs.ids, id)
		}
	}
	slices.Sort(inputs.ids)
	inputs.ids = append([]string{replyID}, inputs.ids...)
	slices.Sort(inputs.watch)
	inputs.watch = slices.Compact(inputs.watch)
	slices.Sort(inputs.pids)
	inputs.pids = slices.Compact(inputs.pids)
	if err := ctx.Err(); err != nil {
		return SessionView{}, refreshInputs{}, nil, false, err
	}
	if r.migrationNotice != nil {
		view.Migration = r.migrationNotice(replyID)
	}
	return view, inputs, reads, true, nil
}

// sessionInputsContext reads capability metadata without page or conversation work.
func (r pageReader) sessionInputsContext(ctx context.Context, s Session) (pageInputs, error) {
	if err := ctx.Err(); err != nil {
		return pageInputs{}, err
	}
	replyID := s.ReplyID
	in := pageInputs{Session: s, Snapshot: r.readSnapshot(replyID), Version: r.version}
	in.streamingReplies = r.streamingReplies
	in.streamingReplies.lang = r.lang
	if r.coldID == replyID {
		in.streamingReplies.cache = nil
	}
	if err := ctx.Err(); err != nil {
		return pageInputs{}, err
	}
	in.Now = r.clock()
	in.IsChild = sessionIsChild(s, r.cardBound, r.agents)
	metaHost, hasSessionMeta := r.agents.(AgentSessionMetaHost)
	if hasSessionMeta {
		if meta, found := metaHost.SessionMeta(replyID); found {
			in.CanSteer = meta.CanSteer
			if meta.IsChild {
				in.IsChild = true
			}
			in.ChildCloseKnown, in.ChildClosed, in.ChildActive = meta.IsChild, meta.Closed, meta.Active
			// AgentSessionMeta.Hosted is the conversation's Lead flag; companion
			// sessions are excluded to match wsagent's whiteboard-only guards.
			in.WhiteboardCapable = meta.Hosted && !meta.IsCompanion
			in.WhiteboardOnly = meta.Hosted && !meta.IsCompanion && meta.WhiteboardOnly
			in.WhiteboardOnlyRev = meta.WhiteboardOnlyRev
			in.PreRouterCapable = meta.Hosted && !meta.IsCompanion
			in.UserMessagePreRouter = meta.Hosted && !meta.IsCompanion && meta.UserMessagePreRouter
			in.UserMessagePreRouterRev = meta.UserMessagePreRouterRev
			in.TierBundle = meta.TierBundle
			in.TierBundleTier = meta.TierBundleTier
			in.Model, in.Effort = meta.Model, meta.Effort
			in.HarnessInstructions = meta.HarnessInstructions
			in.CredentialStale = meta.CredentialStale
			in.AuthRefreshQueued = meta.AuthRefreshQueued
			in.Compacting = meta.Compacting
			in.WorkflowModeApplied = meta.WorkflowModeApplied
			in.WorkflowModeEffective = meta.WorkflowModeEffective
			in.WorkflowModeActive = meta.WorkflowModeActive
			in.WorkflowModeOverride = meta.WorkflowModeOverride
			in.WorkflowModeStale = meta.WorkflowModeStale
			in.WorkflowModeFallback = meta.WorkflowModeFallback
		}
	}
	recordHost, hasRecordHost := r.agents.(AgentMetadataHost)
	if !hasSessionMeta && s.Registration.Agent {
		if hasRecordHost {
			if snap, found := recordHost.AgentRecord(replyID); found {
				if snap.Parent != nil {
					in.IsChild = true
				}
				in.WhiteboardCapable = snap.Lead && snap.CompanionRole == ""
				in.WhiteboardOnly = snap.Lead && snap.CompanionRole == "" && snap.WhiteboardOnly
				in.PreRouterCapable = snap.Lead && snap.CompanionRole == ""
				in.UserMessagePreRouter = snap.Lead && snap.CompanionRole == "" && snap.UserMessagePreRouter
				in.TierBundle = snap.TierBundle
				in.TierBundleTier = snap.TierBundleTier
				in.Model, in.Effort = snap.Model, snap.Effort
			}
		} else if r.agents == nil {
			// Fallback when no live in-memory runner is attached (e.g. unit tests).
			record, hosted := readAgentRecordEnd(r.sessionDirFor(replyID))
			if hosted {
				if record.Parent != nil {
					in.IsChild = true
				}
				in.WhiteboardCapable = record.Lead && record.CompanionRole == ""
				in.WhiteboardOnly = record.Lead && record.CompanionRole == "" && record.WhiteboardOnly
				in.PreRouterCapable = record.Lead && record.CompanionRole == ""
				in.UserMessagePreRouter = record.Lead && record.CompanionRole == "" && record.UserMessagePreRouter
				in.TierBundle = record.TierBundle
				in.TierBundleTier = record.TierBundleTier
				in.Model, in.Effort = record.Model, record.Effort
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return pageInputs{}, err
	}
	if !s.Registration.Hosted && !s.Live {
		if hasRecordHost {
			if snap, found := recordHost.AgentRecord(replyID); found {
				if !hasSessionMeta {
					in.TierBundle = snap.TierBundle
					in.TierBundleTier = snap.TierBundleTier
				}
				in.HandedOff = snap.Lead && snap.HandedOffAt != ""
				if in.Session.ParentReplyID == "" && snap.Parent != nil {
					in.Session.ParentReplyID = snap.Parent.ReplyID
				}
				if snap.Parent != nil {
					in.IsChild = true
				}
				if in.Model == "" {
					in.Model = snap.Model
				}
				if in.Effort == "" {
					in.Effort = snap.Effort
				}
			}
		} else if r.agents == nil {
			record, _ := readAgentRecordEnd(r.sessionDirFor(replyID))
			if !hasSessionMeta {
				in.TierBundle = record.TierBundle
				in.TierBundleTier = record.TierBundleTier
			}
			in.HandedOff = record.Lead && record.HandedOffAt != ""
			// An ended child's row may predate ParentReplyID; this record is
			// already open, so naming its owner from it costs no read.
			if in.Session.ParentReplyID == "" && record.Parent != nil {
				in.Session.ParentReplyID = record.Parent.ReplyID
			}
			if record.Parent != nil {
				in.IsChild = true
			}
			if in.Model == "" {
				in.Model = record.Model
			}
			if in.Effort == "" {
				in.Effort = record.Effort
			}
		}
	}
	if r.coldID == replyID {
		in.Session.Agent = false
	}
	return in, ctx.Err()
}

func (r pageReader) sessionRing(replyID string) []wslive.RingRecord {
	if r.coldID == replyID {
		var ring []wslive.RingRecord
		_ = r.coldRead(replyID, "ring", &ring, func() (any, error) {
			return wslive.ReadRing(wslive.RingDir(r.sessionDirFor(replyID)))
		})
		return ring
	}
	ring, _ := r.entries.readRing(replyID, wslive.RingDir(r.sessionDirFor(replyID)))
	return ring
}

func (r pageReader) finishSessionView(replyID string, view *SessionView) {
	if r.coldID == replyID {
		view.Adapter, view.Hosted, view.CanEditSettings, view.WhiteboardCapable = false, false, false, false
		view.PreRouterCapable, view.UserMessagePreRouter, view.UserMessagePreRouterRev = false, false, 0
		view.Live, view.ProcessRunning, view.HandedOff, view.Compacting = false, false, false, false
		view.WorkflowModeApplied, view.WorkflowModeEffective, view.WorkflowModeActive = "", "", ""
		view.WorkflowModeOverride, view.WorkflowModeStale, view.WorkflowModeFallback = false, false, false
		view.CredentialStale, view.AuthRefreshQueued = false, false
	}
}

// readSessionFrameContext reads only inputs to frameKindFor. It deliberately
// avoids ReadPage, inboxes, and conversation/tree/history projection.
func (r pageReader) readSessionFrameContext(ctx context.Context, replyID string) (SessionView, bool, error) {
	r = r.forFragmentRead(replyID)
	s, ok, err := r.servedSessionContext(ctx, replyID)
	if !ok || err != nil {
		return SessionView{}, false, err
	}
	in, err := r.sessionInputsContext(ctx, s)
	if err != nil {
		return SessionView{}, false, err
	}
	if !in.Session.Agent && !adapterPresent(in.Snapshot, in.Now) {
		in.Ring = r.sessionRing(replyID)
	}
	if err := ctx.Err(); err != nil {
		return SessionView{}, false, err
	}
	view := buildSessionFrameView(in)
	r.finishSessionView(replyID, &view)
	return view, true, ctx.Err()
}

// sessionStamp is the refresh stamp of replyID's session page over the
// inputs of its last read (stream_cache.go). Each call folds, from memory:
// for each session it looked up, whether the index holds it, its revision,
// its liveness, and whether its snapshot names a present adapter, all at
// call time; the liveness of each watched process; and each contact's
// liveness at call time (Contact.liveAt) over the contacts last read. The
// foreign inputs come from the shared foreign look (foreign_schedule.go):
// the state of the watched paths (StampWatched) and the session's mailbox
// stamp (mailStamp). ok is false when the page shows contacts the source
// cannot re-read.
func (r pageReader) sessionStamp(replyID string, in refreshInputs) (string, bool) {
	return r.sessionStampContext(context.Background(), replyID, in)
}

func (r pageReader) sessionStampContext(ctx context.Context, replyID string, in refreshInputs) (string, bool) {
	if r.index == nil || ctx.Err() != nil {
		return "", false
	}
	now := r.clock()
	h := newStampHash()
	if r.badges != nil {
		r.badgeSnapshot()
		fmt.Fprintf(h, "badges:%d/", r.badges.revision())
	}
	if r.tiers != nil {
		fmt.Fprint(h, r.tiers.revision())
	}
	if metaHost, ok := r.agents.(AgentSessionMetaHost); ok {
		meta, found := metaHost.SessionMeta(replyID)
		if found && meta.CanSteer != nil && !*meta.CanSteer {
			io.WriteString(h, "steer_unsupported\x01")
		}
		if found && meta.HarnessInstructions != nil {
			hi := meta.HarnessInstructions
			fmt.Fprintf(h, "hi\x00%s\x00%s\x00%s\x01", hi.State, strings.Join(hi.Stale, ","), hi.AppliedModel)
		} else {
			io.WriteString(h, "hi\x00none\x01")
		}
		if found && meta.CredentialStale {
			io.WriteString(h, "cred_stale\x01")
		}
		if found && meta.AuthRefreshQueued {
			io.WriteString(h, "auth_queued\x01")
		}
		// The head reads the runner's compaction state even before the
		// snapshot shows the phase.
		if found && meta.Compacting {
			io.WriteString(h, "cmp\x01")
		}
		if found && (meta.WorkflowModeApplied != "" || meta.WorkflowModeEffective != "" || meta.WorkflowModeActive != "" || meta.WorkflowModeOverride) {
			fmt.Fprintf(h, "wm\x00%s\x00%s\x00%s\x00%t\x00%t\x00%t\x01", meta.WorkflowModeApplied, meta.WorkflowModeEffective, meta.WorkflowModeActive, meta.WorkflowModeOverride, meta.WorkflowModeStale, meta.WorkflowModeFallback)
		} else {
			io.WriteString(h, "wm\x00none\x01")
		}
	}
	if ctx.Err() != nil {
		return "", false
	}
	io.WriteString(h, r.boardAgentStamp(replyID, in.boardAgents))
	for _, id := range in.ids {
		if ctx.Err() != nil {
			return "", false
		}
		s, ok := r.index.Session(id)
		if r.tiers != nil && ok {
			r.tiers.get(s.Registration.Project, r.tierOptions, now)
		}
		present, evidence := r.adapterStamp(id, now)
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00%t\x00%t\x00%s\x01", id, ok, s.Rev, ok && s.Registration.Live(now), ok && present, evidence)
	}
	for _, pid := range in.pids {
		if ctx.Err() != nil {
			return "", false
		}
		fmt.Fprintf(h, "pid\x00%d\x00%t\x01", pid, processAlive(pid))
	}
	if ctx.Err() != nil {
		return "", false
	}
	stampWatchedSince(ctx, h, in.watch, r.foreign.filesSince())
	if ctx.Err() != nil {
		return "", false
	}
	key := replyID
	if in.contacts {
		key += "\x00contacts"
	}
	mail, contacts, ok := r.foreign.mailStamp(key, func() (string, []Contact, bool) { return r.mailStamp(ctx, replyID, in.contacts) })
	if !ok {
		return "", false
	}
	io.WriteString(h, mail)
	// A contact's lapse follows the clock and its process, so it is folded
	// every tick; a recovery needs a store read, at the next mailbox look.
	for _, c := range contacts {
		if ctx.Err() != nil {
			return "", false
		}
		fmt.Fprintf(h, "live\x00%t\x01", c.liveAt(now))
	}
	return sumHex(h), true
}

// mailStamp reads the mailbox side of replyID's refresh stamp: the session's
// mail print (MailPrintSource), since mail to a reply-id sends no wake, and,
// when the page shows contacts, the contacts as re-read now, which it also
// returns. ok is false when the page shows contacts the source cannot
// re-read.
func (r pageReader) mailStamp(ctx context.Context, replyID string, contacts bool) (string, []Contact, bool) {
	var b strings.Builder
	var list []Contact
	if src, ok := r.source.(MailPrintSource); ok {
		if s, ok := r.sessionFor(replyID); ok {
			if print, ok := src.MailPrint(s.Registration); ok {
				fmt.Fprintf(&b, "mail\x00%s\x01", print)
			}
		}
	}
	if ctx.Err() != nil {
		return "", nil, false
	}
	if contacts {
		src, ok := r.source.(ContactSource)
		if !ok {
			return "", nil, false
		}
		s, ok := r.sessionFor(replyID)
		if !ok {
			return "", nil, false
		}
		if list, ok = src.ReadContacts(s.Registration); !ok {
			return "", nil, false
		}
		for _, c := range list {
			fmt.Fprintf(&b, "%s\x00%s\x00%t\x00%s\x00%d\x01", c.Address, c.ReplyID, c.PresenceLive, c.Cwd, c.LastExchange.UnixNano())
		}
	}
	return b.String(), list, true
}

// indexStamp is the refresh stamp of the sessions index: for each listed
// session, its revision, its liveness, whether its snapshot names a present
// adapter, and whether it is inside the ended-session window, all at call
// time. Everything else the index shows comes from the session records,
// which the revision covers.
func (r pageReader) indexStamp() (string, bool) {
	if r.index == nil {
		return "", true
	}
	now := r.clock()
	h := newStampHash()
	if r.badges != nil {
		r.badgeSnapshot()
		fmt.Fprintf(h, "badges:%d/", r.badges.revision())
	}
	for s := range r.index.sessionRows() {
		if s.Unlisted || (r.miniSession != nil && r.miniSession(s.ReplyID)) {
			continue
		}
		reg := s.Registration
		present, evidence := r.adapterStamp(reg.ReplyID, now)
		fmt.Fprintf(h, "%s\x00%d\x00%t\x00%t\x00%t\x00%s\x01", reg.ReplyID, s.Rev, reg.Live(now),
			present, now.Sub(reg.LastSeen()) <= endedSessionWindow, evidence)
	}
	return sumHex(h), true
}

// history reads one page of a served session's older conversation (see
// wslive.ReadRingPage) and builds its entries as the live view builds them.
// It reads whenever the session page itself is served, adapter present or
// not; false when the daemon does not serve that reply-id.
func (r pageReader) history(replyID, before string, n int) (ConversationView, wslive.RingPage, bool, error) {
	r = r.coldReader(replyID)
	s, page, ok := r.served(replyID)
	if !ok {
		return ConversationView{}, wslive.RingPage{}, false, nil
	}
	var ring wslive.RingPage
	var err error
	if r.coldID == replyID {
		err = r.coldRead(replyID, fmt.Sprintf("history/%s/%d", before, n), &ring, func() (any, error) {
			return wslive.ReadRingPage(wslive.RingDir(r.sessionDirFor(replyID)), before, n)
		})
	} else {
		ring, err = wslive.ReadRingPage(wslive.RingDir(r.sessionDirFor(replyID)), before, n)
	}
	if err != nil {
		return ConversationView{}, wslive.RingPage{}, true, err
	}
	reg := s.Registration
	contacts := resolvedContacts(page.Contacts, reg.ReplyID)
	cv := conversation(wslive.Lead{}, ring.Records, page.MailBodies, contacts, r.lookup(), pageReplyMarkdown(reg.Project, reg.ReplyID, page), reg)
	cv.MailboxCtx.Dir = reg.Project
	splitUserEntries(cv.Entries, wsinbox.AttachmentsDir(r.inboxFor(replyID)), reg.ReplyID)
	cv.Users = countUserEntries(cv.Entries)
	attributeBoardNavigation(&cv, page.BoardTargets, page)
	return cv, ring, true, nil
}

// indexView builds the / view. It reads no session page: what it shows of
// a board (whether there is one, its open policy and check items) comes with the
// session from the index (SessionData.CountPolicy).
func (r pageReader) indexView() IndexView {
	var inputs []indexInput
	if r.index != nil {
		metaHost, _ := r.agents.(AgentSessionMetaHost)
		for s := range r.index.sessionRows() {
			if s.Unlisted || (r.miniSession != nil && r.miniSession(s.ReplyID)) {
				continue
			}
			in := indexInput{Session: s, Snapshot: r.readSnapshotWithoutObserved(s.ReplyID)}
			// Only a hosted session compacts under this daemon's runner (RAM).
			if metaHost != nil && s.Registration.Hosted {
				if meta, found := metaHost.SessionMeta(s.ReplyID); found {
					in.Compacting = meta.Compacting
				}
			}
			inputs = append(inputs, in)
		}
	}
	return buildIndexView(inputs, r.clock(), r.version)
}

func (d *Daemon) pages() pageReader {
	d.hudTiers.configure(d.harnesses)
	opts := wsconfig.Options{}
	if d.config != nil {
		opts = d.config.Options
	}
	return pageReader{streamingReplies: streamingReplyContext{cache: d.entries, generation: wsdevassets.Current().Gen}, archive: d.archive, planUsage: d.planUsage, miniSession: d.isMiniSession, tiers: &d.hudTiers, badges: &d.tierBadges, tierOptions: opts, dir: d.dir, index: d.index, source: d.source, version: d.endpoint.Version, entries: d.entryFiles, snapshots: d.snapshots, foreign: d.foreign, layout: d.layout, agents: d.agents, cardBound: d.cardBound, harnesses: d.harnesses, answerThrough: d.cachedAnswerThrough, migrationNotice: d.migrationNoticeForReply}
}

// pagesIn is pages reading in the viewer's language.
func (d *Daemon) pagesIn(lang string) pageReader {
	r := d.pages()
	r.lang = lang
	return r
}

// cachedAnswerThrough reads only the daemon's memory mirror. Readers without
// that mirror conservatively hide ambiguous marks rather than touching disk.
func (d *Daemon) cachedAnswerThrough(id string) int64 {
	d.inboxMu.Lock()
	defer d.inboxMu.Unlock()
	return d.ackChecks[id].Through
}
