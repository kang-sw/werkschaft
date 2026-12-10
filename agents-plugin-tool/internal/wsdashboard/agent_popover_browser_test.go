//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// The session's agents live in an island at the top right of the
// conversation grid cell, whose full view the running-agent badge on the
// composer border (or a click on the compact island) opens. The script checks
// the island's placement, open and collapse (badge, Esc, outside click, the
// close button), the pin (an outside click and Esc keep the island open) and
// its reload persistence, the panel's default width and its persisted
// left-edge resize, the group order (lead, running, ended, background,
// peers), a row's recent output and its full output action, expand-all, the
// two-step stop, the reply-id copy, the narrow fit, the board tab hiding the island with the
// conversation cell in the one-column layout, the muted zero-running badge
// (including a non-live page retained for a draft), and that every row the
// agents region renders is inside the full view. WS_AGPOP_SHOTS=<dir> saves
// screenshots. Needs WS_PLAYWRIGHT_MODULE.
func TestAgentBadgePopoverBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for disposable Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := startPageFixture(t)
	now := time.Now().UnixMilli()
	seq := int64(0)
	batches := func(n int, tools ...string) []wslive.BatchView {
		var out []wslive.BatchView
		for i := 0; i < n; i++ {
			seq++
			out = append(out, wslive.BatchView{Seq: seq, ToolNames: []string{tools[i%len(tools)]}, CallCount: 1 + i%3, StartedAt: now - int64(n-i)*20000, EndedAt: now - int64(n-i)*20000 + 4000})
		}
		return out
	}
	bg := 2
	agent := func(id, label, status, model string, ctx int64, b []wslive.BatchView, done, failed int, startedAgo int64) wslive.Agent {
		a := wslive.Agent{ID: id, Label: label, Status: status, Model: model, ContextTokens: ctx, StartedAt: now - startedAgo}
		a.Batches, a.Done, a.Failed = b, done, failed
		if status == wslive.StatusRunning {
			a.Phase, a.TurnStartedAt = wslive.PhaseThinking, now-startedAgo
		} else {
			a.EndedAt, a.ActiveMs = now-60000, startedAgo
		}
		return a
	}
	child := agent("a7", "probe-child", wslive.StatusRunning, "haiku-4.5", 9000, batches(1, "Read"), 1, 0, 30000)
	child.ParentID = "a1"
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now, HeartbeatMs: 30000,
		Usage: &wslive.Usage{Background: &bg},
		Lead:  wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking, PhaseStartedAt: now - 5000, Batches: batches(3, "Read", "Grep")}},
		Agents: []wslive.Agent{
			agent("a1", "explore-ui", wslive.StatusRunning, "sonnet-5.5", 41000, batches(7, "Read", "Grep", "Bash"), 0, 0, 134000),
			agent("a2", "worker-css", wslive.StatusRunning, "sonnet-5.5", 67000, batches(3, "Edit"), 3, 0, 302000),
			agent("a3", "review-a", wslive.StatusDone, "opus-4.7", 88000, batches(5, "Read"), 5, 0, 580000),
			agent("a4", "review-b", wslive.StatusDone, "sonnet-5.5", 52000, batches(2, "Read"), 2, 0, 371000),
			agent("a5", "probe-go", wslive.StatusDone, "haiku-4.5", 12000, batches(1, "Bash"), 1, 0, 48000),
			agent("a6", "worker-test", wslive.StatusFailed, "sonnet-5.5", 30000, batches(2, "Bash"), 0, 2, 200000),
			child,
		}}
	// Keep the ordinary done class for legacy rows. A supported hosted
	// worker can still sleep, while retired Pi history is ended.
	for i, id := range map[int]string{3: "sleepchild", 4: "deletedchild"} {
		snap.Agents[i].AgentKind, snap.Agents[i].ReplyID = wslive.AgentKindPi, id
		dir := SessionDir(f.dir, id)
		if err := os.MkdirAll(filepath.Join(dir, "pi"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, AgentRecordFileName), []byte(`{"backend":"pi","closed_at":"2026-11-18"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if id == "sleepchild" {
			if err := os.WriteFile(filepath.Join(dir, "pi", "session.jsonl"), []byte("session\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	snap.Agents[3].Harness = "claude"
	// A running hosted worker without a session page: its card carries the
	// copy and the two-step stop, and its summary toggles its batches.
	snap.Agents[1].ReplyID = "csschild"
	f.d.snapshots.SetLive(f.dir, "livesession", snap)
	f.d.broker.wake(liveDep("livesession"))
	// The zero-running fixture keeps a working lead and one ended agent;
	// removing its adapter then exercises the non-live draft-retained page.
	ended := agent("ended", "finished-worker", wslive.StatusDone, "sonnet-5.5", 12000, nil, 1, 0, 60000)
	ended.ID = wslive.NativeAgyPrefix + "ended"
	ended.EndUnknown = true
	zero := wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", HeartbeatMs: 30000,
		Lead:   wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: []wslive.Agent{ended}}
	// Each request swaps the agents region with a new caption or fixture state.
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := snap
		switch r.URL.Query().Get("state") {
		case "zero":
			next = zero
		case "nonlive":
			next = zero
			next.Adapter = ""
		default:
			next.Agents[0].Caption = r.URL.Query().Get("caption")
		}
		next.UpdatedAt = time.Now().UnixMilli()
		f.d.snapshots.SetLive(f.dir, "livesession", next)
		f.d.broker.wake(liveDep("livesession"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	// Every row the agents region renders, by its stable key: the server's
	// own markup is the list the popover must keep whole. The framed page
	// serves the region as its lazy stub; ?regions=tree is the canonical one.
	_, tree := get(t, f.base+"/s/livesession/fragment?regions=tree")
	var canon struct {
		Regions map[string]struct{ HTML string } `json:"regions"`
	}
	if err := json.Unmarshal([]byte(tree), &canon); err != nil {
		t.Fatal(err)
	}
	body := canon.Regions[regionTree].HTML
	rows := map[string]any{"peers": len(regexp.MustCompile(`class="peer `).FindAllString(body, -1))}
	var keys []string
	for _, m := range regexp.MustCompile(`data-key="(agent-[^"]+)"`).FindAllStringSubmatch(body, -1) {
		keys = append(keys, m[1])
	}
	rows["keys"] = keys
	if len(keys) != 8 || rows["peers"] == 0 {
		t.Fatalf("fixture rendered %v, want the lead, seven agents and a peer", rows)
	}
	want, _ := json.Marshal(rows)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/agent-popover.browser.cjs")
	cmd.Env = append(os.Environ(), "AGPOP_BASE="+f.base, "AGPOP_UPDATES="+updates.URL, "AGPOP_ROWS="+string(want), "AGPOP_SHOTS="+os.Getenv("WS_AGPOP_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("agent badge popover: %v", err)
	}
}

func TestHUDOrgChartBrowser(t *testing.T) { runHUDOrgChartBrowser(t, false) }

func TestHUDTierOverflowBrowser(t *testing.T) { runHUDOrgChartBrowser(t, true) }

func runHUDOrgChartBrowser(t *testing.T, tierOnly bool) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for disposable Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := startPageFixture(t)
	now := time.Now().UnixMilli()
	mk := func(id, parent, label, harness, status, phase, model, effort, cap string, activeMs int64, holding, alive bool) wslive.Agent {
		a := wslive.Agent{ID: id, ParentID: parent, Label: label, Harness: harness, Status: status, Model: model, Effort: effort, Holding: holding, Alive: alive, ActiveMs: activeMs, StartedAt: now - activeMs}
		a.Caption = cap
		if status == wslive.StatusRunning {
			a.Phase, a.TurnStartedAt = phase, now-activeMs
		} else {
			a.EndedAt = now - 10000
		}
		return a
	}
	// Heavy 12-agent 3-level tree covering all 6 states and 4 harnesses + 2 done folded into 완료 2
	h2 := mk("h2", "h1", "ast-scanner", "claude", wslive.StatusDone, "", "sonnet-4.6", "medium", "Aggregating symbols", 108000, true, true)
	h2.ReplyID = "boardsession"
	h2.HoldingShell = true
	h5 := mk("h5", "h1", "schema-diff", "codex", wslive.StatusRunning, wslive.PhaseTool, "gpt-5.4", "high", "apply_patch", 65000, false, true)
	h5.Batches = []wslive.BatchView{{Seq: 1, StartedAt: now - 5000, Running: &wslive.RunningView{ToolName: "apply_patch", ArgsPreview: "v2.go", StartedAt: now - 5000}}}
	h7 := mk("h7", "h6", "cycle-detect", "claude", wslive.StatusRunning, wslive.PhaseThinking, "sonnet-4.6", "medium", "Needs approval", 78000, false, true)
	h7.Permission = &wslive.Permission{ToolName: "bash", ArgsPreview: "git diff", StartedAt: now - 4000}
	h8 := mk("h8", "h6", "import-lint", "codex", wslive.StatusDone, "", "gpt-5.4", "low", "Standby", 44000, false, true)
	h8.ReplyID = "boardsession"
	h11 := mk("h11", "h9", "e2e-smoke", "agy", wslive.StatusFailed, "", "sonnet-4.6", "medium", "exit 1", 37000, false, false)
	h11.ReplyID = "boardsession"
	heavy := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: []wslive.Agent{
			mk("h1", "", "parser-worker", "codex", wslive.StatusDone, "", "gpt-5.4", "high", "Waiting on ast-scanner", 134000, true, true),
			h2,
			mk("h3", "h2", "sym-extract", "agy", wslive.StatusRunning, wslive.PhaseTool, "gemini-4-h", "high", "rg -n internal/", 41000, false, true),
			mk("h4", "h2", "type-bounds", "claude", wslive.StatusRunning, wslive.PhaseThinking, "o3-mini", "medium", "Constraint graph", 29000, false, true),
			h5,
			mk("h6", "", "graph-auditor", "claude", wslive.StatusDone, "", "opus-4.6", "high", "Waiting on cycle-detect", 129000, true, true),
			h7,
			h8,
			mk("h9", "", "test-runner", "agy", wslive.StatusDone, "", "gemini-4-h", "high", "Collecting test matrix", 115000, true, true),
			mk("h10", "h9", "unit-matrix", "codex", wslive.StatusRunning, wslive.PhaseTool, "gpt-5.4", "medium", "go test", 58000, false, true),
			h11,
			mk("h12", "h8", "pkg-edges", "codex", wslive.StatusRunning, wslive.PhaseTool, "gpt-5.4", "medium", "go list -deps", 19000, false, true),
			mk("hd1", "h1", "cache-warm", "claude", wslive.StatusDone, "", "gpt-5.4", "low", "", 30000, false, false),
			mk("hd2", "h9", "bench-closed", "agy", wslive.StatusDone, "", "gemini-4-h", "low", "", 40000, false, false),
		}}

	// Depth-4 + 2 overflow children at depth 5
	depth := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Agents: []wslive.Agent{
			mk("d1", "", "arch-lead", "claude", wslive.StatusDone, "", "opus-4.6", "high", "", 60000, true, true),
			mk("d2", "d1", "core-split", "codex", wslive.StatusDone, "", "gpt-5.4", "high", "", 50000, true, true),
			mk("d3", "d2", "ast-rewriter", "agy", wslive.StatusDone, "", "gemini-4-h", "high", "", 40000, true, true),
			mk("d4", "d3", "leaf-patcher", "claude", wslive.StatusRunning, wslive.PhaseTool, "o3-mini", "medium", "patching", 30000, false, true),
			mk("d5a", "d4", "depth5-a", "codex", wslive.StatusRunning, wslive.PhaseThinking, "gpt-5.4", "low", "", 10000, false, true),
			mk("d5b", "d4", "depth5-b", "claude", wslive.StatusRunning, wslive.PhaseTool, "sonnet-4.6", "low", "", 8000, false, true),
		}}

	// Wide fan-out (14 direct)
	fanAgents := make([]wslive.Agent, 14)
	harnesses := []string{"claude", "codex", "agy"}
	for i := range fanAgents {
		fanAgents[i] = mk(string(rune('a'+i)), "", "shard", harnesses[i%len(harnesses)], wslive.StatusRunning, wslive.PhaseTool, "gpt-5.4", "medium", "work", int64(10000+i*1000), false, true)
	}
	fanout := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000, Agents: fanAgents}
	idleOnly := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Agents: []wslive.Agent{
			mk("done1", "", "done-a", "claude", wslive.StatusDone, "", "sonnet-4.6", "low", "", 15000, false, false),
			mk("done2", "", "done-b", "codex", wslive.StatusDone, "", "gpt-5.4", "low", "", 22000, false, false),
		}}
	single := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: []wslive.Agent{
			mk("s1", "", "worker-one", "claude", wslive.StatusRunning, wslive.PhaseTool, "sonnet-4.6", "medium", "rg -n hud", 24000, false, true),
		}}

	// Active direct children + 8 alive-idle Co direct children -> single +8 fold badge
	foldedAgents := []wslive.Agent{
		mk("fa1", "", "hud-lead", "codex", wslive.StatusRunning, wslive.PhaseThinking, "gpt-5.4", "high", "Reviewing patch", 42000, false, true),
		mk("fa2", "", "css-check", "claude", wslive.StatusRunning, wslive.PhaseTool, "sonnet-4.6", "medium", "go test ./internal/wsdashboard", 28000, false, true),
	}
	for i := 1; i <= 8; i++ {
		fi := mk(
			"fi"+string(rune('0'+i)),
			"",
			"codex-worker-"+string(rune('0'+i)),
			"codex",
			wslive.StatusDone,
			"",
			"gpt-5.4",
			"medium",
			"Standby for follow-up",
			int64(10000+i*1000),
			false,
			true,
		)
		fi.ReplyID = "folded-r" + string(rune('0'+i))
		foldedAgents = append(foldedAgents, fi)
	}
	folded := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Lead:   wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: foldedAgents,
	}

	// Context figures for the hover card: h5 is an unlinked hosted agent with
	// ws thresholds on its row (a bar), h10 an unlinked agent with tokens and
	// no scale (variant C); the linked rows take boardsession's own usage,
	// normal (variant A) by default and past its ws soft threshold (variant B)
	// when a scenario asks for usage=soft.
	for i := range heavy.Agents {
		switch heavy.Agents[i].ID {
		case "h5":
			// Unlinked hosted child: its runner carried the ws thresholds on the row.
			heavy.Agents[i].ContextTokens = 156_000
			heavy.Agents[i].ContextWindow = 1_000_000
			heavy.Agents[i].ContextCompaction = &wslive.UsageCompaction{Soft: 140_000, Hard: 200_000}
			// Compaction line D: compacting now, two behind it, the latest ws auto.
			heavy.Agents[i].Compacting = true
			heavy.Agents[i].Compactions = 2
			heavy.Agents[i].CompactOrigin = wslive.CompactOriginAuto
		case "h2":
			// Compaction line E: not compacting, three behind it, the latest harness native.
			heavy.Agents[i].Compactions = 3
			heavy.Agents[i].CompactOrigin = wslive.CompactOriginNative
		case "h10":
			heavy.Agents[i].ContextTokens = 41_000
		}
	}
	boardUsage := func(tokens int64, soft bool) *wslive.Snapshot {
		ctx := &wslive.UsageContext{Tokens: &tokens, Window: 272_000}
		if soft {
			ctx.Window = 1_000_000
			ctx.Compaction = &wslive.UsageCompaction{Soft: 140_000, Hard: 200_000}
		}
		return &wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000, Usage: &wslive.Usage{Context: ctx}}
	}
	f.d.snapshots.SetLive(f.dir, "boardsession", *boardUsage(104_000, false))
	f.d.snapshots.SetLive(f.dir, "livesession", heavy)
	f.d.broker.wake(liveDep("livesession"))
	switcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var next wslive.Snapshot
		switch r.URL.Query().Get("s") {
		case "depth":
			next = depth
		case "depth-siblings":
			next = depth
			next.Agents = append([]wslive.Agent(nil), depth.Agents[:3]...)
			for _, side := range []string{"left", "right"} {
				id := "boundary-" + side
				a := mk(id, "d3", id, "claude", wslive.StatusFailed, "", "claude-opus-4-6", "high", "", 30000, false, true)
				a.ReplyID = "tierchild" + side
				if r.URL.Query().Get("state") == "permission" {
					a.Status = wslive.StatusRunning
					a.Permission = &wslive.Permission{ToolName: "bash", ArgsPreview: "fixture"}
				}
				next.Agents = append(next.Agents, a)
				if side == "right" || r.URL.Query().Get("both") == "true" {
					for i := 0; i < 123; i++ {
						next.Agents = append(next.Agents, mk(fmt.Sprintf("%s-child-%d", id, i), id, "capped-child", "codex", wslive.StatusRunning, wslive.PhaseTool, "fixture-model", "high", "", 10000, false, true))
					}
				}
			}
		case "fanout":
			next = fanout
		case "idle":
			next = idleOnly
		case "folded":
			next = folded
		case "single":
			next = single
			if cap := r.URL.Query().Get("cap"); cap != "" {
				agents := append([]wslive.Agent(nil), single.Agents...)
				agents[0].Caption = cap
				next.Agents = agents
			}
		default:
			next = heavy
		}
		next.UpdatedAt = time.Now().UnixMilli()
		if r.URL.Query().Get("usage") == "soft" {
			f.d.snapshots.SetLive(f.dir, "boardsession", *boardUsage(156_000, true))
		} else {
			f.d.snapshots.SetLive(f.dir, "boardsession", *boardUsage(104_000, false))
		}
		if r.URL.Query().Get("cmp") == "done" {
			// The compaction on h5 ended: D turns into a count-only line.
			agents := append([]wslive.Agent(nil), next.Agents...)
			for i := range agents {
				if agents[i].ID == "h5" {
					agents[i].Compacting = false
					agents[i].Compactions = 3
					agents[i].CompactOrigin = wslive.CompactOriginManual
				}
			}
			next.Agents = agents
		}
		f.d.snapshots.SetLive(f.dir, "livesession", next)
		f.d.broker.wake(liveDep("livesession"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer switcher.Close()

	mockupPath, _ := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261120", "chat-agent-roster-hud", "roster-hud-v2.html"))
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/hud.browser.cjs")
	cmd.Env = append(os.Environ(), "HUD_BASE="+f.base, "HUD_SWITCH="+switcher.URL, "HUD_MOCKUP="+mockupPath, "HUD_SHOTS="+os.Getenv("WS_HUD_SHOTS"))
	if tierOnly {
		cmd.Env = append(cmd.Env, "HUD_TIER_ONLY=1")
	}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("hud org chart browser: %v", err)
	}
}
