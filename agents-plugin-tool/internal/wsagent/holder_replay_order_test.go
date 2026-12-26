package wsagent

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// holderReplayOrderRig is claudeReplayInitFixture with a test-owned
// unbuffered events channel: every emit blocks until the test receives it,
// so a received event proves the feed, deliver or finish that sent it still
// holds feedMu. Goroutines started through run are joined at cleanup after
// closing is closed, which unblocks any emit the test left pending.
type holderReplayOrderRig struct {
	t     *testing.T
	p     *streamProcess
	h     *holderChild
	mu    sync.Mutex
	dones []<-chan struct{}
}

func newHolderReplayOrderRig(t *testing.T) *holderReplayOrderRig {
	t.Helper()
	p, h := claudeReplayInitFixture(t, false)
	p.events = make(chan Event)
	r := &holderReplayOrderRig{t: t, p: p, h: h}
	t.Cleanup(func() {
		close(p.closing)
		r.mu.Lock()
		dones := slices.Clone(r.dones)
		r.mu.Unlock()
		for _, done := range dones {
			wstestutil.WaitSignal(t, "holder replay order goroutine exit", done)
		}
	})
	return r
}

// run calls fn on its own goroutine (the holder reader, or the runner's
// ReplayUntil) and returns a channel closed when fn returns.
func (r *holderReplayOrderRig) run(fn func()) <-chan struct{} {
	done := make(chan struct{})
	r.mu.Lock()
	r.dones = append(r.dones, done)
	r.mu.Unlock()
	go func() {
		defer close(done)
		fn()
	}()
	return done
}

func (r *holderReplayOrderRig) replaying() bool {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	return r.h.replaying
}

// recv receives the next event; ok is false once finish closed the stream.
func (r *holderReplayOrderRig) recv(what string) (Event, bool) {
	r.t.Helper()
	ctx, cancel := wstestutil.WaitContext(r.t)
	defer cancel()
	select {
	case ev, ok := <-r.p.events:
		return ev, ok
	case <-ctx.Done():
		r.t.Fatalf("waiting for %s: %v", what, ctx.Err())
		return Event{}, false
	}
}

// replayHeld runs replayUntil(first, target) while the reader goroutine is
// still applying the target record under feedMu and asserts that it neither
// ends the replay nor waits on feedMu: the record is not applied yet.
func (r *holderReplayOrderRig) replayHeld(first, target uint64) <-chan struct{} {
	r.t.Helper()
	replayed := r.run(func() { r.h.replayUntil(first, target) })
	wstestutil.Wait(r.t, "replayUntil returns or ends the replay", func() (bool, string) {
		select {
		case <-replayed:
			return true, "replayUntil returned"
		default:
		}
		if !r.replaying() {
			return true, "replay ended"
		}
		return false, "replayUntil running with the replay open"
	})
	if !r.replaying() {
		r.t.Fatalf("replayUntil(%d, %d) ended the replay before record %d was applied", first, target, target)
	}
	return replayed
}

// A runner ReplayUntil racing the reader goroutine while it feeds the target
// record must not end the replay until that record's events and LineEnd were
// delivered: ReplayDone never overtakes a replayed record.
func TestHolderReplayOrderOutputBeforeReplayDone(t *testing.T) {
	t.Parallel()
	r := newHolderReplayOrderRig(t)
	fed := r.run(func() {
		r.h.event(wsholder.Event{Event: "output", Seq: 2, Stream: "stdout", Data: claudeReplayInitLine("Read")})
	})
	first, ok := r.recv("record 2's first mapped event")
	if !ok || first.LineEnd || first.ReplayDone {
		t.Fatalf("record 2 mapped no event before its LineEnd: %+v", first)
	}
	replayed := r.replayHeld(1, 2)
	evs := []Event{first}
	for !evs[len(evs)-1].ReplayDone {
		ev, ok := r.recv("record 2's remaining events and ReplayDone")
		if !ok {
			t.Fatalf("stream closed before ReplayDone: %+v", evs)
		}
		evs = append(evs, ev)
	}
	wstestutil.WaitSignal(t, "reader event return", fed)
	wstestutil.WaitSignal(t, "replayUntil return", replayed)
	lineEnd := slices.IndexFunc(evs, func(ev Event) bool { return ev.LineEnd && ev.Seq == 2 })
	if lineEnd < 0 || lineEnd != len(evs)-2 {
		t.Fatalf("record 2's LineEnd must directly precede ReplayDone: %+v", evs)
	}
	for _, ev := range evs[:len(evs)-1] {
		if ev.ReplayDone || ev.Seq != 2 {
			t.Fatalf("unexpected event before ReplayDone: %+v", ev)
		}
	}
	if r.replaying() {
		t.Fatal("replay still open after ReplayDone")
	}
}

// holderReplayOrderGapMapper marks the start of deliver(ReplayGap) with an
// event of its own, so a received mark proves deliver holds feedMu before it
// emits ReplayGap.
type holderReplayOrderGapMapper struct{ lineMapper }

const holderReplayOrderGapMark = "replay-gap-mark"

func (holderReplayOrderGapMapper) replayState(ev Event) []Event {
	if ev.ReplayGap {
		return []Event{{SessionID: holderReplayOrderGapMark}}
	}
	return nil
}

// A gap covering the replay target delivers ReplayGap before ReplayDone even
// when the runner's ReplayUntil races the reader's gap delivery.
func TestHolderReplayOrderGapBeforeReplayDone(t *testing.T) {
	t.Parallel()
	r := newHolderReplayOrderRig(t)
	r.p.mapper = holderReplayOrderGapMapper{r.p.mapper}
	gapped := r.run(func() { r.h.event(wsholder.Event{Event: "gap", From: 1, To: 4}) })
	if mark, ok := r.recv("gap delivery mark"); !ok || mark.SessionID != holderReplayOrderGapMark {
		t.Fatalf("expected the gap mark first, got %+v", mark)
	}
	replayed := r.replayHeld(1, 3)
	if ev, ok := r.recv("ReplayGap"); !ok || !ev.ReplayGap {
		t.Fatalf("expected ReplayGap, got %+v", ev)
	}
	if ev, ok := r.recv("ReplayDone"); !ok || !ev.ReplayDone {
		t.Fatalf("expected ReplayDone after ReplayGap, got %+v", ev)
	}
	wstestutil.WaitSignal(t, "reader gap return", gapped)
	wstestutil.WaitSignal(t, "replayUntil return", replayed)
}

// An exit record that is itself the replay target ends the stream alone
// (9140): a ReplayUntil racing finish leaves the replay open, and no later
// check delivers ReplayDone after finish or hangs on the closed stream.
func TestHolderReplayOrderExitTarget(t *testing.T) {
	t.Parallel()
	r := newHolderReplayOrderRig(t)
	code := 1
	exited := r.run(func() { r.h.event(wsholder.Event{Event: "exit", Seq: 3, ExitCode: &code}) })
	// finish closes exited under feedMu, then blocks emitting its Fatal.
	wstestutil.WaitSignal(t, "finish in flight", r.p.exited)
	replayed := r.replayHeld(1, 3)
	var evs []Event
	for {
		ev, ok := r.recv("exit events")
		if !ok {
			break
		}
		evs = append(evs, ev)
	}
	if len(evs) != 1 || evs[0].Fatal == nil {
		t.Fatalf("exit-target replay must end with the exit Fatal alone: %+v", evs)
	}
	wstestutil.WaitSignal(t, "reader exit return", exited)
	wstestutil.WaitSignal(t, "replayUntil return", replayed)
	r.h.mu.Lock()
	last := r.h.last
	r.h.mu.Unlock()
	if last != 3 {
		t.Fatalf("exit left last at %d, want 3", last)
	}
	// A later check (the runner's next ReplayUntil) ends the replay without
	// delivering ReplayDone on the closed stream.
	wstestutil.WaitSignal(t, "post-exit replayUntil return", r.run(func() { r.h.replayUntil(1, 3) }))
	if r.replaying() {
		t.Fatal("post-exit replay check left the replay open")
	}
}

// A replay target before the exit record gets its ReplayDone before the exit.
func TestHolderReplayOrderTargetBeforeExit(t *testing.T) {
	t.Parallel()
	p, h := claudeReplayInitFixture(t, false)
	h.replayUntil(1, 2)
	h.event(wsholder.Event{Event: "output", Seq: 1, Stream: "stderr", Data: []byte("warming up\n")})
	h.event(wsholder.Event{Event: "output", Seq: 2, Stream: "stdout", Data: claudeReplayInitLine("Read")})
	code := 1
	h.event(wsholder.Event{Event: "exit", Seq: 3, ExitCode: &code})
	var evs []Event
	for ev := range p.events {
		evs = append(evs, ev)
	}
	done := slices.IndexFunc(evs, func(ev Event) bool { return ev.ReplayDone })
	lineEnd := slices.IndexFunc(evs, func(ev Event) bool { return ev.LineEnd && ev.Seq == 2 })
	fatal := slices.IndexFunc(evs, func(ev Event) bool { return ev.Fatal != nil })
	if lineEnd < 0 || done != lineEnd+1 || fatal != len(evs)-1 || done > fatal {
		t.Fatalf("want record 2, ReplayDone, then the exit Fatal: %+v", evs)
	}
}

// A replay target that feeds no line (a partial chunk, standard error, an
// oversized line, or a line dropped after finish) still advances the replay
// to ReplayDone.
func TestHolderReplayOrderNonFeedTargets(t *testing.T) {
	// Not parallel: the oversize case lowers the package-wide maxLineBytes.
	for _, tc := range []struct {
		name  string
		event wsholder.Event
		fatal bool
	}{
		{"partial", wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Partial: true, Data: []byte(`{"type":`)}, false},
		{"stderr", wsholder.Event{Event: "output", Seq: 1, Stream: "stderr", Data: []byte("note\n")}, false},
		{"oversize", wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Partial: true, Data: []byte(strings.Repeat("x", 64))}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "oversize" {
				restore := maxLineBytes
				maxLineBytes = 16
				t.Cleanup(func() { maxLineBytes = restore })
			}
			p, h := claudeReplayInitFixture(t, false)
			h.host, h.table = auditNopHost{}, &holderTable{}
			h.replayUntil(1, 1)
			h.event(tc.event)
			var evs []Event
			for len(p.events) > 0 {
				evs = append(evs, <-p.events)
			}
			want := 1
			if tc.fatal {
				want = 2
			}
			if len(evs) != want || !evs[len(evs)-1].ReplayDone || tc.fatal && evs[0].Fatal == nil {
				t.Fatalf("events = %+v", evs)
			}
			if h.replaying || h.last != 1 {
				t.Fatalf("replaying=%v last=%d", h.replaying, h.last)
			}
		})
	}
	t.Run("finished", func(t *testing.T) {
		p, h := claudeReplayInitFixture(t, false)
		h.replayUntil(1, 1)
		p.finish(nil)
		h.event(wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: claudeReplayInitLine("Read")})
		for ev := range p.events {
			t.Fatalf("event after finish: %+v", ev)
		}
		if h.replaying || h.last != 1 {
			t.Fatalf("replaying=%v last=%d", h.replaying, h.last)
		}
	})
}
