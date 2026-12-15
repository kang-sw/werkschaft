package wsagent

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// reports collects Options.ChildMail calls and routes hosted-parent envelopes
// through the harness's fakeMail when present.
type reports struct {
	childMailRecorder
	h *harness
}

func (r *reports) add(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
	_ = r.childMailRecorder.add(recipient, env, hold)
	if r.h == nil || r.h.runner == nil {
		if hold != nil {
			hold.Enqueued()
		}
		return nil
	}
	rec, ok := r.h.runner.memoryRecordOf(recipient)
	if (!ok || rec.WSKey == "") && r.h.dir != "" {
		// During runner startup a child loop can settle and post mail before
		// later records in toStart register their parent in r.convs; resolve
		// the parent's WSKey from its persisted record so fake mail queues it.
		if persisted, err := ReadRecord(r.h.dir, recipient); err == nil {
			rec, ok = persisted, true
		}
	}
	if !ok || rec.WSKey == "" {
		if hold != nil {
			hold.Enqueued()
		}
		return nil
	}
	sender, _ := strings.CutPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
	if sender == "" {
		sender, _ = strings.CutPrefix(env.From, wsmailbox.ReplyIDPrefix)
	}
	switch m := r.h.config.Mail.(type) {
	case interface {
		deliverEnvelope(key, sender, text string, hold *CollectionMailHold)
	}:
		m.deliverEnvelope(rec.WSKey, sender, env.Content, hold)
	case *fakeMail:
		enqueueFakeMail(m, rec.WSKey, sender, env.Content, hold)
	case *peekingMail:
		enqueueFakeMail(m.fakeMail, rec.WSKey, sender, env.Content, hold)
	default:
		if hold != nil {
			hold.Enqueued()
		}
	}
	return nil
}

// enqueueFakeMail mirrors wsmailbox/queue_holds.go and mcp.PostChildMail: it
// appends the mail and notifies hold.Enqueued under m.mu without signaling
// resident watchers directly (postChildMail/wakeCollection handle flush and Wake).
// Visible (unheld) entries still wake parked watches outside m.mu.
func enqueueFakeMail(m *fakeMail, key, sender, text string, hold *CollectionMailHold) {
	m.mu.Lock()
	m.queued[key] = append(m.queued[key], ClaimedMail{Text: text, Sender: sender})
	if hold != nil {
		hold.Enqueued()
	}
	var parked []func()
	if hold == nil || !hold.Held() {
		parked = m.takeParkedLocked(key)
	}
	m.mu.Unlock()
	for _, fn := range parked {
		fn()
	}
}

type heldFakeSlot struct {
	cm   ClaimedMail
	hold *CollectionMailHold
}

// heldFakeMail extends fakeMail with CollectionMailHold gating so tests
// exercise the actual CollectionMailHold enqueue, held-visibility, and removal
// protocol.
type heldFakeMail struct {
	*fakeMail
	holdMu sync.Mutex
	holds  map[string][]heldFakeSlot
}

func newHeldFakeMail() *heldFakeMail {
	return &heldFakeMail{
		fakeMail: newFakeMail(),
		holds:    make(map[string][]heldFakeSlot),
	}
}

func (m *heldFakeMail) hasVisibleHoldLocked(key string) bool {
	for _, s := range m.holds[key] {
		if s.hold == nil || !s.hold.Held() {
			return true
		}
	}
	return false
}

// WatchParked implements ParkedMailWatcher on heldFakeMail while checking both
// fakeMail.queued and visible (non-held) slots in m.holds without exposing held
// CollectionMailHold slots.
func (m *heldFakeMail) WatchParked(_, key string, changed func()) func() {
	m.holdMu.Lock()
	hasHold := m.hasVisibleHoldLocked(key)
	w, fireNow := m.fakeMail.registerParked(key, changed, hasHold)
	m.holdMu.Unlock()
	if fireNow {
		if changed != nil {
			changed()
		}
		return func() {}
	}
	return func() {
		m.fakeMail.stopParked(key, w)
	}
}

// deliverEnvelope appends a runtime ChildMail slot (held or unheld) to key's
// single per-key FIFO and runs hold.Enqueued under holdMu so holds are never
// exposed before Enqueued. It does not signal resident watches directly;
// postChildMail and wakeCollection handle mailbox wake and parent debounce
// flush, while visible (unheld) deliveries wake parked watches outside locks.
func (m *heldFakeMail) deliverEnvelope(key, sender, text string, hold *CollectionMailHold) {
	m.holdMu.Lock()
	m.holds[key] = append(m.holds[key], heldFakeSlot{
		cm:   ClaimedMail{Text: text, Sender: sender},
		hold: hold,
	})
	if hold != nil {
		hold.Enqueued()
	}
	var parked []func()
	if hold == nil || !hold.Held() {
		m.mu.Lock()
		parked = m.takeParkedLocked(key)
		m.mu.Unlock()
	}
	m.holdMu.Unlock()
	for _, fn := range parked {
		fn()
	}
}

func (m *heldFakeMail) Drain(root, key string, relation func(string) string) ([]ClaimedMail, error) {
	out, err := m.fakeMail.Drain(root, key, relation)
	m.holdMu.Lock()
	slots := m.holds[key]
	if len(slots) == 0 {
		m.holdMu.Unlock()
		return out, err
	}
	groupHeld := make(map[string]bool)
	isHeld := func(h *CollectionMailHold) bool {
		if h == nil {
			return false
		}
		if g := h.HoldGroup(); g != "" {
			if held, ok := groupHeld[g]; ok {
				return held
			}
			held := h.Held()
			groupHeld[g] = held
			return held
		}
		return h.Held()
	}
	var kept, released []heldFakeSlot
	for _, s := range slots {
		if isHeld(s.hold) {
			kept = append(kept, s)
		} else {
			released = append(released, s)
		}
	}
	if len(kept) == 0 {
		delete(m.holds, key)
	} else {
		m.holds[key] = kept
	}
	m.holdMu.Unlock()
	for _, s := range released {
		if s.hold != nil {
			s.hold.Removed()
		}
		cm := s.cm
		if relation != nil {
			if rel := relation(cm.Sender); rel != "" {
				cm.Text = "(" + rel + ") " + cm.Text
			}
		}
		out = append(out, cm)
	}
	return out, err
}

func (m *heldFakeMail) waiting(key string) []string {
	out := m.fakeMail.waiting(key)
	m.holdMu.Lock()
	for _, s := range m.holds[key] {
		out = append(out, s.cm.Text)
	}
	m.holdMu.Unlock()
	return out
}

func waitTurnResult(t *testing.T, ch <-chan TurnResult, what string) TurnResult {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case res := <-ch:
		return res
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
		return TurnResult{}
	}
}

// spawnHarness is a harness whose runner posts child mail to the returned reports.
func spawnHarness(t *testing.T) (*harness, *reports) {
	t.Helper()
	h := newHarness(t, map[string]string{"chat": chatProfile})
	got := &reports{h: h}
	h.config.ChildMail = got.add
	h.runner.Close()
	h.start()
	return h, got
}

var leadParent = ParentRef{Kind: ParentLead, ReplyID: "parentreplyid"}

func (h *harness) spawn(prompt string, parent ParentRef) State {
	h.t.Helper()
	st, err := h.runner.Spawn(SpawnSpec{Profile: "chat", Root: h.root, Prompt: prompt, Parent: &parent})
	if err != nil {
		h.t.Fatalf("Spawn: %v", err)
	}
	return st
}

func TestSpawnRecordsParentCwdAndSendsPrompt(t *testing.T) {
	h, _ := spawnHarness(t)
	sub := filepath.Join(h.root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := h.runner.Spawn(SpawnSpec{Profile: "chat", Root: h.root, Cwd: sub, Model: "sonnet", Effort: "high", Prompt: "do the thing", Label: "  \n worker one\nmore", Parent: &leadParent})
	if err != nil {
		t.Fatal(err)
	}
	if st.Parent == nil || *st.Parent != leadParent || st.Cwd != sub || st.Label != "worker one" || st.Model != "sonnet" || st.Effort != "high" {
		t.Fatalf("spawned state = %+v", st)
	}
	rec, err := readRecord(wsdashboard.SessionDir(h.dir, st.ID))
	if err != nil || rec.Parent == nil || *rec.Parent != leadParent || rec.Cwd != sub || rec.Lead {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	if got := h.backend.waitProc(t, 0).nextSent(t); got != h.envelope("do the thing") {
		t.Fatalf("first turn = %q", got)
	}
	if spec := h.backend.start(0); spec.Cwd != sub || spec.Root != h.root || spec.Model != "sonnet" {
		t.Fatalf("the child runs in its cwd on its root: %+v", spec)
	}
	eventually(t, "the turn open on the record", func() bool {
		rec, _ := readRecord(wsdashboard.SessionDir(h.dir, st.ID))
		return rec.TurnOpen
	})

	// Without a cwd the child runs in its root, and the record names none.
	other := h.spawn("again", leadParent)
	if other.Cwd != "" {
		t.Fatalf("a spawn without a cwd records none: %+v", other)
	}
	if spec := h.backend.waitProcStart(t, 1); spec.Cwd != "" {
		t.Fatalf("a spawn without a cwd runs in its root: %+v", spec)
	}
}

// waitProcStart waits for the i-th start and returns its spec.
func (b *fakeBackend) waitProcStart(t *testing.T, i int) StartSpec {
	t.Helper()
	b.waitProc(t, i)
	return b.start(i)
}

func TestSpawnRefusesBadSpec(t *testing.T) {
	t.Parallel()
	h, _ := spawnHarness(t)
	file := filepath.Join(h.root, "agent.md")
	for name, spec := range map[string]SpawnSpec{
		"empty prompt":  {Profile: "chat", Root: h.root, Prompt: "  "},
		"relative cwd":  {Profile: "chat", Root: h.root, Prompt: "x", Cwd: "sub"},
		"missing cwd":   {Profile: "chat", Root: h.root, Prompt: "x", Cwd: filepath.Join(h.root, "absent")},
		"file cwd":      {Profile: "chat", Root: h.root, Prompt: "x", Cwd: file},
		"bad parent":    {Profile: "chat", Root: h.root, Prompt: "x", Parent: &ParentRef{Kind: ParentLead, ReplyID: "not a reply id"}},
		"kindless":      {Profile: "chat", Root: h.root, Prompt: "x", Parent: &ParentRef{ReplyID: "parentreplyid"}},
		"bad model":     {Profile: "chat", Root: h.root, Prompt: "x", Model: "bad model!"},
		"relative root": {Profile: "chat", Root: "rel", Prompt: "x"},
	} {
		if _, err := h.runner.Spawn(spec); requestStatus(err) != http.StatusBadRequest {
			t.Errorf("%s: Spawn = %v, want a 400", name, err)
		}
	}
	if n := len(h.runner.List()); n != 0 {
		t.Fatalf("a refused spawn opens nothing, %d open", n)
	}
}

func TestSpawnReportsSettledTurns(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	var seen []State
	var mu sync.Mutex
	stop := h.runner.Watch(func(st State) {
		mu.Lock()
		seen = append(seen, st)
		mu.Unlock()
	})
	defer stop()

	plain := h.create("chat").ID
	h.runner.Send(plain, "no parent")
	h.backend.waitProc(t, 0).nextSent(t)
	h.backend.proc(0).reply("unreported")
	eventually(t, "the plain turn to end", func() bool { return h.state(plain).Status == StatusIdle })

	id := h.spawn("first", leadParent).ID
	p := h.backend.waitProc(t, 1)
	p.nextSent(t)
	p.events <- Event{Live: nil, SessionID: "s-1"}
	p.reply("the answer")
	eventually(t, "one child mail", func() bool { return len(got.list()) == 1 })
	rep := got.list()[0]
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "the answer" {
		t.Fatalf("child mail = %+v", rep)
	}
	h.settledLoop(id)
	rec, _ := readRecord(wsdashboard.SessionDir(h.dir, id))
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("settled record = %+v", rec)
	}

	// Empty or whitespace-only TurnDone posts "(no final message)".
	h.runner.Send(id, "empty")
	p.nextSent(t)
	p.reply("   \n\t ")
	eventually(t, "empty-text child mail", func() bool { return len(got.list()) == 2 })
	if rep := got.list()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "(no final message)" {
		t.Fatalf("empty-text child mail = %+v", rep)
	}

	// A process lost mid-turn settles the turn as failed.
	h.runner.Send(id, "second")
	p.nextSent(t)
	p.exit()
	eventually(t, "the failure mail", func() bool { return len(got.list()) == 3 })
	if rep := got.list()[2]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.HasPrefix(rep.env.Content, "turn "+TurnFailed+": ") {
		t.Fatalf("lost process child mail = %+v", rep)
	}
	h.settledLoop(id)
	if rec, _ := readRecord(wsdashboard.SessionDir(h.dir, id)); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("lost process record = %+v", rec)
	}

	// A start that fails settles the turn as failed too.
	h.backend.mu.Lock()
	h.backend.startErr = errNoPi
	h.backend.mu.Unlock()
	h.runner.Send(id, "third")
	eventually(t, "the start failure mail", func() bool { return len(got.list()) == 4 })
	if rep := got.list()[3]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.HasPrefix(rep.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(rep.env.Content, errNoPi.Error()) {
		t.Fatalf("start failure child mail = %+v", rep)
	}
	h.settledLoop(id)
	if rec, _ := readRecord(wsdashboard.SessionDir(h.dir, id)); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("start failure record = %+v", rec)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, st := range seen {
		if st.ID == plain {
			t.Fatalf("a conversation without a parent is not watched")
		}
	}
	if len(seen) < 4 {
		t.Fatalf("the watcher should see the spawn, the turns, and the settles: %d states", len(seen))
	}
}

var errNoPi = os.ErrNotExist

func TestWaitWaitsForTheTurnAfterTheLastSend(t *testing.T) {
	t.Parallel()
	h, _ := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	ctx, _ := wstestutil.WaitContext(t)

	if res, err := h.runner.Wait(context.Background(), id, 50*time.Millisecond); err != nil || res.Status != TurnRunning {
		t.Fatalf("a wait that times out reports running: %+v, %v", res, err)
	}
	done := make(chan TurnResult, 1)
	go func() {
		res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
		done <- res
	}()
	p.reply("one")
	if res := waitTurnResult(t, done, "first turn wait"); res.Status != TurnDone || res.Message != "one" {
		t.Fatalf("the wait returns the settled turn: %+v", res)
	}
	if res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); res.Message != "one" {
		t.Fatalf("a turn settled before the wait returns at once: %+v", res)
	}

	h.runner.Send(id, "second")
	if res, _ := h.runner.Wait(context.Background(), id, 50*time.Millisecond); res.Status != TurnRunning {
		t.Fatalf("after a send the wait must not return the previous turn: %+v", res)
	}
	p.nextSent(t)
	// A send held during the turn: the wait needs the turn that takes it.
	h.runner.Send(id, "third")
	go func() {
		res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
		done <- res
	}()
	p.reply("two")
	if got := p.nextSent(t); got != h.envelope("third") {
		t.Fatalf("the held send's turn = %q", got)
	}
	h.runner.conv(id).do(func() {})
	select {
	case res := <-done:
		t.Fatalf("the turn before the held send answered the wait: %+v", res)
	default:
	}
	p.reply("three")
	if res := waitTurnResult(t, done, "held send turn wait"); res.Message != "three" {
		t.Fatalf("the wait returns the held send's turn: %+v", res)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	h.runner.Send(id, "fourth")
	cancel()
	if res, _ := h.runner.Wait(cancelCtx, id, time.Until(wstestutil.WaitDeadline(t))); res.Status != TurnRunning {
		t.Fatalf("an ended context ends the wait as running: %+v", res)
	}
	if _, err := h.runner.Wait(ctx, "nosuchagent", time.Until(wstestutil.WaitDeadline(t))); err == nil {
		t.Fatalf("a wait on an unknown id fails")
	}
}

func TestCloseReportsNothingAndEndsWaits(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	c := h.runner.conv(id)
	ctx, _ := wstestutil.WaitContext(t)
	done := make(chan TurnResult, 1)
	go func() {
		res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
		done <- res
	}()
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "closed conversation loop exit", c.done)
	if res := waitTurnResult(t, done, "close ends wait"); res.Status != TurnClosed {
		t.Fatalf("a close ends a wait as closed: %+v", res)
	}
	if n := len(got.list()); n != 0 {
		t.Fatalf("a closed conversation posts nothing to lead: %+v", got.list())
	}
	if res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); res.Status != TurnClosed {
		t.Fatalf("a wait on a closed conversation: %+v", res)
	}
	if st := h.runner.Children(leadParent); len(st) != 1 || st[0].Status != StatusClosed || st[0].Parent == nil {
		t.Fatalf("a closed child is still listed with its parent: %+v", st)
	}
	if _, err := h.runner.Transcript(id); err != nil {
		t.Fatalf("a closed child's transcript stays readable: %v", err)
	}
}

func TestDaemonExitReportsTheCutTurnAsInterrupted(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	h.backend.waitProc(t, 0).nextSent(t)
	eventually(t, "the turn open on the record", func() bool {
		rec, _ := readRecord(wsdashboard.SessionDir(h.dir, id))
		return rec.TurnOpen
	})
	h.runner.Close()
	if n := len(got.list()); n != 0 {
		t.Fatalf("the exiting daemon posts nothing: %+v", got.list())
	}

	h.start()
	eventually(t, "the interrupted mail", func() bool { return len(got.list()) == 1 })
	rep := got.list()[0]
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.HasPrefix(rep.env.Content, "turn "+TurnInterrupted) {
		t.Fatalf("interrupted mail = %+v", rep)
	}
	h.settledLoop(id)
	rec, _ := readRecord(wsdashboard.SessionDir(h.dir, id))
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnInterrupted {
		t.Fatalf("interrupted record = %+v", rec)
	}
	h.runner.Close()
	h.start()
	ctx, _ := wstestutil.WaitContext(t)
	if err := h.runner.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	h.runner.Close()
	if n := len(got.list()); n != 1 {
		t.Fatalf("a turn is posted once: %+v", got.list())
	}
}

func TestChildrenAreScopedToTheParent(t *testing.T) {
	t.Parallel()
	h, _ := spawnHarness(t)
	other := ParentRef{Kind: ParentLead, ReplyID: "otherreplyid"}
	a := h.spawn("one", leadParent).ID
	b := h.spawn("two", leadParent).ID
	h.spawn("three", other)
	h.create("chat")
	var ids []string
	for _, st := range h.runner.Children(leadParent) {
		ids = append(ids, st.ID)
	}
	if len(ids) != 2 || !(ids[0] == a && ids[1] == b || ids[0] == b && ids[1] == a) {
		t.Fatalf("Children = %v, want %s and %s", ids, a, b)
	}
}

// TestCommandTurnDoesNotAnswerAWaitForTheTextBehindIt: a leading slash
// command drained with a sent message runs as its own turn, which covers
// none of that message: the wait for it takes the text's turn.
func TestCommandTurnDoesNotAnswerAWaitForTheTextBehindIt(t *testing.T) {
	t.Parallel()
	h, _ := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("one")
	eventually(t, "the first turn settled", func() bool { return h.state(id).Status == StatusIdle })

	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.Send(id, "the text"); err != nil {
		t.Fatal(err)
	}
	ctx, _ := wstestutil.WaitContext(t)
	done := make(chan TurnResult, 1)
	go func() {
		res, _ := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
		done <- res
	}()
	if got := p.nextSent(t); got != "/compact" {
		t.Fatalf("the command's turn = %q", got)
	}
	p.reply("compacted")
	if got := p.nextSent(t); got != h.envelope("the text") {
		t.Fatalf("the text's turn = %q", got)
	}
	h.runner.conv(id).do(func() {})
	select {
	case res := <-done:
		t.Fatalf("the command's turn answered the wait for the text: %+v", res)
	default:
	}
	p.reply("answered")
	if res := waitTurnResult(t, done, "text turn wait"); res.Message != "answered" {
		t.Fatalf("the wait takes the text's turn: %+v", res)
	}
}

func TestHeldFakeMailWatchParkedAndEnqueueIsolation(t *testing.T) {
	t.Parallel()
	var _ ParkedMailWatcher = newHeldFakeMail()

	newHold := func(released bool) *CollectionMailHold {
		g := &spawnCollection{id: "g1"}
		g.ready.Store(released)
		return &CollectionMailHold{member: &collectionMember{group: g}}
	}

	t.Run("held_slots_not_exposed_and_visible_slots_wake_outside_locks", func(t *testing.T) {
		t.Parallel()
		m := newHeldFakeMail()
		var residentCalls, parkedCalls int
		stopResident := m.Watch("", "k1", func() { residentCalls++ })
		defer stopResident()

		held := newHold(false)
		m.deliverEnvelope("k1", "c1", "held-only", held)

		// Registration must not expose a held slot or trigger resident watches.
		stopParked := m.WatchParked("", "k1", func() {
			parkedCalls++
			if _, err := m.Drain("", "k1", nil); err != nil {
				t.Fatalf("Drain inside WatchParked: %v", err)
			}
		})
		defer stopParked()
		if parkedCalls != 0 || residentCalls != 0 {
			t.Fatalf("after held registration: parkedCalls=%d residentCalls=%d, want 0/0", parkedCalls, residentCalls)
		}

		// Delivering another held slot must not fire parked or resident watches.
		m.deliverEnvelope("k1", "c2", "held-two", newHold(false))
		if parkedCalls != 0 || residentCalls != 0 {
			t.Fatalf("after held deliverEnvelope: parkedCalls=%d residentCalls=%d, want 0/0", parkedCalls, residentCalls)
		}

		// Visible unheld delivery wakes parked watch once outside locks without
		// directly signaling resident Watch, and Drain keeps held slots queued.
		m.deliverEnvelope("k1", "c3", "visible", nil)
		if parkedCalls != 1 || residentCalls != 0 {
			t.Fatalf("after visible deliverEnvelope: parkedCalls=%d residentCalls=%d, want 1/0", parkedCalls, residentCalls)
		}
		if got := m.waiting("k1"); len(got) != 2 || got[0] != "held-only" || got[1] != "held-two" {
			t.Fatalf("remaining waiting = %q, want held slots retained", got)
		}
	})

	t.Run("pending_visible_slot_on_registration_fires_once", func(t *testing.T) {
		t.Parallel()
		m := newHeldFakeMail()
		released := newHold(true)
		m.deliverEnvelope("k1", "c1", "released-slot", released)
		var parkedCalls int
		var drained []ClaimedMail
		stop := m.WatchParked("", "k1", func() {
			parkedCalls++
			var err error
			drained, err = m.Drain("", "k1", nil)
			if err != nil {
				t.Fatalf("Drain inside WatchParked: %v", err)
			}
		})
		defer stop()
		if parkedCalls != 1 {
			t.Fatalf("parkedCalls = %d, want 1", parkedCalls)
		}
		if len(drained) != 1 || drained[0].Text != "(c1) released-slot" && drained[0].Text != "released-slot" {
			t.Fatalf("drained = %+v", drained)
		}
	})

	t.Run("enqueueFakeMail_skips_direct_resident_signal_and_wakes_parked", func(t *testing.T) {
		t.Parallel()
		pm := newPeekingMail()
		var residentCalls, parkedCalls int
		stopResident := pm.Watch("", "k1", func() { residentCalls++ })
		defer stopResident()
		stopParked := pm.WatchParked("", "k1", func() {
			parkedCalls++
			_ = pm.waiting("k1")
		})
		defer stopParked()

		enqueueFakeMail(pm.fakeMail, "k1", "child", "held-enqueue", newHold(false))
		if parkedCalls != 0 || residentCalls != 0 {
			t.Fatalf("after held enqueueFakeMail: parkedCalls=%d residentCalls=%d, want 0/0", parkedCalls, residentCalls)
		}

		enqueueFakeMail(pm.fakeMail, "k1", "child", "visible-enqueue", nil)
		if parkedCalls != 1 || residentCalls != 0 {
			t.Fatalf("after visible enqueueFakeMail: parkedCalls=%d residentCalls=%d, want 1/0", parkedCalls, residentCalls)
		}
		enqueueFakeMail(pm.fakeMail, "k1", "child", "second-enqueue", nil)
		if parkedCalls != 1 || residentCalls != 0 {
			t.Fatalf("after second enqueueFakeMail: parkedCalls=%d residentCalls=%d, want 1/0 (once)", parkedCalls, residentCalls)
		}
	})
}
