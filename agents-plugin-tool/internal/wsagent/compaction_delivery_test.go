package wsagent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Read the actual delivered span, retaining checkpoint/dialog/held-mail tails
// without depending on the restore bundle's current section composition.
func deliveredCarryover(t *testing.T, prompt, suffix, static string) int64 {
	t.Helper()
	note, _, ok := strings.Cut(prompt, suffix)
	if !ok || !strings.Contains(note, "<ws-restore cause=\"compaction\"") {
		t.Fatalf("missing restore or input boundary %q in %q", suffix, prompt)
	}
	if static != "" {
		if !strings.Contains(note, static) {
			t.Fatalf("static instructions missing from delivered note: %q", note)
		}
		note = strings.Replace(note, static, "", 1)
	}
	return int64(len(strings.TrimSpace(note)))
}

func deliveryRing(t *testing.T, c *conv) []wslive.RingRecord {
	t.Helper()
	records, err := wslive.ReadRing(wslive.RingDir(c.dir))
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func TestCompactionDeliveryRotatedCheckpointAndKick(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			restore := func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("<ws-restore cause=%q>\ncurrent state\n</ws-restore>\n", cause), nil
			}
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), backend, wsconfig.CompactionModeWS, restore)
			c := r.conv(id)
			manual := "\nSTATIC LAUNCH INSTRUCTIONS\n"
			c.do(func() { r.opts.LeadManual = func(_, _, _ string) (string, error) { return manual, nil } })
			if _, err := r.Send(id, "initial"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "initial input accepted", func() bool {
				p := b.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			p := b.latest()
			p.events <- Event{SessionID: "native-1"}
			p.events <- Event{TurnEnd: true}
			eventually(t, "initial turn idle", func() bool { st, _ := r.Get(id); return st.Status == StatusIdle })
			resume := false
			if out := r.CompactWithSummary(c.record().WSKey, "", &resume, testLeadSummary()); out.Status != "queued" {
				t.Fatal(out)
			}
			eventually(t, "checkpoint committed", func() bool {
				_, _, procs := b.snapshot()
				if len(procs) != 2 {
					return false
				}
				_, audits := procs[1].audits()
				return len(audits) == 1
			})
			c.do(func() {})
			p = b.latest()
			_, audits := p.audits()
			checkpoint := audits[0].Out
			var floor int64 = -1
			for _, rec := range deliveryRing(t, c) {
				if rec.Kind == wslive.RingCompact {
					floor = rec.CompactionBytes
				}
			}
			if floor != int64(len(checkpoint)) || floor <= 0 {
				t.Fatalf("RingCompact bytes = %d; checkpoint bytes = %d", floor, len(checkpoint))
			}
			var static string
			c.do(func() { static = c.compactNoteStatic })

			if _, err := r.Send(id, "post compact"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "post-compaction kick accepted", func() bool { sends, _ := p.sent(); return len(sends) == 1 })
			c.do(func() {})
			sends, _ := p.sent()
			if !strings.Contains(sends[0], strings.TrimSpace(checkpoint)) {
				t.Fatal("delivered checkpoint differs from cut")
			}
			want := deliveredCarryover(t, sends[0], "\n\n<ws:user", static)
			if want <= floor {
				t.Fatalf("delivered carryover %d must include restore beyond checkpoint %d", want, floor)
			}
			p.events <- Event{TurnEnd: true}
			eventually(t, "post-compaction turn closed", func() bool { st, _ := r.Get(id); return st.Status == StatusIdle })
			c.do(func() {}) // the idle status is set just before the ring append
			records := deliveryRing(t, c)
			if last := records[len(records)-1]; last.Kind != wslive.RingTurn || last.CompactionBytes != want {
				t.Fatalf("last ring entry = %+v; want RingTurn bytes %d", last, want)
			}
		})
	}
}

func TestCompactionDeliveryNativeAndRestart(t *testing.T) {
	for _, cause := range []RestoreCause{RestoreCompaction, RestoreRestart} {
		for _, persists := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/persists=%t", cause, persists), func(t *testing.T) {
				h := newLeadHarness(t)
				setNativeLeadCompaction(t, h)
				reg := h.opts.Backends[BackendClaude]
				reg.Catalog = ClaudeCatalog()
				reg.Catalog.Compaction.PromptPersists = persists
				h.opts.Backends[BackendClaude] = reg
				h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
					return fmt.Sprintf("<ws-restore cause=%q>\nCURRENT STATE\n</ws-restore>\n", cause), nil
				}
				const manual = "\nSTATIC MANUAL TO EXCLUDE\n"
				h.opts.LeadManual = func(_, _, _ string) (string, error) { return manual, nil }
				h.start()
				id, holder := h.runLead("initial")
				h.holders.out(holder, turnLines("native", "u1", "done")...)
				h.idle(id)
				c := h.runner.conv(id)
				if cause == RestoreCompaction {
					compactBoundary(h, id, holder)
					h.idle(id)
					for _, rec := range h.ring(id) {
						if rec.Kind == wslive.RingCompact && rec.CompactionBytes != 0 {
							t.Fatalf("native compaction unexpectedly has checkpoint floor: %+v", rec)
						}
					}
				} else {
					c.do(func() {
						c.deliveredCompactionBytes = 999
						c.queueRestore(RestoreRestart)
						c.appendRestoreInstructions()
					})
				}
				h.send(id, "next")
				prompt := h.userInputs(holder)[1]
				var want int64
				if cause == RestoreCompaction {
					static := ""
					if !persists {
						static = manual
					}
					want = deliveredCarryover(t, prompt, "\n\n<ws:user", strings.TrimRight(static, "\n"))
					note, _, _ := strings.Cut(prompt, "\n\n<ws:user")
					if !persists && want >= int64(len(note)) {
						t.Fatal("static text counted as carryover")
					}
				}
				h.holders.out(holder, turnLines("native", "u2", "done")...)
				h.idle(id)
				records := h.ring(id)
				last := records[len(records)-1]
				if last.Kind != wslive.RingTurn || last.CompactionBytes != want {
					t.Fatalf("last ring entry = %+v; want bytes %d", last, want)
				}
			})
		}
	}
}

// RestoreBundle runs on the conversation loop after the mail snapshot and
// before submission. Change the live queue there to exercise the boundary
// without racing the loop or depending on backend timing.
func TestIdleNudgeCompactMailAcknowledgement(t *testing.T) {
	captured := []string{"(parent) first", "(parent) second"}
	later := []string{"(peer) third", "(parent) fourth"}
	for _, tc := range []struct {
		name        string
		queue, want []string
		fail        bool
	}{
		{"accepted prefix", slices.Concat(captured, later), later, false},
		{"prefix mismatch", slices.Concat(captured[:1], later, captured[1:]), slices.Concat(captured[:1], later, captured[1:]), false},
		{"failed submission", slices.Concat(captured, later), slices.Concat(captured, later), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := compactionHarness(t)
			id, holder := h.runLead("initial")
			h.holders.out(holder, turnLines("native", "initial", "done")...)
			h.idle(id)
			c := h.runner.conv(id)
			if tc.fail {
				h.holders.failInputs("user", 1)
			}
			c.doT(t, func(failf func(string, ...any)) {
				c.r.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
					c.update(func(rec *Record) { rec.Mail = slices.Clone(tc.queue) })
					return "<ws-restore cause=\"compaction\">\n</ws-restore>", nil
				}
				c.queueRestore(RestoreCompaction)
				c.update(func(rec *Record) { rec.Mail = slices.Clone(captured) })
				c.compactResume = true
				if accepted := c.compactIdle(); accepted == tc.fail || !slices.Equal(c.rec.Mail, tc.want) {
					failf("accepted=%v remaining=%q, want accepted=%v remaining=%q", accepted, c.rec.Mail, !tc.fail, tc.want)
				}
			})
			inputs := h.userInputs(holder)
			if tc.fail {
				if len(inputs) != 1 || !strings.Contains(c.lastError(), "broken pipe") {
					t.Fatalf("expected rejected continuation, inputs=%q error=%q", inputs, c.lastError())
				}
				return
			}
			want := "<held-mail>\n" + strings.Join(captured, "\n\n") + "\n</held-mail>"
			if len(inputs) != 2 || !strings.Contains(inputs[1], want) || strings.Contains(inputs[1], later[0]) {
				t.Fatalf("expected only captured mail in continuation, inputs=%q", inputs)
			}
		})
	}
}

func TestCompactionDeliveryFailedSendRetry(t *testing.T) {
	h := compactionHarness(t)
	id, holder := h.runLead("initial")
	h.holders.out(holder, turnLines("native", "u1", "done")...)
	h.idle(id)
	c := h.runner.conv(id)
	attempts := 0
	h.holders.failInputs("user", 1)
	c.do(func() {
		h.runner.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			attempts++
			return fmt.Sprintf("<ws-restore cause=%q>\nrender %d\n</ws-restore>\n", cause, attempts), nil
		}
		c.queueRestore(RestoreCompaction)
		c.update(func(r *Record) { r.Mail = []string{"held mail survives retry"} })
		c.compactResume = true
		before := c.summaryTurnEpoch
		c.compactIdle()
		if len(c.rec.Mail) != 1 {
			t.Error("failed send consumed held mail")
		}
		if c.summaryTurnEpoch != before || c.deliveredCompactionBytes != 0 || c.compactNote == "" {
			t.Errorf("failed send emitted a turn or consumed note: epoch %d -> %d; delivered %d", before, c.summaryTurnEpoch, c.deliveredCompactionBytes)
		}
		c.compactResume = true
		c.compactIdle()
		if len(c.rec.Mail) != 0 {
			t.Errorf("accepted continuation retained mail: %q", c.rec.Mail)
		}
		if attempts != 2 {
			t.Errorf("retry rendered %d times, want 2", attempts)
		}
	})
	prompt := h.userInputs(holder)[1]
	want := deliveredCarryover(t, prompt, "\n\nContinue the work that was pending.", "")
	if !strings.Contains(prompt, "<held-mail>") || !strings.Contains(prompt, "render 2") {
		t.Fatalf("retry did not remeasure held-mail/current bundle: %s", prompt)
	}
	h.holders.out(holder, turnLines("native", "u2", "done")...)
	h.idle(id)
	h.send(id, "later")
	h.holders.out(holder, turnLines("native", "u3", "done")...)
	h.idle(id)
	var nonzero []int64
	for _, rec := range h.ring(id) {
		if rec.CompactionBytes > 0 {
			nonzero = append(nonzero, rec.CompactionBytes)
		}
	}
	if len(nonzero) != 1 || nonzero[0] != want {
		t.Fatalf("delivery bytes = %v; want once: %d", nonzero, want)
	}
}

// This fixture owns its conv synchronously; no scheduler races with admission,
// a failed submit, or the late backend turn-start event.
func compactionDeliveryDurableConv(t *testing.T) (*conv, *failingDurableProc) {
	t.Helper()
	dir := t.TempDir()
	sessionDir := wsdashboard.SessionDir(dir, "delivery")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fp := &failingDurableProc{quotaProc: newQuotaProc()}
	t.Cleanup(func() { _ = fp.Close() })
	reg := BuiltinBackendRegistrations()[BackendCodex]
	reg.ProcessKind = ProcessDurable
	r := NewRunner(Options{
		Dir: dir, Backends: map[string]BackendRegistration{BackendCodex: reg}, Now: time.Now,
		RestoreBundle: func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return fmt.Sprintf("<ws-restore cause=%q>\nDURABLE STATE\n</ws-restore>\n", cause), nil
		},
	})
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	rec := Record{ReplyID: "delivery", Lead: true, Backend: BackendCodex, Root: t.TempDir(), WSKey: "k-delivery", OpenGen: 1}
	c := &conv{
		r: r, dir: sessionDir, inbox: wsinbox.Dir(sessionDir), id: rec.ReplyID,
		rec: rec, proc: fp, inboxC: make(chan struct{}, 1),
		live: newLiveWriter(sessionDir, rec.WSKey, rec.Backend, time.Now, io.Discard),
	}
	c.queueRestore(RestoreCompaction)
	return c, fp
}

func TestCompactionDeliveryDurableContinuationStartsOnce(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%t", fail), func(t *testing.T) {
			c, fp := compactionDeliveryDurableConv(t)
			fp.failFirst.Store(fail)
			mail := "held mail " + strings.Repeat("long message ", 500)
			c.update(func(rec *Record) { rec.Mail = []string{mail, "last held mail"} })
			c.compactDurableContinue()
			if len(c.rec.Mail) != 0 {
				t.Fatal("committed continuation retained mail")
			}
			if fail {
				if c.summaryTurnEpoch != 0 {
					t.Fatal("failed submission emitted TurnStart")
				}
				if c.rec.DurableTurn == nil || c.compactNote != "" {
					t.Fatal("committed retry lost its captured input")
				}
				c.proc = fp
				c.resumeDurableTurn()
			}
			prompt := fp.nextSend(t).Text
			if strings.Count(prompt, mail) != 1 || strings.Count(prompt, "last held mail") != 1 {
				t.Fatal("durable continuation omitted, truncated, or duplicated held mail")
			}
			want := deliveredCarryover(t, prompt, "\n\nContinue the work that was pending.", "")
			if c.summaryTurnEpoch != 1 {
				t.Fatalf("continuation emitted %d TurnStarts", c.summaryTurnEpoch)
			}
			c.handle(Event{TurnStart: true, TurnID: c.rec.DurableTurn.ID})
			if c.summaryTurnEpoch != 1 {
				t.Fatalf("late backend event duplicated TurnStart: %d", c.summaryTurnEpoch)
			}
			c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
			records := deliveryRing(t, c)
			if len(records) != 1 || records[0].Kind != wslive.RingTurn || records[0].CompactionBytes != want {
				t.Fatalf("durable continuation ring = %+v; want one RingTurn bytes %d", records, want)
			}
			if c.deliveredCompactionBytes != 0 {
				t.Fatal("delivered sample was not consumed")
			}
		})
	}
}

func TestCompactionDeliveryQuietReplayResetAndStaticGuard(t *testing.T) {
	c, _ := compactionDeliveryDurableConv(t)
	c.compactNoteStatic = "stale static"
	rendered := c.renderPendingNote(c.compactNote)
	before := wsstate.FileIOCounters()
	c.measurePendingCompactionNote(c.compactNote, rendered)
	for site, n := range wsstate.FileIOCounters() {
		if n != before[site] {
			t.Fatalf("measurement touched files at %s", site)
		}
	}
	want := int64(len(strings.TrimSpace(rendered)))
	c.acceptPendingNote()
	for _, quiet := range []bool{true, false} {
		c.replaying = !quiet
		c.apply(wslive.Event{Kind: wslive.KindTurnStart}, quiet)
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd}, quiet)
		if c.deliveredCompactionBytes != want {
			t.Fatal("quiet/replay start consumed delivery")
		}
	}
	c.replaying = false
	c.apply(wslive.Event{Kind: wslive.KindTurnStart})
	c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	records := deliveryRing(t, c)
	if records[len(records)-1].CompactionBytes != want {
		t.Fatal("live start lost retained sample")
	}
	c.renderPendingNote(c.compactNote)
	c.acceptPendingNote()
	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	if c.pendingCompactionBytes != 0 || c.deliveredCompactionBytes != 0 {
		t.Fatal("new cut retained stale sample")
	}
	for _, source := range []string{restartRestoreMarker, leadStartStateMarker, "plain advisory"} {
		c.measurePendingCompactionNote(source, rendered)
		if c.pendingCompactionBytes != 0 {
			t.Fatalf("non-compaction source measured: %q", source)
		}
	}
}

func TestCompactionDeliveryWorkerStaticAndFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%t", fallback), func(t *testing.T) {
			c, fp := compactionDeliveryDurableConv(t)
			c.rec.Lead = false
			if fallback {
				c.r.opts.RestoreBundle = nil
			}
			c.systemPrompt = "WORKER LAUNCH PROMPT"
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
			prompt := c.compactInput("USER INPUT")
			want := deliveredCarryover(t, prompt, "\n\nUSER INPUT", c.systemPrompt)
			if c.pendingCompactionBytes != want {
				t.Fatalf("worker pending bytes %d, want %d", c.pendingCompactionBytes, want)
			}
			if err := fp.Send(prompt); err != nil {
				t.Fatal(err)
			}
			c.clearPendingNote()
			c.apply(wslive.Event{Kind: wslive.KindTurnStart})
			c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
			records := deliveryRing(t, c)
			if len(records) != 1 || records[0].CompactionBytes != want {
				t.Fatalf("worker ring = %+v; want %d", records, want)
			}
		})
	}
}

func TestCompactionDeliveryPendingRestoreStatic(t *testing.T) {
	for _, lead := range []bool{true, false} {
		for _, fallback := range []bool{false, true} {
			t.Run(fmt.Sprintf("lead=%t/fallback=%t", lead, fallback), func(t *testing.T) {
				c, _ := compactionDeliveryDurableConv(t)
				c.rec.Lead = lead
				const static = "STATIC LAUNCH INSTRUCTIONS"
				c.r.opts.LeadManual = func(_, _, _ string) (string, error) { return "\n" + static + "\n", nil }
				c.rec.SystemPrompt = !lead
				c.systemPrompt = static
				if !lead {
					if err := os.WriteFile(filepath.Join(c.dir, systemPromptFile), []byte(static), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if fallback {
					c.r.opts.RestoreBundle = nil
				}
				c.queueRestore(RestoreCompaction)
				c.appendRestoreInstructions()
				c.rec.PendingCompaction = pendingCompactionFromState(c.compactNote, true, false, "")
				if err := writeRecord(c.dir, c.rec); err != nil {
					t.Fatal(err)
				}
				rec, err := readRecord(c.dir)
				if err != nil {
					t.Fatal(err)
				}
				fresh, fp := compactionDeliveryDurableConv(t)
				fresh.rec = rec
				if !lead {
					if err := os.WriteFile(filepath.Join(fresh.dir, systemPromptFile), []byte(static), 0600); err != nil {
						t.Fatal(err)
					}
				}
				fresh.r.opts.RestoreBundle = c.r.opts.RestoreBundle
				fresh.r.opts.LeadManual = c.r.opts.LeadManual
				fresh.restorePendingCompaction(rec.PendingCompaction)
				if fresh.compactNoteStatic == "" {
					t.Fatal("static exclusion not restored")
				}
				fresh.compactDurableContinue()
				prompt := fp.nextSend(t).Text
				want := deliveredCarryover(t, prompt, "\n\nContinue the work that was pending.", static)
				fresh.apply(wslive.Event{Kind: wslive.KindTurnEnd})
				records := deliveryRing(t, fresh)
				if len(records) != 1 || records[0].CompactionBytes != want {
					t.Fatalf("restored delivery = %+v; want bytes %d", records, want)
				}
			})
		}
	}
}
