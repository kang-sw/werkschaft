package wsholdergo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestV1GoldenFrames(t *testing.T) {
	e := endpoint()
	values := []any{
		hello{Hello: "ws-holder-go", ProtocolVersion: 1, Kind: "core", ID: e.ID, BinaryHash: e.BinaryHash},
		request{Op: "auth", RequestID: 1, Authorization: "Bearer " + e.Token, ProtocolVersion: 1},
		request{Op: "spawn", RequestID: 3, Spec: &SpawnSpec{ChildID: e.ID + ":1", Kind: "exec", Argv: []string{"/bin/tool"}, Cwd: "/work", Env: []string{}}},
		response(3, Status{ChildID: e.ID + ":1", State: "running", AttachmentEpoch: 1, FirstSeq: 1, NextSeq: 1}, nil),
		Event{Op: "output", ChildID: e.ID + ":1", AttachmentEpoch: 1, Seq: 1, Stream: "stdout", Data: []byte{0, 0xff, '\n'}},
		Event{Op: "exit", ChildID: e.ID + ":1", AttachmentEpoch: 1, Seq: 2, Exit: &ExitStatus{Code: 0}, Totals: &Totals{Stdout: 3, Combined: 3}},
		response(4, nil, uncertain("result_expired", "allocated result is no longer retained", e.ID+":1")),
	}
	var actual bytes.Buffer
	for _, v := range values {
		b, err := encodeFrame(v)
		if err != nil {
			t.Fatal(err)
		}
		actual.Write(b)
	}
	golden, err := os.ReadFile("testdata/v1-frames.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual.Bytes(), golden) {
		t.Fatalf("v1 wire changed:\n%s", actual.String())
	}
	var req request
	lines := bytes.Split(golden, []byte{'\n'})
	if err = json.Unmarshal(lines[2], &req); err != nil {
		t.Fatal(err)
	}
	if req.Spec == nil || req.Spec.Env == nil || len(req.Spec.Env) != 0 {
		t.Fatal("explicit empty env lost on v1 round trip")
	}
}
func TestBoundedFramesAndPreAdmissionValidation(t *testing.T) {
	for name, data := range map[string][]byte{"oversize": []byte(strings.Repeat(" ", MaxFrameBytes) + "\n"), "trailing": []byte("{} {}\n"), "utf8": {'"', 0xff, '"', '\n'}, "malformed": []byte("{\n")} {
		t.Run(name, func(t *testing.T) {
			if err := readFrame(bufio.NewReaderSize(bytes.NewReader(data), 64), new(any)); err == nil {
				t.Fatal("invalid frame accepted")
			}
		})
	}
	for _, env := range [][]string{nil, {"bad"}, {"A=1", "A=2"}, {"A=\x00"}} {
		spec := fakeSpec(t, "id")
		spec.Env = env
		if _, _, _, err := normalizeSpec(spec); err == nil {
			t.Fatalf("invalid env accepted: %q", env)
		}
	}
	for _, mutate := range []func(*SpawnSpec){func(s *SpawnSpec) { s.Cwd = "relative" }, func(s *SpawnSpec) { s.Mode = "pty" }, func(s *SpawnSpec) { s.Kind = "terminal" }, func(s *SpawnSpec) { s.RingBytes = 1<<30 + 1 }, func(s *SpawnSpec) { s.Session = json.RawMessage(strings.Repeat(" ", 16<<10+1)) }, func(s *SpawnSpec) { s.Argv = []string{strings.Repeat("a", 256<<10+1)} }} {
		spec := fakeSpec(t, "id")
		mutate(&spec)
		if _, _, _, err := normalizeSpec(spec); err == nil {
			t.Fatal("invalid spec accepted")
		}
	}
}
func TestAuthenticationAndIdentity(t *testing.T) {
	s := testService(t, Options{})
	for _, change := range []func(*Endpoint){func(e *Endpoint) { e.Token = fmt.Sprintf("%064x", 8) }, func(e *Endpoint) { e.ID = fmt.Sprintf("%032x", 8) }, func(e *Endpoint) { e.BinaryHash = fmt.Sprintf("%064x", 8) }} {
		e := s.Endpoint()
		change(&e)
		if c, err := Dial(testContext(t), e); err == nil {
			c.Close()
			t.Fatal("wrong endpoint accepted")
		}
	}
	conn, err := net.Dial("tcp4", s.Endpoint().Address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(wstestutil.Deadline(t, 0))
	r := bufio.NewReader(conn)
	var h hello
	if err = readFrame(r, &h); err != nil {
		t.Fatal(err)
	}
	b, _ := encodeFrame(request{Op: "reserve", RequestID: 1})
	writeFull(conn, b)
	var rep reply
	if err = readFrame(r, &rep); err != nil {
		t.Fatal(err)
	}
	code(t, rep.Error, "authentication")
	s.mu.Lock()
	alloc := s.allocation
	s.mu.Unlock()
	if alloc != 0 {
		t.Fatal("unauthenticated mutation changed state")
	}
}

func TestPositiveRequestIDsNeedNotIncrease(t *testing.T) {
	s := testService(t, Options{})
	conn, err := net.Dial("tcp4", s.Endpoint().Address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(wstestutil.Deadline(t, 0))
	r := bufio.NewReader(conn)
	var h hello
	if err = readFrame(r, &h); err != nil {
		t.Fatal(err)
	}
	send := func(req request) reply {
		t.Helper()
		b, err := encodeFrame(req)
		if err != nil {
			t.Fatal(err)
		}
		if err = writeFull(conn, b); err != nil {
			t.Fatal(err)
		}
		var rep reply
		if err = readFrame(r, &rep); err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := send(request{Op: "auth", RequestID: 100, ProtocolVersion: 1, Authorization: "Bearer " + s.Endpoint().Token}); !rep.OK {
		t.Fatal(rep.Error)
	}
	for _, id := range []uint64{42, 7, 99, 1} {
		if rep := send(request{Op: "list", RequestID: id}); !rep.OK || rep.RequestID != id {
			t.Fatalf("id=%d reply=%+v", id, rep)
		}
	}
}

func TestReplayGapExitOnlyAndAck(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Limits: Limits{OutputBytes: 1}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	a := testClient(t, s)
	ctx := testContext(t)
	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	// Preserve whole-line framing; the aggregate one-byte cap still evicts output.
	spec.RingBytes = 64
	if _, err = a.Spawn(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if err = a.Ack(ctx, id); err == nil {
		t.Fatal("acked live child")
	} else {
		code(t, err, "not_exited")
	}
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
	a.Close()
	b := testClient(t, s)
	f, err := b.Attach(ctx, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if f.FirstSeq != 3 || f.NextSeq != 4 {
		t.Fatalf("fence=%+v", f)
	}
	var got []Event
	wstestutil.Wait(t, "exit-only replay", func() (bool, string) {
		for {
			select {
			case e := <-b.Events():
				got = append(got, e)
				if e.Op == "replay_done" {
					return true, fmt.Sprint(got)
				}
			default:
				return false, fmt.Sprint(got)
			}
		}
	})
	if len(got) != 3 || got[0].Op != "gap" || got[0].FromSeq != 1 || got[0].ToSeq != 3 || got[1].Op != "exit" || got[1].Totals.Combined != 7 || got[2].Op != "replay_done" {
		t.Fatalf("events=%+v", got)
	}
	if err = b.Ack(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err = b.Ack(ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestRingAndTerminalEvictionPreference(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint(), Limits: Limits{OutputBytes: 300, TerminalEntries: 2}})
	if err != nil {
		t.Fatal(err)
	}
	add := func(id string, acked bool, at uint64) *child {
		c := &child{id: id, state: "exited", acked: acked, attachedAt: at, terminalAt: at, metadata: 1, ring: outputRing{limit: 1024, next: 2, records: []ringRecord{{Event{Seq: 1, Data: []byte("x")}, at, 257}}, bytes: 257}}
		s.children[id] = c
		s.updateEvictionLocked(c)
		s.outputBytes += 257
		s.metadata++
		if !acked {
			s.unconsumed++
		}
		return c
	}
	unacked := add("unacked", false, 1)
	acked := add("acked", true, 2)
	s.trimOutputLocked(acked)
	if len(unacked.ring.records) != 1 || len(acked.ring.records) != 0 {
		t.Fatal("unacked ring evicted before acked")
	}
	add("third", false, 3)
	s.evictTerminalLocked()
	if s.children["acked"] != nil || s.children["unacked"] == nil {
		t.Fatal("terminal map did not prefer acked eviction")
	}
	add("fourth", false, 4)
	s.evictTerminalLocked()
	if s.children["unacked"] != nil || s.unconsumed != 2 {
		t.Fatalf("unconsumed accounting=%d", s.unconsumed)
	}
}

func TestShutdownRetirementReplyCloseOrdering(t *testing.T) {
	var retired atomic.Bool
	s := testService(t, Options{Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error { retired.Store(true); return nil }}})
	c := testClient(t, s)
	r, err := c.Shutdown(testContext(t), ShutdownOptions{})
	if err != nil || !r.ShuttingDown {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	if !retired.Load() {
		t.Fatal("shutdown success preceded guarded unlink")
	}
	wstestutil.WaitSignal(t, "holder closes after reply", s.Done())
	wstestutil.WaitSignal(t, "client closes after reply", c.Done())
}
func TestRetirementFailureRetry(t *testing.T) {
	var attempts atomic.Int32
	s := testService(t, Options{Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
		if attempts.Add(1) == 1 {
			return errors.New("injected guarded unlink failure")
		}
		return nil
	}}})
	c := testClient(t, s)
	ctx := testContext(t)
	r, err := c.Shutdown(ctx, ShutdownOptions{})
	code(t, err, "cleanup_failed")
	if r.ShuttingDown || s.State() != "draining" {
		t.Fatal("failed retirement advertised success")
	}
	r, err = c.Shutdown(ctx, ShutdownOptions{})
	if err != nil || !r.ShuttingDown {
		t.Fatalf("retry=%+v err=%v", r, err)
	}
	wstestutil.WaitSignal(t, "retirement retry closes", s.Done())
}
func TestReadyFailureJoinsCleanup(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s, err := NewService(Options{Endpoint: endpoint(), Hooks: Hooks{Ready: func(context.Context, Endpoint) error { return errors.New("publish failed") }, Cleanup: func(context.Context, Endpoint) error { close(entered); <-release; return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan struct{})
	var result error
	go func() { result = s.Serve(context.Background(), ln); close(returned) }()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "startup failure joined", returned)
	})
	wstestutil.WaitSignal(t, "cleanup entered before owner release", entered)
	select {
	case <-returned:
		t.Fatal("Serve returned before cleanup completed")
	default:
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "Serve error return", returned)
	if result == nil {
		t.Fatal("publish error lost")
	}
}

func TestSlowSubscriberDoesNotBlockSiblingControl(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	slow := testClient(t, s)
	sibling := testClient(t, s)
	ctx := testContext(t)
	id, err := slow.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = slow.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	// The bounded client event queue is intentionally left unread. Its reader
	// closes rather than blocking control replies or spawning per-event work.
	for i := 0; i < 100; i++ {
		if _, err = p.outWriter.Write([]byte("line\n")); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "slow client detached", slow.Done())
	code(t, slow.Err(), "slow_consumer")
	st, err := sibling.Status(ctx, id)
	if err != nil || st.State != "running" {
		t.Fatalf("sibling status=%+v err=%v", st, err)
	}
	f, err := sibling.Attach(ctx, id, st.NextSeq)
	if err != nil {
		t.Fatal(err)
	}
	// Drain events independently of issuing Stop, never from the reply reader.
	drained := make(chan struct{})
	go func() {
		for range sibling.Events() {
		}
		close(drained)
	}()
	if err = sibling.Stop(ctx, id, f.AttachmentEpoch); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, id, "exited")
	sibling.Close()
	wstestutil.WaitSignal(t, "event drain joined", drained)
}

func TestReservedControlAndFairCursorScheduling(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := newServerConn(s, a)
	for _, id := range []string{"a", "b"} {
		ch := &child{id: id, state: "running", ring: outputRing{next: 100, limit: 10000}}
		for seq := uint64(1); seq < 100; seq++ {
			ch.ring.records = append(ch.ring.records, ringRecord{event: Event{Op: "output", Seq: seq, Data: []byte("x")}})
		}
		sub := s.attachLocked(c, ch, 1)
		sub.ready = true
	}
	c.enqueueLocked(response(9, map[string]bool{"control": true}, nil), nil)
	v, _ := c.nextLocked()
	v.data, err = v.encode()
	if err != nil {
		t.Fatal(err)
	}
	var rep reply
	json.Unmarshal(v.data, &rep)
	if rep.RequestID != 9 {
		t.Fatal("output starved reserved control")
	}
	for i := 0; i < 10; i++ {
		v, ok := c.nextLocked()
		if !ok {
			t.Fatal("missing output")
		}
		v.data, err = v.encode()
		if err != nil {
			t.Fatal(err)
		}
		var e Event
		json.Unmarshal(v.data, &e)
		want := "a"
		if i%2 == 1 {
			want = "b"
		}
		if e.ChildID != want {
			t.Fatalf("turn %d child=%s", i, e.ChildID)
		}
	}
	if len(c.control) != 0 || len(c.subs) != 2 {
		t.Fatal("replay copied into control queue")
	}
}

// Ensure malformed streams don't turn an EOF into a fabricated child result.
func TestLostMutationReplyIsUncertain(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	e := endpoint()
	e.Address = "127.0.0.1:1"
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer serverSide.Close()
		b, _ := encodeFrame(hello{Hello: "ws-holder-go", ProtocolVersion: 1, Kind: "core", ID: e.ID, BinaryHash: e.BinaryHash})
		writeFull(serverSide, b)
		r := bufio.NewReader(serverSide)
		var auth request
		readFrame(r, &auth)
		b, _ = encodeFrame(response(1, struct{}{}, nil))
		writeFull(serverSide, b)
		var req request
		readFrame(r, &req)
	}()
	c, err := Dial(testContext(t), e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) { return clientSide, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.Stdin(testContext(t), e.ID+":1", 1, []byte("once"), false)
	var typed *Error
	if !errors.As(err, &typed) || !typed.Uncertain || typed.PreAdmission {
		t.Fatalf("lost reply=%v", err)
	}
	wstestutil.WaitSignal(t, "transport fixture complete", serverDone)
}

var _ io.Reader = (*bytes.Reader)(nil)
