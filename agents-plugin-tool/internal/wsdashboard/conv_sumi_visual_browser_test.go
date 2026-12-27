//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type sumiVisualAgentHost struct{ stubWhiteboardAgentHost }

func (*sumiVisualAgentHost) Start(func(string, string)) {}
func (*sumiVisualAgentHost) InboxChanged(string)        {}
func (*sumiVisualAgentHost) Close()                     {}
func (h *sumiVisualAgentHost) SessionMeta(id string) (AgentSessionMeta, bool) {
	if id != "sumivisual" {
		return AgentSessionMeta{}, false
	}
	m, _ := h.stubWhiteboardAgentHost.SessionMeta(id)
	return AgentSessionMeta{
		WhiteboardOnly:    m.WhiteboardOnly,
		WhiteboardOnlyRev: m.WhiteboardOnlyRev,
		Hosted:            true,
		HasProcess:        true,
		SafeStop:          true,
		Model:             "claude-sonnet-4-6",
		Effort:            "high",
	}, true
}
func (*sumiVisualAgentHost) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"backend":"claude","status":"running","can_control":true,"process":true}`))
	})
}

func TestConvSumiVisualBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	dir := t.TempDir()
	project := t.TempDir()
	now := time.Now()
	if err := WriteRegistration(dir, Registration{
		ReplyID:      "sumivisual",
		Project:      project,
		Harness:      "claude",
		Hosted:       true,
		Agent:        true,
		RegisteredAt: now.Add(-10 * time.Minute).UTC().Format(time.RFC3339Nano),
		HeartbeatAt:  now.UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	wbState := &wswhiteboard.State{}
	wbRes, problems := wswhiteboard.Apply(wbState, `<wb:topic name="sumi-rework" label="Chat Panel Sumi Rework">
<wb:panel recap="Five-tier ink hierarchy and eight live-UI fixes locked"><p>Tier 1 whiteboard cards lead the stream, Tier 2 bubbles carry conversation prose, and Tier 3 traces recede into graphite.</p></wb:panel>
<wb:log>Verified chronological stream order and timestamp chrome alignment across desktop and 360px compact panes.</wb:log>
<wb:add class="policy"><wb:title>Confirm default wash intensity for Sumi dark stage</wb:title><wb:option>Subtle wash (default)</wb:option><wb:option>Vivid wash</wb:option></wb:add>
</wb:topic>`, wswhiteboard.Env{Now: now})
	if len(problems) != 0 {
		t.Fatalf("whiteboard apply problems: %v", problems)
	}
	wbEntry, ok := wslive.NewWhiteboardEffects(wbRes.Effects)
	if !ok {
		t.Fatalf("NewWhiteboardEffects returned false")
	}

	src := newPageFake()
	src.setPage("sumivisual", PageContent{
		HasBoard: true,
		Seq:      5,
		Board:    boardRegions(t, "Sumi visual verification board"),
		MailBodies: map[string]string{
			"m-send-1":    "Dispatching focused visual verification pass for Sumi tiers.",
			"m-recv-1":    "Completed geometry inspection; all five tiers aligned.",
			"m-align-tok": "Mail payload with token delta for right-column alignment verification.",
		},
	})

	longArgs := "agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css — verifying strict single-line truncation priority so the tool name stays whole while long arguments ellipsize smoothly across both desktop and 360px compact viewports"
	ringEntries := []wslive.RingEntry{
		// Turn 1: full Sumi showcase — user, tools (long args, spawn, solo ws/do, parented ws/do, unparented ws/do + mail flush continuation), wake, WB card, lead reply, normal exact-token footer.
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Apply the Sumi five-tier visual rework and verify every live-UI alignment invariant."},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 8, DurationMs: 1420, InBytes: 1800, OutBytes: 5400,
			Batches: []wslive.ToolBatch{{
				Calls: 8, DurationMs: 1420,
				CallArgs: []wslive.ToolCallArgs{
					{ID: "call-long-1", Name: "Read", ArgsPreview: longArgs, InBytes: 320, OutBytes: 1200},
					{ID: "call-spawn-1", Name: "ws/agent.spawn_playbook", ArgsPreview: "delegate-implementer · visual-verifier", InBytes: 240, OutBytes: 420},
					{ID: "call-do-solo", Name: "ws/do", ArgsPreview: "solo script with no nested children", InBytes: 180, OutBytes: 260},
					{ID: "call-do-outer", Name: "ws/do", ArgsPreview: "inspect CSS contracts and capture geometry", InBytes: 260, OutBytes: 640},
					{ID: "do-10-1", ParentID: "call-do-outer", Name: "ws/fs.read", ArgsPreview: "dashboard-audit-rows.css (parented inner call with long descriptive path to check indentation truncation)", InBytes: 180, OutBytes: 900},
					{ID: "do-10-2", ParentID: "call-do-outer", Name: "ws/mailbox.send", ArgsPreview: "peer@lead · parented nested send", InBytes: 140, OutBytes: 180},
					{ID: "do-20-1", Name: "ws/git.status", ArgsPreview: "unparented do batch step 1 before mail flush", InBytes: 220, OutBytes: 720},
					{ID: "call-fail-1", Name: "Bash", ArgsPreview: "go test -run TestTransientFailure ./internal/wsdashboard/", Failed: true, InBytes: 260, OutBytes: 1080},
				},
			}},
		}},
		{Kind: wslive.RingMail, Direction: wslive.MailSent, Peer: "verifier@worktree", Title: "Check Sumi alignment across desktop and compact", HistoryKey: "m-send-1", BodyBytes: 240},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "verifier@worktree", Title: "All five Sumi tiers verified cleanly", HistoryKey: "m-recv-1", BodyBytes: 310},
		// Continuation of unparented ws/do group do-20 across the mail flush:
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 210, InBytes: 180, OutBytes: 420,
			Batches: []wslive.ToolBatch{{
				Calls: 1, DurationMs: 210,
				CallArgs: []wslive.ToolCallArgs{
					{ID: "do-20-2", Name: "ws/git.diff", ArgsPreview: "unparented do batch step 2 continued after mail flush", InBytes: 180, OutBytes: 420},
				},
			}},
		}},
		{Kind: wslive.RingWake, Cause: "subagent_done", Source: "visual-verifier", Text: "Subagent finished checking Sumi hierarchy and reported clean geometry."},
		wbEntry,
		{Kind: wslive.RingReply, Text: "Sumi five-tier styling is applied across the stream. Whiteboard updates stay at Tier 1, dialogue bubbles anchor Tier 2, and spawn, mail, and routine tool rows step cleanly down Tier 3."},
		{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 9, DurationMs: 4200, AddedTokens: 2840, Reason: "completed"},

		// Compaction divider between turns:
		{Kind: wslive.RingCompact, Trigger: "auto"},

		// Turn 2: zero-tool turn with estimated tokens:
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Confirm zero-tool turns still show the whisper-quiet micro-footer."},
		{Kind: wslive.RingReply, Text: "Confirmed — zero-tool turns emit the same single-line whisper-quiet footer with estimated token counts when exact usage is absent."},
		{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 0, DurationMs: 650, Reason: "completed"},

		// Turn 3: failed turn with reasoning summary + estimated tokens:
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Verify failed turn micro-footer and reasoning summary styling."},
		{Kind: wslive.RingReply, Text: "Captured failed turn state for visual inspection."},
		{
			Kind:       wslive.RingTurn,
			Origin:     wslive.OriginWhiteboard,
			Done:       1,
			Failed:     1,
			DurationMs: 1100,
			Reason:     "failed",
			SummaryHistory: &wslive.SummaryHistory{
				V:      1,
				Commit: strings.Repeat("a", 64),
				Requests: []wslive.SummaryAttempt{{
					Request: 1, Attempt: 1, Provider: "anthropic", API: "messages", Model: "claude-sonnet-4-6", Status: wslive.SummaryComplete,
					Parts: []wslive.SummaryPart{{Text: "Checked failed micro-footer contrast against Sumi stage.", Status: wslive.SummaryComplete, ObservedBytes: 54, RetainedBytes: 54}},
				}},
			},
		},

		// Active Turn 4 (no RingTurn): interleaved tool/thinking/mail chain with
		// and without token deltas so right-column X-alignment, empty .au-tok
		// placeholders, and standalone KindThinking .au-hid styling can be verified.
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Verify right-column timestamp alignment and compact chain density across tool, thinking, and mail rows."},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 180, InBytes: 200, OutBytes: 600,
			Batches: []wslive.ToolBatch{{
				Calls: 1, DurationMs: 180,
				CallArgs: []wslive.ToolCallArgs{
					{ID: "call-align-tok", Name: "Read", ArgsPreview: "agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css — tool row with duration and token delta for right-column axis check", InBytes: 200, OutBytes: 600},
				},
			}},
		}},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 140,
			Batches: []wslive.ToolBatch{{
				Calls: 1, DurationMs: 140,
				CallArgs: []wslive.ToolCallArgs{
					{ID: "call-align-notok", Name: "Grep", ArgsPreview: "agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.css — tok-less tool row verifying invisible spacer width and preview ellipsizing", InBytes: 0, OutBytes: 0},
				},
			}},
		}},
		{Kind: wslive.RingMail, Direction: wslive.MailSent, Peer: "worker@align", Title: "Mail row with token delta verifying shared right-column timestamp axis across desktop and compact", HistoryKey: "m-align-tok", BodyBytes: 320},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "worker@align", Title: "Tok-less mail row verifying empty placeholder alignment and preview truncation across desktop and compact", BodyBytes: 0},
	}

	if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, "sumivisual")), ringEntries); err != nil {
		t.Fatal(err)
	}
	records, err := wslive.ReadRing(wslive.RingDir(SessionDir(dir, "sumivisual")))
	if err != nil {
		t.Fatal(err)
	}
	var thinkAt time.Time
	for _, rec := range records {
		if rec.Kind == wslive.RingTools && rec.Tools != nil {
			for _, b := range rec.Tools.Batches {
				for _, c := range b.CallArgs {
					if c.ID == "call-align-notok" {
						thinkAt = rec.At
					}
				}
			}
		}
	}
	if thinkAt.IsZero() {
		t.Fatal("failed to locate call-align-notok timestamp in ring")
	}
	fx := &fixtureAudit{}
	fx.set("sumivisual", wsauditstore.View{
		Events: []wsaudit.Envelope{{
			V:       1,
			ID:      "sumi-thinking-1",
			Seq:     1,
			Session: "sumivisual",
			At:      thinkAt,
			Harness: "claude",
			Kind:    wsaudit.KindThinking,
			Subkind: "reasoning",
			Out:     "Checking standalone thinking row right-column alignment, muted opacity, and compact vertical density beside tool and mail rows.",
		}},
	})
	writeSnapshot(t, dir, "sumivisual", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "claude",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   3600000,
		Lead: wslive.Lead{
			Activity: wslive.Activity{Phase: wslive.PhaseIdle},
		},
	})

	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		seedPostCutoverFloor(t, o)
		o.noGitBadge = true
		o.Home = t.TempDir()
		o.auditRead = fx
		o.Agents = &sumiVisualAgentHost{stubWhiteboardAgentHost: stubWhiteboardAgentHost{
			project: project, meta: map[string]AgentSessionMeta{"sumivisual": {Hosted: true}},
		}}
	})
	waitFor(t, "sumivisual indexed", func() bool {
		_, ok := d.Index().Session("sumivisual")
		return d.Index().Loaded() && ok
	})

	base := endpointURL(d.Endpoint(), "")
	shotsDir := os.Getenv("CONV_SUMI_SHOTS")
	mockupPath, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261212", "chat-panel-rework-tones", "index.html"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/conv-sumi-visual.browser.cjs", base, shotsDir, mockupPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("conv-sumi-visual browser check failed: %v\n%s", err, out)
	}
	t.Log(string(out))
}
