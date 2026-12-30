package wsdashboard

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSettingsPopoverHasExtraMotionAndNoLayoutSwitcher(t *testing.T) {
	f := startPageFixture(t)
	for _, path := range []string{"/", "/s/livesession"} {
		code, body := get(t, f.base+path)
		if code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, code)
		}
		gmenuIdx := strings.Index(body, `id="gmenu"`)
		if gmenuIdx < 0 {
			t.Fatalf("%s: missing #gmenu settings popover", path)
		}
		gmenuSlice := body[gmenuIdx:]
		if end := strings.Index(gmenuSlice, `</select>`); end > 0 {
			gmenuSlice = gmenuSlice[:end]
		}
		for _, want := range []string{
			`data-extra-motion="on"`,
			`data-extra-motion="off"`,
			`Extra Motion`,
		} {
			if !strings.Contains(gmenuSlice, want) {
				t.Errorf("%s: settings popover missing %q", path, want)
			}
		}
		if strings.Contains(gmenuSlice, `data-layout=`) || strings.Contains(body, `<button data-layout=`) {
			t.Errorf("%s: settings popover must not contain obsolete data-layout controls:\n%s", path, gmenuSlice)
		}
	}
}

func TestConvLiveAdditiveMotionAttributesAndExactTokens(t *testing.T) {
	now := testNow
	lead := wslive.Lead{
		Activity: wslive.Activity{
			Phase:          wslive.PhaseTool,
			PhaseStartedAt: now.Add(-1 * time.Second).UnixMilli(),
			Done:           3,
			Failed:         1,
			Batches: []wslive.BatchView{
				{
					ToolNames: []string{"ws/exec.shell"},
					CallCount: 3,
					Failed:    1,
					StartedAt: now.Add(-4 * time.Second).UnixMilli(),
					EndedAt:   now.Add(-2 * time.Second).UnixMilli(),
				},
				{
					StartedAt: now.Add(-1 * time.Second).UnixMilli(),
					Running: &wslive.RunningView{
						ToolName:    "ws/git.diff",
						ArgsPreview: "HEAD~1",
						StartedAt:   now.Add(-1 * time.Second).UnixMilli(),
					},
				},
			},
		},
		TurnStartedAt:   now.Add(-5 * time.Second).UnixMilli(),
		TurnAddedTokens: 1440,
		ToolGap: &wslive.ToolSummary{
			Calls:   1,
			Batches: []wslive.ToolBatch{{Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "running-diff", Name: "ws/git.diff", ArgsPreview: "HEAD~1"}}}},
		},
	}

	view := buildSessionView(pageInputs{
		Session:  liveSession("motion-test", "/tmp/proj", now),
		Snapshot: liveSnap(now, lead),
		Now:      now,
	})
	set, err := renderSessionRegions(view, newEntryCache())
	if err != nil {
		t.Fatalf("render r-convlive: %v", err)
	}
	html := string(set[regionConvLive].HTML)
	for _, want := range []string{
		`data-phase="tool"`,
		`data-tool="ws/git.diff"`,
		`data-done="3"`,
		`data-failed="1"`,
		`data-turn-tokens="1440"`,
		`data-key="tools-live"`,
		`data-key="call-running-diff"`,
		`class="conv-row au-row au-run"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("r-convlive missing %q in:\n%s", want, html)
		}
	}

	// Estimated (~) fallback must NOT emit exact data-tokens on [data-conv-turn-tokens].
	leadEst := lead
	leadEst.TurnAddedTokens = 0
	viewEst := buildSessionView(pageInputs{
		Session:  liveSession("motion-test", "/tmp/proj", now),
		Snapshot: liveSnap(now, leadEst),
		Now:      now,
	})
	setEst, err := renderSessionRegions(viewEst, newEntryCache())
	if err != nil {
		t.Fatalf("render estimated r-convlive: %v", err)
	}
	htmlEst := string(setEst[regionConvLive].HTML)
	if !strings.Contains(htmlEst, `data-key="tools-live"`) {
		t.Errorf("live tools missing key=\"1\":\n%s", htmlEst)
	}
	if strings.Contains(htmlEst, `data-tokens=`) {
		t.Errorf("estimated turn summary must not emit exact data-tokens:\n%s", htmlEst)
	}
}

func renderLiveActivity(t *testing.T, harness string, inProcess bool, lead wslive.Lead) string {
	t.Helper()
	session := liveSession("progress", "/p", testNow)
	session.Harness, session.Hosted = harness, true
	snap := liveSnap(testNow, lead)
	snap.Adapter, snap.InProcessLive = harness, inProcess
	v := buildSessionView(pageInputs{Session: session, Snapshot: snap, Now: testNow})
	return string(mustRegions(t, v)[regionConvLive].HTML)
}

func TestConvLiveHostedMarker(t *testing.T) {
	for _, harness := range []string{"claude", "codex", "agy", "pi"} {
		t.Run(harness, func(t *testing.T) {
			for _, inProcess := range []bool{true, false} {
				// A hosted registration can outlive the in-process adapter.
				html := renderLiveActivity(t, harness, inProcess, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}})
				tag, _, _ := strings.Cut(html, ">")
				if !strings.Contains(tag, `class="conv clive"`) || strings.Contains(tag, `data-live-hosted="1"`) != inProcess ||
					(!inProcess && strings.Contains(tag, "data-live-hosted")) {
					t.Errorf("InProcessLive=%t, got %s", inProcess, tag)
				}
			}
		})
	}
}

func TestConvLivePreparingAlongsideRunningCall(t *testing.T) {
	start := testNow.Add(-time.Minute).UnixMilli()
	lead := wslive.Lead{
		Activity: wslive.Activity{
			Phase: wslive.PhaseTool, PhaseStartedAt: start,
			Batches: []wslive.BatchView{
				{Running: &wslive.RunningView{ToolName: "Read", StartedAt: start - 1000}},
				{Generating: &wslive.GeneratingView{Kind: wslive.PhaseTool, ToolName: "mcp__ws__edit", PhaseStartedAt: start, Tokens: 99}},
			},
		},
		ToolGap: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{
			{Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "reading", Name: "Read"}}},
		}},
		TurnStartedAt: start - 5000, LiveAt: start + 1000,
	}
	html := renderLiveActivity(t, "claude", true, lead)
	for _, want := range []string{
		`data-key="call-reading"`, `class="conv-row au-row au-run"`, `lead preparing edit`,
		fmt.Sprintf(`data-ms="%d" data-f="since"`, start-1000),
		fmt.Sprintf(`data-ms="%d" data-f="since"`, start),
		fmt.Sprintf(`data-ms="%d" data-f="since"`, lead.TurnStartedAt),
		fmt.Sprintf(`data-ms="%d" data-f="quiet"></time>`, lead.LiveAt),
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
	if strings.Contains(html, "~99") {
		t.Errorf("tool preparation showed a thinking estimate: %s", html)
	}
}

func TestConvLiveThinkingProgress(t *testing.T) {
	start := testNow.Add(-time.Second).UnixMilli()
	old := start - 60000
	for _, tc := range []struct {
		name       string
		inProcess  bool
		pulse      int64
		generating *wslive.GeneratingView
		wantQuiet  int64
		wantTokens bool
	}{
		{"new block after old pulse", true, old, &wslive.GeneratingView{Kind: "thinking", PhaseStartedAt: start, Tokens: 1234}, start, true},
		{"new pulse, zero tokens", true, start, &wslive.GeneratingView{Kind: "thinking", PhaseStartedAt: old}, start, false},
		{"no pulse", true, 0, &wslive.GeneratingView{Kind: "thinking", PhaseStartedAt: old, Tokens: 1234}, 0, true},
		{"no generating block", true, old, nil, 0, false},
		{"file-backed pulse", false, start, &wslive.GeneratingView{Kind: "thinking", PhaseStartedAt: old}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking, PhaseStartedAt: old}, LiveAt: tc.pulse}
			if tc.generating != nil {
				lead.Batches = []wslive.BatchView{{Generating: tc.generating}}
			}
			html := renderLiveActivity(t, "claude", tc.inProcess, lead)
			if !strings.Contains(html, "lead thinking") || strings.Contains(html, "· ~1234 tokens") != tc.wantTokens ||
				strings.Contains(html, "~") != tc.wantTokens || strings.Contains(html, "data-turn-tokens") {
				t.Errorf("wrong thinking estimate: %s", html)
			}
			if tc.wantQuiet == 0 {
				if strings.Contains(html, `data-f="quiet"`) {
					t.Errorf("unexpected quiet clock: %s", html)
				}
			} else if !strings.Contains(html, fmt.Sprintf(`data-ms="%d" data-f="quiet"></time>`, tc.wantQuiet)) {
				t.Errorf("want quiet clock from %d: %s", tc.wantQuiet, html)
			}
		})
	}
}
