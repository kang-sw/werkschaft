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

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func startAdvisoryTurn(t *testing.T, c *conv, seq uint64, text string) {
	t.Helper()
	var ok bool
	if !c.do(func() {
		if seq > 0 {
			c.seq = seq
		}
		c.compactNudge = compactionNudge{standalone: true, text: text}
		c.compactUsageFresh = true
		ok = c.sendCompactionNudge()
	}) {
		t.Fatal("conversation loop exited")
	}
	if !ok {
		t.Fatal("sendCompactionNudge returned false")
	}
}

func sendSteerEntry(t *testing.T, dir, id string, entry wsinbox.Entry, now time.Time) {
	t.Helper()
	entry.Steer = true
	entry.SentAt = now.UnixMilli()
	if _, _, err := wsinbox.Send(wsinbox.Dir(wsdashboard.SessionDir(dir, id)), entry, now); err != nil {
		t.Fatalf("wsinbox.Send: %v", err)
	}
}

func TestAdvisorySteerGenuineVsDaemonPromotion(t *testing.T) {
	fixedNow := time.Date(2026, 12, 15, 5, 0, 0, 0, time.UTC)

	t.Run("child inbox daemon-only ignored then genuine promotes and opens TurnOpen", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return fixedNow }
		})
		h.backend.steers = true
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "initial", Tier: "small", Authority: "workdir-write"})
		ap.reply("turn1")
		wstestutil.Wait(t, "turn 1 child mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})

		c := h.runner.conv(a)
		startAdvisoryTurn(t, c, 42, "advisory nudge")
		if sent := ap.nextSent(t); sent != "advisory nudge" {
			t.Fatalf("advisory prompt = %q", sent)
		}
		if rec := h.record(a); rec.TurnOpen || rec.TurnStartedAt != 0 || rec.TurnStartSeq != 0 {
			t.Fatalf("advisory turn unexpectedly opened TurnOpen: %+v", rec)
		}

		// Daemon-only steered entries must neither enter nor promote compactInternalTurn.
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"daemon notice"}, SystemNotice: true}, fixedNow)
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"<ws:exec>done</ws:exec>"}, EventID: "exec:1:exit"}, fixedNow)
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"cron tick"}, Cron: &wsinbox.Cron{ID: "c1", Name: "c1", At: fixedNow.UTC().Format(time.RFC3339)}}, fixedNow)
		h.runner.InboxChanged(a)
		c.do(func() {})
		if steered, _ := ap.steered(); len(steered) != 0 {
			t.Fatalf("daemon-only entries steered into advisory turn: %q", steered)
		}
		var stillInternal bool
		c.do(func() { stillInternal = c.compactInternalTurn })
		if !stillInternal {
			t.Fatal("daemon-only entries cleared compactInternalTurn")
		}
		if rec := h.record(a); rec.TurnOpen || rec.TurnStartedAt != 0 || rec.TurnStartSeq != 0 {
			t.Fatalf("daemon-only entries opened TurnOpen: %+v", rec)
		}
		// Daemon-only notices stay held rather than steered during compactInternalTurn.
		held, err := wsinbox.Held(wsinbox.Dir(wsdashboard.SessionDir(h.dir, a)))
		if err != nil || len(held) != 3 {
			t.Fatalf("held daemon-only entries = %d (%v), want 3", len(held), err)
		}

		// Genuine steered input promotes the advisory turn and opens TurnOpen with seq/time.
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"genuine user steer"}}, fixedNow)
		h.runner.InboxChanged(a)
		var steered []string
		wstestutil.Wait(t, "genuine steer accepted", func() (bool, string) {
			steered, _ = ap.steered()
			return len(steered) == 1 && strings.Contains(steered[0], "genuine user steer"), fmt.Sprintf("steered=%q", steered)
		})
		var internalAfter bool
		c.do(func() { internalAfter = c.compactInternalTurn })
		if internalAfter {
			t.Fatal("genuine steer left compactInternalTurn true")
		}
		rec := h.record(a)
		if !rec.TurnOpen || rec.TurnStartedAt != fixedNow.UnixMilli() || rec.TurnStartSeq != 42 {
			t.Fatalf("promoted TurnOpen=%v StartedAt=%d (want %d) StartSeq=%d (want 42)",
				rec.TurnOpen, rec.TurnStartedAt, fixedNow.UnixMilli(), rec.TurnStartSeq)
		}

		ap.events <- Event{UserTaken: steered[0]}
		ap.reply("promoted answer")
		wstestutil.Wait(t, "promoted turn child mail", func() (bool, string) {
			return len(got.lead()) == 2, fmt.Sprintf("mails=%+v", got.lead())
		})
		if rep := got.lead()[1]; rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "promoted answer" {
			t.Fatalf("promoted child mail = %+v", rep)
		}
		h.settledLoop(a)
		if rec = h.record(a); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("settled promoted record = %+v", rec)
		}
	})

	t.Run("advisory turn without genuine input suppresses child mail", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return fixedNow }
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "initial", Tier: "small", Authority: "workdir-write"})
		ap.reply("turn1")
		wstestutil.Wait(t, "turn 1 child mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})
		h.settledLoop(a)
		firstRec := h.record(a)
		if firstRec.LastTurn == nil {
			t.Fatalf("turn 1 settled without a LastTurn stamp: %+v", firstRec)
		}
		firstMark := firstRec.LastTurn.Mark

		c := h.runner.conv(a)
		startAdvisoryTurn(t, c, 10, "advisory only")
		if sent := ap.nextSent(t); sent != "advisory only" {
			t.Fatalf("advisory prompt = %q", sent)
		}
		ap.reply("advisory ack")
		wstestutil.Wait(t, "advisory turn finished", func() (bool, string) {
			var busy bool
			c.do(func() { busy = c.turn || c.compactInternalTurn })
			return !busy, fmt.Sprintf("busy=%v", busy)
		})
		if len(got.lead()) != 1 {
			t.Fatalf("advisory acknowledgement leaked child mail: %+v", got.lead())
		}
		if rec := h.record(a); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != firstMark {
			t.Fatalf("advisory turn altered LastTurn: %+v (want mark %d)", rec.LastTurn, firstMark)
		}
	})

	t.Run("child parent mail via steersMail promotes and opens TurnOpen", func(t *testing.T) {
		t.Parallel()
		mail := newFakeMail()
		h, got := agentHarness(t, func(o *Options) {
			o.Mail = mail
			o.Now = func() time.Time { return fixedNow }
		})
		h.backend.steers = true
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "initial", Tier: "small", Authority: "workdir-write"})
		aKey := h.keyOf(a)
		wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
			return mail.watched(aKey), "watch not installed"
		})
		ap.reply("turn1")
		wstestutil.Wait(t, "turn 1 child mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})

		c := h.runner.conv(a)
		startAdvisoryTurn(t, c, 77, "advisory for mail")
		if sent := ap.nextSent(t); sent != "advisory for mail" {
			t.Fatalf("advisory prompt = %q", sent)
		}

		mail.deliverFrom(aKey, leadParent.ReplyID, "parent mid-turn mail")
		var steered []string
		wstestutil.Wait(t, "parent mail steered", func() (bool, string) {
			steered, _ = ap.steered()
			return len(steered) == 1 && strings.Contains(steered[0], "parent mid-turn mail"), fmt.Sprintf("steered=%q", steered)
		})
		var internalAfter bool
		c.do(func() { internalAfter = c.compactInternalTurn })
		if internalAfter {
			t.Fatal("parent mail steer left compactInternalTurn true")
		}
		rec := h.record(a)
		if !rec.TurnOpen || rec.TurnStartedAt != fixedNow.UnixMilli() || rec.TurnStartSeq != 77 {
			t.Fatalf("mail-promoted TurnOpen=%v StartedAt=%d StartSeq=%d", rec.TurnOpen, rec.TurnStartedAt, rec.TurnStartSeq)
		}

		ap.events <- Event{UserTaken: steered[0]}
		ap.reply("mail handled")
		wstestutil.Wait(t, "mail-promoted child mail", func() (bool, string) {
			return len(got.lead()) == 2, fmt.Sprintf("mails=%+v", got.lead())
		})
		if rep := got.lead()[1]; rep.env.Content != "mail handled" {
			t.Fatalf("mail-promoted child mail = %+v", rep)
		}
	})

	t.Run("lead inbox genuine vs daemon-only promotion", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		got := &reports{}
		h.opts.ChildMail = h.recordChildMail(got)
		h.opts.Now = func() time.Time { return fixedNow }
		h.start()

		id, holder := h.runLead("lead turn1")
		c := h.runner.conv(id)
		c.do(func() { c.endTurn("", false) })
		startAdvisoryTurn(t, c, 15, "lead advisory")
		wstestutil.Wait(t, "lead advisory sent", func() (bool, string) {
			inputs := h.userInputs(holder)
			return len(inputs) == 2 && inputs[1] == "lead advisory", fmt.Sprintf("inputs=%q", inputs)
		})

		sendSteerEntry(t, h.dir, id, wsinbox.Entry{Parts: []string{"daemon system notice"}, SystemNotice: true}, fixedNow)
		h.runner.InboxChanged(id)
		c.do(func() {})
		var stillInternal bool
		c.do(func() { stillInternal = c.compactInternalTurn })
		if !stillInternal || len(h.userInputs(holder)) != 2 {
			t.Fatalf("daemon-only notice promoted lead advisory: internal=%v inputs=%q", stillInternal, h.userInputs(holder))
		}

		sendSteerEntry(t, h.dir, id, wsinbox.Entry{Parts: []string{"genuine lead steer"}}, fixedNow)
		h.runner.InboxChanged(id)
		wstestutil.Wait(t, "genuine lead steer delivered", func() (bool, string) {
			inputs := h.userInputs(holder)
			return len(inputs) == 3 && strings.Contains(inputs[2], "genuine lead steer"), fmt.Sprintf("inputs=%q", inputs)
		})
		var internalAfter bool
		c.do(func() { internalAfter = c.compactInternalTurn })
		if internalAfter {
			t.Fatal("genuine lead steer left compactInternalTurn true")
		}
		if rec := h.record(id); rec.TurnOpen {
			t.Fatalf("lead TurnOpen unexpectedly true: %+v", rec)
		}
		held, err := wsinbox.Held(wsinbox.Dir(wsdashboard.SessionDir(h.dir, id)))
		if err != nil || len(held) != 1 || !held[0].Entry.SystemNotice {
			t.Fatalf("daemon-only notice not kept held on lead: held=%+v err=%v", held, err)
		}
	})

	t.Run("takeSteerLive vs takeSteerLiveWith genuine promotion", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		r := NewRunner(Options{
			Dir: dir,
			Log: io.Discard,
			Now: func() time.Time { return fixedNow },
		})
		defer r.Close()
		sdir := wsdashboard.SessionDir(dir, "w1")
		if err := os.MkdirAll(sdir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := &fakeProc{events: make(chan Event, 4), sent: make(chan string, 4)}
		c := &conv{
			r:   r,
			dir: sdir,
			rec: Record{
				ReplyID: "w1",
				WSKey:   "wk1",
				Root:    dir,
				Parent:  &leadParent,
			},
			proc:                fakeSteerProc{p},
			turn:                true,
			seq:                 91,
			compactInternalTurn: true,
			settleC:             make(chan struct{}),
		}
		c.live = newLiveWriter(c.dir, c.rec.WSKey, c.rec.Backend, r.opts.Now, r.opts.Log)

		c.takeSteerLive("daemon-origin steer", 1, userEvents("daemon-origin steer"))
		if steered, _ := p.steered(); len(steered) != 0 {
			t.Fatalf("non-genuine takeSteerLive steered proc: %q", steered)
		}
		if !c.compactInternalTurn || c.rec.TurnOpen || len(c.rec.Reports) != 1 {
			t.Fatalf("non-genuine state internal=%v turnOpen=%v reports=%v", c.compactInternalTurn, c.rec.TurnOpen, c.rec.Reports)
		}

		c.takeSteerLiveWith("genuine steer", 2, userEvents("genuine steer"), true)
		if steered, _ := p.steered(); !slices.Equal(steered, []string{"genuine steer"}) {
			t.Fatalf("genuine takeSteerLiveWith steered=%q", steered)
		}
		if c.compactInternalTurn || !c.rec.TurnOpen || c.rec.TurnStartedAt != fixedNow.UnixMilli() || c.rec.TurnStartSeq != 91 {
			t.Fatalf("promoted state internal=%v turnOpen=%v startedAt=%d startSeq=%d",
				c.compactInternalTurn, c.rec.TurnOpen, c.rec.TurnStartedAt, c.rec.TurnStartSeq)
		}
	})

	t.Run("heldInternalWorker continuation sendStandalonePrompt opens TurnOpen and reports despite turnDaemonInternal", func(t *testing.T) {
		t.Parallel()
		got := &childMailRecorder{}
		dir := t.TempDir()
		r := NewRunner(Options{
			Dir:       dir,
			Log:       io.Discard,
			Now:       func() time.Time { return fixedNow },
			ChildMail: got.add,
			Backends: map[string]BackendRegistration{
				"held": {Lifecycle: LifecyclePolicy{InternalTurns: true}},
			},
		})
		defer r.Close()
		sdir := wsdashboard.SessionDir(dir, "w2")
		if err := os.MkdirAll(sdir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := &fakeProc{events: make(chan Event, 4), sent: make(chan string, 4)}
		c := &conv{
			r:   r,
			dir: sdir,
			rec: Record{
				ReplyID:     "w2",
				WSKey:       "wk2",
				Backend:     "held",
				HolderID:    "holder-1",
				HandedOffAt: fixedNow.UTC().Format(time.RFC3339),
				Root:        dir,
				Parent:      &leadParent,
			},
			proc:                  p,
			seq:                   33,
			compactResume:         true,
			compactResumeInternal: true,
			compactNote:           "compacted context",
			settleC:               make(chan struct{}),
		}
		c.live = newLiveWriter(c.dir, c.rec.WSKey, c.rec.Backend, r.opts.Now, r.opts.Log)
		if !c.compactIdle() {
			t.Fatal("compactIdle returned false")
		}
		if sent := p.nextSent(t); !strings.Contains(sent, "Continue the work that was pending.") {
			t.Fatalf("continuation prompt = %q", sent)
		}
		if c.compactInternalTurn || c.compactResumeInternal || !c.turnDaemonInternal {
			t.Fatalf("flags compactInternal=%v compactResumeInternal=%v turnDaemonInternal=%v",
				c.compactInternalTurn, c.compactResumeInternal, c.turnDaemonInternal)
		}
		if !c.rec.TurnOpen || c.rec.TurnStartedAt != fixedNow.UnixMilli() || c.rec.TurnStartSeq != 33 {
			t.Fatalf("continuation TurnOpen=%v StartedAt=%d StartSeq=%d", c.rec.TurnOpen, c.rec.TurnStartedAt, c.rec.TurnStartSeq)
		}

		c.reply = "continuation finished"
		c.endTurn("", false)
		mails := got.list()
		if len(mails) != 1 || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+"w2" || mails[0].env.Content != "continuation finished" {
			t.Fatalf("continuation endTurn mails = %+v", mails)
		}
	})
}

func TestAdvisorySteerPendingRecMailFIFOBeforeInbox(t *testing.T) {
	now := time.Date(2026, 12, 15, 5, 30, 0, 0, time.UTC)

	t.Run("flushes pending rec.Mail FIFO before draining inbox", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return now }
		})
		h.backend.steers = true
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "t1", Tier: "small", Authority: "workdir-write"})
		ap.reply("done1")
		wstestutil.Wait(t, "t1 mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})

		if _, err := h.runner.Send(a, "t2"); err != nil {
			t.Fatalf("Send(t2): %v", err)
		}
		ap.nextSent(t)
		c := h.runner.conv(a)
		c.do(func() {
			c.heldSenders = []string{"s1", "s2"}
			c.update(func(rec *Record) { rec.Mail = []string{"pending-1", "pending-2"} })
		})
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"inbox-3"}}, now)
		h.runner.InboxChanged(a)

		wstestutil.Wait(t, "FIFO pending mail then inbox steered", func() (bool, string) {
			steered, _ := ap.steered()
			return len(steered) == 3, fmt.Sprintf("steered=%q", steered)
		})
		steered, _ := ap.steered()
		if steered[0] != "pending-1" || steered[1] != "pending-2" || !strings.Contains(steered[2], "inbox-3") {
			t.Fatalf("steer order = %q, want [pending-1 pending-2 inbox-3]", steered)
		}
		if rec := h.record(a); len(rec.Mail) != 0 {
			t.Fatalf("remaining rec.Mail = %q, want empty", rec.Mail)
		}
		var heldSenders []string
		c.do(func() { heldSenders = slices.Clone(c.heldSenders) })
		if len(heldSenders) != 0 {
			t.Fatalf("heldSenders = %q, want empty", heldSenders)
		}
	})

	t.Run("partial rec.Mail failure keeps remaining FIFO and blocks inbox overtake", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return now }
		})
		h.backend.steers = true
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "t1", Tier: "small", Authority: "workdir-write"})
		ap.reply("done1")
		wstestutil.Wait(t, "t1 mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})

		if _, err := h.runner.Send(a, "t2"); err != nil {
			t.Fatalf("Send(t2): %v", err)
		}
		ap.nextSent(t)
		ap.failSteers(func(text string) bool { return strings.Contains(text, "pending-2") })

		c := h.runner.conv(a)
		c.do(func() {
			c.heldSenders = []string{"s1", "s2", "s3"}
			c.update(func(rec *Record) { rec.Mail = []string{"pending-1", "pending-2", "pending-3"} })
		})
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"inbox-4"}}, now)
		h.runner.InboxChanged(a)
		c.do(func() {})

		steered, _ := ap.steered()
		if !slices.Equal(steered, []string{"pending-1"}) {
			t.Fatalf("partial steer = %q, want [pending-1]", steered)
		}
		if rec := h.record(a); !slices.Equal(rec.Mail, []string{"pending-2", "pending-3"}) {
			t.Fatalf("remaining rec.Mail = %q, want [pending-2 pending-3]", rec.Mail)
		}
		var heldSenders []string
		c.do(func() { heldSenders = slices.Clone(c.heldSenders) })
		if !slices.Equal(heldSenders, []string{"s2", "s3"}) {
			t.Fatalf("remaining heldSenders = %q, want [s2 s3]", heldSenders)
		}
		// Inbox entry must remain held and never overtake unsteerable rec.Mail.
		held, err := wsinbox.Held(wsinbox.Dir(wsdashboard.SessionDir(h.dir, a)))
		if err != nil || len(held) != 1 || !strings.Contains(held[0].Entry.Text(), "inbox-4") {
			t.Fatalf("inbox entry overtook pending rec.Mail: held=%+v err=%v", held, err)
		}

		// Clearing the refusal flushes remaining rec.Mail then inbox in FIFO order.
		ap.failSteers(nil)
		h.runner.InboxChanged(a)
		wstestutil.Wait(t, "remaining FIFO mail then inbox steered", func() (bool, string) {
			steered, _ := ap.steered()
			return len(steered) == 4, fmt.Sprintf("steered=%q", steered)
		})
		steered, _ = ap.steered()
		if steered[0] != "pending-1" || steered[1] != "pending-2" || steered[2] != "pending-3" || !strings.Contains(steered[3], "inbox-4") {
			t.Fatalf("final steer order = %q, want [pending-1 pending-2 pending-3 inbox-4]", steered)
		}
	})

	t.Run("pending rec.Mail during compactInternalTurn promotes and preserves FIFO before inbox", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return now }
		})
		h.backend.steers = true
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "t1", Tier: "small", Authority: "workdir-write"})
		ap.reply("done1")
		wstestutil.Wait(t, "t1 mail", func() (bool, string) {
			return len(got.lead()) == 1, fmt.Sprintf("mails=%d", len(got.lead()))
		})

		c := h.runner.conv(a)
		startAdvisoryTurn(t, c, 64, "advisory")
		if sent := ap.nextSent(t); sent != "advisory" {
			t.Fatalf("advisory = %q", sent)
		}
		c.do(func() {
			c.heldSenders = []string{"s1"}
			c.update(func(rec *Record) { rec.Mail = []string{"pending-mail-1"} })
		})
		sendSteerEntry(t, h.dir, a, wsinbox.Entry{Parts: []string{"inbox-2"}}, now)
		h.runner.InboxChanged(a)

		wstestutil.Wait(t, "pending mail promotes advisory before inbox", func() (bool, string) {
			steered, _ := ap.steered()
			return len(steered) == 2, fmt.Sprintf("steered=%q", steered)
		})
		steered, _ := ap.steered()
		if steered[0] != "pending-mail-1" || !strings.Contains(steered[1], "inbox-2") {
			t.Fatalf("steer order = %q", steered)
		}
		var internalAfter bool
		c.do(func() { internalAfter = c.compactInternalTurn })
		rec := h.record(a)
		if internalAfter || !rec.TurnOpen || rec.TurnStartedAt != now.UnixMilli() || rec.TurnStartSeq != 64 {
			t.Fatalf("promoted state internal=%v rec=%+v", internalAfter, rec)
		}
	})
}

// No loop runs in this fixture: each refresh/consume is a causal boundary.
func TestAdvisorySteerCachedInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry wsinbox.Entry
		want  bool
	}{
		{"genuine", wsinbox.Entry{Steer: true}, true},
		{"ordinary", wsinbox.Entry{}, false},
		{"notice", wsinbox.Entry{Steer: true, SystemNotice: true}, false},
		{"event", wsinbox.Entry{Steer: true, EventID: "exec:1:exit"}, false},
		{"alarm", wsinbox.Entry{Steer: true, Cron: &wsinbox.Cron{ID: "alarm", Name: "alarm", At: "2026-12-15T00:00:00Z"}}, false},
		{"command", wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			reads := 0
			c := &conv{r: &Runner{opts: Options{stateInboxRead: func(string) { reads++ }}}, inbox: dir}
			entry := tc.entry
			if entry.Command == nil {
				entry.Parts = []string{"input"}
			}
			name, _, err := wsinbox.Send(dir, entry, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			// An uninitialized caller must initialize the snapshot.
			if got := c.hasGenuineSteerOrMail(); got != tc.want {
				t.Fatalf("initial = %v, want %v", got, tc.want)
			}
			if reads != 1 {
				t.Fatalf("initial reads = %d", reads)
			}
			// Deliberately corrupt the immutable file: warm predicates and refresh
			// must retain its classification rather than reopening its body.
			if err := os.WriteFile(filepath.Join(dir, name), []byte("invalid"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := c.hasGenuineSteerOrMail(); got != tc.want {
				t.Fatalf("warm = %v", got)
			}
			if reads != 1 {
				t.Fatalf("warm predicate refreshed: %d", reads)
			}
			c.refreshHeld()
			if got := c.hasGenuineSteerOrMail(); got != tc.want {
				t.Fatalf("immutable name = %v", got)
			}
			c.mu.Lock()
			c.consumeHeldRecordsLocked([]wsinbox.Record{{Name: name, Entry: entry}})
			c.mu.Unlock()
			if c.hasGenuineSteerOrMail() {
				t.Fatal("consumed input still genuine")
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			replacement := wsinbox.Entry{Parts: []string{"replacement"}, Steer: true, SystemNotice: tc.want}
			if _, _, err := wsinbox.Send(dir, replacement, time.Now()); err != nil {
				t.Fatal(err)
			}
			c.refreshHeld()
			if got := c.hasGenuineSteerOrMail(); got == tc.want {
				t.Fatalf("replacement = %v", got)
			}
		})
	}
}
