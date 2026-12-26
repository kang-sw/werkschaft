package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Every credential here is minted by a test's own runner for a fake worker
// process, and no failure message prints one. Each surface is built before the
// worker starts, so it must read the runner's current values, not a copy.

// liveWorkerToken starts a fake Claude worker under the fixture's lead and
// returns the credential the runner gave it.
func (f *callerBindingFixture) liveWorkerToken(t *testing.T) string {
	t.Helper()
	lead := f.hello
	lead.Conversation = f.lead
	if text := bindingToolText(t, f.accept(t, lead), "agent.spawn", map[string]any{"session_key": f.leadKey, "prompt": "work", "tier": "claude.small", "authority": "read-only"}); !strings.Contains(text, "id:") {
		t.Fatalf("spawn = %s", text)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case spec := <-f.starts:
		if spec.WSMCP == nil || len(spec.WSMCP.Env[wsagent.EnvPiToken]) != 64 {
			t.Fatal("the worker has no capability token")
		}
		return spec.WSMCP.Env[wsagent.EnvPiToken]
	case <-ctx.Done():
		t.Fatal("the worker did not start")
		return ""
	}
}

func liveWiringDigest() string {
	sum := sha256.Sum256([]byte("synthetic wiring digest"))
	return hex.EncodeToString(sum[:])
}

func liveWiringText(token string) string {
	return "digest " + liveWiringDigest() + " value " + token + " end"
}

// checkLiveWiring checks that got holds the wiring text with only the value
// masked, by mask.
func checkLiveWiring(t *testing.T, surface, got, token, mask string) {
	t.Helper()
	if strings.Contains(got, token) {
		t.Errorf("%s: the live value is readable", surface)
	}
	if !strings.Contains(got, liveWiringText(mask)) {
		t.Errorf("%s: the masked text with its digest is missing", surface)
	}
}

// Every connection kind gets the lookup, also the ones that get no runner
// handle: a worker's, a forwarding worker's and one from a worker's exec job.
func TestLiveTokenLookupReachesEveryConnection(t *testing.T) {
	f := newCallerBindingFixture(t)
	forwarding := f.hello
	forwarding.Conversation = f.worker
	forwarding.WorkerMCP = &wsdashboard.WorkerMCPBinding{
		Admit:       func(string) func() { return func() {} },
		Credentials: func(string) (string, string, bool) { return "", "", false },
	}
	fromExec := f.hello
	fromExec.Env = envMap(wsharnessenv.WorkerExec(envList(f.hello.Env)))
	capability := f.helloWith(map[string]string{wsagent.EnvPiToken: "synthetic-capability", wsagent.EnvPiEndpoint: f.daemon})
	cli := func(hello wsdashboard.ProxyHello) mcp.ServerOptions {
		return (&hostedCLI{hello: hello, host: f.host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: envList(hello.Env)}).serverOptions(hello.Cwd)
	}
	connections := []struct {
		name   string
		opts   mcp.ServerOptions
		runner bool
	}{
		{"launcher", f.host.mcpOptions(f.hello), true},
		{"worker", f.host.mcpOptions(capability), false},
		{"forwarding worker", f.host.mcpOptions(forwarding), false},
		{"worker exec job", f.host.mcpOptions(fromExec), false},
		{"command line", cli(f.hello), true},
		{"command line in a worker exec job", cli(fromExec), false},
	}
	token := f.liveWorkerToken(t)
	for _, c := range connections {
		if (c.opts.Agents != nil) != c.runner {
			t.Errorf("%s: runner handle given = %t, want %t", c.name, c.opts.Agents != nil, c.runner)
		}
		if !c.opts.LiveTokens.Enabled() {
			t.Errorf("%s: no live value is known", c.name)
		}
		checkLiveWiring(t, c.name, c.opts.LiveTokens.Mask(liveWiringText(token)), token, wsredact.Mask)
	}

	// Mail sent over a connection with no runner handle is stored masked.
	server := f.accept(t, fromExec)
	bindingToolText(t, server, "mailbox.send", map[string]any{"session_key": f.workerKey, "to": wsmailbox.ReplyIDPrefix + f.lead, "content": liveWiringText(token)})
	checkLiveWiring(t, "stored mail", bindingToolText(t, server, "mailbox.history", map[string]any{"session_key": f.workerKey, "body": true}), token, wsredact.Mask)
	if err := filepath.WalkDir(f.hello.Env["WS_CACHE_HOME"], func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), token) {
			t.Errorf("%s holds the live value", filepath.Base(path))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLiveTokenLookupReachesTheEphemeralPool(t *testing.T) {
	f := newCallerBindingFixture(t)
	opts := daemonEphemeralPoolOptions(f.runner, nil, nil, t.TempDir())
	token := f.liveWorkerToken(t)
	checkLiveWiring(t, "ephemeral pool", opts.LiveTokens.Mask(liveWiringText(token)), token, wsredact.Mask)
}

// liveEchoHolders starts nothing: each child writes its last argument and
// exits.
type liveEchoHolders struct {
	execjob.HostedHolders // Nothing else is called.
	hosted                *execjob.Hosted

	mu   sync.Mutex
	n    int
	last string
}

func (h *liveEchoHolders) Scan()                  {}
func (h *liveEchoHolders) List() wsholder.Listing { return wsholder.Listing{} }
func (h *liveEchoHolders) Stop(string) error      { return nil }
func (h *liveEchoHolders) Replay(string) error    { return nil }

func (h *liveEchoHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.n++
	return fmt.Sprintf("synthetic-%d", h.n), nil
}

func (h *liveEchoHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	text, code := spec.Argv[len(spec.Argv)-1], 0
	h.mu.Lock()
	h.last = text
	h.mu.Unlock()
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: []byte(text)})
	h.hosted.HolderEvent(id, wsholder.Event{Event: "exit", Seq: 2, ExitCode: &code})
	return wsholder.ChildStatus{State: "running", PID: 123}, nil
}

// The daemon's hosted exec masks what a worker's job prints; the job itself gets
// the raw argument. (A lead's job would wait for an approval here.)
func TestLiveTokenLookupReachesHostedExec(t *testing.T) {
	old, lockRoot := newHostedLockProjection, t.TempDir()
	newHostedLockProjection = func() (*wslockview.Projector, error) { return wslockview.New(lockRoot) }
	t.Cleanup(func() { newHostedLockProjection = old })
	f := newCallerBindingFixture(t)
	holders, link := &liveEchoHolders{}, &hostedExecLink{}
	hosted := openHostedExecWithHolders(t.TempDir(), holders, f.runner, link, io.Discard, nil)
	if hosted == nil {
		t.Fatal("hosted exec did not open")
	}
	t.Cleanup(func() { _ = hosted.Close(); _ = link.locks.Load().Close() })
	holders.hosted = hosted
	f.host.exec.Store(hosted)
	hello := f.hello
	hello.Conversation, hello.ExecCutover = f.worker, wsagent.BackendAgy
	server := f.accept(t, hello)
	token := f.liveWorkerToken(t)
	reply := bindingToolText(t, server, "exec.run", map[string]any{"session_key": f.workerKey, "exe": "/bin/fake", "args": []string{liveWiringText(token)}})
	holders.mu.Lock()
	raw := holders.last == liveWiringText(token)
	holders.mu.Unlock()
	if !raw {
		t.Fatalf("the job did not get the raw argument: %s", strings.ReplaceAll(reply, token, "<value>"))
	}
	checkLiveWiring(t, "exec output", reply, token, strings.Repeat("*", len(token)))
	checkLiveWiring(t, "exec command", reply, token, wsredact.Mask)
}

// The daemon's own stores take the lookup from the agent host it starts with:
// audit rows and memos are stored masked, and history is read masked.
func TestLiveTokenLookupReachesTheDaemonStores(t *testing.T) {
	f := newCallerBindingFixture(t)
	dir := t.TempDir()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.50.2", LockWait: 200 * time.Millisecond,
		Log: io.Discard, Proxy: f.host, Agents: &tokenAgents{Runner: f.runner}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	token := f.liveWorkerToken(t)
	text, ctx := liveWiringText(token), context.Background()

	ev, err := wsaudit.NewEnvelope(f.lead, wsagent.BackendAgy, time.Now(), wsaudit.KindToolResult)
	if err != nil {
		t.Fatal(err)
	}
	ev.Out = text
	if err := d.AuditSink().Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := d.AuditStore().Flush(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := d.AuditStore().View(ctx, f.lead)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(view.Events))
	}
	checkLiveWiring(t, "audit", view.Events[0].Out, token, wsredact.Mask)

	memo, _, err := d.AddGlobalMemo(ctx, text, "")
	if err != nil {
		t.Fatal(err)
	}
	checkLiveWiring(t, "memo", memo.Text, token, wsredact.Mask)

	// This row is raw on disk, as one written before the value was known.
	if err := wslive.AppendRing(wslive.RingDir(wsdashboard.SessionDir(dir, f.lead)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: text}}); err != nil {
		t.Fatal(err)
	}
	read, err := d.TranscriptRead(ctx, wsdashboard.TranscriptReadRequest{CallerReplyID: f.lead, CallerWSKey: f.leadKey, Source: wsdashboard.TranscriptSourceRing})
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Records) != 1 {
		t.Fatalf("history rows = %d, want 1", len(read.Records))
	}
	checkLiveWiring(t, "history", read.Records[0].Text, token, wsredact.Mask)
}
