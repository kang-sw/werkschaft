package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsindex"
)

const leaseMergeBranch = "impl/develop/lease-release"

func leaseMergeCommit(t *testing.T, c *ixCheckout, branch string) {
	t.Helper()
	c.git("switch", "-c", branch)
	docsCommit(t, c.root, "ai-docs/merge.md", "landed\n")
}

func leaseMerge(t *testing.T, c *ixCheckout, branch string, extra ...any) implMergeResult {
	t.Helper()
	args := map[string]any{"branch": branch, "title": "merge " + branch, "ai_context": []any{"x"}, "format": "json"}
	for i := 0; i < len(extra); i += 2 {
		args[extra[i].(string)] = extra[i+1]
	}
	text := c.mustCall("git.merge", args)
	var result implMergeResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("decode git.merge: %v\n%s", err, text)
	}
	return result
}

func leaseMergeDiagnostics(t *testing.T, result implMergeResult, code string, stems ...string) {
	t.Helper()
	var found []implMergeDiagnostic
	for _, d := range result.Diagnostics {
		if d.Code == code {
			if d.Classification != "advisory" || d.Resolution == "" {
				t.Fatalf("non-advisory or missing resolution: %+v", d)
			}
			found = append(found, d)
		}
	}
	if len(found) != len(stems) {
		t.Fatalf("%s: want %d diagnostics for %v, got %+v", code, len(stems), stems, result.Diagnostics)
	}
	for i, stem := range stems {
		if !strings.Contains(found[i].Reason, stem) {
			t.Fatalf("%s: diagnostic %d missing %s: %+v", code, i, stem, found[i])
		}
	}
}

func requireLeaseMergeLanded(t *testing.T, result implMergeResult) {
	t.Helper()
	if result.Status != "merged" || result.Commit == "" {
		t.Fatalf("merge did not land: %+v", result)
	}
}

func TestGitMergeLeaseReleaseMatchingAndUnrelated(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	c.init()
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	other := c.worktree("other", "impl/develop/other", "develop")
	other.acquire(stemBeta)
	before := *e.lease(stemBeta)
	c.git("switch", "develop")
	c.runner.reset()
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	if e.lease(stemAlpha) != nil || !reflect.DeepEqual(e.lease(stemBeta), &before) {
		t.Fatalf("matching/unrelated leases: %+v", e.index())
	}
	leaseMergeDiagnostics(t, r, mergeLeaseReleased, stemAlpha)
	leaseMergeDiagnostics(t, r, mergeLeaseRetained)
	if c.runner.count("push") != 1 {
		t.Fatalf("want one index push, got %d", c.runner.count("push"))
	}
	message := string(runGitOutput(t, e.origin, "log", "-1", "--format=%B", wsindex.RemoteRef))
	if !strings.Contains(message, "release "+stemAlpha+" by ") {
		t.Fatalf("release audit missing: %s", message)
	}
}

func TestGitMergeLeaseReleaseIndexAbsent(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.git("switch", "develop")
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	if len(r.Diagnostics) != 0 {
		t.Fatalf("index-absent output gained diagnostics: %+v", r.Diagnostics)
	}
	encoded, err := json.Marshal(r)
	if err != nil || strings.Contains(string(encoded), `"diagnostics"`) {
		t.Fatalf("diagnostics field must stay absent: %s, %v", encoded, err)
	}
}

func TestGitMergeLeaseReleaseFreshBranchGuard(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	c.init()
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	other := c.worktree("other", "impl/develop/other", "develop")
	cl, err := c.server.openTicketIndex(context.Background(), c.root)
	if err != nil {
		t.Fatal(err)
	}
	view, err := cl.ReadCached(context.Background())
	if err != nil || view.Index.Registrations[stemAlpha].Lease.Impl.Branch != leaseMergeBranch {
		t.Fatalf("expected cached matching branch: %+v, %v", view, err)
	}
	c.git("switch", "develop")
	changed := false
	c.runner.setBeforeRemote(func(sub string, _ []string) {
		if sub == "fetch" && !changed {
			changed = true
			other.acquire(stemAlpha)
		}
	})
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	lease := e.lease(stemAlpha)
	if !changed || lease == nil || lease.Impl.Branch != "impl/develop/other" {
		t.Fatalf("fresh branch was released: changed=%t lease=%+v", changed, lease)
	}
	leaseMergeDiagnostics(t, r, mergeLeaseReleased)
	leaseMergeDiagnostics(t, r, mergeLeaseRetained)
}

func TestGitMergeLeaseReleaseOtherOwnerAndCASRetry(t *testing.T) {
	t.Parallel()

	for _, retry := range []bool{false, true} {
		t.Run(map[bool]string{false: "one-write", true: "lost-CAS"}[retry], func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("caller", "caller@example.com")
			other := e.clone("holder", "holder@example.com")
			c.init()
			other.git("switch", "-c", leaseMergeBranch)
			other.acquire(stemAlpha)
			holder := e.lease(stemAlpha).Owner().String()
			leaseMergeCommit(t, c, leaseMergeBranch)
			c.acquire(stemBeta)
			c.git("switch", "develop")
			other.git("switch", "develop")
			c.runner.reset()
			competed := false
			if retry {
				c.runner.setBeforeRemote(func(sub string, _ []string) {
					if sub == "push" && !competed {
						competed = true
						other.acquire(stemGamma)
					}
				})
			}
			r := leaseMerge(t, c, leaseMergeBranch)
			requireLeaseMergeLanded(t, r)
			if e.lease(stemBeta) != nil || e.lease(stemAlpha).Owner().String() != holder {
				t.Fatalf("wrong release/retention: %+v", e.index())
			}
			leaseMergeDiagnostics(t, r, mergeLeaseReleased, stemBeta)
			leaseMergeDiagnostics(t, r, mergeLeaseRetained, stemAlpha)
			d := requireMergeDiagnostic(t, r, mergeLeaseRetained, "advisory")
			if !strings.Contains(d.Reason, holder) || !strings.Contains(d.Resolution, "tickets.release") {
				t.Fatalf("holder/recovery missing: %+v", d)
			}
			wantPushes := 1
			if retry {
				wantPushes = 2
				if !competed || e.lease(stemGamma) == nil {
					t.Fatal("competing index write did not land")
				}
			}
			if c.runner.count("push") != wantPushes {
				t.Fatalf("want %d CAS pushes, got %d", wantPushes, c.runner.count("push"))
			}
		})
	}
}

func TestGitMergeLeaseReleaseOfflineNoPending(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	c.init()
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	c.git("switch", "develop")
	c.offline()
	// Keep an existing entry too: the merge must neither append nor flush it offline.
	c.acquire(stemGamma)
	pending := c.pendingCount()
	if pending != 1 {
		t.Fatalf("offline fixture pending=%d", pending)
	}
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	leaseMergeDiagnostics(t, r, mergeLeaseReleaseSkipped, "nothing was recorded for later replay")
	leaseMergeDiagnostics(t, r, mergeLeaseReleased)
	leaseMergeDiagnostics(t, r, mergeLeaseReleaseFailed)
	if got := c.pendingCount(); got != pending {
		t.Fatalf("merge changed pending log: %d -> %d", pending, got)
	}
	c.online()
	if lease := e.lease(stemAlpha); lease == nil || lease.Impl.Branch != leaseMergeBranch {
		t.Fatalf("offline release changed origin: %+v", lease)
	}
}

func TestGitMergeLeaseReleaseCleanupFailures(t *testing.T) {
	t.Parallel()

	for _, strategy := range []string{"merge", "linear_docs"} {
		t.Run(strategy, func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("caller", "caller@example.com")
			c.init()
			leaseMergeCommit(t, c, leaseMergeBranch)
			c.acquire(stemAlpha)
			c.git("switch", "develop")
			if strategy == "merge" {
				// This checkout holds the source so git branch -d must fail.
				holder := c.worktree("source-holder", "holder", leaseMergeBranch)
				holder.git("switch", leaseMergeBranch)
			} else {
				// Git invokes post-merge after the ff-only linear_docs landing,
				// before mergeImplBranch checks the original source tip.
				hooks := t.TempDir()
				mustWrite(t, hooks, "post-merge", "#!/bin/sh\ngit update-ref refs/heads/"+leaseMergeBranch+" HEAD\n")
				if err := os.Chmod(filepath.Join(hooks, "post-merge"), 0o755); err != nil {
					t.Fatal(err)
				}
				c.git("config", "core.hooksPath", hooks)
			}
			r := leaseMerge(t, c, leaseMergeBranch, "strategy", strategy)
			requireLeaseMergeLanded(t, r)
			requireMergeDiagnostic(t, r, "cleanup_failed", "advisory")
			if r.BranchDeleted || !c.hasRef("refs/heads/"+leaseMergeBranch) || e.lease(stemAlpha) != nil {
				t.Fatalf("cleanup failure skipped release: %+v, lease=%+v", r, e.lease(stemAlpha))
			}
			leaseMergeDiagnostics(t, r, mergeLeaseReleased, stemAlpha)
		})
	}
}

func TestGitMergeLeaseReleaseClosedPhaseSkipped(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	c.init()
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	c.mustCall("tickets.close", map[string]any{"stem": stemAlpha, "status": "done"})
	c.git("commit", "--quiet", "-m", "close alpha")
	before := *e.lease(stemAlpha)
	c.git("switch", "develop")
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	if before.Phase != wsindex.PhaseClosed || !reflect.DeepEqual(e.lease(stemAlpha), &before) {
		t.Fatalf("closed lease must await landing on origin: %+v", e.lease(stemAlpha))
	}
	leaseMergeDiagnostics(t, r, mergeLeaseReleased)
	leaseMergeDiagnostics(t, r, mergeLeaseRetained)
}

func TestGitMergeLeaseReleaseWriteFailure(t *testing.T) {
	t.Parallel()

	e := newIxEnv(t)
	c := e.clone("caller", "caller@example.com")
	c.init()
	leaseMergeCommit(t, c, leaseMergeBranch)
	c.acquire(stemAlpha)
	c.git("switch", "develop")
	// Reject the index push after mutation, so no tentative release may be reported.
	mustWrite(t, e.origin, "hooks/pre-receive", "#!/bin/sh\necho index-write-refused >&2\nexit 1\n")
	if err := os.Chmod(filepath.Join(e.origin, "hooks", "pre-receive"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := leaseMerge(t, c, leaseMergeBranch)
	requireLeaseMergeLanded(t, r)
	leaseMergeDiagnostics(t, r, mergeLeaseReleaseFailed, "the remote refused the ticket index push")
	leaseMergeDiagnostics(t, r, mergeLeaseReleased)
	leaseMergeDiagnostics(t, r, mergeLeaseRetained)
	if e.lease(stemAlpha) == nil || c.pendingCount() != 0 {
		t.Fatal("failed write released or queued the lease")
	}
}

func TestGitMergeLeaseReleaseIndexReports(t *testing.T) {
	t.Parallel()

	for _, removed := range []bool{false, true} {
		t.Run(map[bool]string{false: "replay-refusal", true: "absent-discard"}[removed], func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("caller", "caller@example.com")
			other := e.clone("holder", "holder@example.com")
			c.init()
			leaseMergeCommit(t, c, leaseMergeBranch)
			c.acquire(stemBeta)
			c.git("switch", "develop")
			c.offline()
			c.acquire(stemAlpha)
			c.online()
			report := "dropped the offline acquire of " + stemAlpha
			if removed {
				// Discontinuity discards are reported even when Write returns absent.
				runGit(t, e.origin, "update-ref", "-d", wsindex.RemoteRef)
				report = "1 offline entries were discarded"
			} else {
				other.acquire(stemAlpha)
			}
			r := leaseMerge(t, c, leaseMergeBranch)
			requireLeaseMergeLanded(t, r)
			leaseMergeDiagnostics(t, r, mergeLeaseIndexReport, report)
			if len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != mergeLeaseIndexReport || !strings.HasPrefix(r.Diagnostics[0].Reason, "ticket-index:") {
				t.Fatalf("index reports must precede release diagnostics: %+v", r.Diagnostics)
			}
			if removed {
				leaseMergeDiagnostics(t, r, mergeLeaseReleased)
			} else {
				leaseMergeDiagnostics(t, r, mergeLeaseReleased, stemBeta)
				if e.lease(stemBeta) != nil || e.lease(stemAlpha).Email != "holder@example.com" {
					t.Fatalf("replay changed another owner's lease or skipped release: %+v", e.index())
				}
			}
			if c.pendingCount() != 0 {
				t.Fatal("pending replay/discard did not complete")
			}
		})
	}
}

func TestGitMergeLeaseReleaseGuards(t *testing.T) {
	t.Parallel()

	// A zero server and nonexistent root prove these guards perform no index work.
	for _, tc := range []struct {
		name, status, branch string
		err                  error
	}{
		{"goal", "merged", "goal/unit", nil},
		{"promotion", "merged", "develop", nil},
		{"blocked", "policy_blocked", leaseMergeBranch, nil},
		{"conflict", "conflict", leaseMergeBranch, nil},
		{"error", "merged", leaseMergeBranch, errors.New("merge failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			result := implMergeResult{Status: tc.status, Branch: tc.branch}
			caller := s.captureMergedImplLeaseCaller(context.Background(), "missing", result, tc.err)
			if caller != nil {
				t.Fatalf("guard captured caller: %+v", caller)
			}
			if got := s.releaseMergedImplLeases(context.Background(), "missing", result, caller); got != nil {
				t.Fatalf("guard returned diagnostics: %+v", got)
			}
		})
	}
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "tool-goal", true: "tool-conflict"}[conflict], func(t *testing.T) {
			e := newIxEnv(t)
			c := e.clone("caller", "caller@example.com")
			c.init()
			branch := "goal/unit"
			if conflict {
				branch = leaseMergeBranch
			}
			leaseMergeCommit(t, c, branch)
			c.acquire(stemAlpha)
			before := *e.lease(stemAlpha)
			c.git("switch", "develop")
			if conflict {
				docsCommit(t, c.root, "ai-docs/merge.md", "conflicting target\n")
			}
			c.runner.reset()
			r := leaseMerge(t, c, branch, "target", "develop")
			want := "merged"
			if conflict {
				want = "conflict"
			}
			if r.Status != want || !reflect.DeepEqual(e.lease(stemAlpha), &before) || c.runner.total() != 0 {
				t.Fatalf("guard did index work: result=%+v lease=%+v remote calls=%d", r, e.lease(stemAlpha), c.runner.total())
			}
			for _, d := range r.Diagnostics {
				if strings.HasPrefix(d.Code, "lease_") || d.Code == mergeLeaseIndexReport {
					t.Fatalf("guard added index diagnostic: %+v", d)
				}
			}
		})
	}
}
