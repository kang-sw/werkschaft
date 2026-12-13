package wsdashboard

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The header model resolves observed > reported > configured and only reads:
// a display fallback never becomes (or overwrites) the observation.
func TestHoverModelPrecedenceNeverWritesObserved(t *testing.T) {
	snap := &wslive.Snapshot{Host: &wslive.Host{ReportedModel: "acp-model"}}
	if m, src, eff, cfg := hoverModel(snap, "record-model", "medium"); m != "acp-model" || src != ModelReported || eff != "medium" || !cfg {
		t.Fatalf("reported = %q %q %q %v", m, src, eff, cfg)
	}
	if snap.Lead.Observed != nil {
		t.Fatal("display fallback wrote an observation")
	}
	obs := &wslive.ObservedModel{Current: wslive.ModelObservation{Model: "physical", Effort: "low", Source: "pi.assistant"}}
	snap.Lead.Observed = obs
	if m, src, eff, cfg := hoverModel(snap, "record-model", "medium"); m != "physical" || src != ModelObserved || eff != "low" || cfg {
		t.Fatalf("observed = %q %q %q %v", m, src, eff, cfg)
	}
	if obs.Current.Model != "physical" || obs.Current.Effort != "low" {
		t.Fatalf("observation mutated: %+v", obs.Current)
	}
	snap.Lead.Observed, snap.Host = nil, &wslive.Host{ReportedModel: "  "}
	if m, src, _, _ := hoverModel(snap, "record-model", ""); m != "record-model" || src != ModelConfigured {
		t.Fatalf("configured = %q %q", m, src)
	}
	if m, src, eff, _ := hoverModel(nil, "", ""); m != "" || src != "" || eff != "" {
		t.Fatalf("nothing known = %q %q %q", m, src, eff)
	}
}

func TestHoverActivityPriority(t *testing.T) {
	child := wslive.Agent{ID: "c1", Label: "reviewer", Status: wslive.StatusRunning, StartedAt: 5}
	grand := wslive.Agent{ID: "g1", ParentID: "c1", Label: "nested", Status: wslive.StatusRunning, StartedAt: 9}
	running := wslive.BatchView{Running: &wslive.RunningView{ToolName: "Bash", ArgsPreview: "go\n  test", StartedAt: 7, OthersRunning: 2}}
	for _, tc := range []struct {
		name string
		lead wslive.Lead
		ag   []wslive.Agent
		exec int
		want railActivity
	}{
		{"permission wins", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhasePermission, Permission: &wslive.Permission{ToolName: "Edit", ArgsPreview: "a.go", StartedAt: 3}, Batches: []wslive.BatchView{running}}}, []wslive.Agent{child}, 2,
			railActivity{Kind: ActPerm, Name: "Edit", Detail: "a.go", Since: 3}},
		{"running tool over child and exec", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool, Batches: []wslive.BatchView{running}}}, []wslive.Agent{child}, 2,
			railActivity{Kind: ActTool, Name: "Bash", Detail: "go test", More: 2, Since: 7}},
		{"tool call being written", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying, Batches: []wslive.BatchView{{Generating: &wslive.GeneratingView{Kind: "tool", ToolName: "Read", PhaseStartedAt: 4}}}}}, []wslive.Agent{child}, 0,
			railActivity{Kind: ActToolPrep, Name: "Read", Since: 4}},
		{"level-one child over exec", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}, []wslive.Agent{child, grand}, 1,
			railActivity{Kind: ActChild, Name: "reviewer", Since: 5}},
		{"own exec over reply", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "x", StartedAt: 8}}, nil, 3,
			railActivity{Kind: ActExec, Count: 3}},
		{"streaming reply", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "x", StartedAt: 8}}, nil, 0,
			railActivity{Kind: ActReply, Since: 8}},
		{"in-flight summary without running metadata never names a tool", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool, PhaseStartedAt: 2}, ToolGap: &wslive.ToolSummary{Calls: 5, Tools: []wslive.ToolTally{{Name: "Read", Calls: 3}}}}, nil, 0,
			railActivity{Kind: ActTool, Since: 2}},
		{"permission without details", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhasePermission}}, nil, 0,
			railActivity{Kind: ActPerm}},
		{"several running children", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}, []wslive.Agent{child, {ID: "c2", Label: "tester", Status: wslive.StatusRunning, StartedAt: 6}}, 0,
			railActivity{Kind: ActChild, Name: "tester", More: 1, Since: 6}},
		{"thinking", wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking, PhaseStartedAt: 6}}, nil, 0,
			railActivity{Kind: ActThinking, Since: 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := hoverActivity(&wslive.Snapshot{Lead: tc.lead, Agents: tc.ag}, tc.exec)
			if got == nil || *got != tc.want {
				t.Fatalf("activity = %+v, want %+v", got, tc.want)
			}
		})
	}
	idle := &wslive.Snapshot{Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle, Caption: "stale caption"}}, Agents: []wslive.Agent{{ID: "d", Status: wslive.StatusDone}}}
	if got := hoverActivity(idle, 0); got != nil {
		t.Fatalf("idle session invents activity: %+v", got)
	}
}

// An idle session with nothing to show renders the header and footer only:
// no context, metrics, activity, or exchange section.
func TestSessionHoverHidesEmptySections(t *testing.T) {
	now := testNow
	reg := Registration{ReplyID: "quiet", Harness: "claude", RegisteredAt: stampFor(now.Add(-time.Hour)), HeartbeatAt: stampFor(now)}
	snap := &wslive.Snapshot{Adapter: "claude", HeartbeatMs: 30000, UpdatedAt: now.UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle, Caption: "never shown"}}}
	row := railRow(railInput{Session: Session{Registration: reg, Label: "조용한 세션"}, Snapshot: snap}, true, now)
	html := renderNamed(t, "session-hover", row)
	contains(t, "idle header", html, `class="rhc-title">조용한 세션`, `class="rhc-pill wait"`, `class="rhc-foot"`)
	for _, absent := range []string{"rhc-ctx", "rhc-metrics", "rhc-act", "rhc-xchg", "rhc-block", "rhc-model", "never shown", "rhc-ref"} {
		if strings.Contains(html, absent) {
			t.Errorf("empty section %q rendered: %s", absent, html)
		}
	}

	// A ws approval wait shows the approval pill like a harness permission.
	row.Approval = &ApprovalWait{Tool: "mcp__ws__tracker_update"}
	contains(t, "approval pill", renderNamed(t, "session-hover", row), `class="rhc-pill perm"`)

	// Nothing for the footer to say: no footer row at all.
	bare := railRow(railInput{Session: Session{Registration: Registration{ReplyID: "bare", Harness: "claude"}}}, true, now)
	if html := renderNamed(t, "session-hover", bare); strings.Contains(html, "rhc-foot") {
		t.Errorf("an empty footer rendered: %s", html)
	}

	// The exchange shows the user message and the reply answering it; a
	// reply older than the user message is not shown as its answer.
	row = railRow(railInput{Session: Session{Registration: reg}, Snapshot: snap, Message: railMessage{UserText: "질문", AgentText: "old answer", AgentBeforeUser: true}}, true, now)
	html = renderNamed(t, "session-hover", row)
	contains(t, "user only", html, `class="rhc-txt c2">질문`)
	if strings.Contains(html, "old answer") {
		t.Errorf("an older reply was shown as the answer: %s", html)
	}

	// While replying, the streaming reply replaces the ring's and is marked live.
	snap.Lead.Phase, snap.Lead.Reply = wslive.PhaseReplying, &wslive.Reply{Text: "<ws:split/>\nwriting\n now", StartedAt: now.UnixMilli()}
	row = railRow(railInput{Session: Session{Registration: reg}, Snapshot: snap, Message: railMessage{UserText: "질문", AgentText: "old answer"}}, true, now)
	if !row.Hover.Streaming || row.Hover.AgentMsg != "writing now" {
		t.Fatalf("streaming exchange = %+v", row.Hover)
	}
	contains(t, "streaming", renderNamed(t, "session-hover", row), `class="rhc-live"`, `class="rhc-txt c3">writing now`, "Writing a reply")
}

// A long streaming reply is cut to a bounded, rune-safe prefix before the
// snippet is built, so a render never scans the whole reply.
func TestReplyHeadBoundsStreamingReply(t *testing.T) {
	long := strings.Repeat("가나다 ", 20000)
	head := replyHead(long)
	if len(head) > 8*hoverMessageRunes || !utf8.ValidString(head) || !strings.HasPrefix(long, head) {
		t.Fatalf("replyHead = %d bytes, valid %v", len(head), utf8.ValidString(head))
	}
	if replyHead("short") != "short" {
		t.Fatal("a short reply was cut")
	}
}

func TestRailMessagesKeepUserAndAgentSides(t *testing.T) {
	dir := wslive.RingDir(t.TempDir())
	if err := wslive.AppendRing(dir, []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "do the\nthing"},
		{Kind: wslive.RingReply, Text: "done it"},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:x", Title: "mail"},
	}); err != nil {
		t.Fatal(err)
	}
	c := newRailMessages()
	got := c.last("s", 1, dir)
	if got.UserText != "do the thing" || got.AgentText != "done it" || got.AgentBeforeUser || got.Text != "done it" || got.User {
		t.Fatalf("exchange = %+v", got)
	}
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "next"}}); err != nil {
		t.Fatal(err)
	}
	got = c.last("s", 2, dir)
	if got.UserText != "next" || got.AgentText != "done it" || !got.AgentBeforeUser || !got.User {
		t.Fatalf("newer user message = %+v", got)
	}
}

func TestSessionHoverOpenAsks(t *testing.T) {
	for _, tc := range []struct{ asks, children int }{{0, 0}, {0, 2}, {3, 0}, {3, 2}} {
		row := railRow(railInput{Session: Session{CountPolicy: tc.asks}}, true, testNow)
		row.Hover.Children = tc.children
		html := renderNamed(t, "session-hover", row)
		if row.Hover.OpenAsks != tc.asks || strings.Contains(html, `class="rhc-metric asks"`) != (tc.asks > 0) {
			t.Fatalf("asks=%d children=%d: %s", tc.asks, tc.children, html)
		}
		if tc.asks > 0 {
			contains(t, "open asks", html, `class="rhc-metrics"`, `<b>3</b>`)
		}
		if tc.asks > 0 && tc.children > 0 && strings.Index(html, `rhc-metric sub`) > strings.Index(html, `rhc-metric asks`) {
			t.Fatal("asks precede children")
		}
	}
	st := &wswhiteboard.State{Items: []wswhiteboard.Item{
		{ID: 1, Class: wswhiteboard.ClassPolicy, Status: wswhiteboard.StatusOpen},
		{ID: 2, Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusOpen},
	}}
	for _, held := range [][]int{nil, {1}, {1, 2}} {
		count := st.OpenAskCountExcluding(held)
		row := railRow(railInput{Session: Session{CountPolicy: count}}, true, testNow)
		if row.Hover.OpenAsks != 2-len(held) {
			t.Fatalf("held=%v hover=%+v", held, row.Hover)
		}
	}
}
