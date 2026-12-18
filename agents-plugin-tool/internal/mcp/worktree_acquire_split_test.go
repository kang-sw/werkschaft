package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type provisioningOutcome struct {
	result worktreeAcquireResult
	err    error
}

func startProvisioningAcquire(t *testing.T, run func() (worktreeAcquireResult, error)) (func() provisioningOutcome, <-chan struct{}) {
	t.Helper()
	var outcome provisioningOutcome
	done := make(chan struct{})
	go func() {
		defer close(done)
		outcome.result, outcome.err = run()
	}()
	join := func() provisioningOutcome {
		t.Helper()
		wstestutil.WaitSignal(t, "provisioning acquisition completes", done)
		return outcome
	}
	return join, done
}

func provisioningResponseOK(t *testing.T, name string, resp response) string {
	t.Helper()
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if toolIsError(t, string(raw)) || jsonrpcHasError(t, string(raw)) {
		t.Fatalf("%s failed while another checkout materialized: %s", name, raw)
	}
	return toolText(t, string(raw))
}

// This executable supplies a portable, event-driven hook and grandchild.
// Live TCP connections prove both processes reached their blocking point;
// EOF proves cancellation ended them without probing PIDs or sleeping.
func TestWorktreeProvisioningChildProcess(t *testing.T) {
	t.Parallel()

	var args []string
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) && os.Args[i+1] == "provisioning-peer" {
			args = os.Args[i+2:]
			break
		}
	}
	if len(args) != 2 {
		return
	}
	mode, address := args[0], args[1]
	branch := "-"
	if mode != "leaf" {
		out, err := exec.Command("git", "symbolic-ref", "--short", "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("hook HEAD is not attached: %s %v", out, err)
		}
		branch = strings.TrimSpace(string(out))
	}
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "%s %d %s\n", mode, os.Getpid(), branch); err != nil {
		t.Fatal(err)
	}
	if mode == "tree" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWorktreeProvisioningChildProcess$", "--", "provisioning-peer", "leaf", address)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
	}
	// Closing the parent fixture socket releases a successful hook; failure
	// tests keep both sockets open so process-tree cancellation must end them.
	_, _ = io.Copy(io.Discard, conn)
}

type provisioningPeer struct {
	mode, branch string
	pid          int
	conn         net.Conn
	closed       chan struct{}
	err          error
}

type provisioningPeerFixture struct {
	address string
	events  chan *provisioningPeer
	seen    map[string]*provisioningPeer
}

func newProvisioningPeerFixture(t *testing.T) *provisioningPeerFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fx := &provisioningPeerFixture{
		address: listener.Addr().String(), events: make(chan *provisioningPeer, 4),
		seen: make(map[string]*provisioningPeer),
	}
	var mu sync.Mutex
	var connections []net.Conn
	var peers []*provisioningPeer
	var readers sync.WaitGroup
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, conn)
			mu.Unlock()
			readers.Add(1)
			go func() {
				defer readers.Done()
				defer conn.Close()
				r := bufio.NewReader(conn)
				line, err := r.ReadString('\n')
				p := &provisioningPeer{conn: conn, closed: make(chan struct{}), err: err}
				if err == nil {
					_, p.err = fmt.Sscanf(line, "%s %d %s", &p.mode, &p.pid, &p.branch)
				}
				mu.Lock()
				peers = append(peers, p)
				mu.Unlock()
				fx.events <- p
				_, _ = io.Copy(io.Discard, r)
				close(p.closed)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		wstestutil.WaitSignal(t, "hook fixture listener exits", accepted)
		mu.Lock()
		allPeers := slices.Clone(peers)
		allConnections := slices.Clone(connections)
		mu.Unlock()
		for _, p := range allPeers {
			select {
			case <-p.closed:
			default:
				if p.pid > 0 {
					_ = execjob.KillTree(p.pid)
				}
			}
		}
		for _, conn := range allConnections {
			_ = conn.Close()
		}
		done := make(chan struct{})
		go func() { readers.Wait(); close(done) }()
		wstestutil.WaitSignal(t, "hook fixture socket readers exit", done)
	})
	return fx
}

func (fx *provisioningPeerFixture) wait(t *testing.T, mode string) *provisioningPeer {
	t.Helper()
	wstestutil.Wait(t, mode+" hook process reaches its socket barrier", func() (bool, string) {
		for {
			select {
			case p := <-fx.events:
				if p.err != nil {
					t.Fatalf("hook handshake: %v", p.err)
				}
				fx.seen[p.mode] = p
			default:
				_, ready := fx.seen[mode]
				return ready, fmt.Sprintf("connected modes=%v", fx.seen)
			}
		}
	})
	return fx.seen[mode]
}

func (fx *provisioningPeerFixture) argv(mode string) []string {
	return []string{os.Args[0], "-test.run=^TestWorktreeProvisioningChildProcess$", "--", "provisioning-peer", mode, fx.address}
}

func TestWorktreeAcquireSlowPhaseBAllowsMutationHandlers(t *testing.T) {
	if testing.Short() {
		t.Skip("real Git handlers and hook subprocess")
	}
	resetProvisioningHooksForTest(t)
	useLeadProfile(t)
	s, _, base, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	commit := acquireForTest(t, s, 1, key, base, "impl/test/split-commit")
	move := acquireForTest(t, s, 2, key, base, "impl/test/split-move")
	release := acquireForTest(t, s, 3, key, base, "impl/test/split-release")
	mustWrite(t, commit.Path, "owned.txt", "commit while materialization is blocked\n")
	mustWrite(t, move.Path, "ai-docs/tickets/idea/260101-feat-split.md", ixTicket("Split"))
	runGit(t, move.Path, "add", ".")
	runGit(t, move.Path, "commit", "-m", "seed move ticket")
	fx := newProvisioningPeerFixture(t)
	slowProfile := map[string]any{"hooks": map[string]any{
		"post_provision": []any{map[string]any{"argv": fx.argv("gate")}},
	}}
	if resp := callToolOnce(t, s, 4, "config.tune", map[string]any{
		"session_key": key, "key": worktreeProfilePrefix + "split-slow", "scope": "project", "value": slowProfile,
	}); toolIsError(t, resp) {
		t.Fatalf("configure slow profile: %s", resp)
	}
	branch := "impl/test/split-slow"
	var slowPath string
	phaseA := make(chan struct{})
	afterWorktreePhaseA = func(path string) {
		if wt := wsgit.WorktreeAdminDirNoSpawn(path); wt != "" {
			st, found, _ := readWorktreeProvisionState(wt)
			if found && st.Branch == branch {
				slowPath = path
				close(phaseA)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var slow response
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		slow = s.handleWorktreeAcquire(ctx, json.RawMessage("5"), map[string]any{
			"session_key": key, "base": base, "profile": "split-slow", "target_branch": branch, "format": "json",
		})
	}()
	var gate *provisioningPeer
	t.Cleanup(func() {
		cancel()
		if gate != nil {
			_ = gate.conn.Close()
		}
		wstestutil.WaitSignal(t, "slow handler joined before fixture cleanup", finished)
	})
	wstestutil.WaitSignal(t, "slow acquire releases global locks after Phase A", phaseA)
	gate = fx.wait(t, "gate")
	if gate.branch != branch {
		t.Fatalf("post_provision observed %q; want attached %s", gate.branch, branch)
	}
	assertProvisioningReserved(t, slowPath)

	// The hook is known to be blocked. Every public handler must complete
	// before its socket is released, proving neither global lock leaked.
	handlerCtx, stopHandlers := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer stopHandlers()
	id := json.RawMessage("6")
	provisioningResponseOK(t, "commit", s.handleGitCommit(handlerCtx, id, map[string]any{
		"session_key": commit.WorkerKey, "paths": []any{"owned.txt"},
		"expected_branch": "impl/test/split-commit", "title": "test: commit while materializing",
		"ai_context": []any{"independent checkout may commit during Phase B"},
	}, nil))
	provisioningResponseOK(t, "tickets.move", s.handleTicketsMove(handlerCtx, id, map[string]any{
		"session_key": move.WorkerKey, "stem": "260101-feat-split", "to": "todo",
	}, nil))
	provisioningResponseOK(t, "release", s.handleWorktreeRelease(handlerCtx, id, map[string]any{
		"session_key": key, "path": release.Path,
	}))
	text := provisioningResponseOK(t, "second acquire", s.handleWorktreeAcquire(handlerCtx, id, map[string]any{
		"session_key": key, "base": base, "profile": "full", "target_branch": "impl/test/split-other", "format": "json",
	}))
	var other worktreeAcquireResult
	if err := json.Unmarshal([]byte(text), &other); err != nil {
		t.Fatal(err)
	}
	if pathsEqual(other.Path, slowPath) {
		t.Fatal("second acquire reused provisioning checkout")
	}
	same := s.handleWorktreeAcquire(handlerCtx, id, map[string]any{
		"session_key": key, "base": base, "profile": "full", "target_branch": branch,
	})
	raw, _ := json.Marshal(same)
	if !toolIsError(t, string(raw)) || !strings.Contains(toolText(t, string(raw)), "checked out") {
		t.Fatalf("concurrent same-branch acquire bypassed attached HEAD: %s", raw)
	}
	select {
	case <-finished:
		t.Fatal("slow hook unexpectedly finished before release")
	default:
	}
	assertProvisioningReserved(t, slowPath)
	if got := strings.TrimSpace(string(runGitOutput(t, commit.Path, "show", "--format=", "--name-only", "HEAD"))); got != "owned.txt" {
		t.Fatalf("concurrent commit staged another worktree's changes: %q", got)
	}
	assertExists(t, move.Path, "ai-docs/tickets/todo/260101-feat-split.md", true)
	if err := gate.conn.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "slow handler publishes after hook release", finished)
	var acquired worktreeAcquireResult
	if err := json.Unmarshal([]byte(provisioningResponseOK(t, "slow acquire", slow)), &acquired); err != nil {
		t.Fatal(err)
	}
	assertAcquiredLease(t, s, acquired, branch, key)
	assertProvisioningCleared(t, slowPath)
}

func TestWorktreeAcquireDisconnectFinishesUnleasedDetached(t *testing.T) {
	if testing.Short() {
		t.Skip("real hook subprocess")
	}
	resetProvisioningHooksForTest(t)
	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	fx := newProvisioningPeerFixture(t)
	profile := hookProfile(t, "disconnect", nil, map[string][]map[string]any{
		worktreeHookPostAcquire: {hook(fx.argv("gate"))},
	})
	// The test releases the real hook explicitly; this is not a timing test.
	worktreeDisconnectFinishTimeout = time.Hour
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	var minted atomic.Int32
	var path string
	phaseA := make(chan struct{})
	afterWorktreePhaseA = func(p string) { path = p; close(phaseA) }
	join, finished := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) {
		return acquireWorktree(ctx, wsgit.ExecRunner{}, nil, root, "develop", "disconnect-target", profile, pool, "parent",
			func(string) (string, error) { minted.Add(1); return "unexpected-worker", nil })
	})
	var gate *provisioningPeer
	t.Cleanup(func() {
		disconnect()
		if gate != nil {
			_ = gate.conn.Close()
		}
		wstestutil.WaitSignal(t, "disconnected acquisition joined before tempdir cleanup", finished)
	})
	wstestutil.WaitSignal(t, "disconnected acquisition enters Phase B", phaseA)
	gate = fx.wait(t, "gate")
	if gate.branch != "disconnect-target" {
		t.Fatalf("post_acquire saw %s", gate.branch)
	}
	disconnect()
	// The real hook has reached its blocking receive, so this negative check
	// is tied to a known fixture state rather than scheduler timing.
	assertProvisioningReserved(t, path)
	select {
	case <-finished:
		t.Fatal("caller cancellation discarded detached finish instead of waiting for the hook")
	default:
	}
	_ = gate.conn.Close()
	outcome := join()
	if !errors.Is(outcome.err, context.Canceled) || minted.Load() != 0 || outcome.result.WorkerKey != "" {
		t.Fatalf("disconnect published key/lease or lost caller cancellation: %+v minted=%d", outcome, minted.Load())
	}
	if wtBranch(t, path) != "HEAD" {
		t.Fatal("disconnected checkout still reserves target branch")
	}
	if lease, err := readWorktreeLease(context.Background(), wsgit.ExecRunner{}, path); err != nil || lease != nil {
		t.Fatalf("disconnected checkout has a lease: %+v %v", lease, err)
	}
	if status := strings.TrimSpace(string(runGitOutput(t, path, "status", "--porcelain"))); status != "" {
		t.Fatalf("disconnected checkout is dirty: %s", status)
	}
	assertExists(t, path, "src/y.go", true)
	assertProvisioningCleared(t, path)
	afterWorktreePhaseA = nil
	// Keep the same profile partition but omit its deliberate blocking hook.
	profile.Definition.Hooks = nil
	later, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "later-target", profile, pool)
	if err != nil || !later.Reused || !pathsEqual(later.Path, path) {
		t.Fatalf("disconnect finish wasted its reusable checkout: %+v %v", later, err)
	}
}

func TestWorktreeAcquireDisconnectTimeoutKillsDescendants(t *testing.T) {
	for _, mode := range []string{"hook", "materialization"} {
		t.Run(mode, func(t *testing.T) {
			if testing.Short() {
				t.Skip("hook and grandchild subprocesses")
			}
			resetProvisioningHooksForTest(t)
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			fx := newProvisioningPeerFixture(t)
			profile := hookProfile(t, "timeout", nil, map[string][]map[string]any{
				worktreeHookPostProvision: {hook(fx.argv("tree"))},
			})
			var runner wsgit.Runner = wsgit.ExecRunner{}
			if mode == "materialization" {
				profile = builtinProfile(t, worktreeProfileFull)
				var injected atomic.Bool
				runner = wsgit.ExecRunner{Output: func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
					if slices.Contains(args, "reset") && slices.Contains(args, "--hard") && injected.CompareAndSwap(false, true) {
						// Preserve Phase B's actual command configuration and cancellation
						// hook; replace only the executable with a blocked process tree.
						cmd.Dir = cmd.Args[2] // ExecRunner's -C <worktree> argument.
						cmd.Path, cmd.Args = os.Args[0], fx.argv("tree")
					}
					return cmd.CombinedOutput()
				}}
			}
			worktreeDisconnectFinishTimeout = time.Millisecond
			ctx, disconnect := context.WithCancel(context.Background())
			defer disconnect()
			var path string
			phaseA := make(chan struct{})
			afterWorktreePhaseA = func(p string) { path = p; close(phaseA) }
			join, finished := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) {
				return acquireWorktree(ctx, runner, nil, root, "develop", "timeout-target", profile, pool, "parent",
					func(string) (string, error) { return "", errors.New("timed-out acquisition reached mint") })
			})
			t.Cleanup(func() {
				disconnect()
				wstestutil.WaitSignal(t, "timed-out hook acquisition joined", finished)
			})
			wstestutil.WaitSignal(t, "timeout acquisition enters Phase B", phaseA)
			parent, child := fx.wait(t, "tree"), fx.wait(t, "leaf")
			assertProvisioningReserved(t, path)
			if mode == "materialization" {
				assertExists(t, path, "src/y.go", false)
			}
			disconnect()
			outcome := join()
			if outcome.err == nil || !strings.Contains(outcome.err.Error(), "disconnect finish timeout") {
				t.Fatalf("timeout was not surfaced: %+v", outcome)
			}
			// Both connections stay open in this test; only process termination can
			// produce EOF, including the descendant that inherited hook stdout.
			wstestutil.WaitSignal(t, "hook process terminated", parent.closed)
			wstestutil.WaitSignal(t, "hook grandchild terminated", child.closed)
			if wtBranch(t, path) != "HEAD" {
				t.Fatal("timeout did not free the attached branch")
			}
			if status := strings.TrimSpace(string(runGitOutput(t, path, "status", "--porcelain"))); status != "" {
				t.Fatalf("timeout cleanup left dirty checkout: %s", status)
			}
			marker, err := readWorktreeMarker(context.Background(), wsgit.ExecRunner{}, path)
			if err != nil || marker == nil || marker.Quarantine == nil {
				t.Fatalf("timeout not quarantined: %+v %v", marker, err)
			}
			assertProvisioningCleared(t, path)
			removed, err := removeWorktree(context.Background(), wsgit.ExecRunner{}, nil, path, pool, 24*time.Hour, time.Now(), lookupOf(profile))
			if err != nil || !removed.Removed {
				t.Fatalf("timed-out checkout is not removable: %+v %v", removed, err)
			}

		})
	}
}

func TestWorktreeAcquireTimeoutBeforeFreshMaterializationCleansEmptyIndex(t *testing.T) {
	resetProvisioningHooksForTest(t)
	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	worktreeDisconnectFinishTimeout = time.Millisecond
	var path string
	phaseA := make(chan struct{})
	afterWorktreePhaseA = func(p string) { path = p; close(phaseA) }
	var blocked atomic.Bool
	entered := make(chan struct{})
	cleanedWithLiveContext := false
	runner := acquireRunnerFunc(func(callCtx context.Context, dir string, args ...string) ([]byte, error) {
		if dir != root && slices.Contains(args, "reset") && slices.Contains(args, "--hard") && blocked.CompareAndSwap(false, true) {
			close(entered)
			<-callCtx.Done()
			return nil, callCtx.Err()
		}
		if blocked.Load() && slices.Contains(args, "reset") && slices.Contains(args, "--hard") && callCtx.Err() == nil {
			cleanedWithLiveContext = true
		}
		return (wsgit.ExecRunner{}).RunGit(callCtx, dir, args...)
	})
	join, finished := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) {
		return acquireWorktree(ctx, runner, nil, root, "develop", "pre-materialization", builtinProfile(t, worktreeProfileFull), pool, "parent",
			func(string) (string, error) { return "", errors.New("timeout reached mint") })
	})
	t.Cleanup(func() { disconnect(); wstestutil.WaitSignal(t, "pre-materialization acquire joined", finished) })
	wstestutil.WaitSignal(t, "fresh checkout registered without checkout", phaseA)
	wstestutil.WaitSignal(t, "first reset blocked before materialization", entered)
	assertExists(t, path, "src/y.go", false)
	disconnect()
	outcome := join()
	if outcome.err == nil || !strings.Contains(outcome.err.Error(), "disconnect finish timeout") || !cleanedWithLiveContext {
		t.Fatalf("timeout cleanup reused failed context or failed to report timeout: %+v independentCleanup=%v", outcome, cleanedWithLiveContext)
	}
	if wtBranch(t, path) != "HEAD" {
		t.Fatal("failed empty-index checkout remains attached")
	}
	assertExists(t, path, "src/y.go", true)
	if status := strings.TrimSpace(string(runGitOutput(t, path, "status", "--porcelain"))); status != "" {
		t.Fatalf("empty-index cleanup did not materialize a clean checkout: %s", status)
	}
	assertProvisioningCleared(t, path)
	removed, err := removeWorktree(context.Background(), wsgit.ExecRunner{}, nil, path, pool, 24*time.Hour, time.Now(), builtinProfileLookup(t))
	if err != nil || !removed.Removed {
		t.Fatalf("fresh failed checkout cannot be removed: %+v %v", removed, err)
	}
}

func TestWorktreeAcquireStaleProvisioningReuseAndUserLockDiagnostics(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"stale_free", "stale_held", "user"} {
		t.Run(kind, func(t *testing.T) {
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			profile := builtinProfile(t, worktreeProfileFull)
			first, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "seed", profile, pool)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := releaseWorktree(context.Background(), wsgit.ExecRunner{}, nil, first.Path, pool, builtinProfileLookup(t)); err != nil {
				t.Fatal(err)
			}
			admin := wsgit.WorktreeAdminDirNoSpawn(first.Path)
			lock, err := wsgit.WorktreeReleaseLock(context.Background(), wsgit.ExecRunner{}, first.Path)
			if err != nil {
				t.Fatal(err)
			}
			ok, err := lock.TryLock()
			if err != nil || !ok {
				t.Fatalf("crash fixture flock: %v %v", ok, err)
			}
			defer lock.Unlock()
			locked := "user maintenance: preserve these bytes\r\n"
			if kind == "user" {
				if err := os.WriteFile(filepath.Join(admin, "locked"), []byte(locked), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := writeWorktreeProvisionState(admin, worktreeProvisionState{
					Token: "crashed", PID: os.Getpid(), Profile: profile.Name, Branch: "seed",
				}); err != nil {
					t.Fatal(err)
				}
				if err := writeWorktreeProvisionLock(admin, "crashed"); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "stale_held" {
				if err := lock.Unlock(); err != nil {
					t.Fatal(err)
				}
			}
			next, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "next", profile, pool)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "stale_free" {
				if !next.Reused || !pathsEqual(next.Path, first.Path) {
					t.Fatalf("free stale provisioning not reclaimed: %+v", next)
				}
				assertProvisioningCleared(t, first.Path)
				return
			}
			if pathsEqual(next.Path, first.Path) {
				t.Fatal("claimed a user-locked or live-reserved candidate")
			}
			want := "locked"
			if kind == "stale_held" {
				want = "release_lock_busy"
			}
			found := false
			for _, skipped := range next.SkippedCandidates {
				if pathsEqual(skipped.Path, first.Path) && skipped.Reason == want {
					found = true
				}
			}
			if !found {
				t.Fatalf("skip lacks %s diagnostic: %+v", want, next.SkippedCandidates)
			}
			if kind == "user" {
				got, err := os.ReadFile(filepath.Join(admin, "locked"))
				if err != nil || string(got) != locked {
					t.Fatalf("user lock modified: %q %v", got, err)
				}
			} else {
				st, found, err := readWorktreeProvisionState(admin)
				if err != nil || !found || st.Token != "crashed" {
					t.Fatalf("held reservation reclaimed: %+v %v", st, err)
				}
			}
		})
	}
}

func TestWorktreeReleaseRecoversStaleProvisioningWithUnmergedCommits(t *testing.T) {
	t.Parallel()

	for _, userLocked := range []bool{false, true} {
		t.Run(strconv.FormatBool(userLocked), func(t *testing.T) {
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			profile := builtinProfile(t, worktreeProfileFull)
			acquired, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "unmerged", profile, pool)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, acquired.Path, "owned.txt", "keep this committed work\n")
			runGit(t, acquired.Path, "add", "owned.txt")
			runGit(t, acquired.Path, "commit", "-m", "unmerged branch work")
			want := provisioningOID(t, acquired.Path, "HEAD")
			admin := wsgit.WorktreeAdminDirNoSpawn(acquired.Path)
			original := []byte("user lock remains byte-for-byte\r\n")
			if userLocked {
				if err := os.WriteFile(filepath.Join(admin, "locked"), original, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := writeWorktreeProvisionState(admin, worktreeProvisionState{Token: "crash", Profile: profile.Name, Branch: "unmerged"}); err != nil {
					t.Fatal(err)
				}
				if err := writeWorktreeProvisionLock(admin, "crash"); err != nil {
					t.Fatal(err)
				}
			}
			released, err := releaseWorktree(context.Background(), wsgit.ExecRunner{}, nil, acquired.Path, pool, builtinProfileLookup(t))
			if err != nil || !released.Detached {
				t.Fatalf("crashed attached checkout could not be released: %+v %v", released, err)
			}
			if got := provisioningOID(t, root, "unmerged"); got != want {
				t.Fatalf("release lost unmerged commits: %s want %s", got, want)
			}
			assertExists(t, acquired.Path, "owned.txt", true)
			if userLocked {
				got, err := os.ReadFile(filepath.Join(admin, "locked"))
				if err != nil || string(got) != string(original) {
					t.Fatalf("release changed user lock: %q %v", got, err)
				}
			} else {
				assertProvisioningCleared(t, acquired.Path)
			}
		})
	}
}
