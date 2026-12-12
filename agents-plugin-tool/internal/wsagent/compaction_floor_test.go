package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The rotation fixture must expose the same synthetic-audit sink as the
// stream process, so warning diagnostics can be distinguished from cuts.
func (p *wsCompactProc) recordAuditEvent(_ string, ev wsaudit.Envelope) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.auditEvents = append(p.auditEvents, ev)
}

func floorSession(t *testing.T, lead bool) (*Runner, *wsCompactBackend, *conv) {
	t.Helper()
	if !lead {
		return rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	}
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendCodex, wsconfig.CompactionModeWS, nil)
	if _, err := r.Send(id, "initial lead task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "lead initial input", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process"
		}
		sends, _ := p.sent()
		return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
	})
	c := r.conv(id)
	c.do(func() {}) // join acceptance after the fake Send
	return r, b, c
}

func floorUsage(c *conv, tokens, window int64) {
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: window}})
}

func floorDelivered(c *conv) {
	c.compactFloorCheck = compactionFloorAwaitDelivery
	note := "<ws-restore cause=\"compaction\">restored state</ws-restore>"
	c.measurePendingCompactionNote(note, note)
	c.acceptPendingNote()
}

func floorEvents(p *wsCompactProc, subkind string) []wsaudit.Envelope {
	_, all := p.audits()
	var out []wsaudit.Envelope
	for _, ev := range all {
		if ev.Kind == wsaudit.KindSystem && ev.Subkind == subkind {
			out = append(out, ev)
		}
	}
	return out
}

func floorAssertCount(t *testing.T, c *conv, want int) {
	t.Helper()
	if got := c.state().CompactionWarnings; got != want {
		t.Fatalf("warnings = %d, want %d", got, want)
	}
}

func TestCompactionWarningHealthyRotationsNeverCount(t *testing.T) {
	_, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.do(func() {
		c.setStatus(func() { c.contextWindow = 1000 })
		for i := 0; i < 30; i++ {
			floorDelivered(c)
			floorUsage(c, 549, 1000)
			// A long turn's later growth must not be mistaken for its initial floor.
			floorUsage(c, 790, 1000)
		}
	})
	floorAssertCount(t, c, 0)
	if events := floorEvents(b.latest(), "compaction_floor_high"); len(events) != 0 {
		t.Fatalf("healthy rotations emitted diagnostics: %+v", events)
	}
}

func TestCompactionFloorCheckSkippedWithoutContextWindow(t *testing.T) {
	_, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.do(func() {
		c.setStatus(func() { c.contextWindow = 0 })
		floorDelivered(c)
		floorUsage(c, 600, 0)
		if c.compactFloorCheck != compactionFloorOff {
			t.Error("unknown window did not consume the check")
		}
		floorUsage(c, 600, 1000)
	})
	floorAssertCount(t, c, 0)
	if events := floorEvents(b.latest(), "compaction_floor_high"); len(events) != 0 {
		t.Fatalf("unknown window emitted diagnostics: %+v", events)
	}
}

func TestCompactionFloorCheckReadsFirstUsageAfterRestoreDelivery(t *testing.T) {
	for _, first := range []int64{549, 550} {
		t.Run(fmt.Sprint(first), func(t *testing.T) {
			_, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
			c.do(func() {
				c.setStatus(func() { c.contextWindow = 1000 })
				c.compactFloorCheck = compactionFloorAwaitDelivery
				floorUsage(c, 900, 1000)
				floorUsage(c, 400, 1000) // a low sample must not clear the pending check
				if c.cmpWarn != 0 || c.compactFloorCheck != compactionFloorAwaitDelivery {
					t.Error("usage before delivery consumed the check")
				}
				note := "<ws-restore cause=\"compaction\">state</ws-restore>"
				c.measurePendingCompactionNote(note, note)
				floorUsage(c, 600, 1000) // rendering alone is not delivery
				if c.cmpWarn != 0 {
					t.Error("render acknowledged delivery")
				}
				c.acceptPendingNote()
				floorUsage(c, 0, 1000) // no positive input context yet
				if c.compactFloorCheck != compactionFloorAwaitUsage {
					t.Error("zero usage consumed the reading")
				}
				floorUsage(c, first, 1000)
				c.acceptPendingNote() // duplicate receipts cannot re-arm
				floorUsage(c, 790, 1000)
			})
			want := 0
			if first >= 550 {
				want = 1
			}
			floorAssertCount(t, c, want)
			if got := len(floorEvents(b.latest(), "compaction_floor_high")); got != want {
				t.Fatalf("diagnostics = %d, want %d", got, want)
			}
		})
	}
}

func TestCompactionWarningEventAndAdvisoryAtMultiplesOfFive(t *testing.T) {
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead=%t", lead), func(t *testing.T) {
			r, b, c := floorSession(t, lead)
			alerts := make(chan string, 16)
			c.do(func() {
				r.opts.SupervisorAlert = func(_ ParentRef, text string) { alerts <- text }
				c.setStatus(func() { c.rec.Label = "floor worker" })
				c.setStatus(func() { c.contextWindow = 1000 })
			})
			for i := 1; i <= 10; i++ {
				c.do(func() {
					c.setStatus(func() { c.cmpCount = i + 20 })
					floorDelivered(c)
					floorUsage(c, 600, 1000)
				})
				want := i / 5
				events := floorEvents(b.latest(), "compaction_floor_warning")
				if len(events) != want {
					t.Fatalf("warning %d: milestone events = %d, want %d", i, len(events), want)
				}
				if i%5 == 0 {
					ev := events[len(events)-1]
					if ev.Meta["compaction_warnings"] != i || ev.Meta["compactions"] != i+20 ||
						ev.Meta["tokens"] != int64(600) || ev.Meta["window"] != int64(1000) || ev.Meta["ratio_percent"] != int64(60) {
						t.Fatalf("wrong diagnostic metadata: %+v", ev)
					}
					if !lead {
						timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
						select {
						case text := <-alerts:
							for _, span := range []string{"floor worker", fmt.Sprintf("%d high", i), fmt.Sprintf("%d total compactions", i+20), "60%", "keeps running", "nothing was sent", "task or agenda", "split the work"} {
								if !strings.Contains(text, span) {
									t.Errorf("advisory lacks %q: %s", span, text)
								}
							}
						case <-timer.C:
							t.Fatal("parent advisory not delivered")
						}
						timer.Stop()
					}
				}
			}
			if len(alerts) != 0 {
				t.Fatalf("unexpected advisory (lead=%t): %s", lead, <-alerts)
			}
			if got := len(floorEvents(b.latest(), "compaction_floor_high")); got != 10 {
				t.Fatalf("high-floor diagnostics = %d, want 10", got)
			}
			floorAssertCount(t, c, 10)
		})
	}
}

func TestCompactionWarningSessionKeepsRunningAfterAdvisory(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(release)
		wstestutil.WaitSignal(t, "advisory finished", finished)
	})
	c.do(func() {
		r.opts.SupervisorAlert = func(_ ParentRef, _ string) {
			close(entered)
			<-release // prove a blocked parent route cannot stop the worker loop
			close(finished)
		}
		c.seedCompactionWarnings(4)
		c.setStatus(func() { c.contextWindow = 1000 })
		floorDelivered(c)
		floorUsage(c, 550, 1000)
	})
	wstestutil.WaitSignal(t, "parent route entered", entered)
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	if _, err := r.Send(c.record().ReplyID, "next task after advisory"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "next turn accepted while advisory is blocked", func() (bool, string) {
		sends, _ := b.latest().sent()
		st := c.state()
		return len(sends) == 2 && st.Status == StatusRunning, fmt.Sprintf("sends=%d state=%+v", len(sends), st)
	})
	floorAssertCount(t, c, 5)
}

func TestCompactionWarningCounterPersistsAcrossCompactResumeAndRestart(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	alerts := make(chan string, 4)
	c.do(func() {
		r.opts.SupervisorAlert = func(_ ParentRef, text string) { alerts <- text }
		c.seedCompactionWarnings(2)
	})
	old := b.latest()
	resume := true
	if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
		t.Fatal(res)
	}
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	assertRotationLaunch(t, b, c, old, true)
	c.do(func() {
		if c.compactFloorCheck != compactionFloorAwaitUsage {
			t.Errorf("rotation/continuation did not arm delivered reading: %d", c.compactFloorCheck)
		}
		floorUsage(c, 550, 1000)
	})
	floorAssertCount(t, c, 3)
	if st := c.state(); st.Compactions != 1 {
		t.Fatalf("compactions = %d, want 1", st.Compactions)
	}
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	if _, err := r.Send(c.record().ReplyID, "resumed task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "resumed input", func() (bool, string) {
		sends, _ := b.latest().sent()
		return len(sends) == 2, fmt.Sprintf("sends=%d", len(sends))
	})
	floorAssertCount(t, c, 3)

	// Reconstruct the restart seam: a new runner starts below the held row's
	// monotonic value and seedSpawnRows recovers it with the same single lookup.
	parent := r.conv(c.record().Parent.ReplyID)
	_, before := b.latest().audits()
	parent.do(func() {
		ev := SpawnAgentEvent(c.state(), c.record().WSKey)
		ev.CompactionWarnings = 10
		parent.live.applyQuiet(ev)
		parent.spawnDirty, parent.spawnNext = true, time.Time{}
		parent.seedSpawnRows()
	})
	floorAssertCount(t, c, 10)
	c.do(func() { c.seedCompactionWarnings(4) })
	parent.do(func() {
		ev := SpawnAgentEvent(c.state(), c.record().WSKey)
		ev.CompactionWarnings = 4
		parent.live.applyQuiet(ev)
		parent.spawnDirty, parent.spawnNext = true, time.Time{}
		parent.seedSpawnRows()
	})
	floorAssertCount(t, c, 10)
	_, after := b.latest().audits()
	if len(after) != len(before) || len(alerts) != 0 {
		t.Fatal("restart seed emitted an event or advisory")
	}
	parent.do(func() {
		rows := parent.live.st.AgentRows()
		for _, row := range rows {
			if row.ReplyID == c.record().ReplyID && row.CompactionWarnings != 10 {
				t.Errorf("row warnings = %d, want 10", row.CompactionWarnings)
			}
		}
	})
}

func TestRotationTelemetryReportsDeliveredRestoreBytes(t *testing.T) {
	for _, mode := range []string{"resume", "input", "slot"} {
		t.Run(mode, func(t *testing.T) {
			r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
			old := b.latest()
			resume := mode == "resume"
			if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
				t.Fatal(res)
			}
			c.do(func() { c.handle(Event{TurnEnd: true}) })
			assertRotationLaunch(t, b, c, old, resume)
			if mode == "input" {
				if _, err := r.Send(c.record().ReplyID, "next task"); err != nil {
					t.Fatal(err)
				}
			} else if mode == "slot" {
				c.do(func() {
					if err := c.sendRestoredSlotContinuation("slot continuation", false, false); err != nil {
						t.Error(err)
					}
				})
			}
			wstestutil.Wait(t, "restore delivered", func() (bool, string) {
				sends, _ := b.latest().sent()
				return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
			})
			c.do(func() {}) // acceptance and beginTurn follow the fake Send callback
			sends, _ := b.latest().sent()
			suffix := "\n\nContinue the work that was pending."
			if mode == "input" {
				suffix = "\n\n<ws:user"
			} else if mode == "slot" {
				suffix = "\n\nslot continuation"
			}
			want := deliveredCarryover(t, sends[0], suffix, "")
			c.do(func() {
				floorUsage(c, 550, 1000)
				c.handle(Event{TurnEnd: true})
			})
			if st := c.state(); st.Compactions != 1 || st.CompactionWarnings != 1 {
				t.Fatalf("rotation telemetry: %+v", st)
			}
			records := deliveryRing(t, c)
			last := records[len(records)-1]
			if last.Kind != wslive.RingTurn || last.CompactionBytes != want {
				t.Fatalf("turn telemetry = %+v, want delivered %d bytes", last, want)
			}
		})
	}
}

// The new check does only RAM work on healthy usage and seed paths.
func TestCompactionFloorHealthyObservationTouchesNoFiles(t *testing.T) {
	_, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.do(func() {
		floorDelivered(c)
		before := wsstate.FileIOCounters()
		floorUsage(c, 549, 1000)
		c.seedCompactionWarnings(4)
		for site, n := range wsstate.FileIOCounters() {
			if n != before[site] {
				t.Errorf("floor check touched files at %s: %d -> %d", site, before[site], n)
			}
		}
	})
}
