package pishard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Synchronous pipes let the test withhold reads, delimit partial writes,
// and acknowledge a close independently of the native process lifetime.
type muxFixture struct {
	host                          *Host
	launch                        wsholdergo.SpawnSpec
	diag                          bytes.Buffer
	stdin, stdout, stderr         net.Conn
	input, output, diagnostics    net.Conn
	frames                        *json.Decoder
	exited                        chan struct{}
	finish                        sync.Once
	waits, kills, closes          atomic.Int32
	failKill, failClose, holdKill atomic.Bool
}

func newMux(t *testing.T) *muxFixture {
	t.Helper()
	f := &muxFixture{exited: make(chan struct{})}
	f.stdin, f.input = net.Pipe()
	f.stdout, f.output = net.Pipe()
	f.stderr, f.diagnostics = net.Pipe()
	for _, c := range []net.Conn{f.input, f.output, f.diagnostics} {
		if err := c.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
			t.Fatal(err)
		}
	}
	f.frames = json.NewDecoder(f.input)
	f.host = New(wsholdergo.StartFunc(func(_ context.Context, s wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		if f.launch.Argv != nil {
			return nil, errors.New("unexpected second native launch")
		}
		f.launch = s
		return f, nil
	}), wstestutil.CanonicalTempDir(t), &f.diag).(*Host)
	t.Cleanup(func() {
		f.failKill.Store(false)
		f.failClose.Store(false)
		f.end()
		if err := f.host.CloseHost(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *muxFixture) PID() int              { return 741 }
func (f *muxFixture) Stdin() io.WriteCloser { return f.stdin }
func (f *muxFixture) Stdout() io.ReadCloser { return f.stdout }
func (f *muxFixture) Stderr() io.ReadCloser { return f.stderr }
func (f *muxFixture) Wait() wsholdergo.ExitStatus {
	f.waits.Add(1)
	<-f.exited
	return wsholdergo.ExitStatus{Code: 1}
}
func (f *muxFixture) end() {
	f.finish.Do(func() {
		close(f.exited)
		f.input.Close()
		f.output.Close()
		f.diagnostics.Close()
	})
}
func (f *muxFixture) SignalTree(signal string) error {
	f.kills.Add(1)
	if signal != "KILL" || f.failKill.Load() {
		return errors.New("kill failed")
	}
	if !f.holdKill.Load() {
		f.end()
	}
	return nil
}
func (f *muxFixture) Close() error {
	f.closes.Add(1)
	if f.failClose.Load() {
		return errors.New("close failed")
	}
	return nil
}

func (f *muxFixture) spec(id string) wsholdergo.SpawnSpec {
	dir := f.host.neutralDir
	return wsholdergo.SpawnSpec{
		ChildID: id, Kind: "lead", Mode: "pipe", Cwd: filepath.Join(dir, id),
		Argv: []string{"runtime", filepath.Join(dir, "pi-mux-host.mjs"), "--mux"},
		Env:  []string{"PI_CODING_AGENT_DIR=" + filepath.Join(dir, "slot"), "ELECTRON_RUN_AS_NODE=1"},
	}
}

func (f *muxFixture) start(t *testing.T, id string) *virtualProcess {
	t.Helper()
	p, err := f.host.Start(context.Background(), f.spec(id))
	if err != nil {
		t.Fatal(err)
	}
	if p.PID() != f.PID() {
		t.Fatal("virtual PID differs from host")
	}
	return p.(*virtualProcess)
}

func writeMux(t *testing.T, w io.Writer, data string) {
	t.Helper()
	if n, err := io.WriteString(w, data); err != nil || n != len(data) {
		t.Fatalf("write %d of %d: %v", n, len(data), err)
	}
}

func (f *muxFixture) expect(t *testing.T, id, stream, line string) {
	t.Helper()
	var got map[string]string
	if err := f.frames.Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"vchild": id, "stream": stream}
	if stream != "close" {
		want["line"] = line
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected envelope for %s %s", id, stream)
	}
}

func muxExit(t *testing.T, p *virtualProcess) wsholdergo.ExitStatus {
	t.Helper()
	wstestutil.WaitSignal(t, "virtual exit "+p.id, p.done)
	return p.Wait()
}

func TestMuxPrivateOpenAndInterleavedStreams(t *testing.T) {
	f := newMux(t)
	s := f.spec("a")
	s.Env = append(s.Env, "PWD=private", "oLdPwD=private", "WS_HOSTED_SESSION=private", "WS_HOSTED_SESSION_ROW=private", "ws_mcp_token=private", "PI_OFFLINE=1", "CODEX_HOME=private")
	s.Session = json.RawMessage(`{"session":"private"}`)
	s.Input = []byte("private")
	a, err := f.host.Start(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	want := f.spec("a")
	want.Cwd, want.Kind, want.ChildID = f.host.neutralDir, "worker", ""
	want.Env[0], want.Env[1] = want.Env[1], want.Env[0]
	if !reflect.DeepEqual(f.launch, want) || a.PID() != f.PID() {
		t.Fatal("native launch must contain only shared argv, scrubbed environment and neutral cwd")
	}
	b := f.start(t, "b")
	for _, change := range []func(*wsholdergo.SpawnSpec){
		func(s *wsholdergo.SpawnSpec) { s.Env = nil },
		func(s *wsholdergo.SpawnSpec) { s.Env[0] = "PI_CODING_AGENT_DIR=relative" },
		func(s *wsholdergo.SpawnSpec) { s.Env[0] += "-other" },
		func(s *wsholdergo.SpawnSpec) { s.Env = append(s.Env, s.Env[0]) },
		func(s *wsholdergo.SpawnSpec) { s.Env = append(s.Env, "CUSTOM=different") },
		func(s *wsholdergo.SpawnSpec) { s.Argv[1] += ".other" },
		func(s *wsholdergo.SpawnSpec) { s.ChildID = "b" },
	} {
		spec := f.spec("c")
		change(&spec)
		if _, err := f.host.Start(context.Background(), spec); err == nil {
			t.Fatal("accepted invalid or conflicting profile or identity")
		}
	}

	// Split a multibyte character and CRLF, then batch the next two
	// requests with the last byte. No SDK response gates get_state.
	open := `{ "type":"open", "mcp":{"token":"private-π"} }`
	state := `{"type":"get_state"}`
	i := strings.Index(open, "π") + 1
	writeMux(t, a.Stdin(), open[:i])
	writeMux(t, b.Stdin(), "opaque open\n")
	f.expect(t, "b", "open", "opaque open")
	writeMux(t, a.Stdin(), open[i:]+"\r")
	writeMux(t, a.Stdin(), "\n"+state+"\nnot JSON\n")
	f.expect(t, "a", "open", open)
	f.expect(t, "a", "stdin", state)
	f.expect(t, "a", "stdin", "not JSON")
	writeMux(t, b.Stdin(), state+"\n")
	f.expect(t, "b", "stdin", state)
	writeMux(t, f.diagnostics, open+"\n")
	writeMux(t, f.output, `{"vchild":"a","stream":"stdout","line":"a1"}
{"vchild":"b","stream":"stderr","line":"b-error"}
{"vchild":"a","stream":"stderr","line":"a-error"}
{"vchild":"b","stream":"stdout","line":"b1"}
{"vchild":"a","stream":"stdout","line":"a2"}
{"vchild":"a","stream":"exit","code":17}
{"vchild":"a","stream":"stdout","line":"late"}
{"vchild":"b","stream":"exit","code":0}
`)
	if muxExit(t, a.(*virtualProcess)).Code != 17 || muxExit(t, b).Code != 0 {
		t.Fatal("wrong virtual exit codes")
	}
	for r, want := range map[io.Reader]string{a.Stdout(): "a1\na2\n", a.Stderr(): "a-error\n", b.Stdout(): "b1\n", b.Stderr(): "b-error\n"} {
		if data, err := io.ReadAll(r); err != nil || string(data) != want {
			t.Fatalf("unexpected post-exit output, want %q, err=%v", want, err)
		}
	}
	if _, err := f.host.Start(context.Background(), f.spec("a")); err == nil {
		t.Fatal("retired child id reused")
	}
	if err := f.host.CloseHost(); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(f.diag.Bytes(), []byte("private")) {
		t.Fatal("unstructured diagnostics exposed private open")
	}
}

func TestMuxSlowReaderOnlyClosesOverflowingChild(t *testing.T) {
	f := newMux(t)
	slow := f.start(t, "slow")
	peer := f.start(t, "peer")
	for _, p := range []*virtualProcess{slow, peer} {
		writeMux(t, p.Stdin(), "open\n")
		f.expect(t, p.id, "open", "open")
	}
	line := `{"vchild":"slow","stream":"stdout","line":"x"}` + "\n"
	writeMux(t, f.output, strings.Repeat(line, maxOutputs+1))
	f.expect(t, "slow", "close", "")
	writeMux(t, f.output, `{"vchild":"peer","stream":"stdout","line":"alive"}
{"vchild":"slow","stream":"exit","code":0}
`)
	if got := muxExit(t, slow); got.Reason != "output_overflow" {
		t.Fatalf("overflow exit=%+v", got)
	}
	if data, err := io.ReadAll(slow.Stdout()); err != nil || string(data) != strings.Repeat("x\n", maxOutputs) {
		t.Fatal("overflow lost retained output or exceeded bound")
	}
	if err := peer.Stdin().Close(); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "peer", "close", "")
	writeMux(t, f.output, `{"vchild":"peer","stream":"exit","code":0}`+"\n")
	if got := muxExit(t, peer); got.Code != 0 || f.kills.Load() != 0 {
		t.Fatalf("sibling exit=%+v", got)
	}
	if data, err := io.ReadAll(peer.Stdout()); err != nil || string(data) != "alive\n" {
		t.Fatal("sibling stalled")
	}
}

func requireMuxPending(t *testing.T, p *virtualProcess) {
	t.Helper()
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	if p.host.children[p.id] != p {
		t.Fatalf("lost pending child %s", p.id)
	}
	select {
	case <-p.done:
		t.Fatalf("%s exited without confirmation", p.id)
	default:
	}
}

func TestMuxBlockedInputClose(t *testing.T) {
	f := newMux(t)
	p := f.start(t, "a")
	peer := f.start(t, "b")
	// The physical writer can take only the open until we read its pipe.
	done := make(chan struct{})
	var n int
	var err error
	go func() {
		defer close(done)
		n, err = p.Stdin().Write([]byte("open\n" + strings.Repeat("x\n", maxInputs+1)))
	}()
	t.Cleanup(func() {
		f.end()
		wstestutil.WaitSignal(t, "blocked writer joined", done)
	})
	wstestutil.Wait(t, "physical write blocked with full virtual queue", func() (bool, string) {
		f.host.mu.Lock()
		defer f.host.mu.Unlock()
		return p.sent && len(p.input) == maxInputs, fmt.Sprintf("sent=%t queued=%d", p.sent, len(p.input))
	})
	local := f.start(t, "local")
	writeMux(t, local.Stdin(), "never sent\n")
	if err := local.Close(); err != nil || muxExit(t, local).Code != 0 {
		t.Fatalf("cancel queued open: %v", err)
	}
	during := f.start(t, "during-drain")
	writeMux(t, during.Stdin(), "also never sent\n")
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f.host.SetDrain(func() { close(entered); <-release })
	writeMux(t, peer.Stdin(), "second\n")
	if p.Close() == nil {
		t.Fatal("close succeeded before delivery")
	}
	wstestutil.WaitSignal(t, "close interrupts blocked writer", done)
	if n != len("open\n")+maxInputs*2 || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("blocked write=%d err=%v", n, err)
	}
	wstestutil.WaitSignal(t, "undelivered close fenced admission", entered)
	canceled := make(chan struct{})
	var closeErr error
	go func() {
		closeErr = during.Close()
		close(canceled)
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "local close joined", canceled) })
	wstestutil.WaitSignal(t, "unsent cancellation independent of drain callback", canceled)
	if closeErr == nil {
		t.Fatal("local close completed before drain")
	}
	select {
	case <-during.done:
		t.Fatal("local exit bypassed drain")
	default:
	}
	unblock()
	if got := muxExit(t, during); got.Code != 0 {
		t.Fatalf("unsent cancellation exit=%+v", got)
	}
	if p.Close() == nil {
		t.Fatal("close succeeded after expiry without disposal")
	}
	requireMuxPending(t, p)
	f.expect(t, "a", "open", "open")
	f.expect(t, "a", "close", "")
	f.expect(t, "b", "open", "second")
	writeMux(t, f.output, `{"vchild":"a","stream":"exit","code":0}`+"\n")
	if got := muxExit(t, p); got.Code != 0 || f.kills.Load() != 0 {
		t.Fatalf("close exit=%+v", got)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("close after confirmed disposal: %v", err)
	}
}

func TestMuxOverdueTeardown(t *testing.T) {
	for _, scenario := range []string{"alone", "last-peer-exits", "all-overdue"} {
		t.Run(scenario, func(t *testing.T) {
			f := newMux(t)
			var drains atomic.Int32
			f.host.SetDrain(func() { drains.Add(1) })
			f.holdKill.Store(true)
			a := f.start(t, "a")
			writeMux(t, a.Stdin(), "open\n")
			f.expect(t, "a", "open", "open")
			var b *virtualProcess
			if scenario != "alone" {
				b = f.start(t, "b")
				writeMux(t, b.Stdin(), "open\n")
				f.expect(t, "b", "open", "open")
			}
			expire := func(p *virtualProcess) {
				t.Helper()
				if err := p.Stdin().Close(); err != nil {
					t.Fatal(err)
				}
				f.expect(t, p.id, "close", "")
				p.closeExpired()
				requireMuxPending(t, p)
			}
			expire(a)
			switch scenario {
			case "last-peer-exits":
				writeMux(t, b.Stdin(), "still here\n")
				f.expect(t, "b", "stdin", "still here")
				writeMux(t, f.output, `{"vchild":"b","stream":"exit","code":0}`+"\n")
				if got := muxExit(t, b); got.Code != 0 {
					t.Fatalf("peer exit=%+v", got)
				}
			case "all-overdue":
				expire(b)
			}
			wstestutil.WaitSignal(t, "physical kill accepted", f.host.killDone)
			if drains.Load() != 1 || f.kills.Load() != 1 || a.Close() == nil {
				t.Fatalf("before native exit: drains=%d kills=%d", drains.Load(), f.kills.Load())
			}
			requireMuxPending(t, a)
			f.end()
			if got := muxExit(t, a); got.Reason != "host_exited" {
				t.Fatalf("unconfirmed child exit=%+v", got)
			}
			if scenario == "all-overdue" {
				if got := muxExit(t, b); got.Reason != "host_exited" {
					t.Fatalf("second overdue exit=%+v", got)
				}
			}
		})
	}
}

func TestMuxFailedSignalRetriesWithoutClient(t *testing.T) {
	f := newMux(t)
	f.failKill.Store(true)
	p := f.start(t, "a")
	writeMux(t, p.Stdin(), "open\n")
	f.expect(t, "a", "open", "open")
	if err := p.SignalTree("KILL"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "a", "close", "")
	p.closeExpired()
	wstestutil.WaitSignal(t, "first signal failed", f.host.killDone)
	requireMuxPending(t, p)
	f.failKill.Store(false)
	if got := muxExit(t, p); got.Reason != "host_exited" || f.kills.Load() < 2 || f.waits.Load() != 1 {
		t.Fatalf("exit=%+v kills=%d waits=%d", got, f.kills.Load(), f.waits.Load())
	}
}

func TestMuxFailureDrainsBeforeExitsAndRetriesCleanup(t *testing.T) {
	for _, failure := range []string{"root", "eof", "malformed", "unknown"} {
		t.Run(failure, func(t *testing.T) {
			f := newMux(t)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			f.host.SetDrain(func() { close(entered); <-release })
			a, b := f.start(t, "a"), f.start(t, "b")
			f.failKill.Store(true)
			switch failure {
			case "root":
				f.end()
			case "eof":
				f.output.Close()
			case "malformed":
				writeMux(t, f.output, "private-invalid-frame\n")
			case "unknown":
				writeMux(t, f.output, `{"vchild":"unknown","stream":"exit","code":0}`+"\n")
			}
			wstestutil.WaitSignal(t, "drain entered", entered)
			if _, err := f.host.Start(context.Background(), f.spec("new")); err == nil {
				t.Fatal("admitted child during drain")
			}
			if err := b.SignalTree("KILL"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-a.done:
				t.Fatal("exit before drain returned")
			case <-b.done:
				t.Fatal("signal bypassed drain")
			default:
			}
			unblock()
			if f.host.CloseHost() == nil || f.closes.Load() != 0 {
				t.Fatal("lost ownership on failed kill")
			}
			if failure != "root" {
				requireMuxPending(t, a)
				requireMuxPending(t, b)
				if a.Close() == nil {
					t.Fatal("virtual Close succeeded while the host was still alive")
				}
				f.failKill.Store(false)
				if err := b.SignalTree("KILL"); err != nil {
					t.Fatal(err)
				}
			}
			for _, p := range []*virtualProcess{a, b} {
				if got := muxExit(t, p); got.Reason != "host_exited" || got.Code != -1 {
					t.Fatalf("exit=%+v", got)
				}
			}
			f.failKill.Store(false)
			f.failClose.Store(true)
			if f.host.CloseHost() == nil {
				t.Fatal("lost failed close")
			}
			f.failClose.Store(false)
			for i := 0; i < 2; i++ {
				if err := f.host.CloseHost(); err != nil {
					t.Fatal(err)
				}
			}
			if f.waits.Load() != 1 || f.closes.Load() != 2 {
				t.Fatalf("waits=%d closes=%d", f.waits.Load(), f.closes.Load())
			}
			if bytes.Contains(f.diag.Bytes(), []byte("private")) {
				t.Fatal("malformed frame leaked")
			}
		})
	}
}

func TestMuxFrameValidation(t *testing.T) {
	for _, raw := range []string{
		`{"vchild":"a","vchild":"b","stream":"stdout","line":"x"}`,
		`{"vchild":"a","stream":"stdout","stream":"stderr","line":"x"}`,
		`{"vchild":"a","stream":"stdout","line":"x\ny"}`,
		`{"vchild":"a","stream":"stderr","line":null}`,
		`{"vchild":"a","stream":"stdout","code":1}`,
		`{"vchild":"a","stream":"exit","line":"x","code":1}`,
		`{"vchild":"a","stream":"exit","code":0.5}`,
		`{"vchild":"a","stream":"exit"}`,
		`{"vchild":"a","stream":"exit","code":0}{}`,
		`{"vchild":"a","stream":"open","line":"private"}`,
		`{"vchild":"","stream":"stdout","line":"x"}`,
	} {
		if _, ok := decodeOutput([]byte(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, ok := readOutput(bufio.NewReader(strings.NewReader(`{"vchild":"a","stream":"exit","code":0}`))); ok {
		t.Fatal("accepted truncated transport")
	}
	// An exactly full inner line still fits after JSON escaping.
	const limit = 16 << 20
	raw := `{"vchild":"a","stream":"stdout","line":"` + strings.Repeat("x", limit-1) + `\u003c"}` + "\n"
	if frame, ok := readOutput(bufio.NewReader(strings.NewReader(raw))); !ok || len(frame.line) != limit || frame.line[limit-1] != '<' {
		t.Fatal("rejected escaped 16 MiB line")
	}
	if _, ok := decodeOutput([]byte(`{"vchild":"a","stream":"stdout","line":"` + strings.Repeat("x", limit+1) + `"}`)); ok {
		t.Fatal("accepted oversized output")
	}
	f := newMux(t)
	for i, invalid := range [][]byte{[]byte("private\rinput\n"), {0xff, '\n'}, bytes.Repeat([]byte{'x'}, limit+1)} {
		p := f.start(t, fmt.Sprint(i))
		if _, err := p.Stdin().Write(invalid); !errors.Is(err, errInvalidInput) || strings.Contains(err.Error(), "private") {
			t.Fatal("expected sanitized invalid-input error")
		}
		if got := muxExit(t, p); got.Reason != "invalid_input" {
			t.Fatalf("invalid input exit=%+v", got)
		}
	}
	peer := f.start(t, "peer")
	writeMux(t, peer.Stdin(), "open\n")
	f.expect(t, "peer", "open", "open")
}

// Runs the real bundled host behind both Go environment filters. They drop
// every WS_MCP_* variable, so only the --mux role argument can select the
// worker marker that reaches the native shell.
func TestBundledHostRoleSelectsWorkerMarker(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	opts := wspiruntime.SystemOptions()
	opts.CacheRoot = wstestutil.CanonicalTempDir(t)
	st, err := wspiruntime.NewManager(opts).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		args   []string
		worker bool
	}{
		{"worker", []string{"--mux", "worker"}, true},
		{"lead", []string{"--mux", "lead"}, false},
		{"missing", []string{"--mux"}, true},
		{"unknown", []string{"--mux", "unknown"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			shell := bundledShellEnv(t, st, c.args)
			var marker []string
			for _, line := range strings.Split(shell, "\n") {
				key, value, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
				if !ok {
					continue
				}
				key = strings.ToUpper(key)
				switch {
				case key == wsharnessenv.WorkerMarker:
					marker = append(marker, value)
				case strings.HasPrefix(key, "WS_MCP_"), strings.HasPrefix(key, "WS_HOSTED_"):
					t.Errorf("native shell received %s", key)
				}
			}
			if strings.Contains(shell, "private-canary") {
				t.Error("native shell received a private value")
			}
			if c.worker && (len(marker) != 1 || marker[0] != "1") || !c.worker && len(marker) != 0 {
				t.Errorf("worker marker = %q, want worker=%t", marker, c.worker)
			}
		})
	}
}

// Opens one virtual session against local model and MCP stubs, has the model
// call bash with env, and returns the tool result.
func bundledShellEnv(t *testing.T, st wspiruntime.RuntimeStatus, args []string) string {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	agentDir, cwd := filepath.Join(root, "slot"), filepath.Join(root, "work")
	sessions, neutral := filepath.Join(root, "sessions"), filepath.Join(root, "shards")
	for _, dir := range []string{agentDir, cwd, sessions, neutral} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	shell := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Context struct {
				Messages []struct {
					Role    string
					Content json.RawMessage
				}
			}
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Context.Messages) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		events := []map[string]any{{"type": "start"}}
		reason := "stop"
		if last := req.Context.Messages[len(req.Context.Messages)-1]; last.Role == "toolResult" {
			var content []struct{ Text string }
			if json.Unmarshal(last.Content, &content) == nil && len(content) != 0 {
				select {
				case shell <- content[0].Text:
				default:
				}
			}
			events = append(events, map[string]any{"type": "text_start", "contentIndex": 0},
				map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "done"},
				map[string]any{"type": "text_end", "contentIndex": 0, "content": "done"})
		} else {
			reason = "toolUse"
			call := map[string]any{"type": "toolCall", "name": "bash", "id": "call-0", "arguments": map[string]string{"command": "env"}}
			events = append(events, map[string]any{"type": "toolcall_start", "contentIndex": 0, "id": "call-0", "toolName": "bash"},
				map[string]any{"type": "toolcall_delta", "contentIndex": 0, "delta": `{"command":"env"}`},
				map[string]any{"type": "toolcall_end", "contentIndex": 0, "toolCall": call})
		}
		events = append(events, map[string]any{"type": "done", "reason": reason, "usage": map[string]any{
			"input": 1, "output": 1, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 2,
			"cost": map[string]int{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0},
		}})
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
	}))
	t.Cleanup(model.Close)
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"tools": []any{}}
		if req.Method == "initialize" {
			result = map[string]any{"protocolVersion": req.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]string{"name": "ws", "version": "1"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(mcp.Close)
	for name, value := range map[string]any{
		"models.json": map[string]any{"providers": map[string]any{"fixture": map[string]any{
			"baseUrl": model.URL, "api": "pi-messages", "models": []any{map[string]any{"id": "test"}}}}},
		"auth.json":     map[string]any{"fixture": map[string]string{"type": "api_key", "key": "fixture-key"}},
		"settings.json": map[string]any{"retry": map[string]any{"enabled": false}, "cacheWarming": "off"},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentDir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "USERPROFILE=" + root,
		"TMPDIR=" + root, "TMP=" + root, "TEMP=" + root, "PI_CODING_AGENT_DIR=" + agentDir,
		"WS_MCP_SESSION_TOKEN=private-canary", "WS_MCP_PI_TOKEN=private-canary",
		"WS_HOSTED_SESSION=private-canary", wsharnessenv.WorkerMarker + "=inherited"}
	for _, key := range []string{"SystemRoot", "ComSpec", "PATHEXT", "ProgramFiles"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	spec, err := physicalSpec(wsholdergo.SpawnSpec{
		ChildID: "a", Kind: "lead", Mode: "pipe", Cwd: cwd,
		Argv: append([]string{st.BinaryPath, st.EntryPath}, args...), Env: st.Env(env),
	}, neutral)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(spec.Argv[2:], args) {
		t.Fatalf("shard adapter changed host arguments: %q", spec.Argv)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...))
	cmd.Dir, cmd.Env = spec.Cwd, spec.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var exitErr error
	go func() {
		defer close(exited)
		exitErr = cmd.Wait()
	}()
	defer func() {
		cancel()
		<-exited
	}()

	open, err := json.Marshal(map[string]any{"type": "open", "cwd": cwd, "agentDir": agentDir,
		"mcp": map[string]string{"url": mcp.URL, "token": "fixture-token"},
		"args": []string{"--mode", "rpc", "-ne", "-e", "builtin:mcp", "-e", "builtin:ws-bridge", "--session-dir", sessions,
			"-ns", "-np", "--no-themes", "-na", "-nc", "--model", "fixture/test"}})
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(stdin)
	for _, frame := range []map[string]string{
		{"vchild": "a", "stream": "open", "line": string(open)},
		{"vchild": "a", "stream": "stdin", "line": `{"id":"1","type":"prompt","message":"env"}`},
	} {
		if err := encoder.Encode(frame); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case result := <-shell:
		return result
	case <-exited:
		// The buffers are safe to read once Wait has returned.
		t.Fatalf("host exited early: %v\nstdout: %s\nstderr: %s", exitErr, stdout.String(), stderr.String())
	case <-ctx.Done():
		cancel()
		<-exited
		t.Fatalf("no shell result\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
	}
	return ""
}
