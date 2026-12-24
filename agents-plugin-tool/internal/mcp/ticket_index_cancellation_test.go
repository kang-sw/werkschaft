package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsindex"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type ixBoundaryRunner func(context.Context, string, wsindex.Command) ([]byte, error)

func (f ixBoundaryRunner) Run(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
	return f(ctx, dir, cmd)
}

// End a request at a causal boundary with either cancellation or expiry.
// The inherited wait budget is only a backstop, never the event under test.
type ixRequest struct {
	context.Context
	mu   sync.Mutex
	done chan struct{}
	err  error
}

func ixNewRequest(t *testing.T) *ixRequest {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	p := &ixRequest{Context: ctx, done: make(chan struct{})}
	t.Cleanup(func() { p.end(context.Canceled); cancel() })
	return p
}

func (p *ixRequest) Done() <-chan struct{} { return p.done }
func (p *ixRequest) Err() error            { p.mu.Lock(); defer p.mu.Unlock(); return p.err }
func (p *ixRequest) end(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
		close(p.done)
	}
}

var ixRequestEnds = []struct {
	name string
	err  error
}{
	{"cancel", context.Canceled}, {"deadline", context.DeadlineExceeded},
}

type ixMutation struct {
	tool, stem, op, path, contents string
	args                           map[string]any
}

func ixMutationCase(t *testing.T, c *ixCheckout, kind string) ixMutation {
	t.Helper()
	m := ixMutation{stem: stemBeta, op: wsindex.OpRegister}
	switch kind {
	case "move":
		m.tool, m.path = "tickets.move", "ai-docs/tickets/todo/"+stemBeta+".md"
		m.args = map[string]any{"stem": m.stem, "to": "todo"}
	case "close":
		c.disableCloseReviewGate()
		m.tool, m.op, m.path = "tickets.close", wsindex.OpClose, "ai-docs/tickets/.done/"+stemBeta+".md"
		m.args = map[string]any{"stem": m.stem, "status": "done"}
	case "create":
		const name = "feat-cancel-created"
		m.tool, m.stem = "tickets.create_empty", time.Now().Format("060102")+"-"+name
		m.path = "ai-docs/tickets/idea/" + m.stem + ".md"
		m.args = map[string]any{"stem": name, "initial_state": "idea"}
	case "sage":
		m.tool, m.path, m.contents = "tickets.sage_stamp", "ai-docs/tickets/ready/"+stemBeta+".md", "sage-review-design: completed"
		m.args = map[string]any{"stem": m.stem, "stage": "design", "verdicts": []any{map[string]any{"reviewer": "design", "verdict": "pass"}}}
	default:
		t.Fatalf("unknown mutation %s", kind)
	}
	// Isolate post-mutation I/O from the move/close ownership guard.
	if v := c.server.loadOwnershipView(c.root, false); v == nil {
		t.Fatal("ownership guard did not warm")
	}
	return m
}

func ixRequireMutation(t *testing.T, c *ixCheckout, m ixMutation) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(m.path)))
	if err != nil || !strings.Contains(string(data), m.contents) {
		t.Errorf("%s did not land: %v, %s", m.tool, err, data)
	}
}

func ixPending(t *testing.T, c *ixCheckout) []wsindex.PendingEntry {
	t.Helper()
	cl, err := wsindex.Open(context.Background(), c.root, wsindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := cl.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func ixRequirePendingAndFlush(t *testing.T, c *ixCheckout, m ixMutation, owner wsindex.Owner) {
	t.Helper()
	entries := ixPending(t, c)
	if len(entries) != 1 {
		t.Fatalf("pending entries: %+v", entries)
	}
	entry := entries[0]
	wantRoot, err := filepath.EvalSymlinks(c.root)
	if err != nil {
		t.Fatal(err)
	}
	gotRoot, err := filepath.EvalSymlinks(entry.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Stem != m.stem || entry.Op != m.op || entry.Owner != owner || gotRoot != wantRoot {
		t.Fatalf("lost captured attribution: %+v, want owner %+v", entry, owner)
	}
	// Reopen through a later dispatch, after restoring the original owner.
	c.server.indexOpts.Runner = c.runner
	c.git("switch", "develop")
	c.mustCall("tickets.release", ixArgs(stemGamma))
	if len(ixPending(t, c)) != 0 {
		t.Fatal("later dispatch did not flush pending")
	}
	idx := c.env.index()
	if idx.Registrations[m.stem] == nil {
		t.Fatalf("flushed registration missing: %s", m.stem)
	}
	if m.op == wsindex.OpClose {
		lease := idx.Registrations[m.stem].Lease
		if lease == nil || lease.Owner() != owner || lease.Phase != wsindex.PhaseClosed {
			t.Fatalf("flushed close lost owner: %+v", lease)
		}
	}
}

type ixDispatchResult struct {
	text  string
	isErr bool
	err   error
}

func ixStartCall(t *testing.T, c *ixCheckout, ctx context.Context, tool string, args map[string]any) (<-chan ixDispatchResult, <-chan struct{}) {
	t.Helper()
	result, done := make(chan ixDispatchResult, 1), make(chan struct{})
	go func() {
		defer close(done)
		text, isErr, err := c.callRawContext(ctx, tool, args)
		result <- ixDispatchResult{text, isErr, err}
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "dispatch cleanup", done) })
	return result, done
}

func ixRequireCall(t *testing.T, result <-chan ixDispatchResult, done <-chan struct{}) string {
	t.Helper()
	wstestutil.WaitSignal(t, "dispatch returned", done)
	r := <-result
	if r.err != nil || r.isErr {
		t.Fatalf("dispatch failed: %v, %s", r.err, r.text)
	}
	return r.text
}

func TestTicketIndexDispatchCancellation(t *testing.T) {
	for _, kind := range []string{"move", "close", "create", "sage"} {
		for _, cause := range ixRequestEnds {
			t.Run(kind+"/"+cause.name, func(t *testing.T) {
				_, c := newInitializedIxEnv(t)
				m := ixMutationCase(t, c, kind)
				owner := c.server.captureIndexCaller(context.Background(), c.root).owner
				owner.CloneID = ixCloneID(t, c)
				p := ixNewRequest(t)
				c.runner.reset()
				ended := false
				c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
					if cmd.Remote {
						if ended {
							t.Error("follow-up remote command after request ended")
						}
						ended = true
						ixRequireMutation(t, c, m)
						p.end(cause.err)
						wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
						return nil, ctx.Err()
					}
					return c.runner.Run(ctx, dir, cmd)
				})
				text, isErr, err := c.callRawContext(p, m.tool, m.args)
				if err != nil || isErr || !ended || !strings.Contains(text, offlineWarning(m.op, m.stem)) {
					t.Fatalf("canceled dispatch: ended=%t error=%v isErr=%t: %s", ended, err, isErr, text)
				}
				ixRequirePendingAndFlush(t, c, m, owner)
			})
		}
	}
}

// The paused hook ignores the remote timeout until explicitly released. Lock
// acquisition therefore cannot pass merely because the remote budget expired.
func TestTicketIndexUnlockBeforeRemote(t *testing.T) {
	for _, kind := range []string{"move", "close"} {
		t.Run(kind, func(t *testing.T) {
			_, c := newInitializedIxEnv(t)
			m := ixMutationCase(t, c, kind)
			owner := c.server.captureIndexCaller(context.Background(), c.root).owner
			owner.CloneID = ixCloneID(t, c)
			p := ixNewRequest(t)
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			c.runner.reset()
			var gate sync.Once
			c.runner.setBeforeRemote(func(_ string, _ []string) {
				gate.Do(func() {
					close(entered)
					// This causal gate runs in ixStartCall's worker; WaitSignal may call t.Fatal/Goexit and leave ixRequireCall blocked on an empty result. Test cleanup releases via sync.Once before joining the worker.
					<-release
				})
			})
			result, done := ixStartCall(t, c, p, m.tool, m.args)
			t.Cleanup(func() { p.end(context.Canceled); once.Do(func() { close(release) }) })
			wstestutil.WaitSignal(t, "post-mutation remote entered", entered)
			ixRequireMutation(t, c, m)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			unlock, err := wsgit.LockGitTransaction(ctx, c.server.gitRunner(), c.root)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			c.git("switch", "-c", "track/after-unlock")
			c.git("config", "user.email", "changed@example.com")
			unlock()
			select {
			case <-done:
				t.Fatal("dispatch returned while remote hook was paused")
			default:
			}
			p.end(context.Canceled)
			once.Do(func() { close(release) })
			text := ixRequireCall(t, result, done)
			if !strings.Contains(text, offlineWarning(m.op, m.stem)) || c.runner.total() != 1 {
				t.Fatalf("canceled remote must stop after one command: calls=%d, %s", c.runner.total(), text)
			}
			c.runner.setBeforeRemote(nil)
			c.git("config", "user.email", owner.Email)
			ixRequirePendingAndFlush(t, c, m, owner)
		})
	}
}

func TestTicketIndexRemoteDeadline(t *testing.T) {
	_, c := newInitializedIxEnv(t)
	m := ixMutationCase(t, c, "create")
	owner := c.server.captureIndexCaller(context.Background(), c.root).owner
	owner.CloneID = ixCloneID(t, c)
	c.hang()
	c.server.indexPiggybackTimeout = 2 * time.Second
	c.runner.reset()
	remoteErr := ixObserveRemoteAbort(c)
	result, done := ixStartCall(t, c, context.Background(), m.tool, m.args)
	text := ixRequireCall(t, result, done)
	if !strings.Contains(text, offlineWarning(m.op, m.stem)) || c.runner.total() != 1 {
		t.Fatalf("real git child deadline did not stop retries: calls=%d, %s", c.runner.total(), text)
	}
	ixRequireRemoteAbort(t, *remoteErr)
	c.online()
	ixRequirePendingAndFlush(t, c, m, owner)
}

func TestTicketIndexRemoteBudget(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second, 2 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			s := &Server{indexPiggybackTimeout: timeout}
			start := time.Now()
			ctx, cancel := s.indexRemoteContext(context.Background())
			defer cancel()
			deadline, ok := ctx.Deadline()
			want := timeout
			if want <= 0 {
				want = 15 * time.Second
			}
			if !ok || deadline.Sub(start) < want || time.Until(deadline) > want {
				t.Fatalf("budget=%v deadline=%v want %v", timeout, deadline, want)
			}
		})
	}
}

func TestTicketIndexOpenFailureAndPlainRoot(t *testing.T) {
	t.Run("git-error", func(t *testing.T) {
		_, c := newInitializedIxEnv(t)
		m := ixMutationCase(t, c, "create")
		c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
			if strings.Join(cmd.Args, " ") == "rev-parse --path-format=absolute --git-common-dir" {
				return nil, errors.New("injected common-dir failure")
			}
			return c.runner.Run(ctx, dir, cmd)
		})
		text := c.mustCall(m.tool, m.args)
		ixRequireMutation(t, c, m)
		if !strings.Contains(text, "was not recorded in the index: open ticket index: injected common-dir failure") || len(ixPending(t, c)) != 0 {
			t.Fatalf("open failure misclassified: %s", text)
		}
	})
	t.Run("plain", func(t *testing.T) {
		root := t.TempDir()
		s := NewServer(root, "test")
		t.Cleanup(s.Close)
		runner := &ixRunner{counts: map[string]int{}}
		s.indexOpts.Runner = runner
		cl, err := s.openTicketIndex(context.Background(), root)
		text := s.indexPiggyback(context.Background(), root, wsindex.OpRegister, time.Now().Format("060102")+"-feat-plain", nil, indexCaller{})
		if cl != nil || err != nil || text != "" || runner.total() != 0 {
			t.Fatalf("plain root index work: client=%v err=%v text=%s", cl, err, text)
		}
	})
}

func TestTicketIndexNeverSeenCancellation(t *testing.T) {
	for _, cause := range ixRequestEnds {
		t.Run(cause.name, func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("never-seen", "a@example.com")
			p := ixNewRequest(t)
			remote := 0
			c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
				if cmd.Remote {
					remote++
					p.end(cause.err)
					wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
					return nil, ctx.Err()
				}
				return c.runner.Run(ctx, dir, cmd)
			})
			m := ixMutation{tool: "tickets.create_empty", stem: "feat-never-seen", op: wsindex.OpRegister}
			text, isErr, err := c.callRawContext(p, m.tool, map[string]any{"stem": m.stem, "initial_state": "idea"})
			if err != nil || isErr || remote != 1 || !strings.Contains(text, "was not recorded in the index") || !strings.Contains(text, cause.err.Error()) {
				t.Fatalf("never-seen cancellation: remote=%d err=%v isErr=%t: %s", remote, err, isErr, text)
			}
			if c.hasRef(wsindex.PendingRef) || c.hasRef(wsindex.CacheRef) {
				t.Fatal("never-seen cancellation created refs")
			}
			cl, err := wsindex.Open(context.Background(), c.root, wsindex.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if cl.ExistingCloneID(context.Background()) != "" {
				t.Fatal("never-seen cancellation created clone id")
			}
			state := filepath.Join(c.root, ".git", wsindex.Namespace, "state.json")
			if data, err := os.ReadFile(state); err == nil && strings.Contains(string(data), "absent_at") {
				t.Fatalf("cancellation cached absence: %s", data)
			}
			// A real remote discovery on the next call proves no absence TTL was poisoned.
			c.server.indexOpts.Runner = c.runner
			c.runner.reset()
			c.mustCall("tickets.create_empty", map[string]any{"stem": "feat-next", "initial_state": "idea"})
			if c.runner.total() == 0 {
				t.Fatal("later discovery suppressed by canceled call")
			}
		})
	}
}

// A context-aware runner pins the post-sync stage by its commands. Prepare
// reads CloneID first; its second pending read is Write's replay read.
func ixCancelWriteStage(c *ixCheckout, p *ixRequest, stage string) *bool {
	fired, synced, preparing, prepared := false, false, false, false
	pendingReads := 0
	c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
		args := strings.Join(cmd.Args, " ")
		if cmd.Remote && fired {
			c.env.t.Error("remote command after stage cancellation")
		}
		if synced && args == "config --local --get "+wsindex.CloneIDConfigKey {
			preparing = true
		}
		if preparing && args == "rev-parse --verify --quiet "+wsindex.PendingRef+"^{commit}" {
			pendingReads++
			if pendingReads == 1 {
				prepared = true
			}
		}
		match := synced && stage == "Prepare" && preparing && !prepared ||
			prepared && stage == "readIndexAt" && strings.HasSuffix(args, ":index.json") ||
			prepared && stage == "readPending" && pendingReads == 2 && strings.HasPrefix(args, "rev-parse --verify --quiet "+wsindex.PendingRef) ||
			prepared && stage == "writeIndexCommit" && args == "hash-object -w --stdin"
		if match && !fired {
			fired = true
			p.end(context.Canceled)
			wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
			return nil, ctx.Err()
		}
		out, err := c.runner.Run(ctx, dir, cmd)
		// Sync has reconciled its fetched ref when Prepare's first command arrives.
		if cmd.Remote && strings.Contains(args, "fetch") && strings.Contains(args, wsindex.RemoteRef) && err == nil {
			synced = true
		}
		return out, err
	})
	return &fired
}

func TestTicketIndexPostSyncCancellation(t *testing.T) {
	for _, stage := range []string{"Prepare", "readIndexAt", "readPending", "writeIndexCommit"} {
		t.Run(stage, func(t *testing.T) {
			_, c := newInitializedIxEnv(t)
			m := ixMutationCase(t, c, "create")
			owner := c.server.captureIndexCaller(context.Background(), c.root).owner
			owner.CloneID = ixCloneID(t, c)
			p := ixNewRequest(t)
			fired := ixCancelWriteStage(c, p, stage)
			text, isErr, err := c.callRawContext(p, m.tool, m.args)
			if err != nil || isErr || !*fired || !strings.Contains(text, offlineWarning(m.op, m.stem)) {
				t.Fatalf("stage %s fired=%t err=%v isErr=%t: %s", stage, *fired, err, isErr, text)
			}
			ixRequirePendingAndFlush(t, c, m, owner)
		})
	}
}

func ixCloneID(t *testing.T, c *ixCheckout) string {
	t.Helper()
	cl, err := wsindex.Open(context.Background(), c.root, wsindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := cl.CloneID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Only the subprocess shim sets IX_CAPTURE_ADDRESS. A local TCP handshake
// cancels the request before the first post-mutation identity command returns;
// no filesystem polling or scheduler race decides which context is tested.
func TestTicketIndexCaptureChild(t *testing.T) {
	if os.Getenv("IX_CAPTURE_ADDRESS") == "" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		os.Exit(90)
	}
	args = args[1:]
	data, err := os.ReadFile(os.Getenv("IX_CAPTURE_PATH"))
	if err == nil && strings.Contains(string(data), os.Getenv("IX_CAPTURE_CONTENTS")) {
		f, err := os.OpenFile(os.Getenv("IX_CAPTURE_ONCE"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_ = f.Close()
			conn, err := net.Dial("tcp", os.Getenv("IX_CAPTURE_ADDRESS"))
			if err != nil {
				os.Exit(91)
			}
			var b [1]byte
			_, err = io.ReadFull(conn, b[:])
			_ = conn.Close()
			if err != nil {
				os.Exit(92)
			}
		}
	}
	cmd := exec.Command(os.Getenv("IX_CAPTURE_GIT"), args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		os.Exit(93)
	}
	os.Exit(0)
}

func ixCaptureGate(t *testing.T, c *ixCheckout, path, contents string, p *ixRequest, cause error) <-chan struct{} {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("capture subprocess shim requires a POSIX executable script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fired, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); wstestutil.WaitSignal(t, "capture gate cleanup", done) })
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		p.end(cause)
		close(fired)
		_, _ = conn.Write([]byte{1})
	}()
	shim := t.TempDir()
	body := fmt.Sprintf("#!/bin/sh\nif [ \"$3\" = config ] && [ \"$4\" = user.email ]; then\n exec %s -test.run='^TestTicketIndexCaptureChild$' -- \"$@\"\nfi\nexec %s \"$@\"\n", gitbatch.ShellQuote(filepath.ToSlash(bin)), gitbatch.ShellQuote(filepath.ToSlash(git)))
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	set := map[string]string{
		"PATH":                shim + string(os.PathListSeparator) + os.Getenv("PATH"),
		"IX_CAPTURE_ADDRESS":  listener.Addr().String(),
		"IX_CAPTURE_PATH":     filepath.Join(c.root, filepath.FromSlash(path)),
		"IX_CAPTURE_CONTENTS": contents,
		"IX_CAPTURE_ONCE":     filepath.Join(shim, "captured"),
		"IX_CAPTURE_GIT":      git,
	}
	var env []string
	for _, kv := range c.server.environ() {
		key, _, _ := strings.Cut(kv, "=")
		if _, replace := set[key]; !replace {
			env = append(env, kv)
		}
	}
	for key, value := range set {
		env = append(env, key+"="+value)
	}
	c.server.env = newProcEnv(env)
	return fired
}

func TestTicketIndexCancellationBeforeCapture(t *testing.T) {
	for _, kind := range []string{"move", "close", "create", "sage"} {
		t.Run(kind, func(t *testing.T) {
			_, c := newInitializedIxEnv(t)
			m := ixMutationCase(t, c, kind)
			owner := c.server.captureIndexCaller(context.Background(), c.root).owner
			owner.CloneID = ixCloneID(t, c)
			p := ixNewRequest(t)
			fired := ixCaptureGate(t, c, m.path, m.contents, p, context.Canceled)
			c.runner.reset()
			result, done := ixStartCall(t, c, p, m.tool, m.args)
			text := ixRequireCall(t, result, done)
			wstestutil.WaitSignal(t, "request canceled before capture returned", fired)
			ixRequireMutation(t, c, m)
			if !strings.Contains(text, offlineWarning(m.op, m.stem)) || c.runner.total() != 0 {
				t.Fatalf("pre-capture cancellation lost mutation or ran remote work: calls=%d: %s", c.runner.total(), text)
			}
			ixRequirePendingAndFlush(t, c, m, owner)
		})
	}
}

func ixSingleRemoteBudget(t *testing.T, merge bool) {
	t.Helper()
	var c *ixCheckout
	var args map[string]any
	tool := "git.merge"
	if merge {
		_, c, args = ixMergeFixture(t)
	} else {
		_, c = newInitializedIxEnv(t)
		m := ixMutationCase(t, c, "create")
		tool, args = m.tool, m.args
	}
	p := ixNewRequest(t)
	// All remote phases must inherit one deadline, without exhausting it
	// to observe expiry at the final push.
	c.server.indexOpts.WriteTimeout = time.Minute
	c.server.indexPiggybackTimeout = 15 * time.Second
	var deadline time.Time
	calls, pushes := 0, 0
	ended := false
	c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
		if cmd.Remote {
			calls++
			if ended {
				t.Error("new remote command after the single budget ended")
			}
			d, ok := ctx.Deadline()
			if !ok {
				t.Error("unbounded remote command")
				return nil, errors.New("unbounded remote command")
			}
			if deadline.IsZero() {
				deadline = d
			} else if !deadline.Equal(d) {
				t.Errorf("remote budget reset: first %v, current %v", deadline, d)
			}
			if strings.Contains(strings.Join(cmd.Args, " "), " push ") {
				pushes++
				ended = true
				p.end(context.DeadlineExceeded)
				wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
				return nil, ctx.Err()
			}
		}
		return c.runner.Run(ctx, dir, cmd)
	})
	text, isErr, err := c.callRawContext(p, tool, args)
	if err != nil || isErr || !ended || pushes != 1 || calls < 2 {
		t.Fatalf("budget did not span sync and push: calls=%d pushes=%d ended=%t err=%v isErr=%t: %s", calls, pushes, ended, err, isErr, text)
	}
	if merge {
		ixRequireMergeSkipped(t, c, ixDecodeMerge(t, text))
	} else if !strings.Contains(text, "recorded in this clone's pending log") || len(ixPending(t, c)) != 1 {
		t.Fatalf("expired cumulative budget lost pending mutation: %s", text)
	}
}

func TestTicketIndexSingleRemoteBudget(t *testing.T) { ixSingleRemoteBudget(t, false) }

func TestTicketIndexCancellationBeforeOpen(t *testing.T) {
	for _, mode := range []string{"no-origin", "seen", "never-seen"} {
		t.Run(mode, func(t *testing.T) {
			var c *ixCheckout
			if mode == "seen" {
				_, c = newInitializedIxEnv(t)
			} else {
				e := newIxEnv(t)
				c = e.clone("caller", "a@example.com")
			}
			if mode == "no-origin" {
				c.git("remote", "remove", "origin")
			}
			p := ixNewRequest(t)
			opened := false
			c.runner.reset()
			c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
				if strings.Join(cmd.Args, " ") == "rev-parse --path-format=absolute --git-common-dir" {
					opened = true
					p.end(context.Canceled)
					if ctx.Err() != nil {
						t.Error("local opening inherited request cancellation")
					}
				}
				if cmd.Remote {
					t.Error("remote command for pre-canceled request")
				}
				return c.runner.Run(ctx, dir, cmd)
			})
			text, isErr, err := c.callRawContext(p, "tickets.create_empty", map[string]any{"stem": "feat-entry-canceled", "initial_state": "idea"})
			if err != nil || isErr || !opened {
				t.Fatalf("canceled open: opened=%t err=%v isErr=%t: %s", opened, err, isErr, text)
			}
			switch mode {
			case "seen":
				if !strings.Contains(text, "recorded in this clone's pending log") || len(ixPending(t, c)) != 1 {
					t.Fatalf("missing pending: %s", text)
				}
			default:
				if c.hasRef(wsindex.PendingRef) || c.hasRef(wsindex.CacheRef) {
					t.Fatal("canceled entry created refs")
				}
				cl, err := wsindex.Open(context.Background(), c.root, wsindex.Options{})
				if err != nil {
					t.Fatal(err)
				}
				if cl.ExistingCloneID(context.Background()) != "" {
					t.Fatal("canceled entry created clone id")
				}
				if mode == "no-origin" && strings.Contains(text, "ticket-index:") {
					t.Fatalf("no-origin became an error: %s", text)
				}
				if mode == "never-seen" && !strings.Contains(text, "was not recorded in the index") {
					t.Fatalf("never-seen cancellation became absence: %s", text)
				}
				for _, name := range []string{"clone-id.lock", "state.json"} {
					data, err := os.ReadFile(filepath.Join(c.root, ".git", wsindex.Namespace, name))
					if err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					if err == nil && (name == "clone-id.lock" || strings.Contains(string(data), "absent_at")) {
						t.Fatalf("cancellation left %s: %s", name, data)
					}
				}
			}
		})
	}
}

func ixObserveRemoteAbort(c *ixCheckout) *error {
	var remoteErr error
	c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
		out, err := c.runner.Run(ctx, dir, cmd)
		if cmd.Remote {
			remoteErr = err
		}
		return out, err
	})
	return &remoteErr
}

func ixRequireRemoteAbort(t *testing.T, err error) {
	t.Helper()
	var gitErr *wsindex.GitError
	if !errors.As(err, &gitErr) || !gitErr.TimedOut || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("real Git child did not report deadline abort: %v", err)
	}
}
