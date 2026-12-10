package wsdashboard

import (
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
			Calls:      3,
			Failed:     1,
			DurationMs: 2500,
			InBytes:    400,
			OutBytes:   1200,
			Batches:    []wslive.ToolBatch{{Names: []string{"ws/exec.shell"}, Calls: 3, Failed: 1, DurationMs: 2500}},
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
		`data-tokens="1440"`,
		`data-conv-turn-tokens`,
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
	if !strings.Contains(htmlEst, `data-estimated="1"`) {
		t.Errorf("estimated turn summary missing data-estimated=\"1\":\n%s", htmlEst)
	}
	if strings.Contains(htmlEst, `data-tokens=`) {
		t.Errorf("estimated turn summary must not emit exact data-tokens:\n%s", htmlEst)
	}
}
