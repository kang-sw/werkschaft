package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// compactingSession is a hosted session in a retire-first compaction's
// summarizer window: the holder exited (HostStopped, HostPID 0, exit
// metadata) while the session itself stays live.
func compactingSession(reason string) Session {
	s := liveSession("cmp", "/project", testNow)
	code := 0
	s.Hosted, s.HostStopped, s.HostPID = true, true, 0
	s.HostExitCode, s.HostExitReason, s.HostStoppedAt = &code, reason, stampFor(testNow)
	return s
}

func compactingMeta(on bool) railHistoryMeta {
	return railHistoryMeta{"cmp": {Backend: "pi", Compacting: on}}
}

func compactingSnap(phase string) *wslive.Snapshot {
	return liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: phase, PhaseStartedAt: testNow.UnixMilli()}})
}

func renderCompactingRail(t *testing.T, row RailRow) string {
	t.Helper()
	region, err := renderRailRegion(RailView{Workspaces: []RailWorkspace{{Path: "/project", Sessions: []RailRow{row}}}}, "en")
	if err != nil {
		t.Fatal(err)
	}
	return string(region.HTML)
}

func renderCompactingSession(t *testing.T, s Session, snap *wslive.Snapshot, compacting bool) (head, tree, live string, view SessionView) {
	t.Helper()
	view = buildSessionView(pageInputs{Session: s, Snapshot: snap, Now: testNow, Compacting: compacting, Lookup: lookupOf(nil, nil)})
	regions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(regions[regionHead].HTML), string(regions[regionTree].HTML), string(regions[regionConvLive].HTML), view
}

func renderCompactingIndex(t *testing.T, s Session, snap *wslive.Snapshot, compacting bool) (string, IndexView) {
	t.Helper()
	view := buildIndexView([]indexInput{{Session: s, Snapshot: snap, Compacting: compacting}}, testNow, "test")
	regions, err := renderIndexRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	return string(regions[regionSessions].HTML), view
}

func assertContains(t *testing.T, name, html string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(html, w) {
			t.Errorf("%s lacks %q:\n%s", name, w, html)
		}
	}
	for _, a := range absent {
		if strings.Contains(html, a) {
			t.Errorf("%s unexpectedly contains %q:\n%s", name, a, html)
		}
	}
}

func TestRailRowCompactingOverridesHostStopped(t *testing.T) {
	for _, phase := range []string{wslive.PhaseCompacting, wslive.PhaseIdle} {
		t.Run(phase, func(t *testing.T) {
			s := compactingSession("child_exited")
			row := railRow(railInput{Session: s, Snapshot: compactingSnap(phase), AgentMeta: compactingMeta(true)}, true, testNow)
			if !row.Compacting || !row.Working || row.ActStage != RailActCompacting || row.Stopped() || row.Exit != nil {
				t.Fatalf("row compacting=%v working=%v stage=%q stopped=%v exit=%+v", row.Compacting, row.Working, row.ActStage, row.Stopped(), row.Exit)
			}
			if row.Hover.Stale || row.Hover.Act == nil || row.Hover.Act.Kind != ActCompacting {
				t.Fatalf("hover stale=%v act=%+v", row.Hover.Stale, row.Hover.Act)
			}
			html := renderCompactingRail(t, row)
			assertContains(t, "rail", html,
				[]string{`class="rhc-pill compact"`, `data-act="compacting"`},
				[]string{`class="rs stopped`, `class="rstate"`, `host-exit`})
		})
	}
}

func TestRailRowCompactingRevertsWhenMetaClears(t *testing.T) {
	for _, tc := range []struct {
		reason    string
		lifecycle SessionLifecycle
	}{{"child_exited", SessionStopped}, {"stop", SessionAsleep}} {
		t.Run(tc.reason, func(t *testing.T) {
			s := compactingSession(tc.reason)
			snap := compactingSnap(wslive.PhaseCompacting)
			got := railRow(railInput{Session: s, Snapshot: snap, AgentMeta: compactingMeta(false)}, true, testNow)
			base := railRow(railInput{Session: s, Snapshot: snap}, true, testNow)
			if got.Compacting || got.Working || got.ActStage != "" || !got.Stopped() || got.Exit == nil || !got.Hover.Stale || got.Lifecycle != tc.lifecycle {
				t.Fatalf("row compacting=%v working=%v stage=%q stopped=%v exit=%+v stale=%v lifecycle=%s", got.Compacting, got.Working, got.ActStage, got.Stopped(), got.Exit, got.Hover.Stale, got.Lifecycle)
			}
			html, baseHTML := renderCompactingRail(t, got), renderCompactingRail(t, base)
			if html != baseHTML {
				t.Errorf("Compacting=false rail differs from the no-meta rail:\n%s\n---\n%s", html, baseHTML)
			}
			assertContains(t, "rail", html, []string{`class="rs stopped`, `host-exit`}, []string{`rhc-pill compact`, `data-act="compacting"`})
		})
	}
}

func TestRailRowCompactingIgnoredOutsideLiveHosted(t *testing.T) {
	archived := compactingSession("child_exited")
	archived.Hidden = true
	deleted := compactingSession("child_exited")
	deleted.EndedAt = stampFor(testNow)
	unhosted := compactingSession("child_exited")
	unhosted.Hosted = false
	for name, s := range map[string]Session{"archived": archived, "pending_deletion": deleted, "unhosted": unhosted} {
		t.Run(name, func(t *testing.T) {
			snap := compactingSnap(wslive.PhaseCompacting)
			got := railRow(railInput{Session: s, Snapshot: snap, AgentMeta: compactingMeta(true)}, true, testNow)
			base := railRow(railInput{Session: s, Snapshot: snap, AgentMeta: compactingMeta(false)}, true, testNow)
			if got.Compacting {
				t.Fatal("Compacting set")
			}
			if html, baseHTML := renderCompactingRail(t, got), renderCompactingRail(t, base); html != baseHTML {
				t.Errorf("rail changed by Compacting meta:\n%s\n---\n%s", html, baseHTML)
			}
			_, view := renderCompactingIndex(t, s, snap, true)
			for _, g := range view.Projects {
				for _, r := range g.Sessions {
					if r.Compacting {
						t.Error("index row Compacting set")
					}
				}
			}
			if _, _, _, sv := renderCompactingSession(t, s, snap, true); sv.Compacting {
				t.Error("session view Compacting set")
			}
		})
	}
}

func TestSessionViewCompactingHead(t *testing.T) {
	s := compactingSession("child_exited")
	snap := compactingSnap(wslive.PhaseCompacting)
	head, tree, live, view := renderCompactingSession(t, s, snap, true)
	if !view.Compacting {
		t.Fatal("view not Compacting")
	}
	assertContains(t, "head", head,
		[]string{`<span class="phase compacting"><span class="spin"></span>`, `data-compacting="1"`},
		[]string{`ended-chip`, `>Stopped<`, `class="nolive"`, `host-exit`})
	assertContains(t, "convlive", live, []string{`boundary-badge compaction`}, nil)
	assertContains(t, "tree", tree, []string{`phase compacting`}, nil)

	head, _, _, view = renderCompactingSession(t, s, snap, false)
	if view.Compacting {
		t.Fatal("view Compacting without meta")
	}
	assertContains(t, "reverted head", head, []string{`ended-chip`}, []string{`data-compacting`})
}

func TestIndexViewCompactingRow(t *testing.T) {
	s := compactingSession("child_exited")
	snap := compactingSnap(wslive.PhaseCompacting)
	html, view := renderCompactingIndex(t, s, snap, true)
	if view.Busy != 1 {
		t.Errorf("busy=%d, want 1", view.Busy)
	}
	assertContains(t, "index", html, []string{`<span class="phase compacting">`}, []string{`host-exit`, `>Stopped<`})

	html, view = renderCompactingIndex(t, s, snap, false)
	if view.Busy != 0 {
		t.Errorf("reverted busy=%d, want 0", view.Busy)
	}
	assertContains(t, "reverted index", html, []string{`Stopped`}, []string{`phase compacting`})
}
