package holderhub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// eventLog records a Core client's events.
type eventLog struct {
	mu     sync.Mutex
	events []core.Event
}

func recordEvents(c *core.Client) *eventLog {
	l := &eventLog{}
	c.SetEventHandler(func(ev core.Event) {
		l.mu.Lock()
		l.events = append(l.events, ev)
		l.mu.Unlock()
	})
	return l
}

func (l *eventLog) has(match func(core.Event) bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.events, match)
}

func waitInputContains(t *testing.T, p *process, want string) {
	t.Helper()
	wstestutil.Wait(t, "input "+strings.TrimSpace(want), func() (bool, string) {
		p.input.mu.Lock()
		defer p.input.mu.Unlock()
		return strings.Contains(string(p.input.data), want), string(p.input.data)
	})
}

// Ticket case 3: while a foreign connection owns the child, normal
// operations fail detached, census and replay never reattach, and Full Stop
// reports the child as remaining without shutting the generation down.
func TestLiveForeignOwnerStaysFencedAcrossOperations(t *testing.T) {
	h, svc, _, g, processes, _ := fixture(t, nil)
	log := newReclaimLog(t, h, "")
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	foreign, _ := dialCore(t, svc)
	seen := recordEvents(foreign)
	fence := displaceBy(t, h, foreign, id, e)
	log.waitRefusals(t, id, 1)

	requireDetached(t, "Input", h.Input(id, []byte("hub\n"), false))
	requireDetached(t, "RequestStop", h.RequestStop(id))
	censusScan(h, g)
	if err := h.Replay(id); err == nil {
		t.Fatal("Replay reattached a child a live foreign connection owns")
	}
	ctx, cancel := callContext(t)
	defer cancel()
	if err := h.ReplayRestored(ctx, id); err == nil {
		t.Fatal("ReplayRestored reattached a child a live foreign connection owns")
	}
	result, release := h.StopAllFenced()
	remaining := slices.ContainsFunc(result.Remaining, func(f wsholder.StopFailure) bool { return f.Info.ID == id })
	state := svc.State()
	release()
	if !remaining || slices.Contains(result.Stopped, id) || state != "accepting" {
		t.Fatalf("Full Stop with a live foreign owner: %+v state=%s", result, state)
	}
	if st := reclaimStateOf(h, id, e); !st.retained || !st.displaced || st.parked {
		t.Fatalf("fenced child left the reclaim loop: %+v", st)
	}
	if _, succeeded, _ := log.counts(id); succeeded != 0 {
		t.Fatal("reclaim stole the child from a live foreign owner")
	}

	// The foreign connection still owns the child: its writes land and its
	// stream continues without a detached frame.
	if _, err := foreign.Stdin(ctx, e.raw, fence.AttachmentEpoch, []byte("foreign\n"), false); err != nil {
		t.Fatalf("foreign owner lost the child: %v", err)
	}
	waitInput(t, p, "foreign\n")
	if _, err := p.write.Write([]byte("boundary\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "foreign owner receives output", func() (bool, string) {
		return seen.has(func(ev core.Event) bool { return ev.Op == "output" && string(ev.Data) == "boundary\n" }), "no boundary output"
	})
	if seen.has(func(ev core.Event) bool { return ev.Op == "detached" }) {
		t.Fatal("hub operations detached the foreign owner")
	}
}

// Ticket case 4: an orphan-only reclaim races a replacement client's attach.
// A plain Attach always wins and keeps ownership (the hub never bounces it);
// between two orphan-only claims exactly one wins and keeps ownership.
func TestOrphanReclaimRacesReplacementAttachWithoutSplitBrain(t *testing.T) {
	wire := newCoreWire()
	h, svc, _, g, processes, _ := fixture(t, nil, wire.configure)
	// A decoy keeps the reclaim loop parked in its hook, so only this test's
	// explicit h.reclaim calls attempt the raced child.
	decoy := reserve(t, h, g, "agent-worker")
	log := newReclaimLog(t, h, decoy)
	spawn(t, h, decoy)
	<-processes
	decoyOwner, _ := dialCore(t, svc)
	displaceBy(t, h, decoyOwner, decoy, entryOf(h, decoy))
	wstestutil.WaitSignal(t, "reclaim loop parked", log.parked)

	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	ctx, cancel := callContext(t)
	defer cancel()
	// orphan leaves the child displaced in the hub and unattached in Core.
	orphan := func() {
		t.Helper()
		x, local := dialCore(t, svc)
		displaceBy(t, h, x, id, e)
		x.Close()
		wire.waitClosed(t, local)
	}
	orphan()
	wins := map[string]int{}
	for _, mode := range []string{"attach", "orphan"} {
		for i := 0; i < 20; i++ {
			r, local := dialCore(t, svc)
			start := make(chan struct{})
			var hubErr, rErr error
			var rFence core.Fence
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				hubErr = h.reclaim(ctx, e)
			}()
			go func() {
				defer wg.Done()
				<-start
				if mode == "attach" {
					rFence, rErr = r.Attach(ctx, e.raw, 0)
				} else {
					rFence, rErr = r.AttachOrphan(ctx, e.raw, 0)
				}
			}()
			close(start)
			wg.Wait()
			mark := fmt.Sprintf("%s-%d\n", mode, i)
			switch {
			case mode == "attach" || rErr == nil:
				if rErr != nil {
					t.Fatalf("%s %d: replacement attach refused: %v", mode, i, rErr)
				}
				if mode == "orphan" && !isDetachedRefusal(hubErr) {
					t.Fatalf("%s %d: both orphan-only claims won: hub=%v", mode, i, hubErr)
				}
				// The replacement owns the child; the hub ends displaced.
				if _, err := r.Stdin(ctx, e.raw, rFence.AttachmentEpoch, []byte(mark), false); err != nil {
					t.Fatalf("%s %d: replacement bounced (hub=%v): %v", mode, i, hubErr, err)
				}
				waitInputContains(t, p, mark)
				waitDisplaced(t, h, id, e)
				requireDetached(t, "hub input while replaced", h.Input(id, []byte("lost\n"), false))
				if hubErr == nil {
					wins["hub-then-replacement"]++
				} else {
					wins[mode+"-replacement"]++
				}
				r.Close()
				wire.waitClosed(t, local)
			default:
				if hubErr != nil {
					t.Fatalf("%s %d: neither orphan-only claim won: hub=%v replacement=%v", mode, i, hubErr, rErr)
				}
				requireDetached(t, "losing orphan-only claim", rErr)
				if st := reclaimStateOf(h, id, e); st.displaced {
					t.Fatalf("%s %d: winning reclaim left the entry displaced: %+v", mode, i, st)
				}
				if err := h.Input(id, []byte(mark), false); err != nil {
					t.Fatalf("%s %d: hub lost the child it reclaimed: %v", mode, i, err)
				}
				waitInputContains(t, p, mark)
				wins["hub"]++
				r.Close()
				wire.waitClosed(t, local)
				orphan()
			}
		}
	}
	t.Logf("outcomes: %v", wins)
}

// Ticket case 4: a stale detached frame (an epoch older than the reclaimed
// attachment) delivered after a successful reclaim does not displace.
func TestStaleDetachedFrameAfterReclaimDoesNotDisplace(t *testing.T) {
	h, svc, client, g, processes, _ := fixture(t, nil)
	log := newReclaimLog(t, h, "")
	events := &sink{}
	h.AddSink(events)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	spawned := reclaimStateOf(h, id, e).owned
	foreign, _ := dialCore(t, svc)
	stolen := displaceBy(t, h, foreign, id, e)
	foreign.Close()
	log.waitSuccess(t, id)
	reclaimed := reclaimStateOf(h, id, e)
	if reclaimed.displaced || reclaimed.owned <= stolen.AttachmentEpoch {
		t.Fatalf("reclaim state %+v", reclaimed)
	}
	for _, epoch := range []uint64{spawned, stolen.AttachmentEpoch} {
		h.dispatchEvent(g, client, core.Event{Op: "detached", ChildID: e.raw, AttachmentEpoch: epoch})
	}
	wstestutil.Wait(t, "stale detached frames delivered", func() (bool, string) {
		events.mu.Lock()
		defer events.mu.Unlock()
		return slices.ContainsFunc(events.events, func(ev wsholder.Event) bool {
			return ev.Event == wsholder.EventAuditDetached && ev.Conn == stolen.AttachmentEpoch
		}), "no injected frame yet"
	})
	if st := reclaimStateOf(h, id, e); st.displaced || st.owned != reclaimed.owned || st.attachedClient != client {
		t.Fatalf("stale detached frame displaced the reclaimed entry: %+v", st)
	}
	if err := h.Input(id, []byte("still owned\n"), false); err != nil {
		t.Fatal(err)
	}
	waitInput(t, p, "still owned\n")
}

// Ticket case 4: a Status reply and a census carrying the foreign epoch land
// between the foreign attach and the delivery of its detached frame; the
// genuine frame still displaces the entry.
func TestDetachedFrameHonoredAfterForeignEpochStatus(t *testing.T) {
	h, svc, client, g, processes, _ := fixture(t, nil)
	newReclaimLog(t, h, "")
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	spawned := reclaimStateOf(h, id, e).owned
	s.block.Store(true)
	if _, err := p.write.Write([]byte("held\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "delivery worker held in the sink", s.blocked)
	foreign, _ := dialCore(t, svc)
	ctx, cancel := callContext(t)
	defer cancel()
	fence, err := foreign.Attach(ctx, e.raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "detached frame recorded", func() (bool, string) {
		st := reclaimStateOf(h, id, e)
		return st.detached == spawned, fmt.Sprintf("%+v", st)
	})
	if _, err := h.Status(id); err != nil {
		t.Fatal(err)
	}
	censusScan(h, g)
	if st := reclaimStateOf(h, id, e); st.displaced || st.status != fence.AttachmentEpoch || st.owned != spawned || st.attachedClient != client {
		t.Fatalf("status/census did not merge the foreign epoch before delivery: %+v", st)
	}
	s.release()
	waitDisplaced(t, h, id, e)
	requireDetached(t, "hub input after the genuine detached frame", h.Input(id, []byte("hub\n"), false))
	if _, err := foreign.Stdin(ctx, e.raw, fence.AttachmentEpoch, []byte("foreign\n"), false); err != nil {
		t.Fatalf("foreign owner lost the child: %v", err)
	}
	waitInput(t, p, "foreign\n")
}

// frameCounter records the outgoing request frames of a hub client whose
// holder hello omits attach_orphan_only (an old holder).
type frameCounter struct {
	net.Conn
	hello   []byte
	mu      sync.Mutex
	partial []byte
	sent    []wireFrame
}

func (c *frameCounter) Read(b []byte) (int, error) {
	if len(c.hello) > 0 {
		n := copy(b, c.hello)
		c.hello = c.hello[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func (c *frameCounter) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.mu.Lock()
	c.partial = append(c.partial, b[:n]...)
	for {
		end := bytes.IndexByte(c.partial, '\n')
		if end < 0 {
			break
		}
		var f wireFrame
		if json.Unmarshal(c.partial[:end], &f) == nil {
			c.sent = append(c.sent, f)
		}
		c.partial = c.partial[end+1:]
	}
	c.mu.Unlock()
	return n, err
}

func (c *frameCounter) attaches() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, f := range c.sent {
		if f.Op == "attach" {
			n++
		}
	}
	return n
}

func dialOldHolder(t *testing.T, svc *core.Service) (*core.Client, *frameCounter) {
	t.Helper()
	var counter *frameCounter
	c, err := core.Dial(context.Background(), svc.Endpoint(), core.ClientOptions{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		line, err := bufio.NewReader(&byteReader{raw}).ReadBytes('\n')
		if err != nil {
			raw.Close()
			return nil, err
		}
		var hello map[string]json.RawMessage
		if err := json.Unmarshal(line, &hello); err != nil {
			raw.Close()
			return nil, err
		}
		var features []string
		_ = json.Unmarshal(hello["features"], &features)
		features = slices.DeleteFunc(features, func(f string) bool { return f == core.FeatureAttachOrphanOnly })
		hello["features"], _ = json.Marshal(features)
		rewritten, err := json.Marshal(hello)
		if err != nil {
			raw.Close()
			return nil, err
		}
		counter = &frameCounter{Conn: raw, hello: append(rewritten, '\n')}
		return counter, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Supports(core.FeatureAttachOrphanOnly) {
		t.Fatal("hello rewrite kept attach_orphan_only")
	}
	return c, counter
}

// byteReader reads one byte per call, so the hello line is consumed without
// buffering any frame that follows it.
type byteReader struct{ c net.Conn }

func (r *byteReader) Read(b []byte) (int, error) {
	if len(b) > 1 {
		b = b[:1]
	}
	return r.c.Read(b)
}

// Ticket case 5: with an old holder (no attach_orphan_only) a displaced child
// stays fenced: no reclaim loop starts and census, replay and Full Stop send
// no attach frame for it (no unconditional steal).
func TestOldHolderWithoutOrphanAttachStaysFenced(t *testing.T) {
	wire := newCoreWire()
	h, svc, _, g, processes, _ := fixture(t, nil, wire.configure)
	log := newReclaimLog(t, h, "")
	old, sent := dialOldHolder(t, svc)
	h.adoptRole(g, old, harnessRole)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	<-processes
	e := entryOf(h, id)
	baseline, wireBaseline := sent.attaches(), wire.count("attach", e.raw, nil)
	foreign, local := dialCore(t, svc)
	displaceBy(t, h, foreign, id, e)
	if st := reclaimStateOf(h, id, e); st.reclaiming {
		t.Fatalf("reclaim loop started for an old holder: %+v", st)
	}
	censusScan(h, g)
	if err := h.Replay(id); err == nil {
		t.Fatal("Replay reattached on an old holder")
	}
	foreign.Close()
	wire.waitClosed(t, local)
	censusScan(h, g)
	result, release := h.StopAllFenced()
	remaining := slices.ContainsFunc(result.Remaining, func(f wsholder.StopFailure) bool { return f.Info.ID == id })
	state := svc.State()
	release()
	if !remaining || state != "accepting" {
		t.Fatalf("old-holder Full Stop: %+v state=%s", result, state)
	}
	st := reclaimStateOf(h, id, e)
	if !st.retained || !st.displaced || !st.parked || st.reclaiming {
		t.Fatalf("old-holder displaced entry state %+v", st)
	}
	if n := sent.attaches() - baseline; n != 0 {
		t.Fatalf("hub sent %d attach frames for a fenced child on an old holder", n)
	}
	orphanOnly := true
	if got, all := wire.count("attach", e.raw, &orphanOnly), wire.count("attach", e.raw, nil); got != 0 || all != wireBaseline+1 {
		t.Fatalf("Core received orphan_only=%d attach=%d frames; want only the foreign attach", got, all)
	}
	if _, _, total := log.counts(id); total != 0 {
		t.Fatalf("reclaim loop attempted %d times on an old holder", total)
	}
}

// Ticket case 7: Full Stop whose own Stop is refused detached before the
// detached frame arrives (here it is dropped) displaces the child and makes
// exactly one orphan-only claim; Stop is retried once when the claim wins.
func TestFullStopReclaimsOnOwnDetachedRefusal(t *testing.T) {
	for _, foreignLive := range []bool{false, true} {
		t.Run(map[bool]string{false: "foreign closed", true: "foreign live"}[foreignLive], func(t *testing.T) {
			wire := newCoreWire()
			h, svc, client, g, processes, _ := fixture(t, nil, wire.configure)
			// A displaced, orphaned decoy parks the background loop so every
			// orphan-only claim on the target comes from Full Stop itself.
			decoy := reserve(t, h, g, "agent-worker")
			log := newReclaimLog(t, h, decoy)
			spawn(t, h, decoy)
			<-processes
			decoyOwner, decoyLocal := dialCore(t, svc)
			displaceBy(t, h, decoyOwner, decoy, entryOf(h, decoy))
			wstestutil.WaitSignal(t, "reclaim loop parked", log.parked)
			decoyOwner.Close()
			wire.waitClosed(t, decoyLocal)

			id := reserve(t, h, g, "agent-worker")
			spawn(t, h, id)
			<-processes
			e := entryOf(h, id)
			dropped := make(chan struct{}, 1)
			client.SetEventHandler(func(ev core.Event) {
				if ev.Op == "detached" && ev.ChildID == e.raw {
					select {
					case dropped <- struct{}{}:
					default:
					}
					return
				}
				h.dispatchEvent(g, client, ev)
			})
			foreign, local := dialCore(t, svc)
			ctx, cancel := callContext(t)
			defer cancel()
			if _, err := foreign.Attach(ctx, e.raw, 0); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "target's detached frame dropped", dropped)
			if st := reclaimStateOf(h, id, e); st.displaced || st.detached != 0 {
				t.Fatalf("dropped frame still recorded: %+v", st)
			}
			if !foreignLive {
				foreign.Close()
				wire.waitClosed(t, local)
			}
			result, release := h.StopAllFenced()
			defer release()
			orphanOnly := true
			claims, stops := wire.count("attach", e.raw, &orphanOnly), wire.count("stop", e.raw, nil)
			st := reclaimStateOf(h, id, e)
			remaining := slices.ContainsFunc(result.Remaining, func(f wsholder.StopFailure) bool { return f.Info.ID == id })
			if claims != 1 {
				t.Fatalf("orphan-only claims=%d want exactly 1", claims)
			}
			if foreignLive {
				if !remaining || slices.Contains(result.Stopped, id) || stops != 1 || !st.displaced || svc.State() != "accepting" {
					t.Fatalf("live foreign owner: result=%+v stops=%d state=%+v svc=%s", result, stops, st, svc.State())
				}
				return
			}
			if remaining || !slices.Contains(result.Stopped, id) || len(result.Remaining) != 0 || stops != 2 || !st.acked || !st.exitSeen {
				t.Fatalf("closed foreign owner: result=%+v stops=%d state=%+v", result, stops, st)
			}
			wstestutil.Wait(t, "generation shut down", func() (bool, string) { return svc.State() != "accepting", svc.State() })
		})
	}
}
