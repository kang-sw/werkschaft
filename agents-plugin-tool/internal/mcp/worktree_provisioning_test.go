package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests mutate provisioning hooks and deliberately remain sequential.
func resetProvisioningHooksForTest(t *testing.T) {
	t.Helper()
	oldAdd, oldPhaseA := afterFreshWorktreeAdd, afterWorktreePhaseA
	oldLock, oldState := writeWorktreeProvisionLockHook, writeWorktreeProvisionStateHook
	oldWait := beforeFreshWorktreeFlockWait
	oldFresh, oldFinish := worktreeFreshFlockTimeout, worktreeDisconnectFinishTimeout
	t.Cleanup(func() {
		afterFreshWorktreeAdd, afterWorktreePhaseA = oldAdd, oldPhaseA
		writeWorktreeProvisionLockHook, writeWorktreeProvisionStateHook = oldLock, oldState
		beforeFreshWorktreeFlockWait = oldWait
		worktreeFreshFlockTimeout, worktreeDisconnectFinishTimeout = oldFresh, oldFinish
	})
}

func provisioningOID(t *testing.T, root, ref string) string {
	t.Helper()
	return strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "--verify", ref)))
}

func assertProvisioningCleared(t *testing.T, path string) {
	t.Helper()
	dir := wsgit.WorktreeAdminDirNoSpawn(path)
	if dir == "" {
		t.Fatalf("no admin directory for %s", path)
	}
	for _, name := range []string{"locked", worktreeProvisionStateFileName} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("reservation %s remains: %v", name, err)
		}
	}
	lock, err := wsgit.WorktreeReleaseLock(context.Background(), wsgit.ExecRunner{}, path)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := lock.TryLock()
	if err != nil || !ok {
		t.Fatalf("release flock leaked: held=%v err=%v", ok, err)
	}
	_ = lock.Unlock()
}

func assertProvisioningReserved(t *testing.T, path string) {
	t.Helper()
	dir := wsgit.WorktreeAdminDirNoSpawn(path)
	present, provisioning, token, _, err := inspectWorktreeGitLock(dir)
	if err != nil || !present || !provisioning || token == "" {
		t.Fatalf("native reservation missing: present=%v provisioning=%v token=%q err=%v", present, provisioning, token, err)
	}
	st, found, err := readWorktreeProvisionState(dir)
	if err != nil || !found || st.Token != token || st.Branch == "" {
		t.Fatalf("provisioning state does not match native lock: %+v found=%v err=%v", st, found, err)
	}
	other, err := wsgit.WorktreeReleaseLock(context.Background(), wsgit.ExecRunner{}, path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := other.TryLock()
	if held {
		_ = other.Unlock()
	}
	if err != nil || held {
		t.Fatalf("native reservation was published without exclusive flock: obtained=%v err=%v", held, err)
	}
}

func TestWorktreeProvisioningRejectsUnavailableBranchBeforeMutation(t *testing.T) {
	for _, tc := range []struct {
		name, where string
		target      bool
	}{
		{"target_in_primary", "primary", true},
		{"target_in_linked", "linked", true},
		{"base_in_primary", "primary", false},
		{"base_in_linked", "linked", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			branch := "occupied"
			runGit(t, root, "branch", branch, "develop")
			holder := root
			if tc.where == "linked" {
				holder = filepath.Join(acquireTempDir(t), "holder")
				runGit(t, root, "worktree", "add", holder, branch)
			} else {
				runGit(t, root, "switch", branch)
			}
			before := provisioningOID(t, root, branch)
			var commands [][]string
			runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
				commands = append(commands, slices.Clone(args))
				return (wsgit.ExecRunner{}).RunGit(ctx, path, args...)
			})
			base, target := "develop", branch
			if !tc.target {
				base, target = branch, ""
			}
			_, err := acquireWorktreeWith(context.Background(), runner, nil, root, base, target,
				builtinProfile(t, worktreeProfileFull), pool, "parent",
				func(string) (string, error) { t.Error("rejected branch reached mint"); return "", nil }, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "checked out") || !strings.Contains(err.Error(), holder) {
				t.Fatalf("unavailable branch refusal = %v; want actual holder %s", err, holder)
			}
			if got := provisioningOID(t, root, branch); got != before || wtBranch(t, holder) != branch {
				t.Fatalf("holder branch changed: %s -> %s", before, got)
			}
			for _, args := range commands {
				if slices.Contains(args, "symbolic-ref") || slices.Contains(args, "add") {
					t.Errorf("mutated before branch availability validation: %v", args)
				}
			}
			entries, err := listWorktrees(context.Background(), wsgit.ExecRunner{}, root)
			wantEntries := 1
			if tc.where == "linked" {
				wantEntries++
			}
			if err != nil || len(entries) != wantEntries {
				t.Fatalf("unexpected registration after refusal: %+v %v", entries, err)
			}
		})
	}
}

func TestWorktreeProvisioningBaseWithoutTargetRequiresLocalBranch(t *testing.T) {
	for _, kind := range []string{"oid", "tag", "remote", "missing", "local"} {
		t.Run(kind, func(t *testing.T) {
			root := profileWorktreeFixture(t)
			oid := provisioningOID(t, root, "develop")
			base := oid
			switch kind {
			case "tag":
				runGit(t, root, "tag", "base-tag", oid)
				base = "base-tag"
			case "remote":
				runGit(t, root, "update-ref", "refs/remotes/origin/remote-base", oid)
				base = "origin/remote-base"
			case "missing":
				base = "absent"
			case "local":
				runGit(t, root, "branch", "local-base", oid)
				base = "local-base"
			}
			res, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, base, "",
				builtinProfile(t, worktreeProfileFull), acquireTempDir(t))
			if kind == "local" {
				if err != nil || wtBranch(t, res.Path) != base {
					t.Fatalf("free local base must attach: %+v %v", res, err)
				}
				assertProvisioningCleared(t, res.Path)
			} else if err == nil || !strings.Contains(err.Error(), "local branch") {
				t.Fatalf("%s base must be rejected before attaching HEAD: %+v %v", kind, res, err)
			}
		})
	}
}

func TestWorktreeProvisioningStaleBranchUsesEncodedMergeRoot(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reused_%v", reuse), func(t *testing.T) {
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			profile := builtinProfile(t, worktreeProfileFull)
			old := provisioningOID(t, root, "develop")
			target := "impl/develop/stale"
			runGit(t, root, "branch", target, old)
			runGit(t, root, "branch", "older-base", old)
			mustWrite(t, root, "merge-root.txt", "merge root advanced\n")
			runGit(t, root, "add", "merge-root.txt")
			runGit(t, root, "commit", "-m", "advance encoded merge root")
			runGit(t, root, "branch", "-f", "develop", "HEAD")
			want := provisioningOID(t, root, "develop")
			var candidate string
			if reuse {
				first, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "older-base",
					"seed", profile, pool)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := releaseWorktree(context.Background(), wsgit.ExecRunner{}, nil, first.Path, pool, builtinProfileLookup(t)); err != nil {
					t.Fatal(err)
				}
				candidate = first.Path
			}
			res, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "older-base", target, profile, pool)
			if err != nil {
				t.Fatal(err)
			}
			if res.Reused != reuse || (reuse && !pathsEqual(res.Path, candidate)) {
				t.Fatalf("candidate selection: %+v; expected %s", res, candidate)
			}
			if got := provisioningOID(t, res.Path, "HEAD"); got != want {
				t.Fatalf("stale target recreated from caller base instead of encoded merge root: %s want %s (old %s)", got, want, old)
			}
			if res.TargetBranchExisted == nil || !*res.TargetBranchExisted {
				t.Fatalf("stale branch lost existing-branch fact: %+v", res)
			}
			assertExists(t, res.Path, "merge-root.txt", true)
		})
	}
}

func TestWorktreeProvisioningReusedBranchStartsAtRequestedBase(t *testing.T) {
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
	mustWrite(t, root, "new-base.txt", "requested base\n")
	runGit(t, root, "add", "new-base.txt")
	runGit(t, root, "commit", "-m", "new requested base")
	baseOID := provisioningOID(t, root, "HEAD")
	runGit(t, root, "branch", "requested-base", baseOID)
	res, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "requested-base", "new-target", profile, pool)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reused || !pathsEqual(res.Path, first.Path) || provisioningOID(t, res.Path, "HEAD") != baseOID {
		t.Fatalf("new target inherited reused candidate's old HEAD: %+v; want base %s", res, baseOID)
	}
	assertExists(t, res.Path, "new-base.txt", true)
	// Re-entering a non-stale branch must preserve its commits even with an older base.
	mustWrite(t, res.Path, "owned.txt", "existing target commit\n")
	runGit(t, res.Path, "add", "owned.txt")
	runGit(t, res.Path, "commit", "-m", "owned target work")
	owned := provisioningOID(t, res.Path, "HEAD")
	if _, err := releaseWorktree(context.Background(), wsgit.ExecRunner{}, nil, res.Path, pool, builtinProfileLookup(t)); err != nil {
		t.Fatal(err)
	}
	again, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "new-target", profile, pool)
	if err != nil || provisioningOID(t, again.Path, "HEAD") != owned {
		t.Fatalf("existing non-stale target was reset: %+v %v; want %s", again, err, owned)
	}
	assertExists(t, again.Path, "owned.txt", true)
}

func TestWorktreeProvisioningFreshPhaseARollback(t *testing.T) {
	for _, failure := range []string{"flock_timeout", "fence", "native_lock", "state", "marker", "head_read",
		"stale_detach", "stale_delete", "branch_create", "symbolic_ref"} {
		t.Run(failure, func(t *testing.T) {
			resetProvisioningHooksForTest(t)
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			target := "impl/develop/rollback"
			old := provisioningOID(t, root, "develop")
			stale := strings.HasPrefix(failure, "stale_")
			if stale {
				runGit(t, root, "branch", target, old)
				mustWrite(t, root, "new.txt", "advance\n")
				runGit(t, root, "add", "new.txt")
				runGit(t, root, "commit", "-m", "advance")
				runGit(t, root, "branch", "-f", "develop", "HEAD")
			}
			injected := errors.New("injected " + failure)
			var path, admin string
			var competitor *flock.Flock
			defer func() {
				if competitor != nil {
					_ = competitor.Unlock()
				}
			}()
			fenceHeld, fenceDropped := false, false
			afterFreshWorktreeAdd = func(p string) {
				path, admin = p, wsgit.WorktreeAdminDirNoSpawn(p)
				if failure == "marker" {
					if err := os.Mkdir(filepath.Join(admin, worktreeMarkerFileName), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if failure == "flock_timeout" {
					var err error
					competitor, err = wsgit.WorktreeReleaseLock(context.Background(), wsgit.ExecRunner{}, p)
					if err != nil {
						t.Fatal(err)
					}
					ok, err := competitor.TryLock()
					if err != nil || !ok {
						t.Fatalf("test holder: %v %v", ok, err)
					}
					// Expired admission budget is an injected state, not a scheduling assertion.
					worktreeFreshFlockTimeout = 0
				}
			}
			if failure == "native_lock" {
				writeWorktreeProvisionLockHook = func(string) error { return injected }
			}
			if failure == "state" {
				writeWorktreeProvisionStateHook = func(string) error { return injected }
			}
			fired, removedUnderLocks := false, false
			globalReleased := false
			runner := acquireRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
				if slices.Contains(args, "remove") {
					removedUnderLocks = !globalReleased
					if fenceHeld {
						t.Error("rollback removed checkout before dropping fence")
					}
					if competitor != nil {
						_ = competitor.Unlock()
						competitor = nil
					}
				}
				match := false
				switch failure {
				case "head_read":
					match = dir == path && reflect.DeepEqual(args, []string{"rev-parse", "--verify", "HEAD"})
				case "stale_detach":
					match = slices.Contains(args, "update-ref") && slices.Contains(args, "--no-deref")
				case "stale_delete":
					match = slices.Contains(args, "branch") && slices.Contains(args, "-d")
				case "branch_create":
					match = len(args) > 2 && args[0] == "branch" && args[1] == "--"
				case "symbolic_ref":
					match = len(args) > 0 && args[0] == "symbolic-ref"
				}
				if match && !fired {
					fired = true
					return nil, injected
				}
				return (wsgit.ExecRunner{}).RunGit(ctx, dir, args...)
			})
			unlockTx, err := wsgit.LockGitTransaction(context.Background(), runner, root)
			if err != nil {
				t.Fatal(err)
			}
			defer unlockTx()
			res, err := acquireWorktreeWithOptions(context.Background(), runner, nil, root, "develop", target,
				builtinProfile(t, worktreeProfileFull), pool, "parent",
				func(string) (string, error) { t.Error("Phase A failure reached mint"); return "", nil },
				worktreeAcquireOptions{
					ReleaseRepoTx: func() { globalReleased = true; unlockTx() },
					FenceExec: func(string) (func(), error) {
						if failure == "fence" {
							return nil, injected
						}
						fenceHeld = true
						return func() { fenceHeld, fenceDropped = false, true }, nil
					},
				})
			if err == nil {
				t.Fatalf("injected %s succeeded: %+v", failure, res)
			}
			if path == "" || admin == "" {
				t.Fatalf("failure was not post-add: path=%q admin=%q error=%v", path, admin, err)
			}
			if !removedUnderLocks || !globalReleased {
				t.Errorf("rollback did not retire under global locks: removedUnderLocks=%v globalReleased=%v", removedUnderLocks, globalReleased)
			}
			if failure != "fence" && failure != "flock_timeout" && !fenceDropped {
				t.Error("Phase A rollback leaked exec fence")
			}
			for _, p := range []string{path, admin} {
				if _, e := os.Lstat(p); !errors.Is(e, os.ErrNotExist) {
					t.Errorf("fresh empty-index checkout stranded at %s: %v (acquire error %v)", p, e, err)
				}
			}
			entries, e := listWorktrees(context.Background(), wsgit.ExecRunner{}, root)
			if e != nil || len(entries) != 1 {
				t.Errorf("fresh registration survived rollback: %+v %v", entries, e)
			}
			if stale {
				if got := provisioningOID(t, root, target); got != old {
					t.Errorf("stale target was not restored: %s want %s", got, old)
				}
			} else if _, e := (wsgit.ExecRunner{}).RunGit(context.Background(), root, "show-ref", "--verify", "--quiet", "refs/heads/"+target); e == nil {
				t.Error("rollback leaked newly-created target branch")
			}
		})
	}
}

func TestWorktreeProvisioningFreshTransientFlockAndReservationOrder(t *testing.T) {
	resetProvisioningHooksForTest(t)
	root := profileWorktreeFixture(t)
	var competitor *flock.Flock
	defer func() {
		if competitor != nil {
			_ = competitor.Unlock()
		}
	}()
	fenceHeld, observedWait := false, false
	afterFreshWorktreeAdd = func(path string) {
		admin := wsgit.WorktreeAdminDirNoSpawn(path)
		present, provisioning, _, _, err := inspectWorktreeGitLock(admin)
		if err != nil || !present || provisioning {
			t.Fatalf("fresh add must start with native non-provisioning lock: %v %v %v", present, provisioning, err)
		}
		var errLock error
		competitor, errLock = wsgit.WorktreeReleaseLock(context.Background(), wsgit.ExecRunner{}, path)
		if errLock != nil {
			t.Fatal(errLock)
		}
		ok, errLock := competitor.TryLock()
		if errLock != nil || !ok {
			t.Fatalf("transient inspector flock: %v %v", ok, errLock)
		}
	}
	beforeFreshWorktreeFlockWait = func(path string) {
		observedWait = true
		if competitor == nil {
			t.Fatal("transient holder was not established")
		}
		present, provisioning, _, _, err := inspectWorktreeGitLock(wsgit.WorktreeAdminDirNoSpawn(path))
		if err != nil || !present || provisioning {
			t.Fatalf("native add lock changed before admission: %v", err)
		}
		if err := competitor.Unlock(); err != nil {
			t.Fatal(err)
		}
		competitor = nil
	}
	writeWorktreeProvisionLockHook = func(admin string) error {
		if !fenceHeld {
			t.Error("provisioning lock written before exec fence")
		}
		if _, err := os.Stat(filepath.Join(admin, "locked")); err != nil {
			t.Error(err)
		}
		return nil
	}
	afterWorktreePhaseA = func(path string) { assertProvisioningReserved(t, path) }
	res, err := acquireWorktreeWith(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "reserved",
		builtinProfile(t, worktreeProfileFull), acquireTempDir(t), "parent",
		func(path string) (string, error) {
			assertProvisioningReserved(t, path)
			return "worker", nil
		}, nil, func(string) (func(), error) {
			fenceHeld = true
			return func() { fenceHeld = false }, nil
		})
	if err != nil || !observedWait || fenceHeld {
		t.Fatalf("fresh transient admission/publication: %+v err=%v wait=%v fence=%v", res, err, observedWait, fenceHeld)
	}
	assertProvisioningCleared(t, res.Path)
}

func TestWorktreeProvisioningStateAndLockTokenIsolation(t *testing.T) {
	admin := t.TempDir()
	for _, contents := range []string{"user maintenance\n", "", worktreeProvisionLockPrefix + "other\n"} {
		if err := os.WriteFile(filepath.Join(admin, "locked"), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := clearWorktreeProvisionLock(admin, "ours"); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(admin, "locked"))
		if err != nil || string(got) != contents {
			t.Fatalf("foreign/user lock was modified: %q %v", got, err)
		}
	}
	st := worktreeProvisionState{Token: "ours", Profile: "full", Branch: "feature", SessionKey: "parent", Reused: true}
	if err := writeWorktreeProvisionState(admin, st); err != nil {
		t.Fatal(err)
	}
	if err := writeWorktreeProvisionLock(admin, st.Token); err != nil {
		t.Fatal(err)
	}
	if err := clearWorktreeProvisionState(admin, "other"); err != nil {
		t.Fatal(err)
	}
	got, present, err := readWorktreeProvisionState(admin)
	if err != nil || !present || got.Token != st.Token || got.PID == 0 || got.StartedAt == "" ||
		got.SchemaVersion != worktreeProvisionStateSchemaVersion || got.Branch != st.Branch || !got.Reused {
		t.Fatalf("durable state changed or incomplete: %+v %v %v", got, present, err)
	}
	if _, err := time.Parse(time.RFC3339, got.StartedAt); err != nil {
		t.Fatal(err)
	}
	if err := clearWorktreeProvisionState(admin, st.Token); err != nil {
		t.Fatal(err)
	}
	if err := clearWorktreeProvisionLock(admin, st.Token); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"locked", worktreeProvisionStateFileName} {
		if _, err := os.Stat(filepath.Join(admin, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("matching token did not clear %s: %v", name, err)
		}
	}
}

func TestWorktreeProvisioningPhaseBContextStartsBudgetOnDisconnect(t *testing.T) {
	resetProvisioningHooksForTest(t)
	// No latency assertion: a second context's observed expiry supplies the
	// positive timer event before checking the connected context remains live.
	worktreeDisconnectFinishTimeout = time.Millisecond
	type contextKey struct{}
	caller, disconnect := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "trace"))
	defer disconnect()
	connected, stopConnected, connectedTimedOut := derivePhaseBContext(caller)
	defer stopConnected()
	otherCaller, disconnectOther := context.WithCancel(context.Background())
	defer disconnectOther()
	other, stopOther, otherTimedOut := derivePhaseBContext(otherCaller)
	defer stopOther()
	if _, ok := connected.Deadline(); ok {
		t.Fatal("connected caller received a finish deadline")
	}
	if connected.Value(contextKey{}) != "trace" {
		t.Fatal("detached Phase B lost caller values")
	}
	disconnectOther()
	wstestutil.Wait(t, "control disconnect exhausts its injected finish budget", func() (bool, string) {
		return other.Err() != nil, fmt.Sprintf("ctx=%v timedOut=%v", other.Err(), otherTimedOut.Load())
	})
	if !otherTimedOut.Load() {
		t.Fatal("disconnect expiry did not set timeout flag")
	}
	if connected.Err() != nil || connectedTimedOut.Load() {
		t.Fatal("finish budget capped a still-connected caller")
	}
	disconnect()
	wstestutil.Wait(t, "caller disconnect starts its own finish budget", func() (bool, string) {
		return connected.Err() != nil, fmt.Sprintf("ctx=%v", connected.Err())
	})
	if !connectedTimedOut.Load() {
		t.Fatal("second disconnect did not exhaust its finish budget")
	}
}

func TestWorktreeProvisioningPhaseBContextExplicitFinishIsNotTimeout(t *testing.T) {
	resetProvisioningHooksForTest(t)
	worktreeDisconnectFinishTimeout = time.Hour
	for _, disconnectFirst := range []bool{false, true} {
		caller, disconnect := context.WithCancel(context.Background())
		phaseB, finish, timedOut := derivePhaseBContext(caller)
		if disconnectFirst {
			disconnect()
		}
		finish()
		disconnect()
		if !errors.Is(phaseB.Err(), context.Canceled) || timedOut.Load() {
			t.Fatalf("explicit finish misclassified: ctx=%v timedOut=%v", phaseB.Err(), timedOut.Load())
		}
		finish() // Completion is idempotent even if its disconnect callback raced.
	}
}

func TestWorktreeProvisioningWindowsPathComparisons(t *testing.T) {
	for _, tc := range []struct {
		name, goos, parent, child string
		equal, under              bool
	}{
		{"windows_drive_case", "windows", "C:/Pool/Repo", "c:/pool/repo", true, true},
		{"windows_slashes", "windows", "C:\\Pool\\Repo\\", "c:/pool/repo/tree", false, true},
		{"windows_dot_clean", "windows", "C:\\Pool\\Repo", "c:/pool/./repo/a/../", true, true},
		{"windows_sibling_boundary", "windows", "C:/Pool/Repo", "c:/pool/repository/a", false, false},
		{"windows_other_drive", "windows", "C:/Pool", "D:/pool/tree", false, false},
		{"windows_parent_escape", "windows", "C:/Pool/Repo", "c:/pool/repo/../other", false, false},
		{"windows_drive_root", "windows", "C:\\", "c:/pool/repo", false, true},
		{"windows_unc_case", "windows", "\\\\Server\\Share\\Pool", "//server/share/pool/tree", false, true},
		{"windows_unc_equal", "windows", "\\\\Server\\Share\\Pool", "//server/share/pool/", true, true},
		{"windows_unc_other_share", "windows", "//server/share/pool", "//server/share2/pool/tree", false, false},
		{"posix_equal", "linux", "/pool/repo", "/pool/repo/./", true, true},
		{"posix_child", "linux", "/pool/repo", "/pool/repo/tree", false, true},
		{"posix_case", "linux", "/Pool/Repo", "/pool/repo/tree", false, false},
		{"posix_boundary", "linux", "/pool/repo", "/pool/repository", false, false},
		{"posix_escape", "linux", "/pool/repo", "/pool/repo/../else", false, false},
		{"posix_root", "linux", "/", "/pool/repo", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Use native POSIX only on POSIX hosts; Windows cases always run,
			// including on Linux/macOS, independently of runtime.GOOS.
			if tc.goos == "linux" && os.PathSeparator != '/' {
				t.Skip("native POSIX filepath cleaning")
			}
			if got := pathsEqualForOS(tc.goos, tc.parent, tc.child); got != tc.equal {
				t.Errorf("pathsEqualForOS(%q, %q, %q)=%v want %v", tc.goos, tc.parent, tc.child, got, tc.equal)
			}
			if got := pathUnderForOS(tc.goos, tc.parent, tc.child); got != tc.under {
				t.Errorf("pathUnderForOS(%q, %q, %q)=%v want %v", tc.goos, tc.parent, tc.child, got, tc.under)
			}
		})
	}
}
