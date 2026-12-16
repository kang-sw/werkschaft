package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A synthetic Git inventory keeps worker ordering tests independent of process
// startup speed. Admin files are real so marker/lease reads use production code.
func worktreeListInventory(t *testing.T, count int) (root, pool string, entries []worktreeEntry, runner acquireRunnerFunc) {
	t.Helper()
	t.Setenv("GIT_DIR", "")
	base := t.TempDir()
	root, pool = filepath.Join(base, "main"), filepath.Join(base, "pool")
	var inventory strings.Builder
	fmt.Fprintf(&inventory, "worktree %s\nbranch refs/heads/main\n\n", filepath.ToSlash(root))
	for i := count - 1; i >= 0; i-- {
		path := filepath.Join(pool, fmt.Sprintf("tree-%02d", i))
		admin := filepath.Join(path, ".git")
		if err := os.MkdirAll(admin, 0o755); err != nil {
			t.Fatal(err)
		}
		entry := worktreeEntry{Path: path, Branch: "refs/heads/impl/test/" + filepath.Base(path)}
		if i%2 == 0 {
			entry.Detached, entry.Branch = true, ""
		}
		if i != 0 {
			marker, _ := json.Marshal(worktreeMarker{SchemaVersion: 1, Profile: worktreeProfileFull})
			if err := os.WriteFile(filepath.Join(admin, worktreeMarkerFileName), marker, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		lease, _ := json.Marshal(worktreeLease{SchemaVersion: 1, WorkerKey: "worker", ParentKey: "parent", AcquiredAt: "2026-12-08T00:00:00Z"})
		if err := os.WriteFile(filepath.Join(admin, worktreeLeaseFileName), lease, 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&inventory, "worktree %s\n", filepath.ToSlash(path))
		if entry.Detached {
			inventory.WriteString("detached\n\n")
		} else {
			fmt.Fprintf(&inventory, "branch %s\n\n", entry.Branch)
		}
		entries = append(entries, entry)
	}
	runner = acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch strings.Join(args, " ") {
		case "worktree list --porcelain":
			return []byte(inventory.String()), nil
		case "--no-optional-locks status --porcelain -z":
			return nil, nil
		case "--no-optional-locks log -1 --format=%ct HEAD":
			return []byte("1700000000\n"), nil
		default:
			return nil, fmt.Errorf("unexpected git command at %s: %v", path, args)
		}
	})
	return
}

func worktreeListKeyMtime(string) (time.Time, bool) {
	return time.Unix(1700000001, 0), true
}

func TestWorktreeListDescribeSharesAdminDir(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%v", fallback), func(t *testing.T) {
			_, _, entries, base := worktreeListInventory(t, 1)
			entry := entries[0]
			admin := filepath.Join(entry.Path, ".git")
			if fallback {
				moved := filepath.Join(entry.Path, "admin")
				if err := os.Rename(admin, moved); err != nil {
					t.Fatal(err)
				}
				admin = moved
				if err := os.WriteFile(filepath.Join(entry.Path, ".git"), []byte("invalid gitfile"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var calls []string
			runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
				call := strings.Join(args, " ")
				calls = append(calls, call)
				if call == "--no-optional-locks rev-parse --absolute-git-dir" {
					return []byte(admin), nil
				}
				return base.RunGit(ctx, path, args...)
			})
			got := describePoolWorktree(context.Background(), runner, entry, worktreeListKeyMtime)
			want := []string{"--no-optional-locks status --porcelain -z", "--no-optional-locks log -1 --format=%ct HEAD"}
			if fallback {
				want = append([]string{"--no-optional-locks rev-parse --absolute-git-dir"}, want...)
			}
			if !reflect.DeepEqual(calls, want) || len(got.Warnings) != 0 || got.WorktreeLease == nil || got.Profile != worktreeLegacyLabel {
				t.Fatalf("calls=%v want=%v entry=%+v", calls, want, got)
			}
			t.Logf("per-worktree git calls=%d rev-parse=%v (baseline=4)", len(calls), fallback)
		})
	}
}

func TestWorktreeListAdminDirFallback(t *testing.T) {
	for _, state := range []string{"missing dotgit", "invalid dotgit", "missing admin", "admin is file", "GIT_DIR"} {
		t.Run(state, func(t *testing.T) {
			path := t.TempDir()
			t.Setenv("GIT_DIR", "")
			pointer := filepath.Join(path, "admin")
			switch state {
			case "invalid dotgit":
				mustWrite(t, path, ".git", "not a gitfile")
			case "missing admin", "admin is file":
				mustWrite(t, path, ".git", "gitdir: "+pointer+"\n")
				if state == "admin is file" {
					mustWrite(t, path, "admin", "not a directory")
				}
			case "GIT_DIR":
				if err := os.Mkdir(filepath.Join(path, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("GIT_DIR", pointer)
			}
			calls := 0
			runner := acquireRunnerFunc(func(_ context.Context, _ string, args ...string) ([]byte, error) {
				calls++
				if strings.Join(args, " ") != "rev-parse --absolute-git-dir" {
					t.Fatalf("unexpected fallback: %v", args)
				}
				return []byte(pointer), nil
			})
			got, err := worktreeAdminDir(context.Background(), runner, path)
			if err != nil || got != pointer || calls != 1 {
				t.Fatalf("admin=%q err=%v calls=%d", got, err, calls)
			}
		})
	}
}

func TestWorktreeListAdminDirHonorsCallerGitDir(t *testing.T) {
	_, _, entries, _ := worktreeListInventory(t, 1)
	for _, overlay := range []bool{false, true} {
		t.Run(fmt.Sprintf("overlay=%v", overlay), func(t *testing.T) {
			calls := 0
			runner := wsgit.ExecRunner{
				Environ: func() []string { return []string{"GIT_DIR=caller-admin"} },
				Output: func(_ context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
					calls++
					if strings.Join(args, " ") != "rev-parse --absolute-git-dir" {
						t.Fatalf("unexpected discovery: %v", args)
					}
					return []byte(newProcEnv(cmd.Env).get("GIT_DIR")), nil
				},
			}
			want := "caller-admin"
			if overlay {
				runner.Env = []string{"GIT_DIR=overlay-admin"}
				want = "overlay-admin"
			}
			got, err := worktreeAdminDir(context.Background(), runner, entries[0].Path)
			if err != nil || got != want || calls != 1 {
				t.Fatalf("admin=%q want=%q err=%v calls=%d", got, want, err, calls)
			}
		})
	}
}

func TestWorktreeListParallelMatchesSerial(t *testing.T) {
	root, pool, entries, base := worktreeListInventory(t, worktreeListConcurrency+3)
	var want []worktreeListEntry
	for _, entry := range entries {
		want = append(want, describePoolWorktree(context.Background(), base, entry, worktreeListKeyMtime))
	}
	sort.Slice(want, func(i, j int) bool { return want[i].Path < want[j].Path })

	entered := make(chan struct{}, len(entries))
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var active, peak atomic.Int32
	runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
		if len(args) > 1 && args[1] == "status" {
			n := active.Add(1)
			defer active.Add(-1)
			for prev := peak.Load(); n > prev; prev = peak.Load() {
				if peak.CompareAndSwap(prev, n) {
					break
				}
			}
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return base.RunGit(ctx, path, args...)
	})
	var got worktreeListResult
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, err = listPoolWorktrees(context.Background(), runner, root, pool, worktreeListKeyMtime)
	}()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "listing joined", done) })
	for range worktreeListConcurrency {
		wstestutil.WaitSignal(t, "concurrent worker entered status", entered)
	}
	unblock()
	wstestutil.WaitSignal(t, "parallel listing completed", done)
	if err != nil || !reflect.DeepEqual(got.Worktrees, want) || peak.Load() != worktreeListConcurrency {
		t.Fatalf("err=%v peak=%d got=%+v want=%+v", err, peak.Load(), got.Worktrees, want)
	}
	t.Logf("peak workers=%d; %d sorted entries match serial facts", peak.Load(), len(got.Worktrees))
}

func TestWorktreeListCancellation(t *testing.T) {
	for _, during := range []string{"before discovery", "discovery", "status", "log"} {
		t.Run(during, func(t *testing.T) {
			root, pool, entries, base := worktreeListInventory(t, worktreeListConcurrency+3)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls, blocked atomic.Int32
			entered := make(chan struct{}, len(entries))
			runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
				calls.Add(1)
				call := strings.Join(args, " ")
				if (during == "discovery" && call == "worktree list --porcelain") ||
					(during == "status" && strings.Contains(call, " status ")) ||
					(during == "log" && strings.Contains(call, " log ")) {
					blocked.Add(1)
					entered <- struct{}{}
					<-ctx.Done()
					return nil, errors.New("subprocess terminated")
				}
				return base.RunGit(ctx, path, args...)
			})
			if during == "before discovery" {
				cancel()
			}
			var got worktreeListResult
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				got, err = listPoolWorktrees(ctx, runner, root, pool, worktreeListKeyMtime)
			}()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "canceled listing joined", done) })
			if during != "before discovery" {
				count := worktreeListConcurrency
				if during == "discovery" {
					count = 1
				}
				for range count {
					wstestutil.WaitSignal(t, "subprocess waiting for cancellation", entered)
				}
				cancel()
			}
			wstestutil.WaitSignal(t, "cancellation propagated", done)
			if err != context.Canceled || len(got.Worktrees) != 0 {
				t.Fatalf("err=%v entries=%+v; want context.Canceled without partial warnings", err, got.Worktrees)
			}
			if during == "before discovery" && calls.Load() != 0 {
				t.Fatalf("pre-canceled listing spawned %d git commands", calls.Load())
			}
			if blocked.Load() > worktreeListConcurrency {
				t.Fatalf("cancellation scheduled extra work: %d blocked calls", blocked.Load())
			}
		})
	}
}

func TestWorktreeListHandlerPropagatesContext(t *testing.T) {
	t.Parallel()

	s, _, _, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprintf("deadline=%v", deadline), func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			want := context.Canceled
			if deadline {
				// An already-expired deadline asserts propagation without a
				// scheduling-sensitive short elapsed-time failure window.
				ctx, cancel = wstestutil.ShortTimeoutContext(t, time.Nanosecond)
				<-ctx.Done()
				want = context.DeadlineExceeded
			} else {
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
			}
			defer cancel()
			resp := s.handleWorktreeList(ctx, json.RawMessage("1"), map[string]any{"session_key": key, "format": "json"})
			data, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			if !toolIsError(t, string(data)) || !strings.Contains(toolText(t, string(data)), want.Error()) {
				t.Fatalf("cancellation did not reach handler: %s", data)
			}
		})
	}
}

func TestWorktreeListDashboardAdminReadsDoNotSpawn(t *testing.T) {
	root, pool, entries, base := worktreeListInventory(t, 3)
	var calls []string
	runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return base.RunGit(ctx, path, args...)
	})
	got, err := readDashboardPool(context.Background(), runner, root, pool)
	if err != nil || len(got.Worktrees) != len(entries) || len(calls) != 1+len(entries) {
		t.Fatalf("pool=%+v err=%v calls=%v; want inventory plus one log per entry", got, err, calls)
	}
	for _, call := range calls {
		if strings.HasPrefix(call, "rev-parse ") {
			t.Fatalf("dashboard admin read spawned Git: %v", calls)
		}
	}
	t.Logf("dashboard git calls=%d for %d entries (baseline=%d)", len(calls), len(entries), 1+3*len(entries))
}

func TestWorktreeListDescribeHonorsRunnerGitDir(t *testing.T) {
	_, _, entries, _ := worktreeListInventory(t, 1)
	admin := t.TempDir()
	var calls []string
	runner := wsgit.ExecRunner{
		Env: []string{"GIT_DIR=" + admin},
		Output: func(_ context.Context, _ *exec.Cmd, args []string) ([]byte, error) {
			call := strings.Join(args, " ")
			calls = append(calls, call)
			switch call {
			case "--no-optional-locks rev-parse --absolute-git-dir":
				return []byte(admin), nil
			case "--no-optional-locks status --porcelain -z":
				return nil, nil
			case "--no-optional-locks log -1 --format=%ct HEAD":
				return []byte("1700000000"), nil
			default:
				return nil, fmt.Errorf("unexpected probe: %s", call)
			}
		},
	}
	got := describePoolWorktree(context.Background(), runner, entries[0], worktreeListKeyMtime)
	if len(got.Warnings) != 0 || got.WorktreeLease != nil || len(calls) != 3 {
		t.Fatalf("runner GIT_DIR ignored: entry=%+v calls=%v", got, calls)
	}
}
