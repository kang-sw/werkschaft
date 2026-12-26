//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// compositeGateRequired reports whether the designated composite browser-gate
// invocation is running (WS_REQUIRE_BROWSER_GATE=1). It turns every missing
// prerequisite (Playwright module, node, -short) into a failure instead of a
// skip, mirroring WS_REQUIRE_FRONTEND_BUILD=1, so the gate cannot pass by
// skipping (frontend-authoring.md section 7, testing.md "Browser tests").
func compositeGateRequired() bool { return os.Getenv("WS_REQUIRE_BROWSER_GATE") == "1" }

// compositeGatePrereqs fails (designated gate) or skips (ordinary browser
// sweep) when the composite gate cannot run, and returns the node path.
func compositeGatePrereqs(t *testing.T) string {
	t.Helper()
	missing := func(why string) {
		if compositeGateRequired() {
			t.Fatalf("WS_REQUIRE_BROWSER_GATE=1: composite browser gate prerequisite missing: %s", why)
		}
		t.Skip(why)
	}
	if testing.Short() {
		missing("heavy fixture: run without -short")
	}
	// The designated gate fails even under WS_ALLOW_PLAYWRIGHT_SKIP=1; an
	// ordinary browser sweep follows the shared fail-loud helper.
	if compositeGateRequired() {
		if _, ok := wstestutil.LookupPlaywright(t); !ok {
			missing("set WS_PLAYWRIGHT_MODULE or include playwright in NODE_PATH")
		}
	} else {
		wstestutil.RequirePlaywright(t)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		missing("node is not on PATH")
	}
	return node
}

// compositeIdentity is the deployed-identity metadata stamped into the gate's
// failure report: the checkout revision this test binary serves from, whether
// the checkout is dirty, and the live-source override if one is in effect.
// The script adds sha256 of every served bundle it fetches (3756).
func compositeIdentity(t *testing.T) string {
	t.Helper()
	git := func(args ...string) string {
		out, err := exec.Command("git", args...).Output()
		if err != nil {
			return "unknown: " + err.Error()
		}
		return strings.TrimSpace(string(out))
	}
	dirty := git("status", "--porcelain", "--untracked-files=no")
	raw, err := json.Marshal(map[string]any{
		"head":       git("rev-parse", "HEAD"),
		"dirty":      dirty != "",
		"liveSource": os.Getenv("WS_MCP_DASHBOARD_DEV_SOURCE"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// compositeBoard builds a rich multi-topic board for id: topics of lazy
// whiteboard history (rolling eviction territory), one versioned panel to dock,
// and one topic with open asks. Bodies are named after id so the A and B
// boards never share a card key. It returns the board state, which the page
// fake's lazy-history routes (topic range, topic history) serve from.
//
// Topic 01 holds longHistory reply entries instead: automatic fill asks one lazy
// page per history, so only the driver's explicit load-older clicks on that
// topic mount more rows than the whiteboard rolling cap (residency-ledger
// whiteboardRows), and rolling eviction then fills the non-droppable row
// cache (stream.js rowHTML) the gate must see exercised.
func compositeBoard(t *testing.T, id string, topics, history, longHistory int) *wswhiteboard.State {
	t.Helper()
	// LoadedAt is the board incarnation the range route stamps on each answer.
	st := &wswhiteboard.State{LoadedAt: "2026-12-01T00:00:00.000Z"}
	tick := 0
	apply := func(xml string) {
		tick++
		if _, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{Now: time.Date(2026, 12, 1, 0, 0, tick, 0, time.UTC)}); len(problems) != 0 {
			t.Fatalf("apply %q: %v", xml, problems)
		}
	}
	for i := 0; i < topics; i++ {
		name := fmt.Sprintf("%s topic %02d", id, i)
		n, tag := history, "wb:log"
		if i == 1 && longHistory > 0 {
			// Replies never fold (Fold Bar B folds adjacent older logs into one
			// .timeline-row), so each is its own row and the rolling cap is
			// reachable.
			n, tag = longHistory, "wb:reply"
		}
		for j := 0; j < n; j++ {
			apply(fmt.Sprintf("<wb:topic name=%q><%s>%s history %d/%d. Retained context with **formatting**, `code` and a [link](https://example.invalid/%d) for real lazy history.</%s></wb:topic>", name, tag, id, i, j, j, tag))
		}
		// The panel and asks live in the newest topics so they are inside the
		// initial board window; the oldest topics stay lazy history.
		if i == topics-1 {
			for v := 0; v < 2; v++ {
				apply(fmt.Sprintf("<wb:topic name=%q><wb:panel name=\"report\" recap=\"%s report\">%s report version %d.\n\nDocked panel body.</wb:panel></wb:topic>", name, id, id, v))
			}
		}
		if i == topics-2 {
			for k := 0; k < 3; k++ {
				apply(fmt.Sprintf("<wb:topic name=%q><wb:add class=\"policy\"><wb:title>%s choice %d</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>", name, id, k))
			}
		}
	}
	return st
}

// compositePage renders st as the production board page for id, with the
// incarnation boundary the bounded history reads check (rangeTopicPage).
func compositePage(t *testing.T, id string, st *wswhiteboard.State, incarnation string) PageContent {
	t.Helper()
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{ReplyID: id, Location: time.UTC, LazyHistory: true, Layout: wswhiteboard.LayoutFull})
	regions, topics, err := wswhiteboard.RenderRegionsWithTopics(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	topics.Shell += template.HTML(`<template data-history-images="fixture" data-board-incarnation="` + template.HTMLEscapeString(incarnation) + `"></template>`)
	return PageContent{HasBoard: true, Seq: st.Seq, BoardIncarnation: incarnation, Board: regions, BoardUnits: NewBoardUnits(topics)}
}

// compositeConversation appends n ring entries (user, tool summary, reply and
// turn rows) so the conversation scrolls well past its rolling window.
func compositeConversation(t *testing.T, dir, id string, n int) {
	t.Helper()
	entries := make([]wslive.RingEntry, 0, n)
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: fmt.Sprintf("%s request %d: check the module and report back", id, i)})
		case 1, 2:
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("%s reply %d.\n\n- point one with `inline` code\n- point two with **bold** text\n\n```go\nx := %d\n```\n\nClosing paragraph %d.", id, i, i, i)})
		default:
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 2, DurationMs: int64(1000 + i)})
		}
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, id)), entries); err != nil {
		t.Fatal(err)
	}
}

// TestCompositeClassifierCases pins the gate's pure flush classification
// (testdata/composite-classify.cjs): only a flush made entirely of the shell
// rail.js botOver refit counts toward ambientRefitFlush ((4985)=a).
func TestCompositeClassifierCases(t *testing.T) {
	runNodeTestSuite(t, "testdata/composite-classify.test.cjs")
}

// TestCompositeRetentionBrowser runs the real Chromium/CDP microfixture for
// the direct post-GC retention collector and its assertions
// (testdata/composite-retention.browser.cjs). It is browser-only and follows
// the composite gate prerequisites so ordinary sweeps skip cleanly.
func TestCompositeRetentionBrowser(t *testing.T) {
	node := compositeGatePrereqs(t)
	ensurePlaywrightBrowsersPath(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/composite-retention.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("composite retention microfixture: %v", err)
	}
}

// TestCompositeAccumulationBudgetBrowser is the composite long-lived
// accumulation and budget gate (frontend-authoring.md section 7): rich
// history traversal, bidirectional board and conversation scrolling, live
// streaming updates, companion opted out and opted in, scenery, a docked
// panel, open asks, a draft, hide/reveal and an A -> B -> A switch, all in one
// shell with its session frame and doc frames. The script enforces the frozen
// ceilings in testdata/composite-budget.json and fails with a report that
// carries the observed values and the deployed identity. On a busy host
// (sampled 1-minute load above cores * measurement.busyLoadPerCore) an
// optedInFrameMsPerWindow breach that is the run's only failure is reported
// as a COMPOSITE-BUDGET WARN line instead ((4435)=a); this test re-logs it as
// a busy-host caveat, which -v keeps visible on a passing run.
//
// Designated invocation (fails closed on missing prerequisites):
//
//	WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright> go test -tags browser -count=1 -v -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard
//
// The two profiles can outlast go test's default 10m alarm on a loaded host;
// the script is stopped 30s before the test deadline so its report survives.
func TestCompositeAccumulationBudgetBrowser(t *testing.T) {
	node := compositeGatePrereqs(t)
	for _, name := range []string{"WS_COMPOSITE_CALIBRATE", "WS_COMPOSITE_PROFILES"} {
		if compositeGateRequired() && os.Getenv(name) != "" {
			t.Fatalf("%s weakens enforcement and is refused under WS_REQUIRE_BROWSER_GATE=1", name)
		}
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "composite-budget.json"))
	if err != nil {
		t.Fatal(err)
	}
	var budget struct {
		Fixture struct {
			Topics       int `json:"topics"`
			History      int `json:"historyPerTopic"`
			LongHistory  int `json:"longTopicHistory"`
			Conversation int `json:"conversationEntries"`
		} `json:"fixture"`
	}
	if err := json.Unmarshal(raw, &budget); err != nil {
		t.Fatalf("composite-budget.json: %v", err)
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	identity := compositeIdentity(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()

	// The companion starts opted out; the script opts it in with the staged
	// synthetic VRM pack for the visible profile.
	backend := companionSettingsBackend(t, CompanionConfig{Enabled: false, Director: "rules", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	const vrmID = "composite-vrm1"
	vrmDir := filepath.Join(paths.packs, vrmID)
	if err := os.MkdirAll(vrmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vrmDir, "model.vrm"), buildRenderableSyntheticVRM(true), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{"schema": "ws-companion-vrm/v1", "id": vrmID, "name": "Composite VRM", "model": "model.vrm"})
	if err := os.WriteFile(filepath.Join(vrmDir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	addLivePeer(t, f)
	peer, ok := f.d.Index().Session("livepeer")
	if !ok {
		t.Fatal("livepeer missing from fixture")
	}
	peer.Harness = "pi"
	if err := WriteRegistration(f.dir, peer.Registration); err != nil {
		t.Fatal(err)
	}
	// The fixture registrations are never re-beaten, and the run outlasts
	// LiveWindow (5m): past it the rail drops every row and the A->B->A
	// switch waits on a row that cannot return. Stamp the heartbeats 30m ahead,
	// past the run's 20m context, so liveness holds for the whole measured run.
	beat := time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339)
	for _, id := range []string{"livesession", "boardsession", "livepeer"} {
		reg, err := ReadRegistration(f.dir, id)
		if err != nil {
			t.Fatalf("ReadRegistration(%s): %v", id, err)
		}
		reg.HeartbeatAt = beat
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	// Lazy history has a working source (CB-01): each board's state backs
	// the topic-history route and a real board DB backs the bounded range
	// route, with the page stamped with that DB's incarnation, as
	// TestTopicRangeGapBrowser seeds them.
	f.src.mu.Lock()
	if f.src.ranges == nil {
		f.src.ranges = map[string]*wswhiteboard.BoardDB{}
	}
	f.src.mu.Unlock()
	for _, id := range []string{"livesession", "livepeer"} {
		st := compositeBoard(t, id, budget.Fixture.Topics, budget.Fixture.History, budget.Fixture.LongHistory)
		db, err := wswhiteboard.CreateBoardDB(t.TempDir(), st, wswhiteboard.BoardDBOptions{})
		if err != nil {
			t.Fatalf("CreateBoardDB(%s): %v", id, err)
		}
		t.Cleanup(func() { db.Close() })
		probe, _, _, err := db.TopicRange(fmt.Sprintf("%s topic %02d", id, 0), 0, 1, false)
		if err != nil || probe.Metadata().LoadedAt == "" {
			t.Fatalf("board DB incarnation for %s: %v", id, err)
		}
		f.src.mu.Lock()
		f.src.boards[id] = st
		f.src.ranges[id] = db
		f.src.mu.Unlock()
		page := compositePage(t, id, st, probe.Metadata().LoadedAt)
		prev := f.src.page(id)
		page.Contacts, page.MailBodies = prev.Contacts, prev.MailBodies
		f.src.setPage(id, page)
		writeSnapshot(t, f.dir, id, &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
		compositeConversation(t, f.dir, id, budget.Fixture.Conversation)
	}
	f.d.Index().Refresh()

	// Live streaming updates: the script posts /stream to grow a streamed
	// reply in livesession and /finish to land it as a ring entry.
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "livesession"))
	if !ok {
		t.Fatal("no hosted slot for livesession")
	}
	var mu sync.Mutex
	streamed := 0
	started := time.Now().UnixMilli()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000}
		switch r.URL.Path {
		case "/stream":
			streamed++
			snap.Lead = wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, TurnStartedAt: started,
				Reply: &wslive.Reply{Text: strings.Repeat("Streaming composite update. ", streamed), StartedAt: started}}
			slot.Publish(snap)
		case "/finish":
			slot.Publish(snap)
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{{Kind: wslive.RingReply, Text: fmt.Sprintf("Finished composite update %d.", streamed)}}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			slot.RingAppended()
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "%d", streamed)
	}))
	t.Cleanup(control.Close)

	// Browser E2E subprocess bound (browser-tagged files own this timeout).
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if dl, ok := t.Deadline(); ok {
		// Stop the script before the test binary's alarm so its partial
		// report is still logged instead of lost in a timeout panic.
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, dl.Add(-30*time.Second))
		defer stop()
	}
	cmd := exec.CommandContext(ctx, node, "testdata/composite-budget.browser.cjs", f.base, control.URL, vrmID)
	cmd.Env = append(os.Environ(), "WS_COMPOSITE_IDENTITY="+identity)
	// SIGTERM lets the script print its partial report; where a platform
	// cannot deliver it, WaitDelay still kills the process.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	for _, line := range strings.Split(string(out), "\n") {
		if warn, ok := strings.CutPrefix(strings.TrimSpace(line), "COMPOSITE-BUDGET WARN "); ok {
			t.Logf("busy-host caveat: %s", warn)
		}
	}
	if err != nil {
		t.Fatalf("composite accumulation budget gate: %v", err)
	}
}
