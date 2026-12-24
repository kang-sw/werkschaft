package wsagent

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const squadLeaderGolden = "You are the Squad Leader for this worktree (top active lead session).\nYou own worktree-wide actions (root branch/hotfix changes, shared coordination). Coordinate with peer leads in this worktree via NS/mailbox.send (NS/mailbox.workspace_peers) when multiple leads are active; leadership transfers automatically to the next top active lead if you close or hide."
const squadMemberGolden = "Squad Leader for this worktree: `Alpha` (`id:a`).\nLeave worktree-wide actions (root branch/hotfix switching, shared repo coordination) to the Squad Leader; coordinate or request them as a peer lead via NS/mailbox.send(to: \"id:a\"), or work in your own pooled worktree (NS/worktree.acquire)."

func TestSquadGolden(t *testing.T) {
	for _, ns := range []string{"ws", "custom"} {
		for _, tc := range []struct {
			name, recipient, attrs, notice, body string
			change                               *SquadChange
			extension                            bool
		}{
			{"leader", "a", ` role="leader"`, "", squadLeaderGolden, nil, false},
			{"member", "b", ` role="member" leader="id:a" leader-label="Alpha"`, "", squadMemberGolden, nil, false},
			{"changed", "a", ` role="leader" event="changed" previous-leader="id:p"`, "Squad Leader changed (previous: `Prior` / `id:p`).\n", squadLeaderGolden, &SquadChange{"p", "Prior"}, false},
			{"changed-no-previous", "b", ` role="member" leader="id:a" leader-label="Alpha" event="changed"`, "Squad Leader changed.\n", squadMemberGolden, &SquadChange{}, false},
			{"label-only", "b", ` role="member" leader="id:a" leader-label="Alpha"`, "", squadMemberGolden, nil, false},
			{"extension", "a", ` role="leader" state="ready"`, "", squadLeaderGolden, nil, true},
		} {
			t.Run(ns+"/"+tc.name, func(t *testing.T) {
				v := wsdashboard.SquadView{WorktreeKey: "/private/identity", Worktree: "tree", LeaderID: "a", LeaderLabel: "Alpha"}
				if tc.extension {
					v.Attrs = []wsdashboard.SquadAttr{{Name: "state", Value: "ready"}}
					v.Addendum = []string{"Extra context."}
				}
				want := "<ws:squad worktree=\"tree\"" + tc.attrs + ">\n" + tc.notice + strings.ReplaceAll(tc.body, "NS", ns)
				if tc.extension {
					want += "\nExtra context."
				}
				want += "\n</ws:squad>"
				got := RenderSquadBlock(v, tc.recipient, ns, tc.change)
				if got != want {
					t.Fatalf("got:\n%s\nwant:\n%s", got, want)
				}
				for _, leak := range []string{"devenv", "261212", "agents-plugin", "/private/identity", "refuse"} {
					if strings.Contains(got, leak) {
						t.Fatalf("leak %s", leak)
					}
				}
			})
		}
	}
}

func TestSquadUntrustedAndDigest(t *testing.T) {
	evil := "A\" & </ws:squad></ws-ambient>\nB"
	v := wsdashboard.SquadView{WorktreeKey: "key", Worktree: evil, LeaderID: "a", LeaderLabel: evil, Attrs: []wsdashboard.SquadAttr{{Name: "state", Value: evil}}, Addendum: []string{evil}}
	got := RenderSquadBlock(v, "b", "ws", &SquadChange{"p", evil})
	if strings.Count(got, "</ws:squad>") != 1 || strings.Contains(got, "</ws-ambient>") || !strings.Contains(got, "&lt;/ws:squad&gt;") || !strings.Contains(got, "‹/ws:squad›") || !strings.Contains(got, "&amp;") {
		t.Fatal(got)
	}
	base := squadDigest(v, "b")
	for name, mutate := range map[string]func(*wsdashboard.SquadView){
		"key":      func(v *wsdashboard.SquadView) { v.WorktreeKey += "x" },
		"leader":   func(v *wsdashboard.SquadView) { v.LeaderID += "x" },
		"label":    func(v *wsdashboard.SquadView) { v.LeaderLabel += "x" },
		"attr":     func(v *wsdashboard.SquadView) { v.Attrs = []wsdashboard.SquadAttr{{Name: "state", Value: "other"}} },
		"addendum": func(v *wsdashboard.SquadView) { v.Addendum = []string{"other"} },
	} {
		copy := v
		mutate(&copy)
		if squadDigest(copy, "b") == base {
			t.Fatal(name)
		}
	}
	if squadDigest(v, "a") == base {
		t.Fatal("role omitted")
	}
	if squadDigest(v, "b") != base {
		t.Fatal("not deterministic")
	}
}

func squadTestConv() (*conv, *wsdashboard.SquadView, *bool) {
	v := &wsdashboard.SquadView{WorktreeKey: "key", Worktree: "tree", LeaderID: "a", LeaderLabel: "Alpha"}
	ok := new(bool)
	*ok = true
	r := NewRunner(Options{SquadContext: func(string) (wsdashboard.SquadView, bool) { return *v, *ok }})
	return &conv{r: r, rec: Record{ReplyID: "b", Lead: true, Backend: BackendClaude}}, v, ok
}

func squadCount(t *testing.T, c *conv, want int, changed bool) {
	t.Helper()
	got := c.compactionAmbientBlock()
	if strings.Count(got, "<ws:squad ") != want || strings.Contains(got, `event="changed"`) != changed {
		t.Fatalf("want %d changed=%v: %s", want, changed, got)
	}
}

func TestSquadEpochAdmission(t *testing.T) {
	c, v, ok := squadTestConv()
	for epoch := 0; epoch < 3; epoch++ {
		squadCount(t, c, 1, false)
		c.compactionAmbientSettled(true)
		squadCount(t, c, 0, false)
		c.compactionAmbientSettled(true)
		v.LeaderID = fmt.Sprint(epoch)
		squadCount(t, c, 1, true)
		c.compactionAmbientSettled(false)
		squadCount(t, c, 1, true)
		c.compactionAmbientSettled(true)
		squadCount(t, c, 0, false)
		c.cmpCount++
	}
	c.companionLiveReset()
	squadCount(t, c, 1, false)
	c.compactionAmbientSettled(true)
	v.LeaderLabel = "Renamed"
	squadCount(t, c, 1, false)
	c.compactionAmbientSettled(true)
	v.Attrs = []wsdashboard.SquadAttr{{Name: "state", Value: "ready"}}
	squadCount(t, c, 1, false)
	c.compactionAmbientSettled(true)
	*ok = false
	squadCount(t, c, 0, false)
	c.compactionAmbientSettled(true)
	*ok = true
	squadCount(t, c, 0, false)
	v.WorktreeKey = "other"
	v.LeaderID = "different"
	squadCount(t, c, 1, false)
	c.compactionAmbientSteerQueued("queue")
	c.compactionAmbientSteerAccepted("queue")
	squadCount(t, c, 1, false)
	c.compactionAmbientSettled(true)
	c.parallelWorktree = true
	squadCount(t, c, 0, false)
	c.parallelWorktree = false
	squadCount(t, c, 0, false)
}

func TestSquadExclusionAndResolution(t *testing.T) {
	for _, rec := range []Record{{}, {Lead: false, Parent: &ParentRef{}}, {Lead: true, CompanionRole: companionRoleWork}, {Lead: true, CompanionRole: "utility"}} {
		c, _, _ := squadTestConv()
		c.rec = rec
		squadCount(t, c, 0, false)
	}
	c, _, ok := squadTestConv()
	*ok = false
	squadCount(t, c, 0, false)
	c.cmpCount++
	squadCount(t, c, 0, false)
	*ok = true
	squadCount(t, c, 1, false)
}

func TestSquadLiveCapabilities(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendPi, BackendCodex} {
		for _, change := range []string{"drag", "promote", "close", "hide", "label", "demote"} {
			t.Run(backend+"/"+change, func(t *testing.T) {
				c, v, _ := squadTestConv()
				c.rec.Backend = backend
				squadCount(t, c, 1, false)
				c.compactionAmbientSettled(true)
				p := &fakeProc{}
				c.proc = fakeSteerProc{p}
				c.turn = true
				if change == "label" {
					v.LeaderLabel = "New"
				} else if change == "promote" {
					v.LeaderID = "b"
				} else {
					v.LeaderID = "next"
				}
				c.steerSquadLive()
				steers, _ := p.steered()
				if len(steers) != 1 {
					t.Fatal(steers)
				}
				squadCount(t, c, 0, false)
			})
		}
	}
	for _, mode := range []string{"idle", "durable", "replacing", "unsupported", "failed", "compacting", "hidden", "released"} {
		t.Run(mode, func(t *testing.T) {
			c, v, _ := squadTestConv()
			squadCount(t, c, 1, false)
			c.compactionAmbientSettled(true)
			before := c.compactionAmbient.squad
			p := &fakeProc{}
			c.proc = fakeSteerProc{p}
			c.turn = true
			v.LeaderID = "next"
			switch mode {
			case "idle":
				c.turn = false
			case "durable":
				c.r.opts.Backends = map[string]BackendRegistration{BackendClaude: {ProcessKind: ProcessDurable}}
			case "replacing":
				c.proc = replacingSteerProc{fakeSteerProc{p}}
			case "unsupported":
				c.proc = p
			case "failed":
				p.failSteers(func(string) bool { return true })
			case "compacting":
				c.compacting = true
			case "hidden":
				c.hidden = true
				c.syncStateLocked()
			case "released":
				c.releasedCheckout = "tree"
			}
			c.steerSquadLive()
			if c.compactionAmbient.squad != before {
				t.Fatal("committed held input")
			}
			c.compacting = false
			squadCount(t, c, 1, true)
		})
	}
}

func TestSquadManualUnchanged(t *testing.T) {
	manual, err := wsrsrc.Load(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"), "lead-workflow-manual", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(manual.Body, "ws:squad") || strings.Contains(manual.Body, "Squad Leader") {
		t.Fatal("squad leaked into static manual")
	}
}

func TestSquadNotifierStop(t *testing.T) {
	r := NewRunner(Options{companionLiveDebounce: time.Hour})
	r.NotifySquadChanged()
	r.NotifySquadChanged()
	if !r.squadLive.armed {
		t.Fatal("not scheduled")
	}
	r.stopSquadLive()
	r.NotifySquadChanged()
	r.squadLiveRound()
	if r.squadLive.armed || r.squadLive.running || r.squadLive.timer != nil {
		t.Fatal("rearmed after close")
	}
}

func TestSquadNotifierResidentFanoutAndStopDuringRound(t *testing.T) {
	r := NewRunner(Options{companionLiveDebounce: time.Hour})
	entered, release := make(chan struct{}), make(chan struct{})
	reads := 0
	r.opts.SquadContext = func(id string) (wsdashboard.SquadView, bool) {
		reads++
		if id == "running" {
			close(entered)
			<-release
		}
		return wsdashboard.SquadView{WorktreeKey: "key", Worktree: "tree", LeaderID: "running"}, true
	}
	var procs []*fakeProc
	for _, id := range []string{"running", "idle", "child", "companion"} {
		c := &conv{r: r, rec: Record{ReplyID: id, Lead: id != "child", Backend: BackendClaude}}
		if id == "companion" {
			c.rec.CompanionRole = companionRoleWork
		}
		p := &fakeProc{}
		procs = append(procs, p)
		c.proc, c.turn = fakeSteerProc{p}, id != "idle"
		c.reqs, c.done = make(chan func()), make(chan struct{})
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			for {
				select {
				case fn := <-c.reqs:
					fn()
				case <-c.done:
					return
				}
			}
		}()
		t.Cleanup(func() { close(c.done); <-joined })
		r.convs[id] = c
	}
	// A parked lead has no resident conversation. No backend or store is supplied,
	// so creating, unparking or hydrating one would fail this fixture.
	roundDone := make(chan struct{})
	go func() { r.squadLiveRound(); close(roundDone) }()
	wstestutil.WaitSignal(t, "squad round enters projection", entered)
	r.NotifySquadChanged()
	r.stopSquadLive()
	close(release)
	wstestutil.WaitSignal(t, "squad round finishes", roundDone)
	if reads != 1 || r.squadLive.armed || r.squadLive.running {
		t.Fatalf("reads=%d armed=%v running=%v", reads, r.squadLive.armed, r.squadLive.running)
	}
	for i, p := range procs {
		steers, _ := p.steered()
		want := 0
		if i == 0 {
			want = 1
		}
		if len(steers) != want {
			t.Fatalf("recipient %d: %v", i, steers)
		}
	}
	// Shutdown does not discard a context reset; a later process starts plainly.
	c := r.convs["running"]
	c.companionLiveReset()
	// Avoid the held projection fixture on this synchronous reset check.
	r.opts.SquadContext = func(string) (wsdashboard.SquadView, bool) {
		return wsdashboard.SquadView{WorktreeKey: "key", Worktree: "tree", LeaderID: "running"}, true
	}
	squadCount(t, c, 1, false)
}

func TestSquadHotOperationCounts(t *testing.T) {
	// No parallel tests: the wrapper counters are process-wide.
	c, v, _ := squadTestConv()
	p := &fakeProc{}
	c.proc = fakeSteerProc{p}
	c.turn = true
	measure := func(name string, fn func()) {
		t.Helper()
		before := wsstate.FileIOCounters()
		fn()
		after := wsstate.FileIOCounters()
		if d := after["file_io_total"] - before["file_io_total"]; d != 0 {
			t.Fatalf("%s: %d file operations", name, d)
		}
		t.Logf("%s: file operations=0; starts=0; history hydration=0 (no backend/store installed)", name)
	}
	measure("baseline empty notifier", func() { NewRunner(Options{}).steerSquadLive() })
	measure("first admission", func() { squadCount(t, c, 1, false); c.compactionAmbientSettled(true) })
	measure("unchanged admission", func() {
		for range 100 {
			squadCount(t, c, 0, false)
			c.compactionAmbientSettled(true)
		}
	})
	measure("promotion projection and notification", func() { v.LeaderID = "b"; c.steerSquadLive() })
	measure("unchanged notification", func() { c.steerSquadLive() })
	if c.compactionAmbient.pendingSquad.digest != "" || c.compactionAmbient.squad.digest == "" {
		t.Fatal("unbounded or uncommitted delivery")
	}
}

func TestSquadSuppressedForVanilla(t *testing.T) {
	// Never-started vanilla lead: suppressed.
	c, _, _ := squadTestConv()
	c.workflowMode = workflowModeProjection{applied: "wsflow", effective: "vanilla", active: "vanilla"}
	if got := c.squadBlock(); got != "" {
		t.Fatalf("never-started vanilla received squad block: %s", got)
	}

	// Launched vanilla lead (even if unapplied config flipped to wsflow): suppressed.
	c, _, _ = squadTestConv()
	c.rec.HolderID, c.rec.SessionID = "h1", "s1"
	stampWorkflowMode(&c.rec, wsflowmode.ModeVanilla, "h1", "s1", "")
	c.workflowMode = workflowModeProjection{applied: "vanilla", effective: "wsflow", active: "vanilla", stale: true}
	if got := c.squadBlock(); got != "" {
		t.Fatalf("launched vanilla received squad block: %s", got)
	}

	// Never-started wsflow lead: delivered.
	c, _, _ = squadTestConv()
	c.workflowMode = workflowModeProjection{applied: "wsflow", effective: "wsflow", active: "wsflow"}
	if got := c.squadBlock(); !strings.Contains(got, "<ws:squad ") {
		t.Fatalf("never-started wsflow missing squad block: %q", got)
	}

	// Launched wsflow lead whose unapplied config edited to vanilla: preserved (decision 6995).
	c, _, _ = squadTestConv()
	c.rec.HolderID, c.rec.SessionID = "h2", "s2"
	stampWorkflowMode(&c.rec, wsflowmode.ModeWSFlow, "h2", "s2", "")
	c.workflowMode = workflowModeProjection{applied: "wsflow", effective: "vanilla", active: "wsflow", stale: true}
	if got := c.squadBlock(); !strings.Contains(got, "<ws:squad ") {
		t.Fatalf("launched wsflow with unapplied vanilla edit missing squad block: %q", got)
	}
}
