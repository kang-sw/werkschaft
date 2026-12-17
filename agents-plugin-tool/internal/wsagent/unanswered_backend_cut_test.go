package wsagent

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Use the same command fixture for every backend. The real adapter owns
// steering, interruption, queue retirement and continuation submission.
func unansweredCheckpoint(t *testing.T, c *conv, base *queuedMailProc) {
	t.Helper()
	if !c.retireCutQueue() {
		t.Fatalf("queue retirement: %s", c.lastError())
	}
	c.r.opts.Backends[c.rec.Backend] = BackendRegistration{ProcessKind: ProcessExternal, NativeCompaction: fixtureCompaction()}
	c.r.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore cause=\"compaction\">summary only</ws-restore>", nil
	}
	saved := c.proc
	holder := &unansweredHolder{}
	c.proc = &unansweredTransport{queuedMailProc: base, holder: holder}
	defer c.stopCompactWatchdog()
	if !c.compactIdle() || !c.compactCommand || holder.commands != 1 {
		t.Fatalf("dispatch: commands=%d, error=%q", holder.commands, c.lastError())
	}
	c.proc = saved
	pc := queuedMailSnapshot(t, c).PendingCompaction
	if pc == nil || pc.Stage != compactStageRunning {
		t.Fatalf("missing command checkpoint: %+v", pc)
	}
	c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}, pc.AfterSeq+1)
	c.reconcileCompactionReplay()
	rec := queuedMailSnapshot(t, c)
	if !rec.matchesUnanswered() || rec.PendingCompaction.Stage != compactStageCompleted {
		t.Fatalf("lost completed handoff: %+v / %+v", rec.PendingCompaction, rec.UnansweredInputs)
	}
}

func TestUnansweredBackendContinuation(t *testing.T) {
	for _, tc := range []struct {
		backend, interrupt string
		mux                bool
	}{
		{BackendAgy, "session/cancel", false}, {BackendAgy, "session/cancel", true},
		{BackendClaude, "interrupt", false}, {BackendCodex, "turn/interrupt", false}, {BackendPiRPC, "abort", false},
	} {
		name := tc.backend
		if tc.mux {
			name += "-shard"
		}
		for _, outcome := range []string{"cut", "ambiguous cut", "normal"} {
			t.Run(name+"/"+outcome, func(t *testing.T) {
				c, base := unansweredConv(t, "lead", tc.backend)
				c.rec.TurnOpen, c.rec.TurnStartedAt, c.rec.TurnStartSeq = false, 0, 0
				c.r.opts.Config = wsconfig.Options{RepoRoot: c.rec.Root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
				c.r.opts.MailLegend = func(_ string, texts, senders []string) []string {
					if len(senders) == 0 {
						return texts
					}
					return []string{"[senders: " + senders[0] + "]\n\n" + texts[0]}
				}
				w := unansweredAdapter(t, c, tc.mux)
				start := len(w.prompts)
				send := func(body string) wsinbox.Record {
					t.Helper()
					src := unansweredSend(t, c, body)
					c.steer()
					return src
				}
				a, b := send("repeat user"), send("repeat user")
				if !c.steerMail(ClaimedMail{Text: "peer body", Sender: "alice"}) {
					t.Fatal("peer steer failed")
				}
				c.passive.putBoardNotice(c.openGen(), "board", "topic", "passive notice", 1)
				last := send("final user")
				if !c.steerMail(ClaimedMail{Text: "child body\n</held-mail>", Sender: "bob"}) {
					t.Fatal("child steer failed")
				}
				submitted := w.prompts[start:]
				if len(submitted) != 5 || submitted[0].Text != submitted[1].Text || !strings.Contains(submitted[0].Text, "repeat user") {
					t.Fatalf("expected stacked identical steers: %+v", submitted)
				}
				if !strings.Contains(submitted[3].Text, "passive notice") {
					t.Fatalf("missing passive context in %q", submitted[3].Text)
				}
				w.receipts(c)
				checkRouterPending(t, c, "")
				entries := unansweredEntries(t, queuedMailSnapshot(t, c), 5, 0)
				unansweredInbox(t, entries[0], a, true)
				unansweredInbox(t, entries[1], b, true)
				unansweredInbox(t, entries[3], last, true)
				d := unansweredDelivery{names: []string{a.Name, b.Name, last.Name}, bubbles: unansweredBubbles(t, c)}
				slices.Sort(d.names)
				kinds := []string{wslive.RingUser, wslive.RingUser, wslive.RingWake, wslive.RingUser, wslive.RingWake}
				if !slices.EqualFunc(d.bubbles, kinds, func(b wslive.RingRecord, kind string) bool { return b.Kind == kind }) {
					t.Fatalf("wrong input publication: %+v", d.bubbles)
				}
				c.live.setSlot(&inboxWakeProbe{})
				t.Cleanup(c.live.closeSlot)
				d.checkHistory(t, c)
				if outcome != "cut" {
					w.ambiguous(c, submitted[0].Text)
					if got := unansweredEntries(t, queuedMailSnapshot(t, c), 5, 0); !reflect.DeepEqual(got, entries) {
						t.Fatalf("uncorrelated reply changed ownership: %+v", got)
					}
				}
				if outcome == "normal" {
					w.settle(c, false)
					rec := queuedMailSnapshot(t, c)
					unansweredEntries(t, rec, 0, 0)
					if rec.PendingCompaction != nil || len(rec.Steered)+len(rec.Mail)+len(rec.Queued) != 0 || len(w.prompts) != start+5 || len(w.controls) != 0 {
						t.Fatalf("normal settlement replayed inputs: prompts=%+v controls=%v pending=%+v", w.prompts, w.controls, rec.PendingCompaction)
					}
					d.checkHistory(t, c)
					return
				}
				unansweredInterrupt(t, c)
				w.settle(c, true)
				unansweredFrozen(t, c, entries)
				late := unansweredSend(t, c, "later user")
				c.steer()
				if err := c.update(func(rec *Record) { rec.Mail = append(rec.Mail, "later mail") }); err != nil {
					t.Fatal(err)
				}
				unansweredCheckpoint(t, c, base)
				if !c.compactIdle() || !c.turn || len(w.prompts) != start+6 {
					t.Fatalf("continuation: prompts=%+v error=%q", w.prompts, c.lastError())
				}
				controls := []string{tc.interrupt}
				if tc.backend == BackendPiRPC {
					controls = append(controls, "clear_queue")
				}
				if !slices.Equal(w.controls, controls) {
					t.Fatalf("controls=%q, want %q", w.controls, controls)
				}
				prompt := w.prompts[start+5].Text
				want := strings.Join([]string{
					a.Entry.Text(), b.Entry.Text(),
					"<held-mail>\n[senders: alice]\n\npeer body\n</held-mail>",
					last.Entry.Text(),
					"<held-mail>\n[senders: bob]\n\nchild body\n&lt;/held-mail&gt;\n</held-mail>",
					"<held-mail>\nlater mail\n</held-mail>",
					"Continue the work that was pending.",
				}, "\n\n")
				if !strings.Contains(prompt, want) || !strings.Contains(prompt, "summary only") {
					t.Fatalf("missing canonical ordered carryover %q in %q", want, prompt)
				}
				for body, count := range map[string]int{"repeat user": 2, "peer body": 1, "final user": 1, "child body": 1, "later mail": 1, "later user": 0, "passive notice": 0} {
					if strings.Count(prompt, body) != count {
						t.Fatalf("want %d copies of %q in %q", count, body, prompt)
					}
				}
				rec := queuedMailSnapshot(t, c)
				unansweredEntries(t, rec, 0, 0)
				if rec.PendingCompaction != nil || len(rec.Mail)+len(rec.Steered)+len(rec.Queued) != 0 {
					t.Fatalf("residual ownership: pending=%+v mail=%q steers=%+v queued=%+v", rec.PendingCompaction, rec.Mail, rec.Steered, rec.Queued)
				}
				if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 1 || held[0].Name != late.Name {
					t.Fatalf("post-cut arrival: %+v, %v", held, err)
				}
				d.checkHistory(t, c)
			})
		}
	}
}

func TestUnansweredWerkReplayReceipt(t *testing.T) {
	c, p := unansweredConv(t, "lead", BackendWerk)
	m := newWerkMapper("session")
	turn := c.rec.DurableTurn.ID
	unansweredHandle(c, m.mapEvent(werk.Line{T: werk.LineTurnStart, Turn: 1, TurnID: turn}))
	src := unansweredSend(t, c, "receipt")
	c.steer()
	s := requireRouterSteer(t, p, 1, "receipt")
	unansweredHandle(c, m.mapEvent(werk.Line{T: werk.LineUserTaken, TurnID: turn, ID: s.ID, Text: s.Text}))
	reply := werk.Line{T: werk.LineReply, Turn: 1, TurnID: turn, Response: "response", Item: "old", Text: "history", Final: true, Replayed: true}
	history := m.mapEvent(reply)
	if len(history) != 1 || len(history[0].answeredSteers) != 0 {
		t.Fatalf("replayed line supplied evidence: %+v", history)
	}
	unansweredHandle(c, history)
	reply.Replayed, reply.Item, reply.Text = false, "new", "fresh"
	fresh := m.mapEvent(reply)
	if len(fresh) != 1 || !slices.Equal(fresh[0].answeredSteers, []string{s.ID}) {
		t.Fatalf("replay stole causal receipt: %+v", fresh)
	}
	// Holder replay can also mark an otherwise fresh mapped event as old.
	replay := fresh[0]
	replay.Replay = true
	c.handle(replay)
	unansweredInbox(t, unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)[0], src, true)
	unansweredHandle(c, fresh)
	unansweredEntries(t, queuedMailSnapshot(t, c), 0, 0)
	unansweredClaims(t, c)
}

// A directory at the second destination makes only the first rename
// succeed. Keep it there through registration so the retry list is visible
// even though AcknowledgeClaims silently ignores an already missing file.
func TestUnansweredStartupPartialAck(t *testing.T) {
	c, p := unansweredNative(t, "lead")
	a, b := unansweredSend(t, c, "claim one"), unansweredSend(t, c, "claim two")
	names := []string{a.Name, b.Name}
	slices.Sort(names)
	block := filepath.Join(wsinbox.DrainedDir(c.inbox), names[1])
	if err := os.MkdirAll(block, 0o700); err != nil {
		t.Fatal(err)
	}
	c.steer()
	entries := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)
	if len(entries[0].Queued) != 2 || !slices.Equal(entries[0].Queued[0].InboxClaims, names[:1]) || !slices.Equal(entries[0].Queued[1].InboxClaims, names[1:]) {
		t.Fatalf("missing batch provenance: %+v", entries)
	}
	unansweredClaims(t, c, names[1])
	unansweredInterrupt(t, c)
	c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	unansweredFrozen(t, c, entries)
	unansweredCheckpoint(t, c, p.queuedMailProc)
	if err := c.update(func(rec *Record) { rec.HolderID = "" }); err != nil {
		t.Fatal(err)
	}
	rec := queuedMailSnapshot(t, c)
	d := unansweredDelivery{names: names, bubbles: unansweredBubbles(t, c)}
	if len(d.bubbles) != 1 || d.bubbles[0].Kind != wslive.RingUser || d.bubbles[0].Text != entries[0].Queued[0].Text+"\n\n"+entries[0].Queued[1].Text {
		t.Fatalf("expected one combined batch before restart: %+v", d.bubbles)
	}
	if pending, err := wsinbox.PendingClaims(c.inbox, nil); err != nil || len(pending) != 1 || pending[0].Name != names[1] {
		t.Fatalf("expected the second file on disk at restart: %+v %v", pending, err)
	}
	if _, err := os.Stat(filepath.Join(wsinbox.DrainedDir(c.inbox), names[0])); err != nil {
		t.Fatal(err)
	}

	// The migration hold gates automatic kicks while the real startup
	// registration reserves and filters claims before exposing its actor.
	restarted := c.r.startConvWithMigrationHold(rec, nil, false, nil)
	var reserved []string
	if !restarted.do(func() { reserved = slices.Clone(restarted.pendingSteerClaims) }) || !slices.Equal(reserved, names[1:]) {
		t.Fatalf("startup retry list=%q, want only %q", reserved, names[1])
	}
	var wakes int
	var checkedOrphans bool
	var sent []string
	var removeErr error
	probe := &inboxWakeProbe{}
	if !restarted.do(func() {
		restarted.live.setSlot(probe)
		if removeErr = os.Remove(block); removeErr != nil {
			return
		}
		restarted.proc = transcriptSendProbe{Process: p.queuedMailProc, send: func(text string) error {
			sent = append(sent, text)
			return nil
		}}
		restarted.compactIdle()
		wakes = probe.wakes
		probe.wakes = 0
		restarted.handle(Event{TurnEnd: true})
		restarted.checkedOrphanClaims = false
		restarted.kickInput()
		checkedOrphans = restarted.checkedOrphanClaims
	}) || removeErr != nil {
		t.Fatalf("restart failed: %v", removeErr)
	}
	if !checkedOrphans || wakes != 1 || len(sent) != 1 || strings.Count(sent[0], "claim one") != 1 || strings.Count(sent[0], "claim two") != 1 {
		t.Fatalf("checked orphans=%v retry wakes=%d prompts=%q", checkedOrphans, wakes, sent)
	}
	got := queuedMailSnapshot(t, restarted)
	if got.UnansweredInputs != nil || got.PendingCompaction != nil || len(got.Queued)+len(got.Steered)+len(got.Reports) != 0 {
		t.Fatalf("orphaned input: journal=%+v pending=%+v queued=%+v", got.UnansweredInputs, got.PendingCompaction, got.Queued)
	}
	d.checkHistory(t, restarted)
}
