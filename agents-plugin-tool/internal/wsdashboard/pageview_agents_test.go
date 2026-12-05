// Agent view tests cover rows, telemetry, and activity.

package wsdashboard

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestRunningCardHasOneActivityLine pins a running direct child's activity
// line: exactly one, showing its permission wait over its running call over
// a tool call streaming its arguments, else its caption, else the idle note.
// No card keeps a live list, and an ended card has no activity line.
func TestRunningCardHasOneActivityLine(t *testing.T) {
	now := testNow
	ms := now.UnixMilli()
	fin := func(tool string) wslive.BatchView {
		return wslive.BatchView{ToolNames: []string{tool}, CallCount: 1, EndedAt: ms}
	}
	running := wslive.BatchView{Running: &wslive.RunningView{ToolName: "RunTool", ArgsPreview: "run args", StartedAt: ms}}
	generating := wslive.BatchView{Generating: &wslive.GeneratingView{Kind: wslive.PhaseTool, ToolName: "GenTool", Chars: 12, PhaseStartedAt: ms}}
	thinking := wslive.BatchView{Generating: &wslive.GeneratingView{Kind: wslive.PhaseThinking, PhaseStartedAt: ms}}
	perm := &wslive.Permission{ToolName: "PermTool", StartedAt: ms}
	const none, capt = "none", "caption"
	cases := []struct {
		name    string
		batches []wslive.BatchView
		perm    *wslive.Permission
		caption string
		want    string // the tool name the line shows, none, or capt
	}{
		{"no batches", nil, nil, "", none},
		{"thinking only", []wslive.BatchView{thinking}, nil, "", none},
		{"finished only", []wslive.BatchView{fin("F1"), fin("F2")}, nil, "", none},
		{"caption", []wslive.BatchView{fin("F1"), thinking}, nil, "Reading the spec", capt},
		{"running and finished", []wslive.BatchView{fin("F1"), fin("F2"), running}, nil, "Reading the spec", "RunTool"},
		{"generating", []wslive.BatchView{fin("F1"), generating}, nil, "", "GenTool"},
		{"generating and running", []wslive.BatchView{fin("F1"), running, generating}, nil, "", "RunTool"},
		{"permission, running, generating", []wslive.BatchView{fin("F1"), running, generating}, perm, "", "PermTool"},
		{"permission alone", nil, perm, "", "PermTool"},
	}
	for _, c := range cases {
		agent := wslive.Agent{ID: "a1", Status: wslive.StatusRunning, StartedAt: ms,
			Activity: wslive.Activity{Phase: wslive.PhaseTool, Batches: c.batches, Permission: c.perm, Caption: c.caption}}
		v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: liveSnap(now, wslive.Lead{}, agent), Now: now})
		html := renderTree(t, v)
		if strings.Contains(html, "brows live") {
			t.Errorf("%s: a card keeps a live list: %s", c.name, html)
		}
		if n := actLines(html); n != 1 {
			t.Errorf("%s: activity lines = %d, want 1: %s", c.name, n, html)
			continue
		}
		line := html[strings.Index(html, `<span class="agp-act`):]
		line = line[:strings.Index(line, `<span class="agp-acts">`)]
		switch c.want {
		case none:
			if !strings.Contains(line, `<span class="agp-det agp-none">`) {
				t.Errorf("%s: no idle note: %s", c.name, line)
			}
		case capt:
			if !strings.Contains(line, `<span class="agp-det agp-cap" title="Reading the spec">Reading the spec</span>`) {
				t.Errorf("%s: no caption: %s", c.name, line)
			}
		default:
			if !strings.Contains(line, `title="`+c.want+`"`) {
				t.Errorf("%s: line lacks %s: %s", c.name, c.want, line)
			}
		}
		switch {
		case c.want == "PermTool" && !strings.HasPrefix(line, `<span class="agp-act agp-perm">`),
			c.want == "RunTool" && !strings.Contains(line, `run args`),
			c.want == "GenTool" && !strings.Contains(line, `writing arguments`):
			t.Errorf("%s: wrong look for %s: %s", c.name, c.want, line)
		}
		if spins := strings.Contains(line, `<span class="spin"></span>`); spins != (c.want == "RunTool" || c.want == "GenTool") {
			t.Errorf("%s: spinner %v on %s: %s", c.name, spins, c.want, line)
		}
	}
	// A finished or failed agent has neither a live list nor an activity line.
	for _, status := range []string{wslive.StatusDone, wslive.StatusFailed} {
		agent := wslive.Agent{ID: "a1", Status: status, Activity: wslive.Activity{Batches: []wslive.BatchView{fin("F1")}}}
		v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: liveSnap(now, wslive.Lead{}, agent), Now: now})
		if html := renderTree(t, v); strings.Contains(html, "brows live") || actLines(html) != 0 {
			t.Errorf("%s agent renders a live line: %s", status, html)
		}
	}
}

// actLines counts the activity lines (agp-act, not the agp-acts actions) in
// html.
func actLines(html string) int {
	return strings.Count(html, `<span class="agp-act"`) + strings.Count(html, `<span class="agp-act `)
}

// TestAgentsPanelSpinsOnlyOnToolRows pins Decision "agent marks are a state
// dot": in the agents panel only live tool rows carry the rotating spinner;
// agent, lead, and peer marks pulse, phase pills and the running-subagent
// label have none. The session index row and the subagent badge keep theirs.
func TestAgentsPanelSpinsOnlyOnToolRows(t *testing.T) {
	now := testNow
	ms := now.UnixMilli()
	run := func(tool string) wslive.BatchView {
		return wslive.BatchView{Running: &wslive.RunningView{ToolName: tool, StartedAt: ms}}
	}
	busy := func(phase string) wslive.Lead {
		return wslive.Lead{Activity: wslive.Activity{Phase: phase, PhaseStartedAt: ms, Batches: []wslive.BatchView{{ToolNames: []string{"Read"}, CallCount: 1, EndedAt: ms}, run("Bash")}}}
	}
	agents := []wslive.Agent{
		{ID: "a", Status: wslive.StatusRunning, Activity: wslive.Activity{Phase: wslive.PhaseTool, Batches: []wslive.BatchView{run("Edit")}}},
		{ID: "b", ParentID: "a", Status: wslive.StatusRunning, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
	}
	sessions := map[string]Session{"samewt": liveSession("samewt", "/p", now), "otherwt": liveSession("otherwt", "/q", now)}
	snaps := map[string]*wslive.Snapshot{
		"samewt":  liveSnap(now, busy(wslive.PhaseReplying), agents...),
		"otherwt": liveSnap(now, busy(wslive.PhaseCompacting), agents...),
	}
	contacts := []Contact{{Address: "id:samewt", ReplyID: "samewt", LastExchange: now}, {Address: "id:otherwt", ReplyID: "otherwt", LastExchange: now}}
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: liveSnap(now, busy(wslive.PhaseTool), agents...), Now: now,
		Page: PageContent{Contacts: contacts}, Lookup: lookupOf(sessions, snaps)})
	html := renderTree(t, v)
	for _, want := range []string{`class="prun"`, `<span class="phase tool">`, `<span class="phase thinking">`, `<span class="phase replying">`} {
		if !strings.Contains(html, want) {
			t.Fatalf("tree lacks %q: %s", want, html)
		}
	}
	// Lead, two peers (one compact), and every running agent row pulse.
	if n := strings.Count(html, `<span class="pulse"></span>`); n < 6 {
		t.Errorf("pulsing marks = %d, want at least 6: %s", n, html)
	}
	// Remove every live tool row (a peer's, and a card's running call on its
	// activity line); no spinner may remain.
	rest := html
	spinRows := 0
	toolSpin := regexp.MustCompile(`<span class="agp-tn" title="[^"]*"><span class="spin"></span>`)
	if n := len(toolSpin.FindAllString(rest, -1)); n != 1 {
		t.Errorf("running card tool spinners = %d, want 1 (agent a's Edit): %s", n, html)
	}
	rest = toolSpin.ReplaceAllString(rest, "")
	for {
		i := strings.Index(rest, `<li class="brow live`)
		if i < 0 {
			break
		}
		j := strings.Index(rest[i:], "</li>")
		if strings.Contains(rest[i:i+j], `class="spin"`) {
			spinRows++
		}
		rest = rest[:i] + rest[i+j+len("</li>"):]
	}
	if spinRows == 0 {
		t.Errorf("no live tool row spins: %s", html)
	}
	if strings.Contains(rest, "spin") {
		t.Errorf("a spinner outside the live tool rows: %s", rest)
	}
	// Outside the agents panel the spinner stays.
	if srow := renderNamed(t, "srow", IndexRow{ReplyID: "s", Live: true, Adapter: true, Phase: wslive.PhaseTool}); !strings.Contains(srow, `<span class="phase tool"><span class="spin"></span>`) {
		t.Errorf("session index row lost its spinner: %s", srow)
	}
	if badge := renderNamed(t, "subbadge", nil); !strings.Contains(badge, `<span class="spin"></span>`) {
		t.Errorf("subagent badge lost its spinner: %s", badge)
	}
	// Reduced motion stops the pulse as it stops the spinner.
	css := mustAsset(t, "dashboard.css")
	if !strings.Contains(css, "@media (prefers-reduced-motion: reduce) { .caret { animation: none; } .spin, .pulse { animation-play-state: paused; } }") {
		t.Errorf("reduced-motion rule does not name .pulse")
	}
}

// TestRetiredPiAgentRowEndsAndLinks keeps stale Pi rows readable as ended history.
func TestRetiredPiAgentRowEndsAndLinks(t *testing.T) {
	now := testNow
	snap := liveSnap(now, wslive.Lead{},
		wslive.Agent{ID: "pi:childone", Label: "pi worker", Status: wslive.StatusRunning, AgentKind: wslive.AgentKindPi, ReplyID: "childone"},
		wslive.Agent{ID: "pi:childtwo", Label: "pi done", Status: wslive.StatusDone, AgentKind: wslive.AgentKindPi, ReplyID: "childtwo"},
		wslive.Agent{ID: "native", Label: "native", Status: wslive.StatusRunning},
	)
	runner := liveSession("childone", "/p", now)
	runner.HasBoard, runner.Agent, runner.Unlisted = false, true, true
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: snap, Now: now, Lookup: lookupOf(map[string]Session{"childone": runner}, nil)})
	html := renderTree(t, v)
	// The compact source repeats presentation marks, not full-tree rows.
	html = html[strings.Index(html, `<div class="agp-hd"`):]
	if n := strings.Count(html, `<span class="pibadge"`); n != 0 {
		t.Fatalf("Pi badge present in ended history: %s", html)
	}
	if n := strings.Count(html, `<span class="pulse"></span>`); n != 1 {
		t.Fatalf("pulses = %d, want the native running row's alone: %s", n, html)
	}
	if !strings.Contains(html, `href="/s/childone"`) {
		t.Fatalf("the pi row should link its runner conversation: %s", html)
	}
	if strings.Contains(html, `href="/s/childtwo"`) {
		t.Fatalf("a reply-id this daemon does not serve must not link: %s", html)
	}
}

func TestAgentTreeCloseControl(t *testing.T) {
	now := testNow
	snap := liveSnap(now, wslive.Lead{},
		wslive.Agent{ID: "child", ReplyID: "child-session", Label: "worker", Status: wslive.StatusRunning},
		wslive.Agent{ID: "native", Status: wslive.StatusRunning},
	)
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: snap, Now: now})
	rows := splitTreeRows(renderTree(t, v))
	if rows == nil {
		t.Fatal("tree rows did not split")
	}
	child := rows.rows["agent-child"].HTML
	if !strings.Contains(child, `<summary class="agp-sum"`) || !strings.Contains(child, `class="agp-qb agp-danger aclose" hidden data-reply-id="child-session"`) {
		t.Fatalf("child close control must be hidden by default: %s", child)
	}
	if strings.Index(child, ` aclose"`) > strings.Index(child, `</summary>`) {
		t.Fatalf("child close control must be inside its summary: %s", child)
	}
	for _, key := range []string{"agent-lead", "agent-native"} {
		if strings.Contains(rows.rows[key].HTML, ` aclose"`) {
			t.Errorf("%s must not render a close control: %s", key, rows.rows[key].HTML)
		}
	}
}

// TestAgentRowRendersHarnessBadgeWhenPresent pins that a running agent.spawn
// child with Harness renders the 2-letter harness badge in both the compact
// roster (.hb.sm) and the panel, where a running direct card's badge is full
// size and an ended card's small. Retired rows carry no running badge.
func TestAgentRowRendersHarnessBadgeWhenPresent(t *testing.T) {
	now := testNow
	snap := liveSnap(now, wslive.Lead{},
		wslive.Agent{ID: "pi:agy1", Label: "agy worker", Status: wslive.StatusRunning, AgentKind: wslive.AgentKindPi, Harness: "agy", ReplyID: "agy1"},
		wslive.Agent{ID: "pi:claude1", Label: "claude worker", Status: wslive.StatusRunning, AgentKind: wslive.AgentKindPi, Harness: "claude", ReplyID: "claude1"},
		wslive.Agent{ID: "pi:claude2", Label: "claude done", Status: wslive.StatusDone, AgentKind: wslive.AgentKindPi, Harness: "claude", ReplyID: "claude2"},
		wslive.Agent{ID: "pi:legacy1", Label: "legacy pi", Status: wslive.StatusRunning, AgentKind: wslive.AgentKindPi, ReplyID: "legacy1"},
	)
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: snap, Now: now})
	fullHTML := renderTree(t, v)
	split := strings.Index(fullHTML, `<div class="agp-hd"`)
	compactHTML, treeHTML := fullHTML[:split], fullHTML[split:]

	for label, c := range map[string]struct {
		html            string
		agy, claude, sm string
	}{
		"compact": {compactHTML, `<span class="hb sm" data-h="agy"></span>`, `<span class="hb sm" data-h="claude"></span>`, ""},
		"tree":    {treeHTML, `<span class="hb" data-h="agy"></span>`, `<span class="hb" data-h="claude"></span>`, `<span class="hb sm" data-h="claude"></span>`},
	} {
		for _, badge := range []string{c.agy, c.claude, c.sm} {
			if badge == "" {
				continue
			}
			if n := strings.Count(c.html, badge); n != 1 {
				t.Fatalf("%s: %s badges = %d, want 1: %s", label, badge, n, c.html)
			}
		}
		if n := strings.Count(c.html, `<span class="pibadge"`); n != 0 {
			t.Fatalf("%s: legacy Pi badge present: %s", label, c.html)
		}
	}
	if !strings.Contains(treeHTML, `<span class="agp-epill">sleep</span>`) {
		t.Fatalf("ended claude child should keep sleep presentation chip: %s", treeHTML)
	}
}

func TestSpawnTreeUsesOrdinaryNestingAndCountsWithoutDuplicateRows(t *testing.T) {
	now := testNow
	st := wslive.NewState("lead-key")
	st.SetAdapter("claude")
	for _, ev := range []wslive.Event{
		{Kind: wslive.KindAgent, AgentID: "pi:child", AgentKind: wslive.AgentKindPi, Harness: "claude", SessionKey: "child-key", Label: "worker", Status: wslive.StatusRunning},
		{Kind: wslive.KindAgent, AgentID: "pi:leaf", AgentKind: wslive.AgentKindPi, Harness: "claude", ParentID: "pi:child", Label: "leaf", Status: wslive.StatusDone},
		{Kind: wslive.KindAgent, AgentID: "harness-child", SessionKey: "child-key", Label: "duplicate", Status: wslive.StatusRunning},
	} {
		if _, err := st.Apply(ev, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	snap := st.Snapshot(now.UnixMilli())
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: &snap, Now: now})
	if len(v.Tree.Agents) != 1 || v.Tree.Agents[0].ID != "pi:child" || len(v.Tree.Agents[0].Children) != 1 || v.Tree.Agents[0].Children[0].ID != "pi:leaf" {
		t.Fatalf("spawn tree = %+v", v.Tree.Agents)
	}
	if v.Tree.Running != 1 || v.Tree.Finished != 1 || v.Tree.Failed != 0 {
		t.Fatalf("counts = %d/%d/%d", v.Tree.Running, v.Tree.Finished, v.Tree.Failed)
	}
	html := renderTree(t, v)
	if !strings.Contains(html, "worker") || !strings.Contains(html, "leaf") || strings.Contains(html, "duplicate") {
		t.Fatalf("ordinary agents pane lost/duplicated a row: %s", html)
	}
}

// TestAgentRowStats pins a card's telemetry row (agp-r2): its id slug, model
// with effort, context, and the rounded output rate; a value the adapter did
// not send leaves its stat out (no placeholder), and an ended card keeps its
// model, effort and context but shows no rate. A direct card with a known
// context window draws the bar with used / window and percent; any other
// card shows the token count alone.
func TestAgentRowStats(t *testing.T) {
	d1 := AgentPanel{Depth: 1}
	full := wslive.Agent{ID: "a", Status: wslive.StatusRunning, Model: "claude-opus-5-5", Effort: "high", ContextTokens: 48_211, OutputTps: 61.6}
	html := renderNamed(t, "agent", AgentNode{Agent: full, Panel: d1})
	for _, want := range []string{`<span class="agp-r2"><span class="agp-slug" title="a">a</span>`,
		`<span class="amodel agp-model" title="model: claude-opus-5-5">claude-opus-5-5 · <span class="aeff" title="effort: high">high</span></span>`,
		`title="context: 48211 tokens"><span class="agp-ctxt">48.2k</span>`, `<span class="atps" title="output: 62 tokens/s">62 t/s</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("full row lacks %s: %s", want, html)
		}
	}
	bar := d1
	bar.CtxUsed, bar.CtxMax, bar.CtxLevel = 48_211, 200_000, "ok"
	html = renderNamed(t, "agent", AgentNode{Agent: full, Panel: bar})
	if want := `<span class="agp-bar"><i style="width:24%"></i></span><span class="agp-ctxt">48.2k / 200k · <b>24%</b></span>`; !strings.Contains(html, want) {
		t.Errorf("direct card with a window lacks its bar %s: %s", want, html)
	}
	kid := bar
	kid.Depth = 2
	if html = renderNamed(t, "agent", AgentNode{Agent: full, Panel: kid}); strings.Contains(html, "agp-bar") || !strings.Contains(html, `<span class="agp-ctxt">48.2k</span>`) {
		t.Errorf("a grandchild card draws a bar: %s", html)
	}

	partial := wslive.Agent{ID: "b", Status: wslive.StatusRunning, Effort: "low"}
	html = renderNamed(t, "agent", AgentNode{Agent: partial, Panel: d1})
	if !strings.Contains(html, `<span class="amodel agp-model"><span class="aeff" title="effort: low">low</span></span>`) || strings.Contains(html, "agp-ctx") {
		t.Errorf("effort-only row = %s", html)
	}
	noEffort := wslive.Agent{ID: "d", Status: wslive.StatusRunning, Model: "claude-sonnet-4-5", ContextTokens: 41_000}
	html = renderNamed(t, "agent", AgentNode{Agent: noEffort, Panel: d1})
	if !strings.Contains(html, `<span class="amodel agp-model" title="model: claude-sonnet-4-5">claude-sonnet-4-5</span>`) || strings.Contains(html, "aeff") {
		t.Errorf("a row without a recorded effort renders one: %s", html)
	}
	if html = renderNamed(t, "agent", AgentNode{Agent: wslive.Agent{ID: "c", Status: wslive.StatusRunning}, Panel: d1}); strings.Contains(html, "agp-model") || strings.Contains(html, "agp-ctx") || strings.Contains(html, "atps") {
		t.Errorf("a row without telemetry renders a stat: %s", html)
	}

	ended := full
	ended.Status, ended.EndedAt = wslive.StatusDone, testNow.UnixMilli()
	html = renderNamed(t, "agent", AgentNode{Agent: ended, Panel: d1})
	if !strings.Contains(html, `class="amodel agp-model"`) || !strings.Contains(html, `class="aeff"`) || !strings.Contains(html, `class="agp-ctxt"`) || strings.Contains(html, "atps") {
		t.Errorf("ended row = %s", html)
	}
	if js := mustAsset(t, "dashboard.js"); strings.Contains(js, "agentTip") {
		t.Errorf("dashboard.js still carries the stats hover card")
	}
}

// TestAgentActiveTime keeps elapsed working time separate from the time since
// completion, including a held Pi row that is marked running but is idle.
func TestAgentActiveTime(t *testing.T) {
	start := testNow.UnixMilli()
	running := AgentNode{Agent: wslive.Agent{ID: "pi:1", Status: wslive.StatusRunning, ActiveMs: 12_000, TurnStartedAt: start, EndedAt: start - 60_000}}
	html := renderNamed(t, "agent", running)
	want := fmt.Sprintf(`data-ms="%d" data-f="since"`, start-12_000)
	if !strings.Contains(html, want) || strings.Contains(html, `data-f="ago"`) {
		t.Errorf("running active time = %s; want %s and no ago", html, want)
	}

	running.TurnStartedAt = 0 // held but no turn is working
	html = renderNamed(t, "agent", running)
	if !strings.Contains(html, `data-span="12000">12s`) || strings.Contains(html, `data-f="since"`) {
		t.Errorf("held idle active time = %s", html)
	}

	// An ended card's elapsed slot reads the time since it ended; without an
	// end it falls back to its active time, and without either it is empty.
	ended := AgentNode{Agent: wslive.Agent{ID: "done", Status: wslive.StatusDone, ActiveMs: 72_000, EndedAt: start, ContextTokens: 1000}, Panel: AgentPanel{Depth: 1}}
	html = renderNamed(t, "agent", ended)
	el := html[strings.Index(html, `<span class="agp-el">`):]
	el = el[:strings.Index(el, "</span>")]
	if !strings.Contains(el, `data-f="ago"`) || strings.Contains(html, `data-f="since"`) {
		t.Errorf("finished elapsed slot = %s", el)
	}

	ended.EndedAt = 0
	html = renderNamed(t, "agent", ended)
	if !strings.Contains(html, `data-span="72000">1m 12s`) {
		t.Errorf("finished row without an end lacks its active time: %s", html)
	}

	ended.ActiveMs = 0 // older snapshots have no accumulated timing
	html = renderNamed(t, "agent", ended)
	if strings.Contains(html, `data-span="0"`) || !strings.Contains(html, `<span class="agp-el"></span>`) {
		t.Errorf("finished row with unknown active time has a duration: %s", html)
	}
}
