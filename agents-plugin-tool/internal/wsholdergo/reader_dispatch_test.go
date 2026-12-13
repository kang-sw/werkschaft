package wsholdergo

import (
	"bufio"
	"fmt"
	"net"
	"reflect"
	"runtime"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// No OS process is needed: these tests exercise transport admission and the
// ordered dispatch boundary, with real stdin queues and ownership checks.
type dispatchProcess struct{ Process }

func (*dispatchProcess) SignalTree(string) error { return nil }

// routedSignal is a signal name the Core (pipe) holder admits on this host.
// Windows pipe children support KILL only: Service.signal validates the name
// through signalInput/platformSignal (process_windows.go) before any
// ownership or queueing work, so INT would be refused before reaching the
// path under test. Fixture processes never act on the name.
func routedSignal() string {
	if runtime.GOOS == "windows" {
		return "KILL"
	}
	return "INT"
}

type readerFixture struct {
	s      *Service
	c      *serverConn
	wire   net.Conn
	reader *bufio.Reader
}

func newReaderFixture(t *testing.T, limit int, hook func(request)) *readerFixture {
	t.Helper()
	s, err := NewService(Options{Endpoint: endpoint(), Limits: Limits{PendingCalls: limit}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	c := newServerConn(s, a)
	c.beforeDispatch = hook
	for _, id := range []string{"a", "b"} {
		ch := &child{id: id, state: "running", proc: &dispatchProcess{}, inputWake: make(chan struct{}, 1), ring: outputRing{next: 1, limit: 1024}}
		s.children[id] = ch
		s.attachLocked(c, ch, 1) // Not activated until an explicit attach reply.
	}
	s.connections[c] = true
	f := &readerFixture{s: s, c: c, wire: b, reader: bufio.NewReader(b)}
	b.SetDeadline(wstestutil.Deadline(t, 0))
	go c.run()
	t.Cleanup(func() {
		b.Close()
		wstestutil.WaitSignal(t, "reader and workers joined", c.done)
	})
	var h hello
	if err := readFrame(f.reader, &h); err != nil {
		t.Fatal(err)
	}
	f.write(t, request{Op: "auth", RequestID: 100, ProtocolVersion: 1, Authorization: "Bearer " + s.Endpoint().Token})
	f.reply(t, 100, true)
	return f
}

func (f *readerFixture) write(t *testing.T, r request) {
	t.Helper()
	b, err := encodeFrame(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFull(f.wire, b); err != nil {
		t.Fatal(err)
	}
}

func (f *readerFixture) reply(t *testing.T, id uint64, ok bool) reply {
	t.Helper()
	for {
		var r reply
		if err := readFrame(f.reader, &r); err != nil {
			t.Fatal(err)
		}
		if r.RequestID == 0 {
			continue
		} // attachment replay events
		if r.RequestID != id || r.OK != ok {
			t.Fatalf("want reply %d ok=%v, got %+v", id, ok, r)
		}
		return r
	}
}

func TestReaderSlowDispatchDoesNotBlockLaterFrames(t *testing.T) {
	for _, op := range []string{"capture_note", "resize", "signal"} {
		t.Run(op, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			f := newReaderFixture(t, 8, func(r request) {
				if r.RequestID == 1 {
					close(entered)
					<-release
				}
			})
			// Registered after fixture cleanup so even a failed assertion releases
			// the handler before the fixture joins run().
			t.Cleanup(unblock)
			f.write(t, request{Op: op, RequestID: 1, ChildID: "a", AttachmentEpoch: 1, Text: "note", Signal: routedSignal(), Rows: 24, Cols: 80})
			wstestutil.WaitSignal(t, "slow handler entered", entered)
			f.write(t, request{Op: "status", RequestID: 2, ChildID: "b"})
			f.reply(t, 2, true)
			f.write(t, request{Op: "stdin", RequestID: 3, ChildID: "b", AttachmentEpoch: 1, Data: []byte("input")})
			f.reply(t, 3, true)
			f.write(t, request{Op: "attach", RequestID: 4, ChildID: "b"})
			f.reply(t, 4, true)
			unblock()
			f.reply(t, 1, op != "resize") // Core resize refusal still follows normal reply delivery.
		})
	}
}

func TestReaderInputSignalFIFO(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var mu sync.Mutex
	var applied []uint64
	f := newReaderFixture(t, 8, func(r request) {
		if r.ChildID != "a" || (r.Op != "stdin" && r.Op != "signal") {
			return
		}
		mu.Lock()
		applied = append(applied, r.RequestID)
		mu.Unlock()
		if r.RequestID == 1 {
			close(entered)
			<-release
		}
	})
	t.Cleanup(unblock)
	f.write(t, request{Op: "stdin", RequestID: 1, ChildID: "a", AttachmentEpoch: 1, Data: []byte("a")})
	wstestutil.WaitSignal(t, "first stdin held", entered)
	f.write(t, request{Op: "signal", RequestID: 2, ChildID: "a", AttachmentEpoch: 1, Signal: routedSignal()})
	f.write(t, request{Op: "stdin", RequestID: 3, ChildID: "a", AttachmentEpoch: 1, Data: []byte("b")})
	f.write(t, request{Op: "status", RequestID: 4, ChildID: "b"})
	f.reply(t, 4, true) // Reader has processed every preceding frame.
	f.s.mu.Lock()
	queued := len(f.c.inputQueues["a"])
	f.s.mu.Unlock()
	mu.Lock()
	before := append([]uint64(nil), applied...)
	mu.Unlock()
	if queued != 3 || !reflect.DeepEqual(before, []uint64{1}) {
		t.Fatalf("queue=%d applied=%v", queued, before)
	}
	unblock()
	for _, id := range []uint64{1, 2, 3} {
		f.reply(t, id, true)
	}
	mu.Lock()
	got := append([]uint64(nil), applied...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []uint64{1, 2, 3}) {
		t.Fatalf("dispatch order=%v", got)
	}
	wstestutil.Wait(t, "idle FIFO drain exits", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(f.c.inputQueues) == 0 && len(f.c.slots) == 0, fmt.Sprint(len(f.c.inputQueues))
	})
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	input := f.s.children["a"].input
	if len(input) != 2 || string(input[0].data) != "a" || string(input[1].data) != "b" {
		t.Fatalf("input=%v", input)
	}
}

func TestReaderCloseJoinsQueuedInput(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var mu sync.Mutex
	var dispatched []uint64
	f := newReaderFixture(t, 8, func(r request) {
		if r.Op != "stdin" && r.Op != "signal" {
			return
		}
		mu.Lock()
		dispatched = append(dispatched, r.RequestID)
		mu.Unlock()
		if r.RequestID == 1 {
			close(entered)
			<-release
		}
	})
	t.Cleanup(unblock)
	f.write(t, request{Op: "stdin", RequestID: 1, ChildID: "a", AttachmentEpoch: 1, Data: []byte("a")})
	wstestutil.WaitSignal(t, "stdin held before close", entered)
	f.write(t, request{Op: "attach", RequestID: 2, ChildID: "a"})
	f.write(t, request{Op: "stop", RequestID: 3, ChildID: "a", AttachmentEpoch: 1})
	f.write(t, request{Op: "status", RequestID: 4, ChildID: "b"})
	f.reply(t, 4, true)
	f.wire.Close()
	wstestutil.WaitSignal(t, "connection closed", f.c.stop)
	select {
	case <-f.c.done:
		t.Fatal("run returned before joining handler")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "run joins all queued work", f.c.done)
	mu.Lock()
	got := append([]uint64(nil), dispatched...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []uint64{1}) {
		t.Fatalf("dispatched after close=%v", got)
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if len(f.c.inflight) != 0 || len(f.c.inputQueues) != 0 || len(f.c.slots) != 0 {
		t.Fatalf("leaked requests: inflight=%d queues=%d slots=%d", len(f.c.inflight), len(f.c.inputQueues), len(f.c.slots))
	}
}

func TestReaderInputQueueSharesPendingLimit(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newReaderFixture(t, 3, func(r request) {
		if r.RequestID == 1 {
			close(entered)
			<-release
		}
	})
	t.Cleanup(unblock)
	f.write(t, request{Op: "stdin", RequestID: 1, ChildID: "a", AttachmentEpoch: 1})
	wstestutil.WaitSignal(t, "head held", entered)
	f.write(t, request{Op: "signal", RequestID: 2, ChildID: "a", AttachmentEpoch: 1, Signal: routedSignal()})
	f.write(t, request{Op: "stdin", RequestID: 3, ChildID: "a", AttachmentEpoch: 1})
	f.write(t, request{Op: "status", RequestID: 4, ChildID: "b"})
	code(t, f.reply(t, 4, false).Error, "capacity")
	f.write(t, request{Op: "status", RequestID: 2, ChildID: "b"})
	code(t, f.reply(t, 2, false).Error, "request_id")
	unblock()
	for _, id := range []uint64{1, 2, 3} {
		f.reply(t, id, true)
	}
}

// The status reply is a reader barrier: all earlier frames have been admitted,
// while the first input handler remains parked outside Service.mu.
func testReaderInputBeforeChange(t *testing.T, input, change string) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var f *readerFixture
	f = newReaderFixture(t, 8, func(r request) {
		if r.RequestID == 1 {
			close(entered)
			<-release
		}
		if r.RequestID == 2 && change == "stop" {
			f.s.mu.Lock()
			// Assert the accepted input is present before liveness changes.
			if len(f.s.children["a"].input) != 1 {
				t.Error("stop overtook stdin")
			}
			// A terminal fixture avoids launching OS cleanup work.
			f.s.children["a"].state = "exited"
			f.s.mu.Unlock()
		}
	})
	t.Cleanup(unblock)
	f.write(t, request{Op: input, RequestID: 1, ChildID: "a", AttachmentEpoch: 1, Data: []byte("ordered"), Signal: routedSignal()})
	wstestutil.WaitSignal(t, "input parked", entered)
	f.write(t, request{Op: change, RequestID: 2, ChildID: "a", AttachmentEpoch: 1})
	f.write(t, request{Op: "status", RequestID: 3, ChildID: "b"})
	f.reply(t, 3, true)
	f.s.mu.Lock()
	queued, epoch := len(f.c.inputQueues["a"]), f.s.children["a"].epoch
	f.s.mu.Unlock()
	if queued != 2 || epoch != 1 {
		t.Fatalf("queued=%d epoch=%d", queued, epoch)
	}
	// Both attachment and input on another child remain independent.
	f.write(t, request{Op: "attach", RequestID: 4, ChildID: "b"})
	f.reply(t, 4, true)
	f.write(t, request{Op: "stdin", RequestID: 5, ChildID: "b", AttachmentEpoch: 2, Data: []byte("other")})
	f.reply(t, 5, true)
	unblock()
	r := f.reply(t, 1, true)
	if input == "stdin" && string(r.Result) != `{"accepted_bytes":7}` {
		t.Fatalf("stdin result=%s", r.Result)
	}
	f.reply(t, 2, true)
	if input == "stdin" {
		f.s.mu.Lock()
		data := string(f.s.children["a"].input[0].data)
		f.s.mu.Unlock()
		if data != "ordered" {
			t.Fatalf("input=%q", data)
		}
	}
}

func TestReaderStdinBeforeAttach(t *testing.T)  { testReaderInputBeforeChange(t, "stdin", "attach") }
func TestReaderSignalBeforeAttach(t *testing.T) { testReaderInputBeforeChange(t, "signal", "attach") }
func TestReaderStdinBeforeStop(t *testing.T)    { testReaderInputBeforeChange(t, "stdin", "stop") }
func TestReaderStdinBeforeReplay(t *testing.T)  { testReaderInputBeforeChange(t, "stdin", "replay") }
