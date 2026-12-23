package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsindex"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func ixMergeFixture(t *testing.T) (*ixEnv, *ixCheckout, map[string]any) {
	t.Helper()
	e, c := newInitializedIxEnv(t)
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	c.git("switch", "develop")
	return e, c, map[string]any{"branch": leaseMergeBranch, "title": "merge cancellation boundary", "ai_context": []any{"bounded lease release regression"}, "format": "json"}
}

func ixDecodeMerge(t *testing.T, text string) implMergeResult {
	t.Helper()
	var r implMergeResult
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("decode merge: %v: %s", err, text)
	}
	requireLeaseMergeLanded(t, r)
	return r
}

func ixRequireMergeSkipped(t *testing.T, c *ixCheckout, r implMergeResult) {
	t.Helper()
	leaseMergeDiagnostics(t, r, mergeLeaseReleaseSkipped, "nothing was recorded for later replay")
	leaseMergeDiagnostics(t, r, mergeLeaseReleaseFailed)
	leaseMergeDiagnostics(t, r, mergeLeaseReleased)
	if len(ixPending(t, c)) != 0 || c.env.lease(stemAlpha) == nil {
		t.Fatal("canceled merge released or queued a lease")
	}
}

func TestGitMergeUnlockBeforeRemote(t *testing.T) {
	e, c, args := ixMergeFixture(t)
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
	result, done := ixStartCall(t, c, p, "git.merge", args)
	t.Cleanup(func() { p.end(context.Canceled); once.Do(func() { close(release) }) })
	wstestutil.WaitSignal(t, "merge release remote entered", entered)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	unlock, err := wsgit.LockGitTransaction(ctx, c.server.gitRunner(), c.root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	c.git("switch", "-c", "track/after-merge")
	c.git("config", "user.email", "changed@example.com")
	unlock()
	select {
	case <-done:
		t.Fatal("merge returned while hook was paused")
	default:
	}
	// Resume successfully: only the owner captured on develop may release.
	once.Do(func() { close(release) })
	r := ixDecodeMerge(t, ixRequireCall(t, result, done))
	leaseMergeDiagnostics(t, r, mergeLeaseReleased, stemAlpha)
	leaseMergeDiagnostics(t, r, mergeLeaseRetained)
	if e.lease(stemAlpha) != nil || len(ixPending(t, c)) != 0 {
		t.Fatal("captured merge owner was not used")
	}
}

func TestGitMergeDispatchCancellation(t *testing.T) {
	for _, cause := range ixRequestEnds {
		for _, boundary := range []string{"remote", "open"} {
			t.Run(cause.name+"/"+boundary, func(t *testing.T) {
				_, c, args := ixMergeFixture(t)
				p := ixNewRequest(t)
				fired, remotes := false, 0
				c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
					a := strings.Join(cmd.Args, " ")
					if boundary == "open" && a == "rev-parse --path-format=absolute --git-common-dir" && !fired {
						fired = true
						p.end(cause.err)
						if ctx.Err() != nil {
							t.Error("post-merge opening inherited canceled context")
						}
					}
					if cmd.Remote {
						remotes++
						if boundary == "open" || remotes > 1 {
							t.Error("remote work after cancellation")
						}
						fired = true
						p.end(cause.err)
						wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
						return nil, ctx.Err()
					}
					return c.runner.Run(ctx, dir, cmd)
				})
				text, isErr, err := c.callRawContext(p, "git.merge", args)
				if err != nil || isErr || !fired {
					t.Fatalf("merge dispatch fired=%t err=%v isErr=%t: %s", fired, err, isErr, text)
				}
				ixRequireMergeSkipped(t, c, ixDecodeMerge(t, text))
			})
		}
	}
}

func TestGitMergePostSyncCancellation(t *testing.T) {
	for _, stage := range []string{"Prepare", "readIndexAt", "readPending", "writeIndexCommit"} {
		t.Run(stage, func(t *testing.T) {
			_, c, args := ixMergeFixture(t)
			p := ixNewRequest(t)
			fired := ixCancelWriteStage(c, p, stage)
			text, isErr, err := c.callRawContext(p, "git.merge", args)
			if err != nil || isErr || !*fired {
				t.Fatalf("stage %s fired=%t err=%v isErr=%t: %s", stage, *fired, err, isErr, text)
			}
			ixRequireMergeSkipped(t, c, ixDecodeMerge(t, text))
		})
	}
}

func TestGitMergeOpenFailureAndNeverSeen(t *testing.T) {
	for _, mode := range []string{"open-error", "never-seen"} {
		t.Run(mode, func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("caller", "a@example.com")
			leaseMergeCommit(t, c, leaseMergeBranch)
			c.git("switch", "develop")
			p := ixNewRequest(t)
			fired := false
			c.server.indexOpts.Runner = ixBoundaryRunner(func(ctx context.Context, dir string, cmd wsindex.Command) ([]byte, error) {
				if mode == "open-error" && strings.Join(cmd.Args, " ") == "rev-parse --path-format=absolute --git-common-dir" {
					fired = true
					return nil, errors.New("injected common-dir failure")
				}
				if cmd.Remote {
					if fired {
						t.Error("remote command after cancellation")
					}
					fired = true
					p.end(context.Canceled)
					wstestutil.WaitSignal(c.env.t, "index context ended", ctx.Done())
					return nil, ctx.Err()
				}
				return c.runner.Run(ctx, dir, cmd)
			})
			text, isErr, err := c.callRawContext(p, "git.merge", map[string]any{"branch": leaseMergeBranch, "title": "merge diagnostic", "ai_context": []any{"x"}, "format": "json"})
			if err != nil || isErr || !fired {
				t.Fatalf("merge dispatch fired=%t err=%v isErr=%t: %s", fired, err, isErr, text)
			}
			r := ixDecodeMerge(t, text)
			fragment := "context canceled"
			if mode == "open-error" {
				fragment = "injected common-dir failure"
			}
			leaseMergeDiagnostics(t, r, mergeLeaseReleaseFailed, fragment)
			leaseMergeDiagnostics(t, r, mergeLeaseReleaseSkipped)
			if c.hasRef(wsindex.PendingRef) || c.hasRef(wsindex.CacheRef) {
				t.Fatal("failed release created index refs")
			}
			cl, err := wsindex.Open(context.Background(), c.root, wsindex.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if cl.ExistingCloneID(context.Background()) != "" {
				t.Fatal("failed release created clone id")
			}
		})
	}
}

func TestGitMergeCancellationBeforeCapture(t *testing.T) {
	for _, cause := range ixRequestEnds {
		t.Run(cause.name, func(t *testing.T) {
			_, c, args := ixMergeFixture(t)
			p := ixNewRequest(t)
			fired := ixCaptureGate(t, c, "ai-docs/merge.md", "landed", p, cause.err)
			c.runner.reset()
			result, done := ixStartCall(t, c, p, "git.merge", args)
			text := ixRequireCall(t, result, done)
			wstestutil.WaitSignal(t, "landed merge canceled before capture", fired)
			ixRequireMergeSkipped(t, c, ixDecodeMerge(t, text))
			if c.runner.total() != 0 {
				t.Fatalf("remote work after landing cancellation: %d", c.runner.total())
			}
		})
	}
}

func TestGitMergeCaptureEligibility(t *testing.T) {
	// Observe identity subprocesses, beyond asserting the helper's nil result.
	for _, tc := range []struct {
		name, status, branch string
		err                  error
	}{
		{"non-impl", "merged", "goal/unit", nil},
		{"failed", "merged", leaseMergeBranch, errors.New("failed merge")},
		{"conflict", "conflict", leaseMergeBranch, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newInitializedIxEnv(t)
			log := filepath.Join(t.TempDir(), "git.log")
			shim := loggingGitDir(t, log)
			c.server.env = newProcEnv(append(c.server.environ(), "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH")))
			result := implMergeResult{Status: tc.status, Branch: tc.branch}
			caller := c.server.captureMergedImplLeaseCaller(context.Background(), c.root, result, tc.err)
			if caller != nil || readGitLog(t, log) != "" {
				t.Fatalf("ineligible merge captured identity: caller=%+v commands=%s", caller, readGitLog(t, log))
			}
			eligible := c.server.captureIndexCaller(context.Background(), c.root)
			if eligible.owner.Email != "a@example.com" || readGitLog(t, log) == "" {
				t.Fatal("identity subprocess observer did not see eligible capture")
			}
		})
	}
}

func TestGitMergeSingleRemoteBudget(t *testing.T) { ixSingleRemoteBudget(t, true) }

func TestGitMergeRemoteDeadline(t *testing.T) {
	_, c, args := ixMergeFixture(t)
	c.hang()
	c.server.indexPiggybackTimeout = 2 * time.Second
	c.runner.reset()
	remoteErr := ixObserveRemoteAbort(c)
	result, done := ixStartCall(t, c, context.Background(), "git.merge", args)
	ixRequireMergeSkipped(t, c, ixDecodeMerge(t, ixRequireCall(t, result, done)))
	ixRequireRemoteAbort(t, *remoteErr)
	if c.runner.total() != 1 {
		t.Fatalf("deadline started follow-up remote commands: %d", c.runner.total())
	}
}
