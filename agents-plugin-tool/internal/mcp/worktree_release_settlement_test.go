package mcp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Scope the Done observation to the runner. The handler and checkout
// reservation also consult Done before the settlement select is reached.
type settlementReleaseRunner struct {
	*wsagent.Runner
	waiting chan struct{}
}

func (r *settlementReleaseRunner) CloseIdleWorktreeChildren(ctx context.Context, target, key string) error {
	observed := &drainObservedContext{Context: ctx, entered: r.waiting}
	return r.Runner.CloseIdleWorktreeChildren(observed, target, key)
}

func TestWorktreeReleaseSettlementSuccess(t *testing.T) {
	testWorktreeReleaseSettlement(t, false)
}

func TestWorktreeReleaseSettlementCancellation(t *testing.T) {
	testWorktreeReleaseSettlement(t, true)
}

func testWorktreeReleaseSettlement(t *testing.T, cancelRelease bool) {
	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	root, base := worktreeFixture(t)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: "claude"})
	t.Cleanup(s.Close)
	key := mailboxLogin(t, s, 1, root)
	const branch = "impl/test/release-settlement"
	acq := acquireForTest(t, s, 2, key, base, branch)
	t.Cleanup(func() { childWorktreeLeases.forget(acq.Path) })
	draft := writeDraft(t, acq.Path)

	runner, childID, publish := holdSettlementAfterMail(t, s, key, acq.Path)
	ctx, cancel := wstestutil.WaitContext(t)
	done := make(chan struct{})
	var resp response
	defer func() {
		cancel()
		publish()
		wstestutil.WaitSignal(t, "join release handler", done)
	}()
	go func() {
		defer close(done)
		resp = s.handleWorktreeRelease(ctx, json.RawMessage("4"), map[string]any{"session_key": key, "path": acq.Path})
	}()
	select {
	case <-runner.waiting:
	case <-done:
		t.Fatalf("release returned before waiting for settlement: %+v", resp)
	case <-ctx.Done():
		t.Fatal("release never reached the settlement wait")
	}

	checkUnchanged := func() {
		t.Helper()
		if got, err := os.ReadFile(draft); err != nil || string(got) != "uncommitted work\n" {
			t.Fatalf("draft changed: %q, err = %v", got, err)
		}
		if closed, ok := runner.AgentClosedAt(childID); !ok || closed != "" {
			t.Fatalf("child prematurely closed: found=%v closed=%q", ok, closed)
		}
	}
	checkUnchanged()
	checkSettlementReservation(t, s, acq.Path, true)
	if cancelRelease {
		cancel()
	} else {
		publish()
	}
	wstestutil.WaitSignal(t, "release handler returned", done)
	checkSettlementReservation(t, s, acq.Path, false)
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if cancelRelease {
		if !toolIsError(t, string(raw)) || !strings.Contains(toolText(t, string(raw)), context.Canceled.Error()) {
			t.Fatalf("canceled release: %s", raw)
		}
		checkUnchanged()
		assertAcquiredLease(t, s, acq, branch, key)
		return
	}
	if toolIsError(t, string(raw)) || !strings.Contains(toolText(t, string(raw)), "detached: true") {
		t.Fatalf("release after publication: %s", raw)
	}
	rec, ok := runner.RecordByReplyID(childID)
	if !ok || rec.ClosedAt == "" || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wsagent.TurnDone {
		t.Fatalf("expected settled, closed child: found=%v closed=%q open=%v last=%+v", ok, rec.ClosedAt, rec.TurnOpen, rec.LastTurn)
	}
	if _, err := os.Stat(draft); !os.IsNotExist(err) {
		t.Fatalf("release did not clean draft: %v", err)
	}
	if lease, err := readWorktreeLease(context.Background(), s.gitRunner(), acq.Path); err != nil || lease != nil {
		t.Fatalf("lease after release = %+v, err = %v", lease, err)
	}
}

// Keep the child in its mail callback after the parent can read the reply
// and before the runner can checkpoint the turn.
func holdSettlementAfterMail(t *testing.T, s *Server, key, path string) (*settlementReleaseRunner, string, func()) {
	t.Helper()
	mailbox, err := wsmailbox.OpenPersistent(wsmailbox.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mailbox.Close(); err != nil {
			t.Error(err)
		}
	})
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	backend := &batchTestBackend{procs: make(chan batchTestProcess, 1)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = backend
	posted, resume := make(chan struct{}), make(chan struct{})
	publish := sync.OnceFunc(func() { close(resume) })
	holdCtx, stopHold := wstestutil.WaitContext(t)
	hold := sync.OnceFunc(func() {
		close(posted)
		select {
		case <-resume:
		case <-holdCtx.Done():
			t.Error("child mail barrier expired before checkpoint")
		}
		stopHold()
	})
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Keys: NewAgentKeyStore(), TierRoles: PackagedTierRoles,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		ChildMail: func(recipient string, env wsmailbox.Envelope, collection *wsagent.CollectionMailHold) error {
			if err := PostChildMail(recipient, env, collection); err != nil {
				t.Errorf("post child mail: %v", err)
				return err
			}
			hold()
			return nil
		},
	})
	daemon := httptest.NewServer(runner.Handler())
	t.Cleanup(daemon.Close)
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	t.Cleanup(runner.Close)
	t.Cleanup(publish)
	observed := &settlementReleaseRunner{Runner: runner, waiting: make(chan struct{})}
	s.agents, s.callerBinding = runner, runner
	s.worktreeChildren = observed

	out := callToolWithKey(t, s, 3, key, "agent.spawn", map[string]any{
		"prompt": "initial-work", "tier": "small", "authority": "workdir-write", "worktree": path,
	})
	if !strings.Contains(out, "spawned agent ") {
		t.Fatalf("spawn: %s", out)
	}
	proc := backend.next(t)
	childID := wsmailbox.ReplyID(proc.key)
	wstestutil.Wait(t, "child prompt sent", func() (bool, string) {
		_, sends := backend.counts()
		return len(sends) > 0, "no prompt yet"
	})
	backend.finish(proc.proc, "work complete")
	wstestutil.WaitSignal(t, "completion mail admitted", posted)
	queue, err := s.mailboxPaths().Store().ReplyQueue(wsmailbox.ReplyID(key))
	if err != nil || len(queue) != 1 || queue[0].ReplyTo != wsagent.AgentAddress(childID) || queue[0].Content != "work complete" {
		t.Fatalf("parent queue = %+v, err = %v", queue, err)
	}
	rec, err := wsagent.ReadRecord(dir, childID)
	if err != nil || !rec.TurnOpen || rec.LastTurn != nil {
		t.Fatalf("checkpoint at mail delivery: open=%v last=%+v err=%v", rec.TurnOpen, rec.LastTurn, err)
	}
	return observed, childID, publish
}

func checkSettlementReservation(t *testing.T, s *Server, path string, held bool) {
	t.Helper()
	lock, err := worktreeReleaseLock(context.Background(), s.gitRunner(), path)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := lock.TryRLock()
	if locked {
		if err := lock.Unlock(); err != nil {
			t.Fatal(err)
		}
	}
	if err != nil || locked == held {
		t.Fatalf("release held=%v: TryRLock=%v, err=%v", held, locked, err)
	}
	job, err := execjob.Launch(execjob.LaunchOptions{Root: path, Cmd: "git", Args: []string{"--version"}})
	if err == nil && !job.ResultReady {
		key := job.ExecKey
		wstestutil.Wait(t, "exec probe finished", func() (bool, string) {
			job, err = execjob.Result(path, key)
			return err != nil || job.ResultReady, job.Status
		})
	}
	if held {
		if err == nil || !strings.Contains(err.Error(), execjob.FenceReleasing) {
			t.Fatalf("exec during settlement: %+v, err=%v", job, err)
		}
	} else if err != nil || job.Error != "" || job.ExitCode != 0 {
		t.Fatalf("exec after release handler: %+v, err=%v", job, err)
	}
}
