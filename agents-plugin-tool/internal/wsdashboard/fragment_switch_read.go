package wsdashboard

import (
	"context"
	"fmt"
	"reflect"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// sessionSwitchReadSource mirrors sse.go sessionPageSourceModeFor's render body
// with fresh=true and boardJSON=false. Keep its fresh-render fallback in sync.
func (d *Daemon) sessionSwitchReadSource(captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, lang, theme string, timing *ServerTiming, archiveCopy ...bool) pageSource {
	return d.sessionSwitchReadSourceContext(context.Background(), captured, assets, replyID, lang, theme, timing, archiveCopy...)
}

func (d *Daemon) sessionSwitchReadSourceContext(ctx context.Context, captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, lang, theme string, timing *ServerTiming, archiveCopy ...bool) pageSource {
	pages := d.fragmentReader(replyID, lang, len(archiveCopy) > 0 && archiveCopy[0])
	src := d.switchReadSourceForReader(ctx, captured, assets, replyID, theme, timing, pages)
	if pages.coldID == "" {
		src.fragment = pages.index
	}
	return src
}

// switchReader keeps the preflight and full switch on the same fresh inputs.
func (r pageReader) switchReader(timing *ServerTiming) pageReader {
	r.freshSnapshots = true
	r.boardJSON = false
	r.timing = timing
	return r
}

func (d *Daemon) switchReadSourceForReader(ctx context.Context, captured *wsdevassets.Snapshot, assets *dashboardAssets, replyID, theme string, timing *ServerTiming, pages pageReader) pageSource {
	lang := pages.lang
	pages = pages.switchReader(timing)
	return pageSource{
		requestCtx: ctx,
		timing:     timing,
		key:        pageKey{replyID: replyID, lang: lang, theme: theme, boardJSON: false},
		render: func(previous *liveRender) pageRender {
			snap := captured
			if snap == nil {
				snap = wsdevassets.Current()
			}
			pages := pages.forFragmentRead(replyID)
			pages.streamingReplies.generation = snap.Gen
			pages.streamingReplies.theme = theme
			view, inputs, reads, ok, err := pages.readSessionWithContext(ctx, replyID, nil, true, true)
			if err != nil || !ok {
				return pageRender{deps: []string{replyID}, err: err}
			}
			view.Lang, view.Theme = lang, theme
			view.Git = d.git.badge(view.Project)
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			reuse := previous != nil && inputs.equal(previous.prev.inputs) && switchReadsEqual(view, reads, previous.prev)
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			if reuse {
				return previous.prev
			}
			d.stats.SessionRenders.Add(1)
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
			}
			pr := pageRender{ok: true, deps: deps, inputs: inputs, reads: reads}
			pr.view = &view
			// The snapshot's repo figures come from the session's ws-mcp;
			// the handle reads again when they changed (follow).
			if view.Band.Repo != nil {
				d.git.follow(view.Project, replyID, *view.Band.Repo)
			}
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			a := assets
			if a == nil {
				a, err = loadDashboardAssetsFor(snap)
			}
			var regions regionSet
			var board *boardTopics
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			if err == nil {
				cache := pages.entryCacheFor(replyID, d.entries)
				if err := ctx.Err(); err != nil {
					return pageRender{err: err}
				}
				regions, board, err = renderSessionRegionsWithAssets(a, view, cache, timing)
			}
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			if err != nil {
				recordLiveBuildError(snap, err)
				pr.assetErr = err
				fmt.Fprintf(d.log, "dashboard: render session %s: %v\n", replyID, err)
				return pr
			}
			pr.regions = regions
			started := timing.Start()
			defer timing.End("split", started, "")
			pr.tree = splitTreeRows(string(regions[regionTree].HTML))
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			pr.entries = splitEntryRows(string(regions[regionEntries].HTML))
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			pr.panels = splitPanelRows(string(regions[regionPanels].HTML))
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			pr.boardJSON = view.BoardProjection
			pr.board = board
			if pr.board == nil && pr.boardJSON == nil {
				pr.board = splitBoardTopics(string(regions[regionBoard].HTML))
			}
			if err := ctx.Err(); err != nil {
				return pageRender{err: err}
			}
			return pr
		},
		stamp: func(in refreshInputs) (string, bool) { return pages.sessionStampContext(ctx, replyID, in) },
	}
}

// switchReadsEqual compares the complete fresh inputs, excluding only the
// BoardUnits theme cache: its immutable source regions determine its output.
// PageContent's resolver interfaces/functions and BoardProjection can hide
// lazy state not identified by these inputs. Refuse reuse when present rather
// than treating function identity or a projection revision as semantic equality.
// Production sessions without a board have none of these opaque fields.
func switchReadsEqual(view SessionView, reads *sessionReads, prev pageRender) bool {
	old, ok := prev.reads.(*sessionReads)
	if !ok || old == nil || reads == nil || prev.view == nil {
		return false
	}
	opaque := func(r *sessionReads) bool {
		return r.page.BoardTargets != nil || r.page.ResolveReferences != nil || r.page.SystemEntries != nil || r.page.BoardProjection != nil
	}
	if opaque(reads) || opaque(old) || view.BoardProjection != nil || prev.view.BoardProjection != nil {
		return false
	}
	// Source regions are immutable; never inspect the concurrently populated cache.
	unitsEqual := func(a, b *BoardUnits) bool {
		if a == nil || b == nil {
			return a == b
		}
		return reflect.DeepEqual(a.regions, b.regions)
	}
	if !unitsEqual(view.BoardUnits, prev.view.BoardUnits) || !unitsEqual(reads.page.BoardUnits, old.page.BoardUnits) {
		return false
	}
	v, before := view, *prev.view
	v.BoardUnits, before.BoardUnits = nil, nil
	// conversation() installs replyMarkdown's closure on every fresh build.
	// With lazy reference resolvers excluded above, its captures are exactly
	// Project, ReplyID and page.References, all compared below. Function identity
	// changes on every read; only presence is meaningful here.
	if (v.Conversation.markdown == nil) != (before.Conversation.markdown == nil) {
		return false
	}
	v.Conversation.markdown, before.Conversation.markdown = nil, nil
	r, prior := *reads, *old
	r.page.BoardUnits, prior.page.BoardUnits = nil, nil
	return reflect.DeepEqual(v, before) && reflect.DeepEqual(r, prior)
}
