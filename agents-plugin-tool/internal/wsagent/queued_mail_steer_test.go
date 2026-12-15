package wsagent

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The test owns the conversation loop. The only concurrent step is a blocked
// submission, so the store can be read at the exact crash boundary.
type queuedMailProc struct {
	*quotaProc
	attempts     []durableSteer
	onSteer      func(int) error
	prompt       string
	turnID       string
	replayed     []durableSteer
	rejectPrompt bool
}

func (p *queuedMailProc) Steer(text string) error {
	return p.submitSteer("", durableSteer{Text: text})
}

func (p *queuedMailProc) ClearSteered() error { return nil }

func (p *queuedMailProc) submitSteer(_ string, s durableSteer) error {
	p.attempts = append(p.attempts, s)
	if p.onSteer != nil {
		return p.onSteer(len(p.attempts))
	}
	return nil
}

func (p *queuedMailProc) Send(text string) error {
	p.prompt = text
	if p.rejectPrompt {
		return errors.New("prompt refused")
	}
	return nil
}

func (p *queuedMailProc) submitTurn(id, text string, steers []durableSteer, _ bool) error {
	p.turnID, p.replayed = id, slices.Clone(steers)
	return p.Send(text)
}

func newQueuedMailWorker(t *testing.T, kind ProcessKind, mail []string) (*conv, *queuedMailProc) {
	t.Helper()
	rec := Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
		Parent: &leadParent, TurnOpen: true, Mail: slices.Clone(mail),
	}
	if kind == ProcessDurable {
		rec.DurableTurn = &durableTurnInput{ID: "running", Text: "initial"}
	} else {
		rec.HolderID = "holder"
	}
	return restoreQueuedMailWorker(t, kind, rec)
}

func restoreQueuedMailWorker(t *testing.T, kind ProcessKind, rec Record) (*conv, *queuedMailProc) {
	t.Helper()
	r := NewRunner(Options{
		Dir:      t.TempDir(),
		Backends: map[string]BackendRegistration{rec.Backend: {ProcessKind: kind}},
	})
	r.Start(nil)
	t.Cleanup(r.Close)
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &queuedMailProc{quotaProc: newQuotaProc()}
	t.Cleanup(func() { _ = p.Close() })
	c := &conv{
		r: r, rec: rec, id: rec.ReplyID, dir: dir, inbox: wsinbox.Dir(dir),
		proc: p, turn: true, inboxC: make(chan struct{}, 1), settleC: make(chan struct{}),
		steered: slices.Clone(rec.Steered), steerSeq: rec.SteerSeq,
		live: newLiveWriter(dir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log),
	}
	if err := r.persistAgentRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	return c, p
}

func queuedMailSnapshot(t *testing.T, c *conv) Record {
	t.Helper()
	rec, ok := c.r.readAgentRecordFromStore(c.id, c.record().Backend)
	if !ok {
		t.Fatal("missing persisted worker")
	}
	return rec
}

// Both the ordinary writer and the durable transaction can persist a record.
func observeQueuedMailWrites(c *conv, hook func(Record) error) {
	c.onPersistRecord = hook
	c.r.opts.beforeDurableWrite = hook
}

func checkQueuedMailJournal(t *testing.T, rec Record, want []string) {
	t.Helper()
	var got []string
	if rec.DurableTurn != nil {
		seen := make(map[string]bool)
		for _, s := range rec.DurableSteers {
			if s.ID == "" || seen[s.ID] {
				t.Fatalf("missing or repeated steer ID in %+v", rec.DurableSteers)
			}
			seen[s.ID] = true
			got = append(got, s.Mail)
		}
	} else {
		for i, s := range rec.Steered {
			if s.Seq != i+1 {
				t.Fatalf("steer %d has sequence %d", i, s.Seq)
			}
			got = append(got, s.Mail)
		}
		if rec.SteerSeq != len(got) {
			t.Fatalf("steer sequence = %d, want %d", rec.SteerSeq, len(got))
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("journal mail = %q, want %q", got, want)
	}
}

func runQueuedMailBackends(t *testing.T, run func(*testing.T, ProcessKind)) {
	t.Helper()
	t.Run("native", func(t *testing.T) { run(t, ProcessExternal) })
	t.Run("durable", func(t *testing.T) { run(t, ProcessDurable) })
}

func TestQueuedMailSteerRecovery(t *testing.T) {
	runQueuedMailBackends(t, func(t *testing.T, kind ProcessKind) {
		mail := []string{"accepted", "in flight", "untouched", "last"}
		c, p := newQueuedMailWorker(t, kind, mail)
		g := newGate(t, func() {})
		p.onSteer = func(n int) error {
			if n == 2 {
				g.wait()
				return errors.New("stopped during submission")
			}
			return nil
		}
		snapshot := func() Record {
			done := make(chan struct{})
			defer func() {
				g.release()
				wstestutil.WaitSignal(t, "blocked steer returned", done)
			}()
			go func() {
				defer close(done)
				c.steerWorker()
			}()
			g.awaitEntered(t)
			return queuedMailSnapshot(t, c)
		}()
		if len(p.attempts) != 2 || p.attempts[0].Text != mail[0] || p.attempts[1].Text != mail[1] {
			t.Fatalf("backend attempts = %+v", p.attempts)
		}
		if len(snapshot.Mail) != 0 || len(snapshot.Reports) != 0 {
			t.Fatalf("staged mail still queued: Mail=%q Reports=%q", snapshot.Mail, snapshot.Reports)
		}
		checkQueuedMailJournal(t, snapshot, mail)

		// Restore only persisted state, then replay the first receipt twice.
		// The interrupted process cannot supply any later receipts.
		fresh, retry := restoreQueuedMailWorker(t, kind, snapshot)
		if kind == ProcessDurable {
			if snapshot.DurableTurn == nil {
				t.Fatal("lost durable turn at crash boundary")
			}
			fresh.turn = false
			fresh.resumeDurableTurn()
			if retry.turnID != snapshot.DurableTurn.ID || !slices.Equal(retry.replayed, snapshot.DurableSteers) ||
				!slices.Equal(retry.replayed[:2], p.attempts) {
				t.Fatalf("resumed turn %q steers = %+v, attempts = %+v", retry.turnID, retry.replayed, p.attempts)
			}
			for range 2 {
				fresh.handle(Event{TurnID: retry.turnID, durableSteerID: p.attempts[0].ID, Replay: true})
			}
			if err := fresh.commitDurableTurn(TurnResult{Status: TurnDone}, nil); err != nil {
				t.Fatal(err)
			}
		} else {
			for range 2 {
				fresh.handle(Event{UserTaken: p.attempts[0].Text, Replay: true})
			}
			fresh.requeueSteered()
		}
		got := queuedMailSnapshot(t, fresh)
		if !slices.Equal(got.Reports, mail[1:]) || len(got.Mail)+len(got.Steered)+len(got.DurableSteers) != 0 {
			t.Fatalf("recovered reports=%q mail=%q native=%+v durable=%+v", got.Reports, got.Mail, got.Steered, got.DurableSteers)
		}
	})
}

func TestQueuedMailSteerPartialRefusal(t *testing.T) {
	runQueuedMailBackends(t, func(t *testing.T, kind ProcessKind) {
		mail := []string{"from restart", "second", "anonymous", "fourth", "last"}
		c, p := newQueuedMailWorker(t, kind, mail)
		// A restored message has no sender slot. Newly claimed anonymous
		// messages must occupy theirs, including the trailing one.
		for _, from := range []string{"alice", "", "bob", ""} {
			c.holdSender(from)
		}
		c.r.opts.MailLegend = func(_ string, texts, senders []string) []string {
			return []string{senders[0] + ":" + texts[0]}
		}
		sendSteerEntry(t, c.r.opts.Dir, c.id, wsinbox.Entry{Parts: []string{"later inbox"}}, c.r.opts.Now())
		c.refreshHeld()
		p.onSteer = func(n int) error {
			if n == 3 {
				return errors.New("refused third")
			}
			return nil
		}
		c.steerWorker()
		rec := queuedMailSnapshot(t, c)
		checkQueuedMailJournal(t, rec, mail[:2])
		if len(p.attempts) != 3 || !slices.Equal(rec.Mail, mail[2:]) || !slices.Equal(c.rec.Mail, mail[2:]) ||
			!slices.Equal(c.heldSenders, []string{"", "bob", ""}) || len(rec.Reports) != 0 {
			t.Fatalf("attempts=%+v stored=%q live=%q senders=%q reports=%q", p.attempts, rec.Mail, c.rec.Mail, c.heldSenders, rec.Reports)
		}
		held, err := wsinbox.Held(c.inbox)
		if err != nil || len(held) != 1 || !held[0].Entry.Steer || !slices.Equal(held[0].Entry.Parts, []string{"later inbox"}) {
			t.Fatalf("inbox overtook refused mail: held=%+v err=%v", held, err)
		}
		c.steerWorker()
		want := []string{":from restart", "alice:second", ":anonymous", ":anonymous", "bob:fourth", ":last"}
		if len(p.attempts) != len(want)+1 || !strings.Contains(p.attempts[len(want)].Text, "later inbox") {
			t.Fatalf("retry order = %+v", p.attempts)
		}
		for i, text := range want {
			if p.attempts[i].Text != text {
				t.Fatalf("attempt %d = %q, want %q", i, p.attempts[i].Text, text)
			}
		}
		if len(c.heldSenders)+len(c.rec.Mail) != 0 {
			t.Fatalf("retry retained mail=%q senders=%q", c.rec.Mail, c.heldSenders)
		}
	})
}

func TestQueuedMailSteerStagingFailure(t *testing.T) {
	runQueuedMailBackends(t, func(t *testing.T, kind ProcessKind) {
		mail := []string{"first", "second"}
		c, p := newQueuedMailWorker(t, kind, mail)
		c.holdSender("last sender")
		writes := 0
		observeQueuedMailWrites(c, func(Record) error {
			writes++
			return errors.New("cannot stage mail")
		})
		c.steerWorker()
		if writes != 1 || len(p.attempts) != 0 || len(c.steered) != 0 || c.steerSeq != 0 || !slices.Equal(c.heldSenders, []string{"last sender"}) {
			t.Fatalf("writes=%d attempts=%+v steers=%+v seq=%d senders=%q", writes, p.attempts, c.steered, c.steerSeq, c.heldSenders)
		}
		for _, rec := range []Record{c.record(), queuedMailSnapshot(t, c)} {
			checkQueuedMailJournal(t, rec, nil)
			if !slices.Equal(rec.Mail, mail) {
				t.Fatalf("failed stage retained %q, want %q", rec.Mail, mail)
			}
		}
	})
}

func TestQueuedMailSteerDurableRollbackFailure(t *testing.T) {
	mail := []string{"first", "second", "third"}
	c, p := newQueuedMailWorker(t, ProcessDurable, mail)
	var staged []durableSteer
	rollback := false
	observeQueuedMailWrites(c, func(rec Record) error {
		if len(rec.Mail) > 0 {
			rollback = true
			return errors.New("rollback failed")
		}
		if staged == nil {
			staged = slices.Clone(rec.DurableSteers)
		}
		return nil
	})
	p.onSteer = func(n int) error {
		if n == 2 {
			return errors.New("second refused")
		}
		return nil
	}
	c.steerWorker()
	rec := queuedMailSnapshot(t, c)
	checkQueuedMailJournal(t, rec, mail)
	if !rollback || c.proc != nil || c.durableRetried != "running" || len(c.inboxC) != 1 || len(p.attempts) != 2 {
		t.Fatalf("rollback=%v proc=%T retry=%q signals=%d attempts=%+v", rollback, c.proc, c.durableRetried, len(c.inboxC), p.attempts)
	}
	if len(rec.Mail)+len(c.rec.Mail) != 0 || !slices.Equal(staged, rec.DurableSteers) || !slices.Equal(staged[:2], p.attempts) {
		t.Fatalf("stored=%+v mail=%q staged=%+v attempts=%+v", rec.DurableSteers, rec.Mail, staged, p.attempts)
	}
	observeQueuedMailWrites(c, nil)
	retry := &queuedMailProc{quotaProc: newQuotaProc()}
	defer retry.Close()
	c.proc = retry
	c.resumeDurableTurn()
	if retry.turnID != "running" || !slices.Equal(retry.replayed, staged) {
		t.Fatalf("retry changed identity: turn=%q steers=%+v, staged=%+v", retry.turnID, retry.replayed, staged)
	}
}

func TestQueuedMailSteerBoundedWrites(t *testing.T) {
	runQueuedMailBackends(t, func(t *testing.T, kind ProcessKind) {
		flush := func(n int, refuse bool) int {
			mail := make([]string, n)
			for i := range mail {
				mail[i] = fmt.Sprintf("pending %d", i)
			}
			c, p := newQueuedMailWorker(t, kind, mail)
			resolutions := 0
			c.r.opts.SessionAddressContext = func(_, _, _ string) (string, string, string) {
				resolutions++
				return "repo", "branch", "label"
			}
			if refuse {
				p.onSteer = func(int) error { return errors.New("first steer refused") }
			}
			writes := 0
			observeQueuedMailWrites(c, func(Record) error {
				writes++
				return nil
			})
			c.steerWorker()
			rec := queuedMailSnapshot(t, c)
			if resolutions != 1 {
				t.Fatalf("address resolutions for %d messages (refuse=%t) = %d, want 1", n, refuse, resolutions)
			}
			if refuse {
				if len(p.attempts) != 1 || !slices.Equal(rec.Mail, mail) {
					t.Fatalf("refusal attempts=%d remaining=%q, want original FIFO", len(p.attempts), rec.Mail)
				}
				return writes
			}
			checkQueuedMailJournal(t, rec, mail)
			if len(p.attempts) != n || len(rec.Mail) != 0 {
				t.Fatalf("attempts=%d, want %d, remaining=%q", len(p.attempts), n, rec.Mail)
			}
			return writes
		}
		one, many := flush(1, false), flush(32, false)
		if one != 1 || many != one {
			t.Fatalf("record writes for 1 and 32 messages = %d and %d, want one each", one, many)
		}
		one, many = flush(1, true), flush(32, true)
		if one != 2 || many != one {
			t.Fatalf("refused record writes for 1 and 32 messages = %d and %d, want two each", one, many)
		}
	})
}

func TestQueuedMailSteerCompactionContinuation(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		kind                      ProcessKind
		rejectWrite, rejectSubmit bool
	}{
		{"native accepted", ProcessExternal, false, false},
		{"native refused", ProcessExternal, false, true},
		{"durable accepted", ProcessDurable, false, false},
		{"durable rejected commit", ProcessDurable, true, false},
		{"durable committed before failed submit", ProcessDurable, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captured := []string{"captured first", "captured second"}
			later := []string{"later anonymous", "later named"}
			c, p := newQueuedMailWorker(t, tc.kind, captured)
			c.turn, c.rec.TurnOpen, c.rec.DurableTurn = false, false, nil
			c.holdSender("alice")
			c.holdSender("")
			p.rejectPrompt = tc.rejectSubmit
			// Rendering runs after the continuation has captured its mail.
			c.r.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
				c.holdSender("")
				c.holdSender("bob")
				if err := c.update(func(rec *Record) { rec.Mail = slices.Concat(rec.Mail, later) }); err != nil {
					t.Fatal(err)
				}
				return "<ws-restore cause=\"compaction\">\n</ws-restore>", nil
			}
			rejected := false
			if tc.rejectWrite {
				c.r.opts.beforeDurableWrite = func(Record) error {
					rejected = true
					return errors.New("cannot commit continuation")
				}
			}
			c.queueRestore(RestoreCompaction)
			c.compactResume = true
			accepted := c.compactIdle()
			wantMail, wantSenders := later, []string{"", "bob"}
			// A committed durable prompt owns the prefix even if submission
			// fails. Its retry must not consume any later arrivals.
			consumed := !tc.rejectWrite && (!tc.rejectSubmit || tc.kind == ProcessDurable)
			if !consumed {
				wantMail = slices.Concat(captured, later)
				wantSenders = []string{"alice", "", "", "bob"}
			}
			rec := queuedMailSnapshot(t, c)
			if accepted != consumed || !slices.Equal(rec.Mail, wantMail) || !slices.Equal(c.rec.Mail, wantMail) || !slices.Equal(c.heldSenders, wantSenders) {
				t.Fatalf("accepted=%t stored=%q live=%q senders=%q, want %t %q %q", accepted, rec.Mail, c.rec.Mail, c.heldSenders, consumed, wantMail, wantSenders)
			}
			if tc.rejectWrite {
				if !rejected || p.prompt != "" || rec.DurableTurn != nil {
					t.Fatalf("uncommitted prompt=%q turn=%+v", p.prompt, rec.DurableTurn)
				}
				return
			}
			if !strings.Contains(p.prompt, strings.Join(captured, "\n\n")) || strings.Contains(p.prompt, later[0]) {
				t.Fatalf("continuation captured wrong prefix: %q", p.prompt)
			}
			if tc.kind == ProcessDurable && (rec.DurableTurn == nil || rec.DurableTurn.Text != p.prompt) {
				t.Fatalf("journal lost continuation: %+v", rec.DurableTurn)
			}
		})
	}
}
