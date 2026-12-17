package mcp

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// These fixtures exercise real Git landing and the public lease/stamp/marker
// tools. Handler dispatch and suite orchestration are prose contracts; the
// shared clean snapshot inspected by both is proved here without fake sleeps.
func TestWatermarkSweepFlow(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"serial", "parallel", "blocked snapshot"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			root, branch, frontier := watermarkFixture(t, "develop")
			mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 2\nlines: 5000\n")
			runGit(t, root, "add", "ai-docs/_review.local.md")
			runGit(t, root, "commit", "-m", "checkpoint thresholds")
			head := func(path string) string { return strings.TrimSpace(string(runGitOutput(t, path, "rev-parse", "HEAD"))) }
			land := func(source, from string) implMergeResult {
				t.Helper()
				r, err := watermarkMerge(t, root, source, implMergeAcknowledgement{}, nil)
				if err != nil || r.Status != "merged" || r.Commit != head(root) {
					t.Fatalf("landing: %+v %v", r, err)
				}
				count := 0
				for _, d := range r.Diagnostics {
					if d.Code == "review_watermark_sweep" {
						count++
						if !strings.Contains(d.Resolution, from+".."+r.Commit) {
							t.Fatalf("moving handoff: %+v", d)
						}
					}
				}
				if count != 1 {
					t.Fatalf("want one post-landing handoff: %+v", r)
				}
				return r
			}
			crossing := land(branch, frontier).Commit
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: sweepServerEnv(t)})
			t.Cleanup(s.Close)
			key, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			stamp := func(base, end, verdict, ref string) string {
				return callToolWithKey(t, s, 10, key, "review.stamp", map[string]any{"base": base, "head": end, "verdict": verdict, "ref": ref})
			}
			marker := func(want int) {
				t.Helper()
				out := callToolWithKey(t, s, 11, key, "review.marker", nil)
				if strings.Count(out, "review-watermark:") != want {
					t.Fatalf("marker due lines want %d: %s", want, out)
				}
			}
			assertFrontier := func(want string) {
				t.Helper()
				f, found, err := wsreview.Frontier(root)
				if err != nil || !found || f.Head != want {
					t.Fatalf("frontier=%+v found=%v err=%v want=%s", f, found, err, want)
				}
			}
			releaseEvidence := func(want string) {
				t.Helper()
				runGit(t, root, "branch", "-f", "main", frontier)
				r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, "develop", "main", mergeMessage(), implMergeAcknowledgement{}, nil, mergeSizeGuard{})
				if err != nil || r.Status != "policy_blocked" || r.Review == nil || r.Review.Frontier == nil || r.Review.Frontier.Head != want || r.Review.UncoveredCount == nil || *r.Review.UncoveredCount == 0 || !strings.Contains(r.Review.UncoveredRange, "^"+want) {
					t.Fatalf("release gate lost uncovered range from %s: %+v err=%v", want, r, err)
				}
			}
			later := func(label string) string {
				t.Helper()
				source := "impl/develop/" + label
				runGit(t, root, "switch", "-c", source)
				mustWrite(t, root, label+".txt", label+"\n")
				runGit(t, root, "add", label+".txt")
				runGit(t, root, "commit", "-m", label)
				return source
			}
			if mode != "serial" {
				scratch := "review/snapshot"
				acq := acquireForTest(t, s, 12, key, crossing, scratch)
				if acq.Head != crossing || head(acq.Path) != crossing {
					t.Fatalf("snapshot: %+v want=%s", acq, crossing)
				}
				if dirty := string(runGitOutput(t, acq.Path, "status", "--porcelain", "--untracked-files=no")); dirty != "" {
					t.Fatalf("ops-runner snapshot precondition: dirty checkout: %s", dirty)
				}
				// A held checkout proves in-flight ordering synchronously: another merge
				// completes before this lease is released or its stamp is appended.
				land(later("later"), frontier)
				assertFrontier(frontier)
				if head(acq.Path) != crossing || len(runGitOutput(t, acq.Path, "status", "--porcelain")) != 0 {
					t.Fatal("reviewer/suite snapshot changed or became dirty")
				}
				if _, err := (wsgit.ExecRunner{}).RunGit(context.Background(), root, "branch", "-D", scratch); err == nil {
					t.Fatal("deleted held scratch branch")
				}
				out := callToolOnce(t, s, 13, "worktree.release", map[string]any{"session_key": key, "key": acq.WorkerKey})
				if toolIsError(t, out) {
					t.Fatalf("release: %s", out)
				}
				runGit(t, root, "branch", "-D", scratch)
			}
			if mode == "blocked snapshot" {
				if out := stamp(frontier, crossing, "block", "snapshot-fix"); !strings.Contains(out, "stamped review ledger:") {
					t.Fatal(out)
				}
				runGit(t, root, "add", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "blocked snapshot")
				assertFrontier(frontier)
				status := wsreview.CheckpointStatusAtCommit(context.Background(), wsgit.ExecRunner{}, root, "develop", head(root), wsreview.ResolveCheckpointPolicy(root, nil))
				if status.Frontier.Head != frontier || status.State != wsreview.CheckpointWarn {
					t.Fatalf("failed review hid release debt: %+v", status)
				}
				marker(1)
				releaseEvidence(frontier)
				return
			}
			if out := stamp(frontier, crossing, "pass", ""); !strings.Contains(out, "stamped review ledger:") {
				t.Fatal(out)
			}
			runGit(t, root, "add", "ai-docs/.review-ledger.md")
			runGit(t, root, "commit", "-m", "snapshot passed")
			assertFrontier(crossing)
			marker(0)
			before, err := os.ReadFile(wsreview.LedgerPath(root))
			if err != nil {
				t.Fatal(err)
			}
			if out := stamp(frontier, crossing, "pass", ""); !strings.Contains(out, "already records") {
				t.Fatal(out)
			}
			if out := stamp(frontier, frontier, "concern", ""); !strings.Contains(out, "refused: superseded") {
				t.Fatal(out)
			}
			after, err := os.ReadFile(wsreview.LedgerPath(root))
			if err != nil || string(before) != string(after) {
				t.Fatal("late stamp rewrote ledger", err)
			}
			if mode == "parallel" {
				status := wsreview.CheckpointStatusAtCommit(context.Background(), wsgit.ExecRunner{}, root, "develop", head(root), wsreview.ResolveCheckpointPolicy(root, nil))
				if status.Frontier.Head != crossing || status.MergesBehind != 1 {
					t.Fatalf("later merge covered: %+v", status)
				}
				releaseEvidence(crossing)
				land(later("due-again"), crossing)
				marker(1)
			}
		})
	}
}

func TestWatermarkSweepLeaseHeadMismatch(t *testing.T) {
	t.Parallel()

	s, root, base, key := worktreeListServer(t)
	runGit(t, root, "branch", "review/existing", base)
	runGit(t, root, "commit", "--allow-empty", "-m", "new base")
	requested := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	acq := acquireForTest(t, s, 1, key, requested, "review/existing")
	if acq.Head != base || acq.Head == requested {
		t.Fatalf("expected retained mismatch: %+v requested=%s", acq, requested)
	}
	out := callToolOnce(t, s, 2, "worktree.release", map[string]any{"session_key": key, "key": acq.WorkerKey})
	if toolIsError(t, out) {
		t.Fatal(out)
	}
}

// The lead owns scheduling; these cases exercise its returned stamps through
// the real dispatcher against a frontier advanced by another completed sweep.
func TestWatermarkSweepFlowStampSafety(t *testing.T) {
	t.Parallel()

	for _, shape := range []string{"late second sweep", "resumed gap", "exact duplicate"} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()

			root, branch, frontier := watermarkFixture(t, "develop")
			landed, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{}, nil)
			if err != nil || landed.Status != "merged" {
				t.Fatalf("landing: %+v err=%v", landed, err)
			}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: sweepServerEnv(t)})
			t.Cleanup(s.Close)
			key, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			stamp := func(base, head, ref string) string {
				t.Helper()
				return callToolOnce(t, s, 10, "review.stamp", map[string]any{"session_key": key, "base": base, "head": head, "verdict": "pass", "ref": ref})
			}
			if out := stamp(frontier, landed.Commit, "first"); toolIsError(t, out) || !strings.Contains(toolText(t, out), "stamped review ledger:") {
				t.Fatal(out)
			}
			f, found, err := wsreview.Frontier(root)
			if err != nil || !found || f.Head != landed.Commit {
				t.Fatalf("frontier=%+v found=%v err=%v", f, found, err)
			}
			base, head, ref := frontier, landed.Commit, "late-second"
			want := "refused: superseded"
			if shape == "resumed gap" {
				// A later landing leaves an uncovered interval after C1. Resuming
				// at that new base skips it even though both objects are on track.
				runGit(t, root, "add", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "first sweep stamp")
				runGit(t, root, "commit", "--allow-empty", "-m", "later landing")
				base = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
				runGit(t, root, "commit", "--allow-empty", "-m", "resumed sweep tip")
				head = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
				want = "refused: gap"
			} else if shape == "exact duplicate" {
				ref, want = "first", "already records"
			}
			before, err := os.ReadFile(wsreview.LedgerPath(root))
			if err != nil {
				t.Fatal(err)
			}
			out := stamp(base, head, ref)
			if !strings.Contains(toolText(t, out), want) || !strings.Contains(toolText(t, out), "nothing written") {
				t.Fatal(out)
			}
			if toolIsError(t, out) != (shape != "exact duplicate") {
				t.Fatalf("unexpected success/error: %s", out)
			}
			after, err := os.ReadFile(wsreview.LedgerPath(root))
			if err != nil || string(before) != string(after) {
				t.Fatalf("stamp changed ledger: %v", err)
			}
		})
	}
}

// sweepServerEnv isolates a sweep test server's cache/config roots through its
// connection environment (session keys, wsstate layout, config and the
// git.merge path resolve through Server.getenv) instead of t.Setenv, so these
// tests may run under t.Parallel(). TestMain already scrubs inherited WS_*
// (the old useLeadProfile).
func sweepServerEnv(t *testing.T) []string {
	t.Helper()
	return parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
}

// sweepChildServer serves root with a resident host holding one running
// direct-child review-handler of the minted lead. The host traps any
// storage-capable child enumeration or record lookup: the merge path must not
// consult child state at all.
func sweepChildServer(t *testing.T, root string) (*Server, string) {
	t.Helper()
	host := &sweepResidentHost{fakePiAgents: newFakePiAgents(), forbidLegacy: true}
	host.records["review-child"] = wsagent.Record{ReplyID: "review-child", Playbook: "review-handler"}
	records := newTestRecordReader(wsagent.Record{ReplyID: "review-child", Playbook: "review-handler"})
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: host, RecordReader: records, Env: sweepServerEnv(t)})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	parent := wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}
	host.order = []string{"review-child"}
	host.states["review-child"] = wsagent.State{ID: "review-child", Parent: &parent, Status: wsagent.StatusRunning}
	return s, key
}

func sweepDispatchMerge(t *testing.T, s *Server, key, branch string) implMergeResult {
	t.Helper()
	out := callToolOnce(t, s, 1, "git.merge", map[string]any{"session_key": key, "branch": branch, "title": "merge(test): sweep", "ai_context": []string{"Exercise the claimed sweep cursor."}, "format": "json"})
	if toolIsError(t, out) {
		t.Fatal(out)
	}
	var result implMergeResult
	if err := json.Unmarshal([]byte(toolText(t, out)), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// A committed claim moves the sweep trigger cursor: merges below the threshold
// past the claimed head stay quiet although the frontier is far behind, and the
// merge that crosses it hands off exactly one disjoint slice from the claimed
// head, even while the earlier sweep's review-handler is still running.
func TestWatermarkSweepClaimedCursor(t *testing.T) {
	t.Parallel()

	root, branch, frontier := watermarkFixture(t, "develop")
	mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 2\nlines: 5000\n")
	runGit(t, root, "add", "ai-docs")
	runGit(t, root, "commit", "-m", "checkpoint policy")
	s, key := sweepChildServer(t, root)
	sweeps := func(r implMergeResult) []implMergeDiagnostic {
		t.Helper()
		if r.Status != "merged" || r.Commit == "" {
			t.Fatalf("result=%+v", r)
		}
		var out []implMergeDiagnostic
		for _, d := range r.Diagnostics {
			if d.Code == "review_watermark_sweep_in_flight" || d.Code == "review_watermark_diverged" {
				t.Fatalf("unexpected watermark diagnostic: %+v", d)
			}
			if d.Code == "review_watermark_sweep" {
				out = append(out, d)
			}
		}
		return out
	}
	later := func(label string) string {
		t.Helper()
		source := "impl/develop/" + label
		runGit(t, root, "switch", "-c", source)
		mustWrite(t, root, label+".txt", label+"\n")
		runGit(t, root, "add", label+".txt")
		runGit(t, root, "commit", "-m", label)
		return source
	}

	first := sweepDispatchMerge(t, s, key, branch)
	orig := first.Commit
	if d := sweeps(first); len(d) != 1 || !strings.Contains(d[0].Resolution, frontier+".."+orig) || !strings.Contains(d[0].Resolution, `verdict: "claimed"`) {
		t.Fatalf("crossing merge handoff: %+v", d)
	}
	out := callToolOnce(t, s, 2, "review.stamp", map[string]any{"session_key": key, "base": frontier, "head": orig, "verdict": "claimed"})
	if toolIsError(t, out) || !strings.Contains(toolText(t, out), "stamped review ledger:") {
		t.Fatal(out)
	}
	runGit(t, root, "add", "ai-docs/.review-ledger.md")
	runGit(t, root, "commit", "-m", "claim sweep")

	// (a) The frontier is now 3 merges behind, the claimed head only 1.
	quiet := sweepDispatchMerge(t, s, key, later("below"))
	if d := sweeps(quiet); len(d) != 0 {
		t.Fatalf("claimed slice re-triggered: %+v", d)
	}
	// (b) Crossing past the claimed head hands off orig..commit once.
	due := sweepDispatchMerge(t, s, key, later("crossing"))
	d := sweeps(due)
	if len(d) != 1 || !strings.Contains(d[0].Resolution, orig+".."+due.Commit) || strings.Contains(d[0].Resolution, frontier+"..") || !strings.Contains(d[0].Reason, "past claimed head "+orig) {
		t.Fatalf("disjoint handoff: %+v", d)
	}
	for _, want := range []string{"Serial:", "Parallel route or parallel-worktree mode:", "Stamp: return", "even while earlier claimed sweeps run"} {
		if !strings.Contains(d[0].Resolution, want) {
			t.Fatalf("missing %q: %+v", want, d[0])
		}
	}
	var marker reviewMarkerJSON
	if err := json.Unmarshal([]byte(toolText(t, callToolOnce(t, s, 3, "review.marker", map[string]any{"session_key": key, "format": "json"}))), &marker); err != nil {
		t.Fatal(err)
	}
	if marker.Head != frontier || marker.ClaimedHead != orig || len(marker.OpenClaims) != 1 || marker.OpenClaims[0] != (reviewClaimJSON{Base: frontier, Head: orig}) {
		t.Fatalf("marker=%+v", marker)
	}
}

// Require mode still gates on the frontier, and a frontier off the landed
// history still reports diverged, with a running review-handler child either way.
func TestWatermarkSweepRequireAndDiverged(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, mode, want string }{
		{name: "require", mode: "require", want: "review_watermark"},
		{name: "diverged", want: "review_watermark_diverged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root, branch, frontier := watermarkFixture(t, "develop")
			if tc.name == "diverged" {
				// A claim-free ledger's last clearing line is still the frontier.
				runGit(t, root, "switch", "-c", "rewritten-frontier", frontier)
				runGit(t, root, "commit", "--allow-empty", "-m", "rewritten")
				frontier = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
				runGit(t, root, "switch", branch)
				if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
					t.Fatal(err)
				}
			}
			runGit(t, root, "add", "ai-docs")
			runGit(t, root, "commit", "-m", "checkpoint policy")
			s, key := sweepChildServer(t, root)
			if tc.mode != "" {
				resolver := s.sessionResolver(key, builtinConfigDefaults())
				if err := resolver.Set(wsconfig.ItemReviewWatermarkMode, tc.mode, wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeProject}); err != nil {
					t.Fatal(err)
				}
			}
			result := sweepDispatchMerge(t, s, key, branch)
			classification, wantStatus := "advisory", "merged"
			if tc.mode == "require" {
				classification, wantStatus = "must_resolve", "policy_blocked"
			}
			if result.Status != wantStatus {
				t.Fatalf("result=%+v", result)
			}
			d := requireMergeDiagnostic(t, result, tc.want, classification)
			if !strings.Contains(d.Reason+d.Resolution, frontier) || hasMergeDiagnostic(result.Diagnostics, "review_watermark_sweep") {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

// This host exposes the resident seam while trapping any accidental reuse of
// the storage-capable legacy enumeration/record path.
type sweepResidentHost struct {
	*fakePiAgents
	forbidLegacy bool
}

func (h *sweepResidentHost) HasActiveChildPlaybook(parent wsagent.ParentRef, playbook string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, st := range h.states {
		status := wsagent.AgentStatus(st)
		if st.Parent != nil && *st.Parent == parent && h.records[id].Playbook == playbook &&
			(status == wsagent.AgentRunning || status == wsagent.AgentStarting || status == wsagent.AgentBackground) {
			return true
		}
	}
	return false
}
func (h *sweepResidentHost) Children(parent wsagent.ParentRef) []wsagent.State {
	if h.forbidLegacy {
		panic("storage-capable child enumeration")
	}
	return h.fakePiAgents.Children(parent)
}
func (h *sweepResidentHost) RecordByReplyID(id string) (wsagent.Record, bool) {
	if h.forbidLegacy {
		panic("storage-capable record lookup")
	}
	return h.fakePiAgents.RecordByReplyID(id)
}
