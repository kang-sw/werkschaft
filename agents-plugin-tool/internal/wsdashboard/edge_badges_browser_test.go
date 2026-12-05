package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func buildEdgeBadgesBrowserHTML(t *testing.T, saved bool) string {
	t.Helper()
	now := testNow
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	snap := liveSnap(now, lead)
	snap.Agents = []wslive.Agent{
		{ID: "ag-claude", ReplyID: "rid-claude", Harness: "claude", Label: "Auth Worker", Status: "done"},
		{ID: "ag-codex", ReplyID: "rid-codex", Harness: "codex", Label: "Code Reviewer", Status: "done"},
		{ID: "ag-agy", ReplyID: "rid-agy", Harness: "agy", Label: "UI Explorer", Status: "failed"},
		{ID: "ag-pi", ReplyID: "rid-pi", Harness: "pi", Label: "Bench Runner", Status: "done"},
		{ID: "ag-werk", ReplyID: "rid-werk", Harness: "werk", Label: "Docs Auditor", Status: "done"},
	}

	tallBody := strings.Repeat("Detailed subagent report paragraph for sticky gutter scroll verification.\n\n", 26)
	ring := []wslive.RingRecord{
		// Top row: user prompt + initial reply (kept unfolded per whiteboard-only afterUsers rule).
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Kick off multi-agent audit"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "Starting audit across subagents."}),

		// Turn 1 + Turn 2 consecutive before .wbupdate -> whiteboard-only clusters them into .wb-turn-cluster.
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 2, DurationMs: 1800,
			Batches: []wslive.ToolBatch{{
				Names: []string{"mcp_ws_agent_spawn_playbook", "mcp_ws_mailbox_send"}, Calls: 2, DurationMs: 1800,
				CallArgs: []wslive.ToolCallArgs{
					{Name: "mcp_ws_agent_spawn_playbook", ArgsPreview: "Auth Worker", ID: "c1"},
					{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-codex verify diff", ID: "c2"},
				},
			}},
		}}),
		ringRecord(4, wslive.RingEntry{Kind: wslive.RingReply, Text: "Spawned auth worker and messaged reviewer."}),
		ringRecord(5, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 2, DurationMs: 1800, Reason: "completed"}),

		ringRecord(6, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 900,
			Batches: []wslive.ToolBatch{{
				Names: []string{"mcp_ws_agent_spawn"}, Calls: 1, DurationMs: 900,
				CallArgs: []wslive.ToolCallArgs{
					{Name: "mcp_ws_agent_spawn", ArgsPreview: "Pending Scout", ID: "c3"},
				},
			}},
		}}),
		ringRecord(7, wslive.RingEntry{Kind: wslive.RingReply, Text: "Waiting on pending scout."}),
		ringRecord(8, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 900, Reason: "completed"}),

		// Lead-only whiteboard update (MUST be excluded from left-edge badges and Option B).
		ringRecord(9, dashboardEffect("board architecture update")),

		// Single closed non-failed turn (Option B eligible).
		ringRecord(10, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 600,
			Batches: []wslive.ToolBatch{{
				Names: []string{"mcp_ws_mailbox_send"}, Calls: 1, DurationMs: 600,
				CallArgs: []wslive.ToolCallArgs{
					{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-claude follow up", ID: "c4"},
				},
			}},
		}}),
		ringRecord(11, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 600, Reason: "completed"}),

		// Failed turn with 5 distinct subagents -> 2 emblems + "+3" overflow + "!" fail action; NOT Option B condensed.
		ringRecord(12, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 5, Failed: 1, DurationMs: 3400,
			Batches: []wslive.ToolBatch{{
				Names: []string{"mcp_ws_agent_spawn"}, Calls: 5, Failed: 1, DurationMs: 3400,
				CallArgs: []wslive.ToolCallArgs{
					{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-claude step 1", ID: "c5"},
					{Name: "mcp_ws_agent_spawn", ArgsPreview: "Code Reviewer", ID: "c6"},
					{Name: "mcp_ws_agent_spawn", ArgsPreview: "UI Explorer", ID: "c7", Failed: true},
					{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-pi bench", ID: "c8"},
					{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-werk docs", ID: "c9"},
				},
			}},
		}}),
		ringRecord(13, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 5, Failed: 1, DurationMs: 3400, Reason: "completed"}),

		// Tall standalone peer mail block for pure-CSS position: sticky verification.
		ringRecord(14, wslive.RingEntry{
			Kind:       wslive.RingMail,
			Direction:  wslive.MailRecv,
			Peer:       "id:rid-claude",
			Title:      "Auth Worker full report",
			HistoryKey: "h-tall",
		}),

		// Reaped/ended agent mail (no harness, not in panel) for degraded fallback verification.
		ringRecord(15, wslive.RingEntry{
			Kind:       wslive.RingMail,
			Direction:  wslive.MailRecv,
			Peer:       "id:rid-reaped",
			Title:      "Historic agent summary",
			HistoryKey: "h-reaped",
		}),
	}

	mailBodies := map[string]string{
		"h-tall":   "Auth Worker full report\n" + tallBody,
		"h-reaped": "Historic agent summary\nEnded agent body text.",
	}
	in := pageInputs{
		Session:           liveSession("self", "/proj", now),
		Page:              PageContent{MailBodies: mailBodies},
		Ring:              ring,
		Now:               now,
		WhiteboardCapable: true,
		WhiteboardOnly:    true,
	}
	if !saved {
		in.Snapshot = snap
	}
	v := buildSessionView(in)
	v.Lang = "en"
	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	entriesHTML := string(set[regionEntries].HTML)

	hudHTML := ""
	if !saved {
		hudHTML = `
<div id="agisland" class="hud-island">
  <button type="button" class="hud-node" data-id="ag-claude" data-reply-id="rid-claude" data-state="thinking">
    <span class="hb" data-h="claude">Cl</span> Auth Worker
  </button>
  <button type="button" class="hud-folded" data-count="1">+1</button>
</div>
<div id="agpop" class="agpop" hidden>
  <div class="agp-card running" data-agent-card="ag-claude">
    <details data-key="agent-ag-claude">
      <summary><span class="hb" data-h="claude">Cl</span><span class="agp-label">Auth Worker</span><button type="button" data-reply-id="rid-claude">x</button></summary>
      <div class="agp-body">Running verification</div>
    </details>
  </div>
  <div class="agp-card" data-agent-card="ag-codex">
    <details data-key="agent-ag-codex">
      <summary><span class="hb" data-h="codex">Co</span><span class="agp-label">Code Reviewer</span><button type="button" data-reply-id="rid-codex">x</button></summary>
      <div class="agp-body">Idle</div>
    </details>
  </div>
</div>`
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html data-wb-only="1" data-theme="dark" data-lang="en">
<head>
<meta charset="utf-8">
<title>Edge Badges Browser Fixture</title>
<link rel="stylesheet" href="/bundle.css">
<style>
  html, body { margin: 0; padding: 0; height: 100%%; background: var(--bg, #131315); color: var(--fg, #e4e4e7); font-family: system-ui, sans-serif; }
  .shell { display: flex; flex-direction: column; height: 100vh; width: 100%%; align-items: center; }
  .convo-frame { width: 760px; max-width: 100%%; height: 640px; display: flex; flex-direction: column; position: relative; border: 1px solid rgba(255,255,255,.08); }
  #convo { flex: 1 1 auto; overflow-y: auto; overflow-x: hidden; position: relative; }
  #agisland { display: flex; gap: 8px; padding: 8px 12px; background: var(--s2, #1c1c21); border-bottom: 1px solid rgba(255,255,255,.08); width: 760px; box-sizing: border-box; }
  .hud-node, .hud-folded { position: relative; padding: 4px 10px; border-radius: 999px; border: 1px solid rgba(255,255,255,.12); background: var(--s3, #25252c); color: inherit; cursor: pointer; }
</style>
<script>
  window.__edgeScrollListeners = 0;
  (function () {
    var orig = EventTarget.prototype.addEventListener;
    EventTarget.prototype.addEventListener = function (type, fn, opts) {
      if (type === "scroll" && this && this.id === "convo") {
        window.__edgeScrollListeners++;
      }
      return orig.call(this, type, fn, opts);
    };
  })();
</script>
</head>
<body>
<div class="shell">
  <div style="display:flex;gap:8px;padding:6px 0;">
    <button id="wbonly" type="button" aria-pressed="true">Whiteboard only</button>
  </div>
  %s
  <div class="convo-frame" id="convo-frame">
    <div id="convo" class="convo">
      <div class="d-jump-wrap"><button type="button" class="d-jump-btn" id="jump-btn">Jump to latest</button></div>
      <div id="r-entries">%s</div>
      <div id="r-convlive"><div class="conv clive" data-wbonly="1"></div></div>
      <div id="apbox" class="apbox">
        <div class="apcard" id="ap-lead" data-audit-owner="approval" data-approval-id="1">
          <code>go test ./...</code><div class="apdesc">Lead-owned approval card</div>
        </div>
        <div class="apcard" id="ap-sub" data-audit-owner="approval" data-approval-id="2" data-agent-id="ag-claude" data-agent-action="recv" data-agent-perm="1" data-agent-harness="claude" data-agent-role="Auth Worker">
          <code>git diff</code><div class="apdesc">Subagent approval card</div>
        </div>
      </div>
    </div>
  </div>
</div>
<script>
  var rid = "r1";
  var root = document.documentElement;
  var doc = document;
  function $(id) { return document.getElementById(id); }
  function region(name) { return document.getElementById("r-" + name); }
  function entriesBox() { var c = $("convo"); return c ? c.querySelector(".centries") : null; }
  var agpop = $("agpop");
  var wsI18n = { lang: "en" };
  var wsT = function (k, a, b) {
    var dict = {
      "js.edge.pop.title": "Subagent activity",
      "js.edge.pop.hint.expand": "Click badge to expand section",
      "js.edge.pop.hint.jump": "Click agent to open in panel",
      "js.edge.pop.hint.readonly": "Saved transcript or ended session (panel unavailable)",
      "js.edge.act.spawn": "Spawned",
      "js.edge.act.send": "Sent message",
      "js.edge.act.recv": "Received report",
      "js.edge.act.fail": "Failed",
      "js.edge.state.thinking": "Thinking",
      "js.edge.state.tool": "Running tool",
      "js.edge.state.permission": "Needs approval",
      "js.edge.state.idle": "Idle",
      "js.edge.state.failed": "Failed",
      "js.edge.state.ended": "Ended",
      "js.edge.state.pending": "Pending",
      "js.edge.cluster.aria": "{0} \u2014 {1}",
      "js.edge.pending": "Pending subagent",
      "js.edge.unknown": "Subagent"
    };
    var s = dict[k] || k;
    if (a !== undefined) s = s.replace("{0}", String(a));
    if (b !== undefined) s = s.replace("{1}", String(b));
    return s;
  };
  var wsTn = function (k, n) {
    if (k.indexOf("turns") >= 0) return n === 1 ? "1 turn" : (n + " turns");
    if (k.indexOf("tools") >= 0) return n === 1 ? "1 tool" : (n + " tools");
    if (k.indexOf("mails") >= 0) return n === 1 ? "1 mail" : (n + " mails");
    if (k.indexOf("events") >= 0) return n === 1 ? "1 event" : (n + " events");
    return n === 1 ? "1 agent" : (n + " agents");
  };
  var onSessionBoot = function () {};
  var onSessionReset = function () {};
  var noteWarn = function () {};
  var post = function (r, b, done) { done(true, { whiteboard_only: !!b.whiteboard_only }); };
  var paneObserver = null, paneVisible = {};
  function visible(el) { return !!el.getClientRects().length; }
  function region(name) { return name === "entries" ? $("r-entries") : $("r-" + name); }
  var ConvoScroll = { captureAnchor: function () { return { ok: 1 }; }, restoreAnchor: function () {} };
  window.__agOpenCalls = [];
  window.__hudFocusCalls = [];
  var agOpen = function (v) {
    window.__agOpenCalls.push(v);
    if (agpop) agpop.hidden = !v;
  };
  var hudFocusNode = function (id, panel) {
    window.__hudFocusCalls.push(id);
    if (panel) {
      var det = panel.querySelector('details[data-key="agent-' + id + '"]');
      if (det) det.open = true;
    }
  };
  var hudRegistry = %s;
</script>
<script src="/bundle.js"></script>
</body>
</html>`, hudHTML, entriesHTML, func() string {
		if saved {
			return "{}"
		}
		return `{
			"ag-claude": { data: { id: "ag-claude", replyId: "rid-claude", harness: "claude", label: "Auth Worker", state: "thinking" } },
			"ag-codex": { data: { id: "ag-codex", replyId: "rid-codex", harness: "codex", label: "Code Reviewer", state: "idle" } }
		}`
	}())
}

func TestEdgeBadgesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium edge badges acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatalf("loadDashboardAssets: %v", err)
	}
	var cssBuf bytes.Buffer
	cssBuf.WriteString(string(assets.data.WhiteboardCSS))
	cssBuf.WriteByte('\n')
	for _, f := range dashboardStyleFiles {
		b, err := dashboardFS.ReadFile("assets/" + f)
		if err != nil {
			t.Fatalf("read css %s: %v", f, err)
		}
		cssBuf.Write(b)
		cssBuf.WriteByte('\n')
	}
	var jsBuf bytes.Buffer
	for _, f := range []string{"dashboard-conversation.js", "dashboard-convo-scroll.js", "dashboard-whiteboard-only.js", "dashboard-edge-badges-pop.js", "dashboard-edge-badges.js"} {
		b, err := dashboardFS.ReadFile("assets/" + f)
		if err != nil {
			t.Fatalf("read js %s: %v", f, err)
		}
		jsBuf.Write(b)
		jsBuf.WriteByte('\n')
	}

	liveHTML := buildEdgeBadgesBrowserHTML(t, false)
	savedHTML := buildEdgeBadgesBrowserHTML(t, true)
	cssBytes := cssBuf.Bytes()
	jsBytes := jsBuf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bundle.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write(cssBytes)
		case "/bundle.js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			_, _ = w.Write(jsBytes)
		case "/saved":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(savedHTML))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(liveHTML))
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/edge-badges.browser.cjs")
	cmd.Env = append(os.Environ(),
		"EDGE_BASE="+srv.URL,
		"EDGE_SHOTS="+os.Getenv("WS_EDGE_BADGES_SHOTS"),
	)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("edge badges browser suite failed: %v\n%s", err, out.String())
	}
	t.Log(out.String())
}
