package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type closeDeclarationsReader struct {
	request *strings.Reader
	tail    *strings.Reader
	allow   chan struct{}
	ended   chan struct{}
	once    sync.Once
}

func (r *closeDeclarationsReader) Read(p []byte) (int, error) {
	if r.request.Len() != 0 {
		return r.request.Read(p)
	}
	<-r.allow
	n, err := r.tail.Read(p)
	if err == io.EOF {
		r.once.Do(func() { close(r.ended) })
	}
	return n, err
}

type closeDeclarationsWriter struct {
	failure error
	result  chan string
	allow   chan struct{}
}

func (w *closeDeclarationsWriter) Write(p []byte) (int, error) {
	var envelope struct {
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(p, &envelope); err != nil {
		return 0, err
	}
	if envelope.Error != nil && envelope.Error.Code == -32700 {
		return 0, w.failure
	}
	w.result <- string(p)
	<-w.allow
	return len(p), nil
}

type closeDeclarationsFixture struct {
	s            *Server
	reader       *closeDeclarationsReader
	writer       *closeDeclarationsWriter
	entered      chan struct{}
	release      chan struct{}
	resolved     chan response
	continueCall chan struct{}
	serveDone    chan struct{}
	serveErr     error
	closeDone    chan struct{}
	closeStarted bool
	before       response
	args         map[string]any
	wantRejected []string
	releaseOnce  sync.Once
	inputOnce    sync.Once
	writeOnce    sync.Once
	continueOnce sync.Once
}

func newCloseDeclarationsFixture(t *testing.T, tail string) *closeDeclarationsFixture {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	manifest := filepath.Join(root, "manifest.json")
	if err := os.WriteFile(manifest, []byte(testManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	badManifest := filepath.Join(root, "rejected.json")
	if err := os.WriteFile(badManifest, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &closeDeclarationsFixture{
		entered: make(chan struct{}), release: make(chan struct{}),
		resolved: make(chan response, 1), continueCall: make(chan struct{}),
		serveDone: make(chan struct{}), closeDone: make(chan struct{}),
		args: map[string]any{"key": "acme.code", "format": "json"},
	}
	f.s = NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Diag: io.Discard,
		Env: parallelTestEnv(t,
			"WS_CACHE_HOME="+filepath.Join(root, "cache"),
			"WS_CONFIG_HOME="+filepath.Join(root, "config"),
			envConfigManifests+"="+manifest+string(os.PathListSeparator)+badManifest),
	})
	f.wantRejected = append([]string(nil), f.s.declared.rejected...)
	f.reader = &closeDeclarationsReader{
		request: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"config.get","arguments":{"key":"acme.code","format":"json"}}}` + "\n"),
		tail:    strings.NewReader(tail), allow: make(chan struct{}), ended: make(chan struct{}),
	}
	f.writer = &closeDeclarationsWriter{
		failure: errors.New("fixture parse-error write failed"),
		result:  make(chan string, 1), allow: make(chan struct{}),
	}
	// This package-global hook runs after dispatch admission and immediately
	// before the real config handler. These tests intentionally stay serial.
	previous := testPanicHook
	testPanicHook = func(name string) {
		if name == "config.get" {
			f.before = f.s.handleConfigGet(json.RawMessage("1"), f.args)
			close(f.entered)
			<-f.release
			// Resolve again in this admitted dispatch after Close's cleanup
			// barrier. Encoder retains its first write error, so a response
			// after an early transport failure cannot reach the writer.
			f.resolved <- f.s.handleConfigGet(json.RawMessage("1"), f.args)
			<-f.continueCall
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	// Release every gate before joining, including on a failed assertion, and
	// close the fixture server before Windows removes any of its state files.
	wstestutil.CloseBeforeTempDir(t, func() error {
		f.allowInput()
		f.allowHandler()
		f.allowDispatch()
		f.allowWrite()
		cancel()
		wstestutil.WaitSignal(t, "fixture ServeStdio joined", f.serveDone)
		if f.closeStarted {
			wstestutil.WaitSignal(t, "fixture Close joined", f.closeDone)
		}
		f.s.Close()
		testPanicHook = previous
		return nil
	})
	go func() {
		f.serveErr = f.s.ServeStdio(ctx, f.reader, f.writer)
		close(f.serveDone)
	}()
	wstestutil.WaitSignal(t, "real config.get entered dispatch", f.entered)
	assertCloseDeclarationsConfig(t, f.before)
	f.assertSnapshot(t)
	return f
}

func (f *closeDeclarationsFixture) allowInput() {
	f.inputOnce.Do(func() { close(f.reader.allow) })
}

func (f *closeDeclarationsFixture) allowHandler() {
	f.releaseOnce.Do(func() { close(f.release) })
}

func (f *closeDeclarationsFixture) allowWrite() {
	f.writeOnce.Do(func() { close(f.writer.allow) })
}

func (f *closeDeclarationsFixture) allowDispatch() {
	f.continueOnce.Do(func() { close(f.continueCall) })
}

func (f *closeDeclarationsFixture) assertSnapshot(t *testing.T) {
	t.Helper()
	f.s.inflightMu.Lock()
	defer f.s.inflightMu.Unlock()
	key, ok := f.s.declared.lookup("acme.code")
	if !ok || key.patternRE == nil || !key.patternRE.MatchString("abc") || key.patternRE.MatchString("abc1") || key.patternRE.MatchString("1abc") {
		t.Fatalf("active reader lost anchored manifest validation: %+v", key)
	}
	if len(f.wantRejected) != 1 || !reflect.DeepEqual(f.s.declared.rejected, f.wantRejected) {
		t.Fatalf("active reader lost rejected manifests: %v, want %v", f.s.declared.rejected, f.wantRejected)
	}
	if f.s.inflight != 1 {
		t.Fatalf("real config.get admission count = %d, want 1", f.s.inflight)
	}
}

func assertCloseDeclarationsConfig(t *testing.T, resp response) {
	t.Helper()
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if toolIsError(t, string(raw)) {
		t.Fatalf("real config reader failed: %s", raw)
	}
	var got configGetResult
	if err := json.Unmarshal([]byte(toolText(t, string(raw))), &got); err != nil {
		t.Fatal(err)
	}
	if got.Key != "acme.code" || got.Value != "abc" || got.Scope != "builtin" {
		t.Fatalf("real config reader lost original manifest default: %+v", got)
	}
}

func (f *closeDeclarationsFixture) resolveHeldHandler(t *testing.T) {
	t.Helper()
	f.allowHandler()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case resp := <-f.resolved:
		assertCloseDeclarationsConfig(t, resp)
	case <-ctx.Done():
		t.Fatal("held config.get did not resolve after release")
	}
	// The dispatch hook keeps the real admission held through both config
	// reads, including the read after Close's cleanup barrier.
	f.assertSnapshot(t)
}

func assertCloseDeclarationsReleased(t *testing.T, s *Server) {
	t.Helper()
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.declared.keys != nil || s.declared.rejected != nil {
		t.Fatalf("Close retained declarations: %+v", s.declared)
	}
}

func TestCloseDeclarationsServeStdioWriteError(t *testing.T) {
	f := newCloseDeclarationsFixture(t, "{\n")
	f.allowInput()
	wstestutil.WaitSignal(t, "ServeStdio returned early on parse-error write failure", f.serveDone)
	if !errors.Is(f.serveErr, f.writer.failure) {
		t.Fatalf("ServeStdio error = %v, want %v", f.serveErr, f.writer.failure)
	}
	f.assertSnapshot(t)
	f.closeStarted = true
	go func() {
		f.s.Close()
		close(f.closeDone)
	}()
	wstestutil.Wait(t, "Close completed dashboard cleanup with config.get held", func() (bool, string) {
		f.s.dashboard.mu.Lock()
		defer f.s.dashboard.mu.Unlock()
		return f.s.dashboard.nudgesClosed, "dashboard cleanup has not run"
	})
	if finish, admitted := f.s.requestStarted(); admitted {
		finish()
		t.Fatal("Close admitted another request after cleanup")
	}
	if err := f.s.drainContext().Err(); err != nil {
		t.Fatalf("Close cancelled active request drain context: %v", err)
	}
	f.assertSnapshot(t)
	// Cleanup is causally past admission closure while the real handler is
	// still gated, so this is a quiescence check without a timing budget.
	select {
	case <-f.closeDone:
		t.Fatal("Close returned while config.get remained admitted")
	default:
	}
	f.resolveHeldHandler(t)
	f.allowDispatch()
	f.allowWrite()
	wstestutil.WaitSignal(t, "Close completed after real config.get dispatch", f.closeDone)
	assertCloseDeclarationsReleased(t, f.s)
	f.s.Close()
}

func TestCloseDeclarationsServeStdioEOF(t *testing.T) {
	f := newCloseDeclarationsFixture(t, "")
	f.allowInput()
	wstestutil.WaitSignal(t, "ServeStdio consumed normal EOF", f.reader.ended)
	// EOF has been delivered while the real dispatch is gated: the normal
	// serve path must still own its request and declaration snapshot.
	select {
	case <-f.serveDone:
		t.Fatal("ServeStdio returned at EOF before config.get completed")
	default:
	}
	f.resolveHeldHandler(t)
	f.allowDispatch()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case raw := <-f.writer.result:
		var resp response
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		assertCloseDeclarationsConfig(t, resp)
	case <-ctx.Done():
		t.Fatal("real config.get response did not reach EOF transport")
	}
	f.assertSnapshot(t)
	f.allowWrite()
	wstestutil.WaitSignal(t, "ServeStdio joined config.get on normal EOF", f.serveDone)
	if f.serveErr != nil {
		t.Fatalf("ServeStdio at EOF: %v", f.serveErr)
	}
	if f.s.declared.keys == nil || f.s.declared.rejected == nil {
		t.Fatal("ServeStdio released declarations before Close")
	}
	f.s.Close()
	assertCloseDeclarationsReleased(t, f.s)
}
