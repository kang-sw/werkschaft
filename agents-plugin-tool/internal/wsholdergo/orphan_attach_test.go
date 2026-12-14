package wsholdergo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// signalKeepAliveProcess wraps fakeProcess so the routed signal (INT, or KILL
// on Windows where pipe children admit nothing else; see routedSignal) records
// delivery without terminating the fixture child while other signals finish it.
type signalKeepAliveProcess struct {
	*fakeProcess
}

func (p *signalKeepAliveProcess) SignalTree(sig string) error {
	if sig == routedSignal() {
		p.mu.Lock()
		p.signals = append(p.signals, sig)
		err := p.signalErr
		p.mu.Unlock()
		return err
	}
	return p.fakeProcess.SignalTree(sig)
}

func waitChildEvent(t *testing.T, log *eventLog, id, desc string, match func(Event) bool) Event {
	t.Helper()
	var matched Event
	wstestutil.Wait(t, desc, func() (bool, string) {
		events := log.snapshot(id)
		for _, e := range events {
			if match(e) {
				matched = e
				return true, fmt.Sprint(events)
			}
		}
		return false, fmt.Sprint(events)
	})
	return matched
}

func waitOutputContains(t *testing.T, log *eventLog, id, substr string) {
	t.Helper()
	wstestutil.Wait(t, "output "+substr, func() (bool, string) {
		var b bytes.Buffer
		for _, e := range log.snapshot(id) {
			if e.Op == "output" {
				b.Write(e.Data)
			}
		}
		return bytes.Contains(b.Bytes(), []byte(substr)), b.String()
	})
}

func waitChildDetachedOnServer(t *testing.T, s *Service, id string) {
	t.Helper()
	wstestutil.Wait(t, "child orphaned on server", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		ch := s.children[id]
		if ch == nil {
			return false, "missing child"
		}
		return ch.attachment == nil, fmt.Sprintf("attached=%v conns=%d", ch.attachment != nil, len(s.connections))
	})
}

func waitAllConnectionsClosed(t *testing.T, s *Service) {
	t.Helper()
	wstestutil.Wait(t, "server connections drained", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.connections) == 0, fmt.Sprintf("connections=%d", len(s.connections))
	})
}

func TestAttachOrphanClaimSemanticsAndOwnReattach(t *testing.T) {
	p := &signalKeepAliveProcess{fakeProcess: newProcess()}
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	t.Cleanup(p.finish)
	a, b := testClient(t, s), testClient(t, s)
	logA, logB := collect(t, a), collect(t, b)
	ctx := testContext(t)

	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := a.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	epochE := st.AttachmentEpoch

	if _, err = p.outWriter.Write([]byte("line-1\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, logA, id, "line-1\n")

	// Foreign connection holds the child: AttachOrphan refuses pre-admission without disturbing A.
	_, err = b.AttachOrphan(ctx, id, 0)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != "detached" || !typed.PreAdmission || typed.Uncertain {
		t.Fatalf("AttachOrphan while attached=%#v, want pre-admission detached", err)
	}

	if _, err = a.Stdin(ctx, id, epochE, []byte("from-a"), false); err != nil {
		t.Fatalf("A Stdin after B refusal failed: %v", err)
	}
	if err = a.Signal(ctx, id, epochE, routedSignal()); err != nil {
		t.Fatalf("A Signal after B refusal failed: %v", err)
	}

	// Known boundary after B's refusal: control frames precede ring output in nextLocked,
	// so observing this output frame on A proves A never received a detached event for E.
	if _, err = p.outWriter.Write([]byte("after-b-refusal\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, logA, id, "after-b-refusal\n")
	for _, ev := range logA.snapshot(id) {
		if ev.Op == "detached" && ev.AttachmentEpoch == epochE {
			t.Fatalf("A unexpectedly received detached event for epoch %d: %+v", epochE, ev)
		}
	}

	// A disconnects -> child is orphaned -> B claims it starting at from_seq=2.
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	waitChildDetachedOnServer(t, s, id)

	f1, err := b.AttachOrphan(ctx, id, 2)
	if err != nil {
		t.Fatalf("AttachOrphan on orphan failed: %v", err)
	}
	if f1.AttachmentEpoch <= epochE {
		t.Fatalf("epoch did not advance: got %d, want > %d", f1.AttachmentEpoch, epochE)
	}
	if f1.FirstSeq != 1 || f1.NextSeq != 3 {
		t.Fatalf("unexpected fence=%+v", f1)
	}

	waitChildEvent(t, logB, id, "B replay_done after orphan attach", func(ev Event) bool {
		return ev.Op == "replay_done" && ev.AttachmentEpoch == f1.AttachmentEpoch && ev.StreamOrder >= f1.ReplyOrder
	})
	var replayed []Event
	for _, ev := range logB.snapshot(id) {
		if ev.AttachmentEpoch == f1.AttachmentEpoch {
			replayed = append(replayed, ev)
		}
	}
	if len(replayed) != 2 || replayed[0].Op != "output" || replayed[0].Seq != 2 || string(replayed[0].Data) != "after-b-refusal\n" || replayed[1].Op != "replay_done" || replayed[1].FromSeq != f1.NextSeq || replayed[1].ToSeq != f1.NextSeq {
		t.Fatalf("unexpected replay sequence from seq 2: %+v", replayed)
	}

	if _, err = b.Stdin(ctx, id, f1.AttachmentEpoch, []byte("-b1"), false); err != nil {
		t.Fatalf("B Stdin with new epoch failed: %v", err)
	}
	if err = b.Signal(ctx, id, f1.AttachmentEpoch, routedSignal()); err != nil {
		t.Fatalf("B Signal with new epoch failed: %v", err)
	}
	_, err = b.Stdin(ctx, id, epochE, []byte("stale"), false)
	code(t, err, "detached")

	// Re-attaching with AttachOrphan on B's own connection succeeds (not foreign).
	f2, err := b.AttachOrphan(ctx, id, f1.NextSeq)
	if err != nil {
		t.Fatalf("own-connection AttachOrphan failed: %v", err)
	}
	if f2.AttachmentEpoch <= f1.AttachmentEpoch {
		t.Fatalf("own-connection AttachOrphan epoch did not advance: %d <= %d", f2.AttachmentEpoch, f1.AttachmentEpoch)
	}
	waitChildEvent(t, logB, id, "B replay_done after own reattach", func(ev Event) bool {
		return ev.Op == "replay_done" && ev.AttachmentEpoch == f2.AttachmentEpoch && ev.StreamOrder >= f2.ReplyOrder
	})
	_, err = b.Stdin(ctx, id, f1.AttachmentEpoch, []byte("old-b1"), false)
	code(t, err, "detached")
	if _, err = b.Stdin(ctx, id, f2.AttachmentEpoch, []byte("-b2"), true); err != nil {
		t.Fatalf("B Stdin after own AttachOrphan failed: %v", err)
	}

	wstestutil.Wait(t, "ordered stdin bytes written", func() (bool, string) {
		p.in.mu.Lock()
		defer p.in.mu.Unlock()
		return p.in.closed && bytes.Equal(p.in.data, []byte("from-a-b1-b2")), string(p.in.data)
	})
	p.finish()
	logB.waitExit(t, id)
	if err = b.Ack(ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestAttachOrphanConcurrentWithAttachNeverSteals(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	t.Cleanup(p.finish)
	ctx := testContext(t)

	a := testClient(t, s)
	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Spawn(ctx, fakeSpec(t, id)); err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	waitChildDetachedOnServer(t, s, id)
	waitAllConnectionsClosed(t, s)

	const iterations = 50
	for i := 0; i < iterations; i++ {
		b := testClient(t, s)
		c := testClient(t, s)
		logB := collect(t, b)
		logC := collect(t, c)

		start := make(chan struct{})
		done := make(chan struct{}, 2)
		var (
			fenceB, fenceC Fence
			errB, errC     error
		)
		go func() {
			<-start
			fenceB, errB = b.AttachOrphan(ctx, id, 0)
			done <- struct{}{}
		}()
		go func() {
			<-start
			fenceC, errC = c.Attach(ctx, id, 0)
			done <- struct{}{}
		}()
		close(start)
		wstestutil.WaitSignal(t, fmt.Sprintf("iter %d first racer finished", i), done)
		wstestutil.WaitSignal(t, fmt.Sprintf("iter %d second racer finished", i), done)

		if errC != nil {
			t.Fatalf("iter %d: unconditional C.Attach failed: %v", i, errC)
		}
		if _, err = c.Stdin(ctx, id, fenceC.AttachmentEpoch, []byte("c"), false); err != nil {
			t.Fatalf("iter %d: C.Stdin with epoch %d failed: %v", i, fenceC.AttachmentEpoch, err)
		}
		waitChildEvent(t, logC, id, fmt.Sprintf("iter %d C replay_done", i), func(ev Event) bool {
			return ev.Op == "replay_done" && ev.AttachmentEpoch == fenceC.AttachmentEpoch && ev.StreamOrder >= fenceC.ReplyOrder
		})
		for _, ev := range logC.snapshot(id) {
			if ev.Op == "detached" && ev.AttachmentEpoch == fenceC.AttachmentEpoch {
				t.Fatalf("iter %d: C received detached for its own epoch %d: %+v", i, fenceC.AttachmentEpoch, ev)
			}
		}

		if errB != nil {
			var typed *Error
			if !errors.As(errB, &typed) || typed.Code != "detached" || !typed.PreAdmission {
				t.Fatalf("iter %d: B.AttachOrphan error=%#v, want pre-admission detached", i, errB)
			}
		} else {
			if fenceC.AttachmentEpoch <= fenceB.AttachmentEpoch {
				t.Fatalf("iter %d: C epoch %d did not supersede B epoch %d", i, fenceC.AttachmentEpoch, fenceB.AttachmentEpoch)
			}
			waitChildEvent(t, logB, id, fmt.Sprintf("iter %d B detached", i), func(ev Event) bool {
				return ev.Op == "detached" && ev.AttachmentEpoch == fenceB.AttachmentEpoch
			})
			_, staleErr := b.Stdin(ctx, id, fenceB.AttachmentEpoch, []byte("stale"), false)
			code(t, staleErr, "detached")
		}

		if err = b.Close(); err != nil {
			t.Fatal(err)
		}
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, fmt.Sprintf("iter %d logB joined", i), logB.done)
		wstestutil.WaitSignal(t, fmt.Sprintf("iter %d logC joined", i), logC.done)
		waitChildDetachedOnServer(t, s, id)
		waitAllConnectionsClosed(t, s)
	}

	p.finish()
	waitState(t, s, id, "exited")
}

func TestAttachOrphanExitedWhileOrphanedReplaysGapExitAndAck(t *testing.T) {
	t.Run("retained_output_and_exit", func(t *testing.T) {
		p := newProcess()
		s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
		a := testClient(t, s)
		ctx := testContext(t)
		id, err := a.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st, err := a.Spawn(ctx, fakeSpec(t, id))
		if err != nil {
			t.Fatal(err)
		}
		if err = a.Close(); err != nil {
			t.Fatal(err)
		}
		waitChildDetachedOnServer(t, s, id)

		if _, err = p.outWriter.Write([]byte("orphan-out\n")); err != nil {
			t.Fatal(err)
		}
		p.finish()
		waitState(t, s, id, "exited")

		b := testClient(t, s)
		logB := collect(t, b)
		f, err := b.AttachOrphan(ctx, id, 1)
		if err != nil {
			t.Fatal(err)
		}
		if f.AttachmentEpoch <= st.AttachmentEpoch || f.Status.State != "exited" {
			t.Fatalf("unexpected fence=%+v", f)
		}
		waitChildEvent(t, logB, id, "replay_done on exited orphan", func(ev Event) bool {
			return ev.Op == "replay_done" && ev.AttachmentEpoch == f.AttachmentEpoch
		})
		got := logB.snapshot(id)
		if len(got) != 3 || got[0].Op != "output" || string(got[0].Data) != "orphan-out\n" || got[1].Op != "exit" || got[2].Op != "replay_done" {
			t.Fatalf("events=%+v", got)
		}
		if err = b.Ack(ctx, id); err != nil {
			t.Fatal(err)
		}
		after, err := b.Status(ctx, id)
		if err != nil || !after.Acked {
			t.Fatalf("status after Ack=%+v err=%v", after, err)
		}
	})

	t.Run("ring_gap_and_exit", func(t *testing.T) {
		p := newProcess()
		s := testService(t, Options{Limits: Limits{OutputBytes: 1}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
		a := testClient(t, s)
		ctx := testContext(t)
		id, err := a.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := fakeSpec(t, id)
		spec.RingBytes = 64
		st, err := a.Spawn(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		if err = a.Close(); err != nil {
			t.Fatal(err)
		}
		waitChildDetachedOnServer(t, s, id)

		if _, err = p.outWriter.Write([]byte{0, 0xff, '\n'}); err != nil {
			t.Fatal(err)
		}
		if _, err = p.errWriter.Write([]byte("err\n")); err != nil {
			t.Fatal(err)
		}
		p.finish()
		v := waitState(t, s, id, "exited")
		if v.Totals != (Totals{Stdout: 3, Stderr: 4, Combined: 7}) {
			t.Fatalf("totals=%+v", v.Totals)
		}

		b := testClient(t, s)
		logB := collect(t, b)
		f, err := b.AttachOrphan(ctx, id, 1)
		if err != nil {
			t.Fatal(err)
		}
		if f.AttachmentEpoch <= st.AttachmentEpoch || f.FirstSeq != 3 || f.NextSeq != 4 {
			t.Fatalf("fence=%+v", f)
		}
		waitChildEvent(t, logB, id, "replay_done with gap and exit", func(ev Event) bool {
			return ev.Op == "replay_done" && ev.AttachmentEpoch == f.AttachmentEpoch
		})
		got := logB.snapshot(id)
		if len(got) != 3 || got[0].Op != "gap" || got[0].FromSeq != 1 || got[0].ToSeq != 3 || got[1].Op != "exit" || got[1].Totals.Combined != 7 || got[2].Op != "replay_done" {
			t.Fatalf("events=%+v", got)
		}
		if err = b.Ack(ctx, id); err != nil {
			t.Fatal(err)
		}
	})
}

type helloStripConn struct {
	net.Conn
	helloRemaining []byte
	mu             sync.Mutex
	sentFrames     [][]byte
	partial        []byte
}

func (c *helloStripConn) Read(p []byte) (int, error) {
	if len(c.helloRemaining) > 0 {
		n := copy(p, c.helloRemaining)
		c.helloRemaining = c.helloRemaining[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

func (c *helloStripConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.mu.Lock()
		c.partial = append(c.partial, p[:n]...)
		for {
			idx := bytes.IndexByte(c.partial, '\n')
			if idx < 0 {
				break
			}
			frame := append([]byte(nil), c.partial[:idx]...)
			c.sentFrames = append(c.sentFrames, frame)
			c.partial = c.partial[idx+1:]
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *helloStripConn) ops() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ops := make([]string, 0, len(c.sentFrames))
	for _, raw := range c.sentFrames {
		var env struct {
			Op string `json:"op"`
		}
		if json.Unmarshal(raw, &env) == nil {
			ops = append(ops, env.Op)
		}
	}
	return ops
}

func (c *helloStripConn) frameMaps() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]map[string]any, 0, len(c.sentFrames))
	for _, raw := range c.sentFrames {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func dialWithoutFeature(t *testing.T, e Endpoint, strippedFeature string) (*Client, *helloStripConn) {
	t.Helper()
	var wrapped *helloStripConn
	c, err := Dial(testContext(t), e, ClientOptions{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			raw.SetDeadline(wstestutil.Deadline(t, 0))
			var line []byte
			var b [1]byte
			for {
				if _, err := raw.Read(b[:]); err != nil {
					raw.Close()
					return nil, err
				}
				line = append(line, b[0])
				if b[0] == '\n' || len(line) > MaxFrameBytes {
					break
				}
			}
			raw.SetDeadline(time.Time{})
			var h hello
			if err := json.Unmarshal(line, &h); err != nil {
				raw.Close()
				return nil, err
			}
			filtered := make([]string, 0, len(h.Features))
			for _, f := range h.Features {
				if f != strippedFeature {
					filtered = append(filtered, f)
				}
			}
			h.Features = filtered
			rewritten, err := encodeFrame(h)
			if err != nil {
				raw.Close()
				return nil, err
			}
			wrapped = &helloStripConn{Conn: raw, helloRemaining: rewritten}
			return wrapped, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, wrapped
}

func TestAttachOrphanFeatureNegotiationAndOldHolderFallback(t *testing.T) {
	p := newProcess()
	core := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	t.Cleanup(p.finish)
	coreClient := testClient(t, core)
	if !coreClient.Supports(FeatureAttachOrphanOnly) {
		t.Fatalf("core hello omitted %s", FeatureAttachOrphanOnly)
	}

	ptySvc := testService(t, Options{Endpoint: ptyEndpoint()})
	ptyClient := testClient(t, ptySvc)
	if !ptyClient.Supports(FeatureAttachOrphanOnly) {
		t.Fatalf("PTY hello omitted %s", FeatureAttachOrphanOnly)
	}

	ctx := testContext(t)
	id, err := coreClient.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := coreClient.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if err = coreClient.Close(); err != nil {
		t.Fatal(err)
	}
	waitChildDetachedOnServer(t, core, id)

	oldClient, wire := dialWithoutFeature(t, core.Endpoint(), FeatureAttachOrphanOnly)
	if oldClient.Supports(FeatureAttachOrphanOnly) {
		t.Fatalf("rewritten client still reports %s", FeatureAttachOrphanOnly)
	}

	_, err = oldClient.AttachOrphan(ctx, id, 0)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != "unsupported_feature" || !typed.PreAdmission {
		t.Fatalf("AttachOrphan against old holder=%#v, want pre-admission unsupported_feature", err)
	}
	if ops := wire.ops(); len(ops) != 1 || ops[0] != "auth" {
		t.Fatalf("old holder observed unexpected frames after local refusal: %v", ops)
	}

	// Plain Attach remains unchanged against an old holder.
	f, err := oldClient.Attach(ctx, id, 0)
	if err != nil {
		t.Fatalf("plain Attach failed against old holder: %v", err)
	}
	if f.AttachmentEpoch <= st.AttachmentEpoch {
		t.Fatalf("plain Attach epoch did not advance: %d <= %d", f.AttachmentEpoch, st.AttachmentEpoch)
	}
	frames := wire.frameMaps()
	if len(frames) != 2 || frames[1]["op"] != "attach" {
		t.Fatalf("unexpected frames after plain Attach: %+v", frames)
	}
	if _, hasOrphanOnly := frames[1]["orphan_only"]; hasOrphanOnly {
		t.Fatalf("plain Attach unexpectedly sent orphan_only: %+v", frames[1])
	}
	if _, err = oldClient.Stdin(ctx, id, f.AttachmentEpoch, []byte("plain"), true); err != nil {
		t.Fatalf("Stdin after plain Attach failed: %v", err)
	}
	p.finish()
	waitState(t, core, id, "exited")
}

func TestAttachOrphanWireCompatibilityT0(t *testing.T) {
	bFalse, err := encodeFrame(request{Op: "attach", RequestID: 7, ChildID: "c1", FromSeq: 1})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bFalse, []byte("orphan_only")) {
		t.Fatalf("orphan_only=false was not omitted on wire: %s", bFalse)
	}

	bTrue, err := encodeFrame(request{Op: "attach", RequestID: 8, ChildID: "c1", FromSeq: 3, OrphanOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(bTrue, []byte(`"orphan_only":true`)) {
		t.Fatalf("orphan_only=true missing on wire: %s", bTrue)
	}

	var decoded request
	if err = readFrame(bufio.NewReader(bytes.NewReader(bTrue)), &decoded); err != nil {
		t.Fatalf("current request decode failed: %v", err)
	}
	if !decoded.OrphanOnly || decoded.Op != "attach" || decoded.ChildID != "c1" || decoded.FromSeq != 3 {
		t.Fatalf("decoded request mismatch: %+v", decoded)
	}

	// Simulate an older daemon/holder request struct lacking OrphanOnly.
	type legacyAttachRequest struct {
		Op              string `json:"op"`
		RequestID       uint64 `json:"request_id"`
		ChildID         string `json:"child_id,omitempty"`
		AttachmentEpoch uint64 `json:"attachment_epoch,omitempty"`
		FromSeq         uint64 `json:"from_seq,omitempty"`
	}
	var legacy legacyAttachRequest
	if err = readFrame(bufio.NewReader(bytes.NewReader(bTrue)), &legacy); err != nil {
		t.Fatalf("legacy request decode failed on orphan_only frame: %v", err)
	}
	if legacy.Op != "attach" || legacy.RequestID != 8 || legacy.ChildID != "c1" || legacy.FromSeq != 3 {
		t.Fatalf("legacy decoded fields mismatch: %+v", legacy)
	}
}

func TestDiscoverPreservesExistingChildAttachmentAndEpoch(t *testing.T) {
	root := t.TempDir()
	r, _ := serveDiscoveryFixture(t, root, Hooks{})
	c, err := Attach(testContext(t), r)
	if err != nil {
		t.Fatal(err)
	}
	logC := collect(t, c)
	ctx := nativeContext(t)

	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.Spawn(ctx, nativeSpec(t, id, "exec", "echo"))
	if err != nil {
		t.Fatal(err)
	}
	epoch := st.AttachmentEpoch

	if _, err = c.Stdin(ctx, id, epoch, []byte("before-discover\n"), false); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, logC, id, "before-discover\n")

	entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil || len(entries) != 1 || !entries[0].Authenticated || entries[0].Record.Generation() != r.Generation() {
		t.Fatalf("Discover=%+v err=%v", entries, err)
	}
	m, err := NewManager(EnsureOptions{CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	managed, err := m.Discover(ctx)
	if err != nil || len(managed) != 1 || !managed[0].Authenticated {
		t.Fatalf("Manager.Discover=%+v err=%v", managed, err)
	}

	after, err := c.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "running" || after.AttachmentEpoch != epoch {
		t.Fatalf("Status after Discover=%+v, want running with unchanged epoch %d", after, epoch)
	}

	if _, err = c.Stdin(ctx, id, epoch, []byte("after-discover\n"), false); err != nil {
		t.Fatalf("owner Stdin after Discover failed: %v", err)
	}
	waitOutputContains(t, logC, id, "after-discover\n")
	for _, ev := range logC.snapshot(id) {
		if ev.Op == "detached" {
			t.Fatalf("owner unexpectedly received detached event during Discover: %+v", ev)
		}
	}

	if _, err = c.Stdin(ctx, id, epoch, nil, true); err != nil {
		t.Fatal(err)
	}
	logC.waitExit(t, id)
	if err = c.Ack(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Shutdown(ctx, ShutdownOptions{}); err != nil {
		t.Fatal(err)
	}
}
