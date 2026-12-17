package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func removalNoGitFixture(t *testing.T) (string, string, wsgit.Runner) {
	t.Helper()
	t.Setenv("GIT_DIR", "")
	target := filepath.Join(t.TempDir(), "checkout")
	admin := filepath.Join(t.TempDir(), "admin")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, ".git"), []byte("gitdir: "+admin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := acquireRunnerFunc(func(context.Context, string, ...string) ([]byte, error) {
		t.Error("removal spawned Git before admission refusal")
		return nil, errors.New("Git discovery forbidden")
	})
	return target, admin, runner
}

func TestWorktreeRemoveNativeLockBeforeGitDiscovery(t *testing.T) {
	for _, reason := range []string{"", "initializing", "user maintenance"} {
		t.Run("reason="+reason, func(t *testing.T) {
			target, admin, runner := removalNoGitFixture(t)
			lockPath := filepath.Join(admin, "locked")
			if err := os.WriteFile(lockPath, []byte(reason), 0o644); err != nil {
				t.Fatal(err)
			}
			fenced, unfenced, queried := false, false, false
			_, err := removeWorktreeFenced(context.Background(), runner, nil, target, "", testStaleAfter, time.Now(), nil,
				func(string) (func(), error) {
					fenced = true
					return func() { unfenced = true }, nil
				},
				func(context.Context, string) (worktreeOccupancy, error) {
					queried = true
					return worktreeOccupancy{}, nil
				}, "")
			if err == nil || !strings.Contains(err.Error(), "it is locked") || !fenced || !unfenced || queried {
				t.Fatalf("err=%v fenced=%v unfenced=%v queried=%v", err, fenced, unfenced, queried)
			}
			got, err := os.ReadFile(lockPath)
			if err != nil || string(got) != reason {
				t.Fatalf("user lock changed: %q, %v", got, err)
			}
			lock, err := worktreeReleaseLock(context.Background(), runner, target)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if ok, err := lock.TryLock(); err != nil || !ok {
				t.Fatalf("failed refusal leaked its flock: %v, %v", ok, err)
			}
		})
	}
}

func TestWorktreeRemoveProvisioningFlockBeforeGitDiscovery(t *testing.T) {
	target, admin, runner := removalNoGitFixture(t)
	if err := writeWorktreeProvisionLock(admin, "live"); err != nil {
		t.Fatal(err)
	}
	lock, err := worktreeReleaseLock(context.Background(), runner, target)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if ok, err := lock.TryLock(); !ok || err != nil {
		t.Fatalf("fixture flock: %v %v", ok, err)
	}
	_, err = removeWorktree(context.Background(), runner, nil, target, "", testStaleAfter, time.Now(), nil)
	if err == nil || !strings.Contains(err.Error(), "reservation is busy") {
		t.Fatalf("expected immediate flock refusal: %v", err)
	}
	if present, provisioning, token, _, err := inspectWorktreeGitLock(admin); err != nil || !present || !provisioning || token != "live" {
		t.Fatalf("live provisioning changed: %v %v %q %v", present, provisioning, token, err)
	}
}

func TestWorktreeRemoveRetirementRejectsProvisioning(t *testing.T) {
	target, admin, runner := removalNoGitFixture(t)
	if err := writeWorktreeProvisionLock(admin, "new"); err != nil {
		t.Fatal(err)
	}
	_, err := reserveWorktreeRemoval(context.Background(), runner, target, admin, nil, nil, false)
	if err == nil || !strings.Contains(err.Error(), "provisioning reservation appeared") {
		t.Fatalf("retirement reclaimed a changed reservation: %v", err)
	}
	if present, _, token, _, err := inspectWorktreeGitLock(admin); err != nil || !present || token != "new" {
		t.Fatalf("changed reservation was removed: %q %v", token, err)
	}
}

func TestWorktreeRemoveRecoversStaleProvisioning(t *testing.T) {
	t.Parallel()

	root := profileWorktreeFixture(t)
	profile := customProfile(t, "stale-remove", "{}")
	res, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "impl/test/stale-remove", profile, "")
	if err != nil {
		t.Fatal(err)
	}
	admin := wsgit.WorktreeAdminDirNoSpawn(res.Path)
	if err := writeWorktreeProvisionLock(admin, "crashed"); err != nil {
		t.Fatal(err)
	}
	if err := writeWorktreeProvisionState(admin, worktreeProvisionState{Token: "crashed", Profile: profile.Name}); err != nil {
		t.Fatal(err)
	}
	removed, err := removeWorktree(context.Background(), wsgit.ExecRunner{}, nil, res.Path, "", testStaleAfter, time.Now(), lookupOf(profile))
	if err != nil || !removed.Removed || worktreeRegistered(t, root, res.Path) {
		t.Fatalf("stale provisioning remove=%+v err=%v", removed, err)
	}
}

func TestWorktreeRemovePostHookRechecks(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess hook and Git fixture")
	}
	for _, change := range []string{"dirty", "unmerged", "lease", "locked", "occupancy", "flock"} {
		t.Run(change, func(t *testing.T) {
			root := profileWorktreeFixture(t)
			profile := hookProfile(t, "recheck-remove", nil, map[string][]map[string]any{
				worktreeHookPreRemove: {hook(hookArgv(t, "env", "out/pre_remove.txt"))},
			})
			wt, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "impl/test/recheck", profile, "")
			if err != nil {
				t.Fatal(err)
			}
			admin := wsgit.WorktreeAdminDirNoSpawn(wt.Path)
			fenceCalls := 0
			changed := false
			var unlockCompetitor func()
			defer func() {
				if unlockCompetitor != nil {
					unlockCompetitor()
				}
			}()
			fence := func(string) (func(), error) {
				fenceCalls++
				first := fenceCalls == 1
				return func() {
					if !first {
						return
					}
					changed = true
					switch change {
					case "dirty", "unmerged":
						mustWrite(t, wt.Path, "new-work.txt", "keep me\n")
						if change == "unmerged" {
							runGit(t, wt.Path, "add", "new-work.txt")
							runGit(t, wt.Path, "commit", "-m", "hook handoff work")
						}
					case "lease":
						if err := writeWorktreeLease(context.Background(), wsgit.ExecRunner{}, wt.Path, worktreeLease{WorkerKey: "new-holder", AcquiredAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
							t.Error(err)
						}
					case "locked":
						if err := os.WriteFile(filepath.Join(admin, "locked"), []byte("user lock after hooks"), 0o644); err != nil {
							t.Error(err)
						}
					}
				}, nil
			}
			// Take the competitor only after the first release handle closes,
			// at step 2's transaction discovery boundary.
			baseRunner := wsgit.ExecRunner{}
			runner := acquireRunnerFunc(func(ctx context.Context, path string, args ...string) ([]byte, error) {
				if change == "flock" && changed && unlockCompetitor == nil && strings.Join(args, " ") == "rev-parse --path-format=absolute --git-common-dir" {
					lock, err := worktreeReleaseLock(ctx, baseRunner, wt.Path)
					if err != nil {
						return nil, err
					}
					ok, err := lock.TryLock()
					if !ok || err != nil {
						_ = lock.Close()
						return nil, errors.New("competitor did not reach handoff")
					}
					unlockCompetitor = func() { _ = lock.Close() }
				}
				return baseRunner.RunGit(ctx, path, args...)
			})
			occupancy := func(context.Context, string) (worktreeOccupancy, error) {
				if change == "occupancy" && changed {
					return worktreeOccupancy{Children: []wsagent.BoundWorktreeChild{{Address: "id:new", State: "running"}}}, nil
				}
				return worktreeOccupancy{}, nil
			}
			result, err := removeWorktreeFenced(context.Background(), runner, os.Environ(), wt.Path, "", testStaleAfter, time.Now(), lookupOf(profile), fence, occupancy, root)
			if err == nil || !strings.Contains(err.Error(), "pre_remove hooks ran") || !strings.Contains(err.Error(), "was not removed") {
				t.Fatalf("post-hook change not reported: result=%+v err=%v", result, err)
			}
			if len(result.Hooks) != 1 || !worktreeRegistered(t, root, wt.Path) {
				t.Fatalf("refused worktree lost registration or hook provenance: %+v", result)
			}
		})
	}
}

func TestWorktreeRemoveSlowHookAllowsOtherMutations(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess hook and Git fixture")
	}
	root := profileWorktreeFixture(t)
	gate := filepath.Join(t.TempDir(), "remove")
	t.Setenv("WS_TEST_ACQUIRE_HOOK_GATE", gate)
	profile := hookProfile(t, "slow-remove", nil, map[string][]map[string]any{
		worktreeHookPreRemove: {hook([]string{os.Args[0], "-test.run=^TestWorktreeAcquireGateHook$"})},
	})
	target, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "impl/test/removing", profile, "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var removeErr error
	t.Cleanup(func() {
		_ = os.WriteFile(gate+".resume", nil, 0o600)
		wstestutil.WaitSignal(t, "removal joined", done)
	})
	go func() {
		_, removeErr = removeWorktree(context.Background(), wsgit.ExecRunner{}, os.Environ(), target.Path, "", testStaleAfter, time.Now(), lookupOf(profile))
		close(done)
	}()
	waitAcquireGate(t, gate+".held")
	// The gate proves the hook is running. Both global locks must admit other
	// operations now; no elapsed-time observation is needed.
	unlockTx, err := wsgit.LockGitTransaction(context.Background(), wsgit.ExecRunner{}, root)
	if err != nil {
		t.Fatal(err)
	}
	unlockPool, err := lockWorktreePool(context.Background(), wsgit.ExecRunner{}, root, "test.remove.hook")
	if err != nil {
		unlockTx()
		t.Fatal(err)
	}
	unlockPool()
	runGit(t, root, "commit", "--allow-empty", "-m", "other mutation during remove hook")
	unlockTx()
	other, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "impl/test/other-during-remove", profile, "")
	if err != nil || other.Path == target.Path {
		t.Fatalf("other acquire failed or reused removing checkout: %+v %v", other, err)
	}
	if err := os.WriteFile(gate+".resume", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "removal finished", done)
	if removeErr != nil {
		t.Fatal(removeErr)
	}
}

func TestWorktreeRemoveClosesFlockImmediatelyBeforeUnregister(t *testing.T) {
	for _, failUnregister := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "rollback"}[failUnregister], func(t *testing.T) {
			root := profileWorktreeFixture(t)
			profile := customProfile(t, "retirement", "{}")
			wt, err := provisionWorktree(context.Background(), wsgit.ExecRunner{}, nil, root, "develop", "impl/test/retirement", profile, "")
			if err != nil {
				t.Fatal(err)
			}
			admin, common, err := worktreeAdminLayout(context.Background(), wsgit.ExecRunner{}, wt.Path, root)
			if err != nil {
				t.Fatal(err)
			}
			execFenced := false
			fence := func(string) (func(), error) {
				if execFenced {
					t.Fatal("retirement re-entered the exec fence")
				}
				execFenced = true
				return func() { execFenced = false }, nil
			}
			probe := func(path string, wantFree bool) {
				t.Helper()
				lock := flock.New(path)
				defer lock.Close()
				free, err := lock.TryLock()
				if err != nil || free != wantFree {
					t.Fatalf("lock %s free=%v want=%v err=%v", path, free, wantFree, err)
				}
			}
			renameOriginal := renameWorktreeAside
			swapSeam(t, &renameWorktreeAside, func(from, to string) error {
				if from == wt.Path {
					probe(filepath.Join(admin, "ws-worktree-release.lock"), false)
				}
				return renameOriginal(from, to)
			})
			called := false
			swapSeam(t, &unregisterWorktreeAdmin, func(from, to string) error {
				called = true
				if !execFenced {
					t.Fatal("unregister lost its exec fence")
				}
				probe(filepath.Join(common, "ws-repo-git-tx.lock"), false)
				probe(filepath.Join(common, "ws-worktree-acquire.lock"), false)
				probe(filepath.Join(admin, "ws-worktree-release.lock"), true)
				if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
					t.Fatalf("unregister began before checkout rename: %v", err)
				}
				if failUnregister {
					return errors.New("simulated Windows admin sharing violation")
				}
				return os.Rename(from, to)
			})
			res, err := removeWorktreeFenced(context.Background(), wsgit.ExecRunner{}, nil, wt.Path, "", testStaleAfter, time.Now(), lookupOf(profile), fence, nil, root)
			if !called || execFenced {
				t.Fatalf("unregister called=%v fence leaked=%v", called, execFenced)
			}
			if failUnregister {
				if err == nil || !strings.Contains(err.Error(), "directory was moved back") || res.Removed || !worktreeRegistered(t, root, wt.Path) {
					t.Fatalf("failed unregister did not roll back intact: %+v %v", res, err)
				}
				if _, err := os.Stat(filepath.Join(wt.Path, ".git")); err != nil {
					t.Fatalf("rollback lost checkout: %v", err)
				}
			} else if err != nil || !res.Removed || worktreeRegistered(t, root, wt.Path) {
				t.Fatalf("retirement=%+v err=%v", res, err)
			}
		})
	}
}
