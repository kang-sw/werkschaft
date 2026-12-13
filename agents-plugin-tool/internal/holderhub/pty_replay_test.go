package holderhub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// recordGate blocks a selected output sequence, then records the exact stream,
// including gaps and exits. Separate live and replay gates prove return ordering.
type recordGate struct {
	mu       sync.Mutex
	id       string
	events   []wsholder.Event
	blockSeq uint64
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func newRecordGate(id string, seq uint64) *recordGate {
	return &recordGate{id: id, blockSeq: seq, entered: make(chan struct{}), release: make(chan struct{})}
}
func (s *recordGate) HolderEvent(id string, ev wsholder.Event) {
	if id != s.id {
		return
	}
	if ev.Event == "output" && ev.Seq == s.blockSeq {
		s.once.Do(func() { close(s.entered) })
		<-s.release
	}
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}
func (s *recordGate) snapshot() []wsholder.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wsholder.Event(nil), s.events...)
}
func writeRecord(t *testing.T, h *Hub, id string, p *ptyProcess, text string) uint64 {
	t.Helper()
	before, err := h.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	wantSeq := before.NextSeq
	if _, err := p.write.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	// Status is published only once this specific output record has entered the
	// service ring.
	wstestutil.Wait(t, fmt.Sprintf("service output seq %d published", wantSeq), func() (bool, string) {
		st, err := h.Status(id)
		return err == nil && st.NextSeq > wantSeq, fmt.Sprintf("want NextSeq>%d got %+v %v", wantSeq, st, err)
	})
	return wantSeq
}

func TestPTYReplayFromQueuedLiveWaitsForSink(t *testing.T) {
	h, _, processes, _, _ := ptyHub(t)
	id := launchPTY(t, h, "terminal")
	spawnPTY(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	first := newRecordGate(id, 1)
	h.AddSink(first)
	t.Cleanup(func() {
		select {
		case <-first.release:
		default:
			close(first.release)
		}
	})
	writeRecord(t, h, id, p, "one")
	wstestutil.WaitSignal(t, "live sink entered", first.entered)
	writeRecord(t, h, id, p, "two")
	writeRecord(t, h, id, p, "three")
	wstestutil.Wait(t, "queued live range", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(e.queue) >= 2, fmt.Sprintf("queued=%d", len(e.queue))
	})
	// This sink joins after live record 1 captured its sinks; it blocks replay
	// record 2. Old
	// queued records 2 and 3 must be fenced out by the new attachment.
	replay := newRecordGate(id, 2)
	h.AddSink(replay)
	t.Cleanup(func() {
		select {
		case <-replay.release:
		default:
			close(replay.release)
		}
	})
	completed := make(chan error, 1)
	go func() { completed <- h.ReplayFrom(id, 2) }()
	wstestutil.Wait(t, "fresh replay attachment installed", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.replay != nil, "replay absent"
	})
	close(first.release)
	wstestutil.WaitSignal(t, "replay sink entered", replay.entered)
	// Positive fixture state: the replay worker is inside record 2's sink,
	// so a completed call here proves it returned before sink delivery.
	select {
	case err := <-completed:
		t.Fatalf("replay returned before sink: %v", err)
	default:
	}
	close(replay.release)
	var err error
	wstestutil.Wait(t, "replay returns after sinks", func() (bool, string) {
		select {
		case err = <-completed:
			return true, ""
		default:
			return false, "pending"
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	events := replay.snapshot()
	var seqs []uint64
	for _, ev := range events {
		if ev.Event == "output" {
			seqs = append(seqs, ev.Seq)
		}
	}
	if fmt.Sprint(seqs) != "[2 3]" {
		t.Fatalf("queued replay range duplicated or lost: %v", seqs)
	}
	writeRecord(t, h, id, p, "four")
	wstestutil.Wait(t, "subsequent live record follows replay", func() (bool, string) {
		var seqs []uint64
		for _, ev := range replay.snapshot() {
			if ev.Event == "output" {
				seqs = append(seqs, ev.Seq)
			}
		}
		return fmt.Sprint(seqs) == "[2 3 4]", fmt.Sprint(seqs)
	})
}

func TestPTYReplayOverflowBeforeFreshDeliveryPreservesRequestedRange(t *testing.T) {
	h, _, processes, _, _ := ptyHub(t)
	id := launchPTY(t, h, "terminal")
	spawnPTY(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	s := newRecordGate(id, 1)
	h.AddSink(s)
	t.Cleanup(func() {
		select {
		case <-s.release:
		default:
			close(s.release)
		}
	})
	writeRecord(t, h, id, p, "001")
	wstestutil.WaitSignal(t, "old epoch sink entered", s.entered)
	for i := 2; i <= 150; i++ {
		writeRecord(t, h, id, p, fmt.Sprintf("%03d", i))
	}
	wstestutil.Wait(t, "old epoch overflow", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.resyncPending, "no overflow"
	})
	completed := make(chan error, 1)
	go func() { completed <- h.ReplayFrom(id, 2) }()
	wstestutil.Wait(t, "fresh replay overflows before delivery", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.replay != nil && e.replay.reset && e.overflowEpoch == e.replay.epoch,
			fmt.Sprintf("overflow epoch=%d replay=%+v", e.overflowEpoch, e.replay)
	})
	close(s.release)
	var err error
	wstestutil.Wait(t, "overflow replay barrier completed", func() (bool, string) {
		select {
		case err = <-completed:
			return true, ""
		default:
			return false, "pending"
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for _, ev := range s.snapshot() {
		if ev.Event == "output" {
			seqs = append(seqs, ev.Seq)
		}
	}
	if len(seqs) != 150 {
		t.Fatalf("replay lost records: %v", seqs)
	}
	for i, seq := range seqs {
		if seq != uint64(i+1) {
			t.Fatalf("out of order/duplicate at %d: %v", i, seqs)
		}
	}
}

func TestPTYReplayEmptyExitAndCloseUnblock(t *testing.T) {
	t.Run("empty-and-exit", func(t *testing.T) {
		h, g, processes, _, exits := ptyHub(t)
		id := launchPTY(t, h, "pi-login")
		spawnPTY(t, h, id)
		p := <-processes
		if err := h.ReplayFrom(id, 0); err != nil {
			t.Fatal(err)
		}
		p.finish()
		e := entryOf(h, id)
		wstestutil.WaitSignal(t, "exit delivered", e.exitDelivered)
		s := &sink{}
		h.AddSink(s)
		if err := h.ReplayFrom(id, 0); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		count := 0
		for _, ev := range s.events {
			if ev.Event == "exit" {
				count++
			}
		}
		s.mu.Unlock()
		if count != 1 {
			t.Fatalf("replay returned without retained exit: %d", count)
		}
		st, err := g.clients[harnessRole].Status(context.Background(), e.raw)
		if err != nil || st.Acked || exits.Load() != 0 {
			t.Fatalf("PTY replay consumed exit: %+v %v", st, err)
		}
		if err := h.Stop(id); err != nil {
			t.Fatal(err)
		}
	})
	for _, how := range []string{"close", "transport"} {
		t.Run(how, func(t *testing.T) {
			h, g, processes, _, _ := ptyHub(t)
			id := launchPTY(t, h, "terminal")
			spawnPTY(t, h, id)
			p := <-processes
			s := newRecordGate(id, 1)
			h.AddSink(s)
			t.Cleanup(func() {
				select {
				case <-s.release:
				default:
					close(s.release)
				}
			})
			writeRecord(t, h, id, p, "blocked")
			wstestutil.WaitSignal(t, "blocked sink", s.entered)
			result := make(chan error, 1)
			go func() { result <- h.ReplayFrom(id, 0) }()
			e := entryOf(h, id)
			wstestutil.Wait(t, "replay waiting", func() (bool, string) { h.mu.Lock(); defer h.mu.Unlock(); return e.replay != nil, "not installed" })
			closed := make(chan struct{})
			if how == "close" {
				go func() { h.Close(); close(closed) }()
			} else {
				g.clients[harnessRole].Close()
				close(closed)
			}
			var err error
			wstestutil.Wait(t, "lost replay returns", func() (bool, string) {
				select {
				case err = <-result:
					return true, ""
				default:
					return false, "pending"
				}
			})
			if !errors.Is(err, wsholder.ErrDetached) {
				t.Fatalf("replay loss: %v", err)
			}
			close(s.release)
			wstestutil.WaitSignal(t, "close joined after sink release", closed)
		})
	}
}

func TestPTYReplayGapAndExitReturnBarrier(t *testing.T) {
	// The service ring can evict early records, but the replay gap and retained
	// exit must both pass the sinks before ReplayFrom returns. Configure a small
	// aggregate output limit on the test service so real ring eviction happens
	// deterministically well within the local non-CI test budget.
	h, g, processes, specs, _ := ptyHub(t, func(o *core.Options) {
		o.Limits.OutputBytes = 128 << 10
	})
	id := launchPTY(t, h, "terminal")
	spawnPTY(t, h, id)
	p := <-processes
	<-specs
	data := strings.Repeat("x", 16<<10)
	for i := 0; i < 16; i++ {
		writeRecord(t, h, id, p, data)
	}
	wstestutil.Wait(t, "ring evicted early records", func() (bool, string) {
		st, err := h.Status(id)
		return err == nil && st.FirstSeq > 1, fmt.Sprintf("FirstSeq=%d NextSeq=%d err=%v", st.FirstSeq, st.NextSeq, err)
	})
	p.finish()
	e := entryOf(h, id)
	wstestutil.Wait(t, "ring fixture exit delivered", func() (bool, string) {
		select {
		case <-e.exitDelivered:
			return true, ""
		default:
		}
		h.mu.Lock()
		seq := e.seq
		queued := len(e.queue)
		resync := e.resyncPending
		needsReattach := e.needsReattach
		exitSeen := e.exitSeen
		client := g.clients[harnessRole]
		h.mu.Unlock()
		var clientErr error
		if client != nil {
			clientErr = client.Err()
		}
		return false, fmt.Sprintf("seq=%d queued=%d resync=%v needsReattach=%v exitSeen=%v clientErr=%v",
			seq, queued, resync, needsReattach, exitSeen, clientErr)
	})
	s := &sink{}
	h.AddSink(s)
	if err := h.ReplayFrom(id, 1); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	gap, exit := false, false
	var previous uint64
	for _, ev := range s.events {
		if ev.Event == "gap" {
			gap = ev.From == 1 && ev.To > 1
		}
		if ev.Seq > 0 {
			if ev.Seq <= previous {
				t.Fatalf("gap replay order: %d after %d", ev.Seq, previous)
			}
			previous = ev.Seq
		}
		if ev.Event == "exit" {
			exit = true
		}
	}
	if !gap || !exit {
		t.Fatalf("missing gap/exit at return: gap=%v exit=%v", gap, exit)
	}
	st, err := g.clients[harnessRole].Status(context.Background(), e.raw)
	if err != nil || st.Acked {
		t.Fatalf("gap replay acked: %+v %v", st, err)
	}
}

func TestCoreReplayFromKeepsConsumerSemantics(t *testing.T) {
	h, _, _, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	p := <-processes
	s := newGatedSink(id)
	h.AddSink(s)
	p.write.Write([]byte("one\n"))
	s.waitOutput(t, "Core initial", id, "one\n")
	if err := h.ReplayFrom(id, 1); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "Core offset replay", id, "one\none\n")
}

var _ core.ProcessResizer = (*ptyProcess)(nil)
