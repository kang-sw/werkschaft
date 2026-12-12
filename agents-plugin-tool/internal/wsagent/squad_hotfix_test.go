package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSquadHotfixGolden(t *testing.T) {
	for _, ns := range []string{"ws", "custom"} {
		for _, orig := range []string{"main", "feature/x", "feature/<x&"} {
			for _, role := range []string{"leader", "member"} {
				for _, ended := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/%s/%v", ns, orig, role, ended), func(t *testing.T) {
						v := wsdashboard.SquadView{Worktree: "tree", LeaderID: "a", LeaderLabel: "Alpha", Attrs: []wsdashboard.SquadAttr{{Name: "extra", Value: "yes"}}, Addendum: []string{"Extra."}}
						recipient, attrs, body := "a", ` role="leader"`, squadLeaderGolden
						if role == "member" {
							recipient, attrs, body = "b", ` role="member" leader="id:a" leader-label="Alpha"`, squadMemberGolden
						}
						ev := SquadEvents{}
						var line string
						if ended {
							ev.HotfixEndedOrig = orig
							attrs += ` hotfix-event="ended"`
							if role == "leader" {
								line = "Hotfix mode ended (`%[1]s` restored): normal delegation posture is back in effect. Complete mandatory exit reconciliation (full range review sweep and regression follow-up) if not yet done."
							} else {
								line = "Hotfix mode ended on root (`%[1]s` restored): normal merge handoffs targeting `%[1]s` may resume."
							}
						} else {
							v.HotfixOrig = orig
							attrs += ` hotfix="hotfix/` + strings.NewReplacer("<", "&lt;", "&", "&amp;").Replace(orig) + `"`
							if role == "leader" {
								line = "Hotfix mode is active on `hotfix/%[1]s` (base: `%[1]s`): delegation posture is relaxed so you may inspect files, edit, build, and run commands directly on the root worktree. When finished, integrate `hotfix/%[1]s` into `%[1]s` before switching back and deleting it, then run mandatory exit reconciliation."
							} else {
								line = "Hotfix mode is active on the root worktree (`hotfix/%[1]s`, managed by the Squad Leader): hold every merge from this worktree's shared checkout (merges switch that checkout) and continue your own work until hotfix mode ends; use a pooled worktree if a merge cannot wait."
							}
						}
						cleanOrig := strings.NewReplacer("<", "‹", "&", "&amp;").Replace(orig)
						want := "<ws:squad worktree=\"tree\"" + attrs + " extra=\"yes\">\n" + strings.ReplaceAll(body, "NS", ns) + "\n" + fmt.Sprintf(line, cleanOrig) + "\nExtra.\n</ws:squad>"
						if got := RenderSquadBlockWith(v, recipient, ns, ev); got != want {
							t.Fatalf("got:\n%s\nwant:\n%s", got, want)
						}
					})
				}
			}
		}
	}
	// Preserve every existing non-hotfix golden through the compatibility wrapper.
	TestSquadGolden(t)
	v := wsdashboard.SquadView{Worktree: "tree", LeaderID: "a", HotfixOrig: "feature/x"}
	got := RenderSquadBlockWith(v, "a", "ws", SquadEvents{Leader: &SquadChange{PrevID: "p"}, HotfixEndedOrig: "old"})
	if !strings.Contains(got, `event="changed" previous-leader="id:p" hotfix="hotfix/feature/x"`) || strings.Contains(got, "hotfix-event=") {
		t.Fatal(got)
	}
}

func TestSquadHotfixEpoch(t *testing.T) {
	for _, delivery := range []string{"accepted", "rejected", "queued", "failed-steer"} {
		t.Run(delivery, func(t *testing.T) {
			c, v, _ := squadTestConv()
			before := wsstate.FileIOCounters()["file_io_total"]
			v.HotfixOrig = "feature/x"
			if got := c.compactionAmbientBlock(); !strings.Contains(got, `hotfix="hotfix/feature/x"`) {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			squadCount(t, c, 0, false)
			v.HotfixOrig = "other"
			if got := c.compactionAmbientBlock(); !strings.Contains(got, `hotfix="hotfix/other"`) || strings.Contains(got, "hotfix-event=") {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			v.HotfixOrig = ""
			got := c.compactionAmbientBlock()
			if strings.Count(got, `hotfix-event="ended"`) != 1 || !strings.Contains(got, "`other` restored") {
				t.Fatal(got)
			}
			switch delivery {
			case "rejected":
				c.compactionAmbientSettled(false)
			case "queued":
				c.compactionAmbientSteerQueued("q")
				c.compactionAmbientSteerAccepted("q")
			case "failed-steer":
				p := &fakeProc{}
				p.failSteers(func(string) bool { return true })
				c.proc = fakeSteerProc{p}
				c.turn = true
				c.steerSquadLive()
			default:
				c.compactionAmbientSettled(true)
			}
			got = c.compactionAmbientBlock()
			if (delivery != "accepted") != strings.Contains(got, `hotfix-event="ended"`) {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			squadCount(t, c, 0, false)
			v.HotfixOrig = "feature/x"
			c.compactionAmbientBlock()
			c.compactionAmbientSettled(true)
			v.HotfixOrig = ""
			c.compactionAmbientBlock()
			c.compactionAmbientSettled(false)
			c.cmpCount++
			if got = c.compactionAmbientBlock(); !strings.Contains(got, `hotfix-event="ended"`) || !strings.Contains(got, "`feature/x` restored") {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			c.cmpCount++
			if got = c.compactionAmbientBlock(); strings.Contains(got, "hotfix-event=") {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			v.HotfixOrig = "new"
			c.cmpCount++
			if got = c.compactionAmbientBlock(); !strings.Contains(got, `hotfix="hotfix/new"`) || strings.Contains(got, "hotfix-event=") {
				t.Fatal(got)
			}
			c.compactionAmbientSettled(true)
			v.HotfixOrig = ""
			v.WorktreeKey = "another"
			if got = c.compactionAmbientBlock(); strings.Contains(got, "hotfix-event=") {
				t.Fatal(got)
			}
			if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
				t.Fatalf("file ops=%d", delta)
			}
			t.Log("entry, switch, exit, unchanged and restore: file operations=0; starts=0")
		})
	}
}

func TestSquadHotfixLeadership(t *testing.T) {
	for _, id := range []string{"a", "b"} {
		c, v, _ := squadTestConv()
		c.rec.ReplyID = id
		v.HotfixOrig = "feature/x"
		c.compactionAmbientBlock()
		c.compactionAmbientSettled(true)
		v.LeaderID = "b"
		got := c.compactionAmbientBlock()
		role := "member"
		if id == "b" {
			role = "leader"
		}
		if !strings.Contains(got, `event="changed"`) || !strings.Contains(got, squadHotfixLine(role, "feature/x", false)) || c.r.HotfixRelaxed(id) != (id == "b") {
			t.Fatal(got)
		}
	}
}

func TestSquadHotfixRelaxed(t *testing.T) {
	var nilRunner *Runner
	if nilRunner.HotfixRelaxed("a") || NewRunner(Options{}).HotfixRelaxed("a") {
		t.Fatal("nil source relaxed")
	}
	c, v, ok := squadTestConv()
	c.r.opts.SquadContext = func(id string) (wsdashboard.SquadView, bool) { return *v, *ok && (id == "a" || id == "b") }
	before := wsstate.FileIOCounters()["file_io_total"]
	for _, hotfix := range []string{"", "feature/x"} {
		v.HotfixOrig = hotfix
		for _, id := range []string{"a", "b", "unknown", "child", "companion"} {
			if got := c.r.HotfixRelaxed(id); got != (id == "a" && hotfix != "") {
				t.Fatalf("%s %s: %v", id, hotfix, got)
			}
		}
	}
	*ok = false
	if c.r.HotfixRelaxed("a") {
		t.Fatal("absent projection relaxed")
	}
	if d := wsstate.FileIOCounters()["file_io_total"] - before; d != 0 {
		t.Fatal(d)
	}
}

func TestSquadHotfixNotifier(t *testing.T) {
	r := NewRunner(Options{companionLiveDebounce: time.Hour})
	t.Cleanup(r.stopSquadLive)
	active := false
	r.opts.SquadContext = func(string) (wsdashboard.SquadView, bool) {
		v := wsdashboard.SquadView{WorktreeKey: "key", Worktree: "tree", LeaderID: "running"}
		if active {
			v.HotfixOrig = "feature/x"
		}
		return v, true
	}
	var procs []*fakeProc
	for _, id := range []string{"running", "idle"} {
		c := &conv{r: r, rec: Record{ReplyID: id, Lead: true, Backend: BackendClaude}}
		c.compactionAmbientBlock()
		c.compactionAmbientSettled(true)
		p := &fakeProc{}
		procs = append(procs, p)
		c.proc = fakeSteerProc{p}
		c.turn = id == "running"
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
		t.Cleanup(func() { close(c.done); wstestutil.WaitSignal(t, "conversation stopped", joined) })
		r.convs[id] = c
	}
	active = true
	before := wsstate.FileIOCounters()["file_io_total"]
	r.NotifySquadChanged()
	// Drain the scheduled round deterministically, without waiting for the debounce.
	r.squadLive.mu.Lock()
	r.squadLive.timer.Stop()
	r.squadLive.mu.Unlock()
	r.squadLiveRound()
	for i, p := range procs {
		got, _ := p.steered()
		want := 0
		if i == 0 {
			want = 1
		}
		if len(got) != want {
			t.Fatalf("%d: %v", i, got)
		}
		if want == 1 && !strings.Contains(got[0], squadHotfixActiveLeader[:25]) {
			t.Fatal(got)
		}
	}
	if len(r.convs) != 2 {
		t.Fatal("parked lead woken")
	}
	if d := wsstate.FileIOCounters()["file_io_total"] - before; d != 0 {
		t.Fatal(d)
	}
}

func TestSquadHotfixEndedCarryCurrentRole(t *testing.T) {
	c, v, _ := squadTestConv()
	c.rec.ReplyID = "a"
	v.HotfixOrig = "feature/x"
	c.compactionAmbientBlock()
	c.compactionAmbientSettled(true)
	v.HotfixOrig = ""
	c.compactionAmbientBlock()
	c.compactionAmbientSettled(false)
	v.LeaderID = "b"
	for range 2 {
		c.cmpCount++
		got := c.compactionAmbientBlock()
		if !strings.Contains(got, `hotfix-event="ended"`) || !strings.Contains(got, squadHotfixLine("member", "feature/x", true)) || c.r.HotfixRelaxed(c.rec.ReplyID) {
			t.Fatal(got)
		}
		c.compactionAmbientSettled(false)
	}
	c.compactionAmbientBlock()
	c.compactionAmbientSettled(true)
	c.cmpCount++
	if got := c.compactionAmbientBlock(); strings.Contains(got, "hotfix-event=") {
		t.Fatal(got)
	}
}
