package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Keep the normal worker transport. A hosted lead additionally requires
// a holder process even when the backend is an in-memory test double.
type executeLeadBackend struct{ *mcpResearchBackend }

func (b executeLeadBackend) Start(ctx context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	p, err := b.mcpResearchBackend.Start(ctx, spec)
	if err != nil || spec.Lead == nil {
		return p, err
	}
	return executeHeldLead{p}, nil
}

type executeHeldLead struct{ wsagent.Process }

func (executeHeldLead) HolderInfo() (string, int, bool) { return "fake-lead", 4242, true }
func (executeHeldLead) HolderKilled() bool              { return false }
func (executeHeldLead) ReplayUntil(uint64, uint64)      {}
func (executeHeldLead) StopError() error                { return nil }
func (p executeHeldLead) Steer(text string) error       { return p.Send(text) }
func (p executeHeldLead) Detach() bool                  { return p.Close() == nil }

type executeInputLead struct {
	*executeRecovery
	proc    *mcpResearchProcess
	settled chan string
}

func newExecuteInputLead(t *testing.T) *executeInputLead {
	t.Helper()
	f := &executeInputLead{executeRecovery: newExecuteRecovery(t), settled: make(chan string, 8)}
	f.opts.Holders = lifecycleHolders{}
	f.opts.Backends = maps.Clone(f.opts.Backends)
	reg := f.opts.Backends[wsagent.BackendClaude]
	reg.Backend = executeLeadBackend{f.backend}
	f.opts.Backends[wsagent.BackendClaude] = reg
	// Install the daemon revision reader and a barrier after nudge staging.
	f.opts.WhiteboardRevision = func(root, key string) uint64 { return f.boards.Revision(root, key) }
	f.opts.OnLeadTurnSettled = func(_ string, snap wsagent.LeadTurnSnapshot) { f.settled <- snap.TurnReply }
	f.restart(t)
	return f
}

func (f *executeInputLead) send(t *testing.T, e wsinbox.Entry) (id, input string) {
	t.Helper()
	dir, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	e.User = true
	name, _, err := wsinbox.Send(dir, e, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id = (wsinbox.Record{Name: name}).ID()
	f.host.InboxChanged(wsmailbox.ReplyID(f.key))
	if f.proc == nil {
		f.proc = receiveMCPResearch(t, "lead process", f.backend.started).proc
	}
	wstestutil.WaitSignal(t, "lead received inbox entry", f.proc.inputSent)
	ids, cell, resident := f.host.BoardSidecarInputs(f.key)
	if !resident || cell == nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("resident=%v ids=%v warning=%v want only %s", resident, ids, cell, id)
	}
	sent := f.proc.sent()
	return id, sent[len(sent)-1]
}

func (f *executeInputLead) finish(t *testing.T, text string) {
	t.Helper()
	f.proc.reply(text)
	if got := receiveMCPResearch(t, "lead settled after warning staging", f.settled); got != text {
		t.Fatalf("settled reply %q want %q", got, text)
	}
}

// enableWhiteboardOnly turns the explicit whiteboard-only mode on after a
// finished warm-up turn. The turn-start board revision snapshot is only
// taken while the mode is on, so the toggle must precede the dispatching turn.
func (f *executeInputLead) enableWhiteboardOnly(t *testing.T) {
	t.Helper()
	f.send(t, wsinbox.Entry{Parts: []string{"Warm up."}})
	f.host.SetWhiteboardOnly(wsmailbox.ReplyID(f.key), true)
	f.finish(t, "Ready.")
}

func TestWhiteboardExecuteWarningAfterParentTurn(t *testing.T) {
	for _, mode := range []string{"success", "failure", "noop", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteInputLead(t)
			f.enableWhiteboardOnly(t)
			f.send(t, wsinbox.Entry{Parts: []string{"Please post the plan."}})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			args := executeArgs()
			args["async"] = mode != "cancel"
			call := f.execute(t, ctx, args)
			w := f.worker(t, call)
			if mode != "cancel" {
				f.detach(t, call, w, false)
			}
			f.finish(t, strings.Repeat("Plain text.", 20))
			_, pending := f.send(t, wsinbox.Entry{Parts: []string{"Progress?"}})
			if strings.Contains(pending, "<ws-advisory>") || f.boards.Revision(f.root, f.key) != 0 {
				t.Fatalf("dispatch warned or changed the board: %q", pending)
			}
			f.finish(t, "Checking.")
			switch mode {
			case "success":
				mcpResearchText(t, w.update("plan", executeCommands), false)
				w.proc.reply(`{"plan":"done"}`)
			case "failure":
				w.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "fixture failure"}
			case "noop":
				w.proc.reply(`{"plan":"noop"}`)
			case "cancel":
				cancel()
				if got := executeResult(t, call.await(t), true); got.Status != "failed" || !strings.Contains(got.Error, "cancel") {
					t.Fatal(got)
				}
				wstestutil.WaitSignal(t, "runner interrupts cancelled executor", w.proc.interrupted)
			}
			if mode != "cancel" {
				f.awaitSettlement(t, w)
			}
			// On cancellation the request has been sealed but the executor
			// has not yet acknowledged interruption or released its turn.
			_, next := f.send(t, wsinbox.Entry{Parts: []string{"Next task"}})
			want := 1
			if mode == "success" {
				want = 0
			}
			if got := strings.Count(next, "<ws-advisory>"); got != want {
				t.Fatalf("advisories=%d want %d: %q", got, want, next)
			}
			if mode == "cancel" {
				w.interrupt()
				f.awaitSettlement(t, w)
			}
			f.finish(t, "OK.")
		})
	}
}

func TestWhiteboardExecuteWarningRestart(t *testing.T) {
	f := newExecuteInputLead(t)
	f.enableWhiteboardOnly(t)
	f.send(t, wsinbox.Entry{Parts: []string{"Dispatch and continue."}})
	_, old, _ := f.host.BoardSidecarInputs(f.key)
	args := executeArgs()
	args["async"] = true
	call := f.execute(t, context.Background(), args)
	w := f.worker(t, call)
	f.detach(t, call, w, false)
	f.finish(t, strings.Repeat("Plain text.", 20))
	if _, err := f.host.Stop(wsmailbox.ReplyID(f.key)); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	f.proc = nil
	f.awaitSettlement(t, w)
	f.mail(t, w, "failed")
	_, input := f.send(t, wsinbox.Entry{Parts: []string{"New interaction."}})
	if strings.Contains(input, "<ws-advisory>") {
		t.Fatalf("replayed process-local advisory: %q", input)
	}
	f.finish(t, strings.Repeat("Missing board update.", 12))
	// A callback retaining a pre-restart cell must have no effect on the
	// newly staged warning.
	old.Commit()
	_, input = f.send(t, wsinbox.Entry{Parts: []string{"Follow up."}})
	if strings.Count(input, "<ws-advisory>") != 1 {
		t.Fatalf("lost fresh advisory after restart: %q", input)
	}
	f.finish(t, "OK.")
}

func TestWhiteboardExecuteQueuedInputRestart(t *testing.T) {
	f := newExecuteInputLead(t)
	ctx := context.Background()
	floor, _ := f.send(t, wsinbox.Entry{Parts: []string{"Open a question."}})
	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	receiveMCPResearch(t, "inline timer", f.clock.registered)
	mcpResearchText(t, w.update("plan", `<wb:topic name="design"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)

	// Drain both entries together. The command runs alone while the answer
	// survives only in the lead's SQLite queue and the drained inbox.
	dir, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Command: &wsinbox.Command{Name: "cost"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	const excerpt = "Choose the first option."
	name, _, err := wsinbox.Send(dir, wsinbox.Entry{
		User: true, WhiteboardFirst: true, SentAt: 2000, Parts: []string{excerpt},
		Chips: []wsinbox.Chip{{ID: "1", Answer: "a"}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	origin := (wsinbox.Record{Name: name}).ID()
	lead := wsmailbox.ReplyID(f.key)
	f.host.InboxChanged(lead)
	f.finish(t, "Opened.")
	wstestutil.WaitSignal(t, "lead received command", f.proc.inputSent)
	if got := f.proc.sent(); len(got) != 2 || got[1] != "/cost" {
		t.Fatalf("command did not run alone: %q", got)
	}
	wstestutil.Wait(t, "SQLite holds only the queued answer", func() (bool, string) {
		queue := f.row(t, lead).Queued
		return len(queue) == 1 && strings.Contains(queue[0].Text, excerpt), "waiting for command checkpoint"
	})

	f.restart(t)
	// The empty holder inventory retires the reattach attempt before the
	// runner launches a fresh process to deliver the queue.
	reattach := receiveMCPResearch(t, "lead reattach attempt", f.backend.started)
	f.proc = receiveMCPResearch(t, "restarted lead", f.backend.started).proc
	if got := reattach.proc.sent(); len(got) != 0 {
		t.Fatalf("sent input to absent holder: %q", got)
	}
	wstestutil.WaitSignal(t, "lead received recovered answer", f.proc.inputSent)
	if got := f.proc.sent(); len(got) != 1 || !strings.Contains(got[0], excerpt) || !strings.Contains(got[0], "1=a") {
		t.Fatalf("recovered input: %q", got)
	}
	if ids, _, resident := f.host.BoardSidecarInputs(f.key); !resident || !slices.Equal(ids, []string{origin}) {
		t.Fatalf("recovered IDs = %v, want only %s", ids, origin)
	}
	call = f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	f.detach(t, call, w, true)
	f.finish(t, "Sent.")
	later, _ := f.send(t, wsinbox.Entry{SentAt: 3000, Parts: []string{"Change my answer."}, Chips: []wsinbox.Chip{{ID: "1", Answer: "b"}}})
	mcpResearchText(t, w.update("plan", `<wb:answer id="1" value="a">A</wb:answer>`), false)
	w.proc.reply(`{"plan":"done"}`)
	f.awaitSettlement(t, w)
	entries := inputEntries(t, &whiteboardFixture{s: f.server, key: f.key, root: f.root})
	if len(entries) < 2 || entries[0].InputsFloor != floor {
		t.Fatalf("missing activation floor %s: %+v", floor, entries)
	}
	answer := entries[len(entries)-1]
	if !(wswhiteboard.EntryView{Entry: answer}).OwnerAnswer() || answer.ItemID != 1 || answer.AnswerSentAt != 2000 {
		t.Fatalf("wrong answer attribution: %+v", answer)
	}
	stamps := stampList(t, answer)
	if len(stamps) != 1 || stamps[0].InboxID != origin || stamps[0].SentAt != 2000 || stamps[0].Excerpt != excerpt ||
		!slices.Equal(stamps[0].ChipIDs, []string{"1"}) {
		t.Fatalf("origin=%s later=%s stamps=%+v", origin, later, stamps)
	}
	f.finish(t, "OK.")
}

func TestWhiteboardExecuteResidentInputs(t *testing.T) {
	f := newExecuteInputLead(t)
	ctx := context.Background()
	board := func() *wswhiteboard.State {
		t.Helper()
		rec, err := f.server.sessions.readWhiteboard(f.key)
		if err != nil || rec.Whiteboard == nil || len(rec.Whiteboard.Topics) != 1 {
			t.Fatalf("read board: %v, %+v", err, rec.Whiteboard)
		}
		return rec.Whiteboard
	}

	floor, _ := f.send(t, wsinbox.Entry{Parts: []string{"Open two questions."}})
	args := executeArgs()
	args["intents"] = map[string]string{"plan": "Open two design questions."}
	call := f.execute(t, ctx, args)
	w := f.worker(t, call)
	receiveMCPResearch(t, "inline timer", f.clock.registered)
	mcpResearchText(t, w.update("plan", `<wb:topic name="design">
<wb:add class="policy"><wb:title>Choose</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add>
<wb:add class="policy"><wb:title>Ready?</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option></wb:add>
</wb:topic>`), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" || !slices.Equal(got.Results["plan"].IDs, []int{1, 2}) {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)
	f.finish(t, "Opened.")
	initial := board().Topics[0].Entries
	if len(initial) == 0 || string(initial[0].Inputs) != "[]" || initial[0].InputsFloor != floor {
		t.Fatalf("activation: %+v", initial)
	}

	// This uncredited delivery is above the activation floor. Scanning the
	// drained directory even at dispatch would incorrectly include it.
	f.send(t, wsinbox.Entry{Parts: []string{"Unrelated question."}})
	f.finish(t, "OK.")
	selection, err := wsinbox.SelectionBlock(wsinbox.Selection{
		Mentions: []wsinbox.Mention{{Topic: "design", ID: "1", Text: "Choose"}}, Comment: "Explain the choice.",
	})
	if err != nil {
		t.Fatal(err)
	}
	const excerpt = "Record these decisions."
	origin, input := f.send(t, wsinbox.Entry{
		SentAt: 2000, Parts: []string{excerpt, selection},
		Chips:         []wsinbox.Chip{{ID: "1", Answer: "a"}, {ID: "2", Note: "Needs review."}},
		CloseRequests: []wsinbox.CloseRequest{{Topic: "design", Reason: "Settled."}},
	})
	for _, part := range []string{excerpt, selection, "1=a", "2=^Needs review.", `<wb:close-request topic="design">Settled.</wb:close-request>`} {
		if !strings.Contains(input, part) {
			t.Fatalf("lead missing %q in %q", part, input)
		}
	}
	intents := map[string]string{
		"explain": "Explain the choice for this selection.\n" + selection,
		"resolve": "Record (1)=a and comment on (2) with Needs review. Close design as Settled.",
	}
	call = f.execute(t, ctx, map[string]any{"intents": intents, "format": "json", "async": true})
	w.next(t)
	f.detach(t, call, w, false)
	if got := verifyLiteralIntentPrompt(t, w.proc.sent()[1], []string{"explain", "resolve"}, intents); got != w.request {
		t.Fatal("wrong request")
	}
	f.finish(t, "Sent.")

	const later = "Intervening lead work."
	laterID, _ := f.send(t, wsinbox.Entry{SentAt: 3000, Parts: []string{later}, Chips: []wsinbox.Chip{{ID: "1", Answer: "b"}}})
	parent := wsdashboard.SessionDir(f.dir, wsmailbox.ReplyID(f.key))
	// The backend receives the input just before the lead records its turn.
	wstestutil.Wait(t, "later user message in the parent ring", func() (bool, string) {
		rows, err := wslive.ReadRing(wslive.RingDir(parent))
		return err == nil && slices.ContainsFunc(rows, func(row wslive.RingRecord) bool {
			return row.Kind == wslive.RingUser && strings.Contains(row.Text, later)
		}), "waiting for " + laterID
	})
	mcpResearchText(t, w.update("explain", `<wb:topic name="design"><wb:log>Explained A.</wb:log></wb:topic>`), false)
	entries := board().Topics[0].Entries
	if len(entries) != len(initial)+1 {
		t.Fatalf("unexpected log entries: %+v", entries)
	}
	log := entries[len(initial)]
	stamps := stampList(t, log)
	if len(stamps) != 1 || stamps[0].InboxID != origin || stamps[0].SentAt != 2000 || stamps[0].Excerpt != excerpt ||
		!slices.Equal(stamps[0].ChipIDs, []string{"1", "2"}) || log.Seq <= initial[0].Seq {
		t.Fatalf("origin=%s later=%s log=%+v stamps=%+v", origin, laterID, log, stamps)
	}
	const reply = "This is the later lead reply."
	f.finish(t, reply)
	mcpResearchText(t, w.update("resolve", `<wb:answer id="1" value="a">A</wb:answer><wb:answer id="2" value="">Needs review.</wb:answer><wb:topic name="design"><wb:close result="Settled."/></wb:topic>`), false)

	check := func() []string {
		t.Helper()
		st := board()
		if !slices.Contains(st.ClosedTopics, "design") || len(st.Items) != 2 || st.Items[0].Answer != "a" || st.Items[1].Status != wswhiteboard.StatusCommented || st.Items[1].AnswerQuote != "Needs review." {
			t.Fatalf("board decisions: closed=%v items=%+v", st.ClosedTopics, st.Items)
		}
		all := st.Topics[0].Entries
		if len(all) <= len(entries) || all[0].InputsFloor != floor || string(all[0].Inputs) != "[]" || string(all[len(initial)].Inputs) != string(log.Inputs) {
			t.Fatalf("changed evidence: %+v", all)
		}
		var answered []int
		for _, e := range all[len(entries):] {
			if e.Inputs != nil || e.InputsFloor != "" || e.Seq <= log.Seq {
				t.Fatalf("duplicate credit or invalid sequence: %+v", e)
			}
			if (wswhiteboard.EntryView{Entry: e}).OwnerAnswer() {
				answered = append(answered, e.ItemID)
				if e.AnswerSentAt != 2000 {
					t.Fatalf("wrong answer time: %+v", e)
				}
			}
		}
		if !slices.Equal(answered, []int{1, 2}) {
			t.Fatalf("owner answers: %v", answered)
		}
		var order, cards []string
		for _, row := range readLiveRing(t, parent) {
			switch {
			case row.Kind == wslive.RingWhiteboardEffects:
				if _, ok := wslive.DecodeWhiteboardEffects(row.RingEntry); !ok {
					t.Fatalf("invalid card: %+v", row)
				}
				cards = append(cards, row.Name)
				order = append(order, "card")
			case row.Kind == wslive.RingUser && strings.Contains(row.Text, later):
				order = append(order, "user")
			case row.Kind == wslive.RingReply && strings.Contains(row.Text, reply):
				order = append(order, "reply")
			}
		}
		if !slices.Equal(order, []string{"card", "user", "card", "reply", "card"}) {
			t.Fatalf("arrival order: %v", order)
		}
		return cards
	}
	cards := check()
	revision := f.boards.Revision(f.root, f.key)
	w.proc.reply(`{"explain":"done","resolve":"done"}`)
	f.awaitSettlement(t, w)
	if _, err := f.host.Stop(wsmailbox.ReplyID(f.key)); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	f.bound(t, w)
	if ids, cell, resident := f.host.BoardSidecarInputs(f.key); !resident || cell != nil || len(ids) != 0 {
		t.Fatalf("restored stale interaction: %v", ids)
	}
	if got := check(); !slices.Equal(got, cards) || f.boards.Revision(f.root, f.key) != revision || len(f.backend.snapshot()) != 2 {
		t.Fatalf("restore replayed changes: cards=%v want %v", got, cards)
	}

	// Before a new user turn the restored lead knows no delivery IDs.
	// The intervening answer remains in history but cannot be claimed.
	previous := len(board().Topics[0].Entries)
	call = f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	restored := board().Topics[0].Entries
	if len(restored) <= previous {
		t.Fatal("missing post-restore entries")
	}
	for _, e := range restored[previous:] {
		if e.Inputs != nil || e.InputsFloor != "" || e.AnswerSentAt != 0 {
			t.Fatalf("restored lead guessed input credit: %+v", e)
		}
	}
}

func TestWhiteboardExecuteDispatchFloorAndUsedInputs(t *testing.T) {
	// A private host without a resident lead can only snapshot retained
	// deliveries. Both the floor and credit must stop at dispatch.
	f := newExecuteFixture(t)
	inbox, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	drain := func(text string) string {
		t.Helper()
		name, _, err := wsinbox.Send(inbox, wsinbox.Entry{User: true, WhiteboardFirst: true, Parts: []string{text}}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wsinbox.Drain(inbox); err != nil {
			t.Fatal(err)
		}
		return (wsinbox.Record{Name: name}).ID()
	}
	board := &whiteboardFixture{s: f.server, key: f.key, root: f.root}
	floor := drain("before activation")
	ctx := context.Background()
	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	next := drain("after activation dispatch")
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	first := inputEntries(t, board)[0]
	if string(first.Inputs) != "[]" || first.InputsFloor != floor {
		t.Fatalf("activation: %+v", first)
	}
	for i, want := range []string{next, ""} {
		call = f.execute(t, ctx, executeArgs())
		w.next(t)
		mcpResearchText(t, w.update("plan", `<wb:topic name="design"><wb:log>Progress</wb:log></wb:topic>`), false)
		w.proc.reply(`{"plan":"done"}`)
		if got := executeResult(t, call.await(t), false); got.Status != "completed" {
			t.Fatal(got)
		}
		entry := lastInput(t, board)
		if want == "" {
			if entry.Inputs != nil {
				t.Fatalf("duplicate credit: %+v", entry)
			}
		} else if stamps := stampList(t, entry); len(stamps) != 1 || stamps[0].InboxID != want {
			t.Fatalf("follow-up %d credited wrong delivery: %+v", i, stamps)
		}
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteResidentInputReads(t *testing.T) {
	f := newExecuteInputLead(t)
	dir, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := f.send(t, wsinbox.Entry{
		SentAt: 1234, Parts: []string{"First answer"}, Chips: []wsinbox.Chip{{ID: "1", Answer: "a"}},
	})
	var reads []string
	unavailable := true
	capture := func(want ...string) *boardInputSnapshot {
		t.Helper()
		deliveries, _, resident := f.host.BoardSidecarDeliveries(f.key)
		if !resident {
			t.Fatal("expected resident lead")
		}
		reads = nil
		got := readResidentBoardInputs(deliveries, func(name string) (wsinbox.Record, error) {
			reads = append(reads, (wsinbox.Record{Name: name}).ID())
			if unavailable {
				return wsinbox.Record{}, errors.New("not yet drained")
			}
			return wsinbox.ReadDrained(dir, name)
		})
		if !slices.Equal(reads, want) {
			t.Fatalf("drained reads %v, want %v", reads, want)
		}
		return got
	}
	if got := capture(first); got.floor != first || len(got.inputs) != 0 {
		t.Fatalf("unavailable delivery lost its floor: %+v", got)
	}
	unavailable = false
	before := capture(first)
	if len(before.inputs) != 1 || before.inputs[0].InboxID != first || before.inputs[0].Excerpt != "First answer" {
		t.Fatalf("retry failed: %+v", before)
	}
	again := capture()
	if len(again.inputs) != 1 || !slices.Equal(again.inputs[0].ChipIDs, []string{"1"}) {
		t.Fatalf("missing cached answer: %+v", again)
	}
	again.inputs[0].ChipIDs[0] = "9"
	again.inputs[0].ChipTimes[0] = 0

	name, _, err := wsinbox.Send(dir, wsinbox.Entry{User: true, Steer: true, Parts: []string{"Follow-up"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second := (wsinbox.Record{Name: name}).ID()
	f.host.InboxChanged(wsmailbox.ReplyID(f.key))
	wstestutil.Wait(t, "steer accepted by the lead", func() (bool, string) {
		ids, _, _ := f.host.BoardSidecarInputs(f.key)
		return slices.Equal(ids, []string{first, second}), strings.Join(ids, ",")
	})
	after := capture(second)
	if after.floor != second || len(after.inputs) != 2 || after.inputs[1].InboxID != second ||
		after.inputs[0].ChipIDs[0] != "1" || after.inputs[0].ChipTimes[0] != 1234 || before.floor != first || len(before.inputs) != 1 {
		t.Fatalf("steer changed prior evidence: before=%+v after=%+v", before, after)
	}
	var entry wswhiteboard.Entry
	after.credit(true, map[string]bool{first: true}, "", &entry)
	if stamps := stampList(t, entry); len(stamps) != 1 || stamps[0].InboxID != second {
		t.Fatalf("credit after steer: %+v", stamps)
	}
	f.finish(t, "OK.")
}

// The cached resident stamp carries the bounded literal text alongside the
// unchanged provenance fields, with the same read counts as the stamp-only
// capture: one failed read, one successful read, then no reads at all.
func TestWhiteboardExecuteResidentUserInputCache(t *testing.T) {
	f := newExecuteInputLead(t)
	dir, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	const note = "resident chip note must stay off provenance wire"
	first, _ := f.send(t, wsinbox.Entry{
		SentAt: 1234, Parts: []string{"First resident answer"},
		Chips: []wsinbox.Chip{{ID: "1", Answer: "a", Note: note}},
	})
	name, ok := wsinbox.NameForID(first)
	if !ok {
		t.Fatalf("bad delivery ID %q", first)
	}
	record, err := wsinbox.ReadDrained(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	wantText := boardLiteralText(record.Entry)

	var reads []string
	capture := func(unavailable bool, want ...string) *boardInputSnapshot {
		t.Helper()
		deliveries, _, resident := f.host.BoardSidecarDeliveries(f.key)
		if !resident {
			t.Fatal("expected resident lead")
		}
		reads = nil
		got := readResidentBoardInputs(deliveries, func(name string) (wsinbox.Record, error) {
			reads = append(reads, (wsinbox.Record{Name: name}).ID())
			if unavailable {
				return wsinbox.Record{}, errors.New("not yet drained")
			}
			return wsinbox.ReadDrained(dir, name)
		})
		if !slices.Equal(reads, want) {
			t.Fatalf("drained reads %v, want %v", reads, want)
		}
		return got
	}
	if got := capture(true, first); got.floor != first || len(got.inputs) != 0 || !slices.Equal(got.unavailable, []string{first}) {
		t.Fatalf("unavailable delivery: %+v", got)
	}
	before := capture(false, first)
	if len(before.inputs) != 1 || before.inputs[0].Text != wantText || !strings.Contains(before.inputs[0].Text, note) {
		t.Fatalf("literal cache miss: %+v want text %q", before.inputs, wantText)
	}
	raw, err := json.Marshal(before.inputs[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), note) {
		t.Fatalf("complete literal text reached provenance wire: %s", raw)
	}
	again := capture(false)
	if len(again.inputs) != 1 || again.inputs[0].Text != wantText || !slices.Equal(again.inputs[0].ChipIDs, []string{"1"}) {
		t.Fatalf("cached literal lost: %+v", again.inputs)
	}
	again.inputs[0].ChipIDs[0] = "9"
	again.inputs[0].ChipTimes[0] = 0
	if later := capture(false); len(later.inputs) != 1 || later.inputs[0].ChipIDs[0] != "1" || later.inputs[0].ChipTimes[0] != 1234 || later.inputs[0].Text != wantText {
		t.Fatalf("caller mutation reached the cache: %+v", later.inputs)
	}
	if got := boardInputForEntry(first, record.Entry).Text; got != "" {
		t.Fatalf("direct stamp retained literal text %q", got)
	}
	f.finish(t, "OK.")
}
