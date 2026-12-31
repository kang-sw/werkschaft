// Conversation and index views project their records for pages.

package wsdashboard

import (
	"html/template"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// replyRender renders lead replies as markdown: finished a reply entry,
// streaming the reply still streaming.
type replyRender struct {
	finished  func(string, string, string, string) template.HTML
	streaming func(string, string) template.HTML
}

// replyMarkdown renders lead replies under the served page's link rule
// (servedTargets): a file target is an action link for the page's link
// menu, and an image inside root is the image route's URL. A finished
// reply's inline HTML is kept through the reply sanitizer under the same
// rule (wswhiteboard.TextTargets.HTML) and its mermaid fences are drawn by
// the page; the streaming reply shows raw HTML as text and keeps mermaid
// fences code blocks, since it re-renders every tick and a half-closed tag
// would shake the layout and a diagram would redraw with it.
func replyMarkdown(root, replyID string, references ...wswhiteboard.ReferenceLookup) replyRender {
	targets := servedTargets(root, replyID)
	if len(references) > 0 {
		targets.References = references[0]
	}
	return replyRenderUnder(targets)
}

// replyRenderUnder is replyMarkdown under the link rule targets.
func replyRenderUnder(targets wswhiteboard.TextTargets) replyRender {
	streaming, finished := targets, targets
	finished.Mermaid = true
	finished.HTML = true
	return replyRender{
		finished: func(s, salt, viewKey, lang string) template.HTML {
			t := finished
			t.Salt, t.ViewKey, t.Lang = salt, viewKey, lang
			return wswhiteboard.RenderText(s, t)
		},
		streaming: func(s, salt string) template.HTML {
			t := streaming
			t.Salt = salt
			return wswhiteboard.RenderText(s, t)
		},
	}
}

// conversation turns the ring into the page's stream: each mail line gets
// its body while the mailbox history still holds it and a link to its peer's
// page when this daemon serves the peer. A lead reply's markdown is left to
// the entry render (renderEntries), which caches it.
func conversation(lead wslive.Lead, ring []wslive.RingRecord, bodies map[string]string, contacts []Contact, lookup sessionLookup, render replyRender, self Registration) ConversationView {
	byAddress := map[string]string{}
	for _, c := range contacts {
		if c.ReplyID != "" {
			byAddress[c.Address] = c.ReplyID
		}
	}
	cv := ConversationView{Reply: lead.Reply, Phase: lead.Phase, Permission: lead.Permission, Summary: liveSummary(lead.ReasoningSummary), markdown: render.finished}
	if lead.Reply != nil {
		for i, segment := range wswhiteboard.SplitReplySegmentsStreaming(lead.Reply.Text) {
			cv.ReplySegments = append(cv.ReplySegments, render.streaming(segment, "live:"+strconv.Itoa(i)))
		}
	}
	_, cv.Running, cv.Generating = splitBatches(lead.Batches)
	cv.ToolGap = lead.ToolGap
	var toolBytes, replyBytes int64
	var liveAnchors map[string]string

	for _, r := range ring {
		atRFC := ""
		if !r.At.IsZero() {
			atRFC = r.At.UTC().Format(time.RFC3339Nano)
		}
		e := ConvEntry{RingEntry: r.RingEntry, Key: r.Name, At: r.At.UnixMilli(), AtRFC: atRFC}
		switch r.Kind {
		case wslive.RingUser:
			cv.Users++
		case wslive.RingWake:
			if r.Cause == "background_exit" {
				ev, at, ok := parseExecNoticeWithAt(r.Text)
				if !ok {
					ev, at, ok = parseDeliveredAlert(r.RingEntry)
				}
				if ok {
					e.ExecNotice = ev
					if at != "" {
						e.EnvelopeAt = at
					}
				}
			}
		case wslive.RingMail:
			cv.Mails++
			if r.HistoryKey != "" {
				e.Body, e.HasBody = bodies[r.HistoryKey]
			}
			rid := byAddress[r.Peer]
			if rid == "" && hasReplyIDPrefix(r.Peer) {
				rid = r.Peer[len(wsmailbox.ReplyIDPrefix):]
			}
			// A sent note describes this session, so only a known lead on
			// the other side can make that exchange peer mail.
			e.suppressPeerLeadBadge = self.Agent || self.ParentReplyID != "" || (rid != "" && rid == self.ReplyID)
			if rid != "" {
				if s, ok := lookup.get(rid); ok {
					e.PeerReplyID, e.PeerLinked = rid, true
					e.suppressPeerLeadBadge = e.suppressPeerLeadBadge || s.Agent || s.ParentReplyID != ""
					if hasReplyIDPrefix(r.Peer) {
						e.PeerLabel = s.Label
					}
				}
			}
			e.suppressPeerLeadBadge = e.suppressPeerLeadBadge || (r.Direction == wslive.MailSent && !e.PeerLinked)
		}

		switch r.Kind {
		case wslive.RingTools:
			liveAnchors = doAnchors(r.Tools, e.Key, liveAnchors)
			if r.Tools != nil {
				toolBytes += int64(max(r.Tools.InBytes, 0)) + int64(max(r.Tools.OutBytes, 0))
			}
		case wslive.RingReply:
			replyBytes += int64(len(r.Text))
		case wslive.RingTurn:
			if r.DurationMs > 0 && !r.At.IsZero() {
				// At is the reserved append stamp, so this is an estimated start.
				e.TurnStartRFC = r.At.Add(-time.Duration(r.DurationMs) * time.Millisecond).UTC().Format(time.RFC3339Nano)
			}
			e.TurnTok = r.AddedTokens
			if e.TurnTok <= 0 {
				e.TurnTok = estTurnTokens(toolBytes, replyBytes)
				e.TurnTokEst = e.TurnTok > 0
			}
			toolBytes, replyBytes, liveAnchors = 0, 0, nil
		}
		cv.Entries = append(cv.Entries, e)
	}
	projectDoFragments(cv.Entries)
	linkMailWakes(cv.Entries, self.ReplyID)
	collapseBoardNudges(cv.Entries)
	linkWhiteboardContinuations(cv.Entries)
	// Only in-flight calls belong in the live block; idle snapshots stay hidden.
	if leadTurnRunning(lead) && lead.ToolGap != nil && lead.ToolGap.Calls > 0 {
		ctx := makeAuditToolsCtx("", 0, "", lead.ToolGap, doAnchors(lead.ToolGap, "live", liveAnchors))
		ctx.live = true
		if cv.Running != nil {
			ctx.runningAt = cv.Running.StartedAt
		}
		cv.LiveTools = &ctx
	}
	return cv
}

// IndexView is what / renders.
type IndexView struct {
	// Lang, LangPref, and Theme are SessionView's.
	Lang, LangPref, Theme string
	Version               string
	Projects              []ProjectGroup
	// Live and Busy count the live sessions and those not idle.
	Live, Busy int
}

// ProjectGroup is one project root's sessions on /.
type ProjectGroup struct {
	Name, Path string
	// Sessions are live sessions and recent inactive sessions; Ended holds
	// recent deletions. HiddenEnded counts older inactive or deleted sessions.
	Sessions    []IndexRow
	Ended       []IndexRow
	HiddenEnded int
}

// IndexRow is one session on /.
type IndexRow struct {
	ReplyID string
	// Label is the session's display label, shown in place of ReplyID;
	// empty when it has none.
	Label     string
	Harness   string
	Live      bool
	Lifecycle SessionLifecycle
	// Adapter, Phase, and Tool come from a live snapshot; Phase is empty
	// without an adapter.
	Adapter       bool
	Phase         string
	Tool          string
	RunningAgents int
	HasBoard      bool
	CountPolicy   int
	// LastSeen is the registration's latest stamp (epoch ms).
	LastSeen int64
	// Hosted, Approval, and Compacting are the rail row's (RailRow); Exit
	// is nil while Compacting.
	Hosted     bool
	Exit       *HostExit
	Approval   *ApprovalWait
	Compacting bool
}

// indexInput is one indexed session with what / shows of it. Compacting is
// the runner's in-memory compaction state (AgentSessionMeta.Compacting).
type indexInput struct {
	Session    Session
	Snapshot   *wslive.Snapshot
	Compacting bool
}

// buildIndexView groups sessions by project. Inactive registrations are
// listed only while they were last seen within endedSessionWindow.
func buildIndexView(sessions []indexInput, now time.Time, version string) IndexView {
	view := IndexView{Version: version}
	byProject := map[string]*ProjectGroup{}
	var order []string
	for _, in := range sessions {
		reg := in.Session.Registration
		group, ok := byProject[reg.Project]
		if !ok {
			group = &ProjectGroup{Name: filepath.Base(reg.Project), Path: reg.Project}
			byProject[reg.Project] = group
			order = append(order, reg.Project)
		}
		row := IndexRow{
			ReplyID:     reg.ReplyID,
			Label:       in.Session.Label,
			Harness:     reg.Harness,
			Live:        reg.Live(now),
			Lifecycle:   DeriveSessionLifecycle(reg, in.Session.Hidden, now),
			HasBoard:    in.Session.HasBoard,
			CountPolicy: in.Session.CountPolicy,
			LastSeen:    reg.LastSeen().UnixMilli(),
			Hosted:      reg.Hosted,
		}
		row.Compacting = sessionCompacting(reg, row.Lifecycle, row.Live, in.Compacting)
		if !row.Compacting {
			row.Exit = hostExit(reg)
		}
		if row.Exit == nil && adapterPresent(in.Snapshot, now) {
			row.Adapter = true
			if row.Live {
				row.Approval = approvalWait(reg, in.Snapshot)
			}
			row.Phase = in.Snapshot.Lead.Phase
			if row.Phase == "" {
				row.Phase = wslive.PhaseIdle
			}
			if _, running, generating := splitBatches(in.Snapshot.Lead.Batches); running != nil {
				row.Tool = running.ToolName
			} else if generating != nil {
				row.Tool = generating.ToolName
			}
			if p := in.Snapshot.Lead.Permission; p != nil {
				row.Tool = p.ToolName
			}
			for _, a := range in.Snapshot.Agents {
				if activeChild(a) {
					row.RunningAgents++
				}
			}
		}
		switch {
		case row.Live:
			group.Sessions = append(group.Sessions, row)
			view.Live++
			if row.Compacting || (row.Adapter && row.Phase != wslive.PhaseIdle) {
				view.Busy++
			}
		case now.Sub(reg.LastSeen()) <= endedSessionWindow:
			if row.Lifecycle == SessionPendingDeletion {
				group.Ended = append(group.Ended, row)
			} else {
				group.Sessions = append(group.Sessions, row)
			}
		default:
			group.HiddenEnded++
		}
	}
	sort.Strings(order)
	for _, path := range order {
		group := byProject[path]
		newest := func(list []IndexRow) {
			sort.SliceStable(list, func(i, j int) bool { return list[i].LastSeen > list[j].LastSeen })
		}
		newest(group.Sessions)
		newest(group.Ended)
		if len(group.Sessions) == 0 && len(group.Ended) == 0 {
			continue // only long-ended sessions: the project leaves /
		}
		view.Projects = append(view.Projects, *group)
	}
	return view
}
