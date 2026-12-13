package mcp

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// These fixtures exercise real Git landing and the public lease/stamp/marker
// tools. Handler dispatch and suite orchestration are prose contracts; the
// shared clean snapshot inspected by both is proved here without fake sleeps.
func TestWatermarkSweepFlow(t *testing.T) {
	for _, mode := range []string{"serial", "parallel", "blocked snapshot"} {
		t.Run(mode, func(t *testing.T) {
			useLeadProfile(t)
			t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
			t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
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
			s := NewServer(root, "test")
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
	for _, shape := range []string{"late second sweep", "resumed gap", "exact duplicate"} {
		t.Run(shape, func(t *testing.T) {
			useLeadProfile(t)
			t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
			t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
			root, branch, frontier := watermarkFixture(t, "develop")
			landed, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{}, nil)
			if err != nil || landed.Status != "merged" {
				t.Fatalf("landing: %+v err=%v", landed, err)
			}
			s := NewServer(root, "test")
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

func TestWatermarkSweepActiveDirectChild(t *testing.T) {
	for _, tc := range []struct {
		name, playbook, state, mode, failure               string
		held, background                                   int
		process, otherParent, conversationParent, diverged bool
		want                                               string
	}{
		{name: "running", playbook: "review-handler", state: wsagent.StatusRunning, want: "review_watermark_sweep_in_flight"},
		{name: "hosted token parent", playbook: "review-handler", state: wsagent.StatusRunning, conversationParent: true, want: "review_watermark_sweep_in_flight"},
		{name: "starting", playbook: "review-handler", state: wsagent.StatusIdle, held: 1, want: "review_watermark_sweep_in_flight"},
		{name: "failed", playbook: "review-handler", state: wsagent.StatusIdle, held: 1, failure: "backend failed", want: "review_watermark_sweep"},
		{name: "background work", playbook: "review-handler", state: wsagent.StatusIdle, background: 1, want: "review_watermark_sweep_in_flight"},
		{name: "handed off", playbook: "review-handler", state: wsagent.StatusHandedOff, want: "review_watermark_sweep"},
		{name: "waiting", playbook: "review-handler", state: wsagent.StatusIdle, want: "review_watermark_sweep"},
		{name: "idle process", playbook: "review-handler", state: wsagent.StatusIdle, process: true, want: "review_watermark_sweep"},
		{name: "closed", playbook: "review-handler", state: wsagent.StatusClosed, want: "review_watermark_sweep"},
		{name: "other playbook", playbook: "review-handler-extra", state: wsagent.StatusRunning, want: "review_watermark_sweep"},
		{name: "grandchild", playbook: "review-handler", state: wsagent.StatusRunning, otherParent: true, want: "review_watermark_sweep"},
		{name: "require", playbook: "review-handler", state: wsagent.StatusRunning, mode: "require", want: "review_watermark"},
		{name: "diverged", playbook: "review-handler", state: wsagent.StatusRunning, diverged: true, want: "review_watermark_diverged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLeadProfile(t)
			t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
			t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
			root, branch, frontier := watermarkFixture(t, "develop")
			if tc.diverged {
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
			host := &sweepResidentHost{fakePiAgents: newFakePiAgents()}
			records := newTestRecordReader(wsagent.Record{ReplyID: "review-child", Playbook: tc.playbook})
			host.records["review-child"] = wsagent.Record{ReplyID: "review-child", Playbook: tc.playbook}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: host, RecordReader: records})
			t.Cleanup(s.Close)
			key, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			parent := wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}
			if tc.conversationParent {
				parent.Kind = wsagent.ParentConversation
			}
			if tc.otherParent {
				parent.ReplyID = "another-parent"
			}
			host.order = []string{"review-child"}
			host.states["review-child"] = wsagent.State{ID: "review-child", Parent: &parent, Status: tc.state, Held: tc.held, Process: tc.process, Error: tc.failure, BackgroundTasks: tc.background}
			if tc.mode != "" {
				resolver := s.sessionResolver(key, builtinConfigDefaults())
				if err := resolver.Set(wsconfig.ItemReviewWatermarkMode, tc.mode, wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeProject}); err != nil {
					t.Fatal(err)
				}
			}
			out := callToolOnce(t, s, 1, "git.merge", map[string]any{"session_key": key, "branch": branch, "title": "merge(test): sweep", "ai_context": []string{"Exercise in-flight review notice."}, "format": "json"})
			if toolIsError(t, out) {
				t.Fatal(out)
			}
			var result implMergeResult
			if err := json.Unmarshal([]byte(toolText(t, out)), &result); err != nil {
				t.Fatal(err)
			}
			classification := "advisory"
			wantStatus := "merged"
			if tc.mode == "require" {
				classification = "must_resolve"
				wantStatus = "policy_blocked"
			}
			if result.Status != wantStatus {
				t.Fatalf("result=%+v", result)
			}
			d := requireMergeDiagnostic(t, result, tc.want, classification)
			if tc.want == "review_watermark_sweep_in_flight" {
				if hasMergeDiagnostic(result.Diagnostics, "review_watermark_sweep") || strings.Contains(d.Resolution, "Serial:") || len(d.Resolution) > 120 {
					t.Fatalf("not a calm notice: %+v", d)
				}
				// Suppression lifts from live state alone, without a Git or ledger write.
				host.states["review-child"] = wsagent.State{ID: "review-child", Parent: &parent, Status: wsagent.StatusIdle}
				probe := implMergeResult{Diagnostics: []implMergeDiagnostic{{Code: "review_watermark_sweep"}}}
				s.calmInFlightReviewSweep(key, sessionEntry{scope: roleLead}, &probe)
				if !hasMergeDiagnostic(probe.Diagnostics, "review_watermark_sweep") {
					t.Fatalf("notice stayed in flight: %+v", probe)
				}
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

func TestWatermarkSweepAdvisoryReusesExpiredCallerWithoutIO(t *testing.T) {
	caches, store, dirs, now := sharedRecordFixture(t)
	host := &sweepResidentHost{fakePiAgents: newFakePiAgents()}
	s := NewServerWithOptions(ServerOptions{Root: "/work", Agents: host, RecordReader: host, SessionRecords: caches})
	t.Cleanup(s.Close)
	s.sessions = store
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	_, caller, err := s.resolveToolRootEntry(map[string]any{"session_key": key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}
	host.states["child"] = wsagent.State{ID: "child", Parent: &parent, Status: wsagent.StatusRunning}
	host.records["child"] = wsagent.Record{Playbook: "review-handler"}
	path := dirs.partPath(key, partKey)
	old := now.Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	store.clearLastTouched(key)
	cache := caches.cache(dirs)
	cache.stat = func(string) (os.FileInfo, error) { t.Fatal("expired caller stat during advisory"); return nil, nil }
	cache.readFile = func(string) ([]byte, error) { t.Fatal("cold caller read during advisory"); return nil, nil }
	host.forbidLegacy = true
	for _, resident := range []bool{true, false} {
		// Simulate closure/cooling after merge validation. No legacy enumeration
		// or storage-backed RecordByReplyID is permitted on either observation.
		if !resident {
			delete(host.states, "child")
			delete(host.records, "child")
		}
		result := implMergeResult{Diagnostics: []implMergeDiagnostic{{Code: "review_watermark_sweep"}}}
		before := wsstate.FileIOCounters()
		s.calmInFlightReviewSweep(key, caller, &result)
		if got := recordIODelta(before, ""); got != 0 {
			t.Fatalf("advisory file operations=%d", got)
		}
		want := "review_watermark_sweep"
		if resident {
			want = "review_watermark_sweep_in_flight"
		}
		if !hasMergeDiagnostic(result.Diagnostics, want) {
			t.Fatalf("resident=%v result=%+v", resident, result)
		}
	}
	afterInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("advisory touched session activity")
	}
}
