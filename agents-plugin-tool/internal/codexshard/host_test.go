package codexshard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real pipe backpressure, no real subprocess or inherited environment.
type fakeServer struct {
	h                            *host
	spec                         wsholdergo.SpawnSpec
	launch                       wsholdergo.SpawnSpec
	in                           *io.PipeWriter
	out                          io.ReadCloser
	stderr                       *io.PipeReader
	input                        *io.PipeReader
	reader                       *bufio.Reader
	output, diagnostics          *io.PipeWriter
	log                          bytes.Buffer
	exited                       chan struct{}
	exitOnce                     sync.Once
	starts, waits, kills, closes atomic.Int32
	failClose, failKill          atomic.Bool
}

func newServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{exited: make(chan struct{})}
	f.spec = wsholdergo.SpawnSpec{
		Kind: "worker", Cwd: t.TempDir(),
		Argv: []string{"codex", "app-server", "-c", "thread_unload_delay_secs=0"},
		Env:  []string{"PATH=/bin", "CODEX_HOME=/slot", "ws_mcp_session_TOKEN=private", "WS_HOSTED_session_key=private", "WS_HOSTED_SESSION=private", "pWd=/worktree"},
	}
	f.input, f.in = io.Pipe()
	f.out, f.output = io.Pipe()
	f.stderr, f.diagnostics = io.Pipe()
	f.reader = bufio.NewReader(f.input)
	f.h = New(wsholdergo.StartFunc(func(_ context.Context, s wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		if f.starts.Add(1) != 1 {
			return nil, errors.New("duplicate start")
		}
		f.launch = s
		return f, nil
	}), t.TempDir(), &f.log, "1.2.3").(*host)
	t.Cleanup(func() {
		f.failKill.Store(false)
		f.failClose.Store(false)
		if err := f.h.CloseHost(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *fakeServer) PID() int              { return 271 }
func (f *fakeServer) Stdin() io.WriteCloser { return f.in }
func (f *fakeServer) Stdout() io.ReadCloser { return f.out }
func (f *fakeServer) Stderr() io.ReadCloser { return f.stderr }
func (f *fakeServer) exit()                 { f.exitOnce.Do(func() { close(f.exited) }) }
func (f *fakeServer) Wait() wsholdergo.ExitStatus {
	f.waits.Add(1)
	<-f.exited
	return wsholdergo.ExitStatus{} // even an unexpected zero exit is a failure
}
func (f *fakeServer) SignalTree(sig string) error {
	if sig != "KILL" || f.failKill.Swap(false) {
		return io.ErrUnexpectedEOF
	}
	f.kills.Add(1)
	f.exit()
	return nil // leave the pipes open like a stalled descendant
}
func (f *fakeServer) Close() error {
	f.closes.Add(1)
	if f.failClose.Swap(false) {
		return io.ErrClosedPipe
	}
	return nil
}

func (f *fakeServer) start(t *testing.T, id string) *process {
	t.Helper()
	s := f.spec
	s.ChildID = id
	p, err := f.h.Start(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	return p.(*process)
}

func await[T any](t *testing.T, name string, fn func() T) T {
	t.Helper()
	var result T
	done := make(chan struct{})
	go func() { result = fn(); close(done) }()
	wstestutil.WaitSignal(t, name, done)
	return result
}

func send(t *testing.T, w io.Writer, data string) {
	t.Helper()
	err := await(t, "write frame", func() error {
		_, err := io.WriteString(w, data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func next(t *testing.T, r *bufio.Reader, method string) wire {
	t.Helper()
	line := await(t, "read "+method, func() []byte {
		line, _ := r.ReadBytes('\n')
		return line
	})
	return (routerFixture{t: t}).check(route{line: line}, "", method)
}

func (f *fakeServer) handshake(t *testing.T, children ...*process) []*bufio.Reader {
	t.Helper()
	var readers []*bufio.Reader
	for i, p := range children {
		readers = append(readers, bufio.NewReader(p.Stdout()))
		send(t, p.Stdin(), `{"method":"init`)
		send(t, p.Stdin(), fmt.Sprintf("ialize\",\"id\":%d}\r\n", i))
	}
	init := next(t, f.reader, "initialize")
	if !bytes.Contains(init["params"], []byte("1.2.3")) {
		t.Fatal("missing shard version")
	}
	send(t, f.output, fmt.Sprintf(`{"id":%s,`, init["id"]))
	send(t, f.output, "\"result\":{}}\n")
	next(t, f.reader, "initialized")
	for i, r := range readers {
		if string(next(t, r, "")["id"]) != fmt.Sprint(i) {
			t.Fatal("wrong initialize reply")
		}
		send(t, children[i].Stdin(), `{"method":"initialized"}`+"\n")
	}
	return readers
}

func TestHostConcurrentChildren(t *testing.T) {
	f := newServer(t)
	if f.starts.Load() != 0 {
		t.Fatal("eager launch")
	}
	var children [2]*process
	var wg sync.WaitGroup
	for i := range children {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := f.spec
			s.ChildID = fmt.Sprint(i)
			if i == 0 {
				s.Kind = "lead"
				s.Env = []string{"CODEX_HOME=/slot", "PATH=/bin", "WS_HOSTED_SESSION_ROW=other"}
			}
			p, err := f.h.Start(context.Background(), s)
			if err != nil {
				t.Error(err)
				return
			}
			children[i] = p.(*process)
		}()
	}
	await(t, "concurrent starts", func() bool { wg.Wait(); return true })
	for _, p := range children {
		if p == nil || p.PID() != f.PID() {
			t.Fatal("wrong shared PID")
		}
	}
	if f.starts.Load() != 1 || f.launch.Cwd != f.h.dir || f.launch.Cwd == f.spec.Cwd ||
		!slices.Equal(f.launch.Env, []string{"CODEX_HOME=/slot", "PATH=/bin"}) || !slices.Equal(f.launch.Argv, f.spec.Argv) {
		t.Fatal("shared launch leaked child state or lost account")
	}
	r := f.handshake(t, children[:]...)
	var ids [2]string
	for i, p := range children {
		params := fmt.Sprintf(`{"cwd":"dir%d","config":{"mcp_servers":{"ws":{"http_headers":{"Authorization":"Bearer private%d"}}}}}`, i, i)
		send(t, p.Stdin(), `{"method":"thread/start","params":`+params+`,"id":7}`+"\n")
		req := next(t, f.reader, "thread/start")
		if string(req["params"]) != params {
			t.Fatal("wrong thread cwd or credentials")
		}
		ids[i] = string(req["id"])
	}
	if ids[0] == ids[1] {
		t.Fatal("reused physical ID")
	}
	for _, i := range []int{1, 0} {
		send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"t%d"},"echo":"Bearer private%d"}}`+"\n", ids[i], i, i))
		m := next(t, r[i], "")
		if string(m["id"]) != "7" || !bytes.Contains(m["result"], []byte(fmt.Sprintf("t%d", i))) || bytes.Contains(m["result"], []byte("private")) {
			t.Fatal("reply misrouted or exposed token")
		}
	}
	send(t, f.diagnostics, "Authorization: Bearer private0\nprivate1")
	send(t, f.output, `{"method":"item/commandExecution/requestApproval","id":11,"params":{"threadId":"t0"}}`+"\n")
	next(t, r[0], "item/commandExecution/requestApproval")
	if err := children[0].Stdin().Close(); err != nil {
		t.Fatal(err)
	}
	if m := next(t, f.reader, ""); string(m["id"]) != "11" || string(m["result"]) != `{"decision":"decline"}` {
		t.Fatal("missing auto-decline")
	}
	if string(next(t, f.reader, "thread/unsubscribe")["params"]) != `{"threadId":"t0"}` {
		t.Fatal("unsubscribed wrong child")
	}
	send(t, f.output, `{"method":"account/updated"}`+"\n"+`{"method":"turn/completed","params":{"threadId":"t1"}}`+"\n")
	next(t, r[1], "turn/completed")
	for _, p := range children {
		if err := p.SignalTree("TERM"); err != nil {
			t.Fatal(err)
		}
		if data, err := io.ReadAll(p.Stderr()); err != nil || len(data) != 0 {
			t.Fatal("shared stderr leaked")
		}
	}
	next(t, f.reader, "thread/unsubscribe")
	if f.kills.Load() != 0 {
		t.Fatal("virtual stop killed physical process")
	}
	if err := f.h.CloseHost(); err != nil {
		t.Fatal(err)
	}
	if f.log.Len() == 0 || strings.Contains(f.log.String(), "private") || strings.Contains(f.log.String(), "Authorization") {
		t.Fatal("unsafe or missing shard diagnostics")
	}
}

func TestHostLineLimit(t *testing.T) {
	// Use a small limit and reader to exercise fragment boundaries cheaply.
	const limit = 32
	full := strings.Repeat("a", limit)
	for _, ending := range []string{"\n", "\r\n", ""} {
		r := bufio.NewReaderSize(strings.NewReader(full+ending), 16)
		if line, ok := readHostLine(r, limit); !ok || string(line) != full {
			t.Fatalf("lost full line with ending %q", ending)
		}
		if _, ok := readHostLine(r, limit); ok {
			t.Fatal("expected EOF")
		}
		r = bufio.NewReaderSize(strings.NewReader(full+"x"+ending), 16)
		if _, ok := readHostLine(r, limit); ok {
			t.Fatalf("accepted overlong line with ending %q", ending)
		}
	}
}

func TestHostLargeThreadRead(t *testing.T) {
	f := newServer(t)
	a, b := f.start(t, "a"), f.start(t, "b")
	r := f.handshake(t, a, b)
	for i, p := range []*process{a, b} {
		send(t, p.Stdin(), `{"method":"thread/start","id":1}`+"\n")
		open := next(t, f.reader, "thread/start")
		send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"t%d"}}}`+"\n", open["id"], i))
		next(t, r[i], "")
	}

	send(t, b.Stdin(), `{"method":"turn/start","id":2,"params":{"threadId":"t1"}}`+"\n")
	turn := next(t, f.reader, "turn/start")
	send(t, a.Stdin(), `{"method":"thread/read","id":"wsc/recover/1/2","params":{"threadId":"t0","includeTurns":true}}`+"\n")
	read := next(t, f.reader, "thread/read")
	const payload = 16 << 20
	send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"t0","turns":[{"text":"`, read["id"]))
	send(t, f.output, strings.Repeat("z", payload))
	send(t, f.output, `"}]}}}`+"\r\n")

	// Leave the large reply unread while the sibling finishes its RPC.
	send(t, f.output, `{"method":"turn/completed","params":{"threadId":"t0"}}`+"\n")
	send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"turn":{"id":"sibling"}}}`+"\n", turn["id"]))
	if m := next(t, r[1], ""); string(m["id"]) != "2" || string(m["result"]) != `{"turn":{"id":"sibling"}}` {
		t.Fatal("sibling reply lost or misrouted")
	}
	if m := next(t, r[0], ""); string(m["id"]) != `"wsc/recover/1/2"` || bytes.Count(m["result"], []byte("z")) != payload {
		t.Fatal("large thread/read reply truncated or misrouted")
	}
	next(t, r[0], "turn/completed")
}

func TestHostStalledDiagnostics(t *testing.T) {
	f := newServer(t)
	r, w := io.Pipe()
	t.Cleanup(func() { _ = r.Close() })
	f.h.diagnostics = w
	f.start(t, "a")
	send(t, f.diagnostics, "private")
	if err := await(t, "close while diagnostics stalled", f.h.CloseHost); err == nil || f.closes.Load() != 1 {
		t.Fatal("expected retry after releasing native handles")
	}
	_ = r.Close()
	wstestutil.WaitSignal(t, "diagnostics released", f.h.reported)
	if err := f.h.CloseHost(); err != nil || f.closes.Load() != 1 {
		t.Fatal("repeated native cleanup after diagnostics retry")
	}
}

func TestHostLaunchValidation(t *testing.T) {
	f := newServer(t)
	s := f.spec
	s.ChildID = "other"
	for _, mutate := range []func(*wsholdergo.SpawnSpec){
		func(s *wsholdergo.SpawnSpec) { s.Env = nil },
		func(s *wsholdergo.SpawnSpec) { s.Env = []string{"CODEX_HOME=a", "CODEX_HOME=b"} },
		func(s *wsholdergo.SpawnSpec) { s.Env = []string{"GODEBUG=http2debug=2"} },
		func(s *wsholdergo.SpawnSpec) { s.Env = []string{"RUST_LOG=trace"} },
		func(s *wsholdergo.SpawnSpec) { s.HTTP2Capture = &wsholdergo.HTTP2Capture{} },
		func(s *wsholdergo.SpawnSpec) { s.Argv = []string{"codex", "app-server"} },
		func(s *wsholdergo.SpawnSpec) { s.Mode = "pty" },
	} {
		bad := s
		mutate(&bad)
		if _, err := f.h.Start(context.Background(), bad); err == nil {
			t.Fatal("accepted invalid launch")
		}
	}
	if f.starts.Load() != 0 {
		t.Fatal("invalid launch started a process")
	}
	f.start(t, "first")
	other := s
	other.Env = []string{"CODEX_HOME=/other", "PATH=/bin"}
	if _, err := f.h.Start(context.Background(), other); err == nil {
		t.Fatal("mixed accounts")
	}
	s.Argv = slices.Clone(s.Argv)
	s.Argv[0] = "other"
	if _, err := f.h.Start(context.Background(), s); err == nil {
		t.Fatal("mixed binaries")
	}
}

// Hold a complete frame in the physical reader after it leaves the pipe.
type gatedStdout struct {
	io.ReadCloser
	buffered, release chan struct{}
}

func (r *gatedStdout) Read(dst []byte) (int, error) {
	n, err := r.ReadCloser.Read(dst)
	if bytes.Contains(dst[:n], []byte("turn/completed")) {
		close(r.buffered)
		<-r.release
	}
	return n, err
}

func TestHostDrainsBufferedCompletion(t *testing.T) {
	for _, first := range []string{"wait", "stdin"} {
		t.Run(first, func(t *testing.T) {
			f := newServer(t)
			gate := &gatedStdout{f.out, make(chan struct{}), make(chan struct{})}
			f.out = gate
			release := sync.OnceFunc(func() { close(gate.release) })
			t.Cleanup(release)
			draining := make(chan struct{})
			f.h.SetDrain(func() { close(draining) })
			a, b := f.start(t, "a"), f.start(t, "b")
			r := f.handshake(t, a, b)
			send(t, a.Stdin(), `{"method":"thread/start","id":1}`+"\n")
			open := next(t, f.reader, "thread/start")
			send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"A"}}}`+"\n", open["id"]))
			next(t, r[0], "")

			// Leave a physical write in flight so EPIPE can race Wait.
			send(t, b.Stdin(), `{"method":"model/list","id":2}`+"\n")
			if err := await(t, "physical write started", func() error {
				_, err := f.input.Read(make([]byte, 1))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			send(t, f.output, `{"method":"turn/completed","params":{"threadId":"A"}}`+"\n")
			wstestutil.WaitSignal(t, "completion buffered", gate.buffered)
			_ = f.output.Close()
			wantReason := "host_exited"
			if first == "wait" {
				f.exit()
			} else {
				wantReason = "host_stdin_failed"
				_ = f.input.Close()
			}
			wstestutil.WaitSignal(t, "drain requested before stdout EOF", draining)
			_ = f.input.Close()
			wstestutil.WaitSignal(t, "stdin failure handled", f.h.written)
			s := f.spec
			s.ChildID = "late"
			if _, err := f.h.Start(context.Background(), s); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("late admission = %v", err)
			}
			if _, err := io.WriteString(a.Stdin(), "x"); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("late input = %v", err)
			}

			closed := make(chan struct{})
			var closeErr error
			go func() { closeErr = f.h.CloseHost(); close(closed) }()
			wstestutil.Wait(t, "concurrent CloseHost joining failure", func() (bool, string) {
				f.h.mu.Lock()
				defer f.h.mu.Unlock()
				return f.h.cleaning != nil, "cleanup has not started"
			})
			for _, p := range []*process{a, b} {
				select {
				case <-p.done:
					t.Fatal("exit published before buffered completion")
				default:
				}
			}
			release()
			for _, p := range []*process{a, b} {
				if exit := await(t, "failed virtual exit", p.Wait); exit.Code != -1 || exit.Reason != wantReason {
					t.Fatalf("exit = %+v, want failure %s", exit, wantReason)
				}
			}
			next(t, r[0], "turn/completed")
			for _, reader := range r {
				if err := await(t, "virtual EOF", func() error { _, err := reader.ReadByte(); return err }); err != io.EOF {
					t.Fatalf("unexpected trailing output or missing EOF: %v", err)
				}
			}
			wstestutil.WaitSignal(t, "host joined", closed)
			if closeErr != nil || f.waits.Load() != 1 || f.kills.Load() != 1 || f.closes.Load() != 1 {
				t.Fatalf("expected one shared cleanup, CloseHost = %v", closeErr)
			}
		})
	}
}

func TestHostFailureOrdering(t *testing.T) {
	for _, failure := range []string{"exit", "protocol", "stdout", "stdin"} {
		t.Run(failure, func(t *testing.T) {
			f := newServer(t)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			f.h.SetDrain(func() { close(entered); <-release })
			a, b := f.start(t, "a"), f.start(t, "b")
			switch failure {
			case "exit":
				f.exit()
			case "protocol":
				send(t, f.output, "{bad\n")
			case "stdout":
				_ = f.output.Close()
			case "stdin":
				_ = f.input.Close()
				send(t, a.Stdin(), `{"method":"initialize","id":0}`+"\n")
			}
			wstestutil.WaitSignal(t, "drain entered", entered)
			_ = a.SignalTree("KILL")
			_ = b.Stdin().Close()
			for _, p := range []*process{a, b} {
				select {
				case <-p.done:
					t.Fatal("exit visible during drain")
				default:
				}
			}
			unblock()
			for _, p := range []*process{a, b} {
				if exit := await(t, "failed virtual exit", p.Wait); exit.Code == 0 || exit.Reason == "" {
					t.Fatal("silent success on shared host failure")
				}
			}
			s := f.spec
			s.ChildID = "next"
			if _, err := f.h.Start(context.Background(), s); err == nil || f.starts.Load() != 1 {
				t.Fatal("restarted failed generation")
			}
			if err := f.h.CloseHost(); err != nil || f.waits.Load() != 1 || f.kills.Load() != 1 || f.closes.Load() != 1 {
				t.Fatal("shared process not joined exactly once")
			}
		})
	}
}
