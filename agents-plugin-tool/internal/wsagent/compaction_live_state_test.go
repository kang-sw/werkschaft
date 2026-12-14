package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// liveStateRotationInput is a delta rotation with a dialog, a failed tool
// result in the summarizer span, and a worker fallback summary whose
// auto-extracted paths include one readable file and one missing file.
func liveStateRotationInput(t *testing.T, c *conv, lead bool, state compactionState) externalRotationInput {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "edited.go"), []byte("package demo\n// FILE-BODY-MUST-NOT-INLINE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := c.record()
	rec.Lead, rec.Root = lead, root
	prose := make([]string, len(wscompact.ProseFields()))
	prose[3] = "mechanical fallback evidence"
	summary := &wscompact.LeadSummary{Prose: prose}
	in := externalRotationInput{
		rec: rec, hasDelta: true, summary: summary, state: state,
		dialog: wscompact.RingDialogResult{Dialog: wscompact.BuildDialog("", []wscompact.DialogItem{
			{Kind: wscompact.DialogUser, Timestamp: time.Unix(1, 0), Text: "DIALOG-USER-TURN"},
		}, wscompact.DialogBytes)},
	}
	if !lead {
		summary.Paths, in.autoFallback = []string{"edited.go", "missing.go"}, true
		in.initialPrompt, in.latestInstruction = "WORKER-ORIGINAL-PROMPT", "WORKER-LATEST-INSTRUCTION"
	}
	in.span = wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
		{ID: "u", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindUser, In: "post-cut progress"},
		{ID: "r", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindToolResult, CallID: "check", Out: "FAILED-TOOL-BODY", Meta: map[string]any{"is_error": true}},
	}})
	return in
}

// runLiveStateRotation returns the checkpoint and whether the lead restore
// bundle owns the children block (OmitChildren).
func runLiveStateRotation(t *testing.T, accepted, lead bool, state compactionState) (string, bool) {
	t.Helper()
	pool := newControlledSummaryPool()
	if !accepted {
		pool.err = errors.New("acquisition failed")
	}
	_, b, _, c := pooledTestRunner(t, pool)
	var pending *pendingRotation
	c.do(func() {
		pending = rotationPending(c.startPooledRotation(&compactRequest{rotate: true}, "manual", liveStateRotationInput(t, c, lead, state)))
	})
	if pending == nil {
		t.Fatal("pooled rotation did not start")
	}
	close(pool.release)
	wstestutil.WaitSignal(t, "live-state rotation", pending.done)
	if err := awaitRotation(pending); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	_, audits := b.latest().audits()
	if len(audits) != 1 {
		t.Fatalf("audits = %d, want 1", len(audits))
	}
	return audits[0].Out, lead && c.r.opts.RestoreBundle != nil
}

// Accepted pooled summaries carry no mechanical replay; the mechanical
// fallback keeps only <dialog> as a safety net. Neither carries
// <failed-tools> or file bodies, and both keep live state and worker <task>.
func TestCompactionRotationLiveStateOnlyAcceptedAndFallback(t *testing.T) {
	live := compactionState{
		ChildrenInFlight: []string{"id:live-child · worker · running"},
		ExecJobs:         []string{"exec-running · exec.shell · running"},
	}
	for _, accepted := range []bool{true, false} {
		for _, lead := range []bool{true, false} {
			name := map[bool]string{true: "accepted", false: "fallback"}[accepted] + "-" + map[bool]string{true: "lead", false: "worker"}[lead]
			t.Run(name, func(t *testing.T) {
				for _, state := range []compactionState{live, {}} {
					cp, omitChildren := runLiveStateRotation(t, accepted, lead, state)
					for _, banned := range []string{"<failed-tools>", "FAILED-TOOL-BODY", "<file path=", "FILE-BODY-MUST-NOT-INLINE", "(none)\n", "finished since the previous compaction"} {
						if strings.Contains(cp, banned) {
							t.Fatalf("checkpoint contains %q:\n%s", banned, cp)
						}
					}
					if strings.Contains(cp, "<dialog>") == accepted || strings.Contains(cp, "DIALOG-USER-TURN") == accepted {
						t.Fatalf("dialog presence want %v:\n%s", !accepted, cp)
					}
					if accepted && !strings.Contains(cp, "pooled unique checkpoint") {
						t.Fatalf("accepted summary missing:\n%s", cp)
					}
					hasLive := len(state.ExecJobs) > 0
					for want, shown := range map[string]bool{
						"<children>": hasLive && !omitChildren, "id:live-child": hasLive && !omitChildren,
						"<exec-jobs>": hasLive, "exec-running": hasLive,
					} {
						if strings.Contains(cp, want) != shown {
							t.Fatalf("%q presence want %v:\n%s", want, shown, cp)
						}
					}
					if lead {
						continue
					}
					for _, want := range []string{"<task>", "WORKER-ORIGINAL-PROMPT", "WORKER-LATEST-INSTRUCTION"} {
						if !strings.Contains(cp, want) {
							t.Fatalf("worker checkpoint missing %q:\n%s", want, cp)
						}
					}
					if !accepted && (!strings.Contains(cp, "- edited.go (2 lines)") || strings.Contains(cp, "missing.go")) {
						t.Fatalf("fallback reread index want only readable edited.go:\n%s", cp)
					}
				}
			})
		}
	}
}

// (2914): a zero-delta rotation right after a fallback checkpoint reuses the
// prior prose and renders no <dialog>, even though the ring still has one.
func TestCompactionZeroDeltaAfterFallbackOmitsDialog(t *testing.T) {
	for _, lead := range []bool{true, false} {
		t.Run(map[bool]string{true: "lead", false: "worker"}[lead], func(t *testing.T) {
			pool := newControlledSummaryPool()
			pool.err = errors.New("acquisition failed")
			_, b, _, c := pooledTestRunner(t, pool)
			var rotated bool
			var err error
			c.do(func() {
				in := liveStateRotationInput(t, c, lead, compactionState{})
				in.hasDelta, in.autoFallback, in.span = false, false, nil
				in.summary.Paths = nil
				rotated, err = c.finishExternalSessionRotation(&compactRequest{rotate: true}, "manual", in)
			})
			if err != nil || !rotated {
				t.Fatalf("rotated=%v err=%v", rotated, err)
			}
			c.do(func() {})
			_, audits := b.latest().audits()
			if len(audits) != 1 {
				t.Fatalf("audits = %d, want 1", len(audits))
			}
			cp := audits[0].Out
			if strings.Contains(cp, "<dialog>") || !strings.Contains(cp, "mechanical fallback evidence") {
				t.Fatalf("zero-delta checkpoint:\n%s", cp)
			}
		})
	}
}

// listingExecJobs adds the hosted List view compactionState reads.
type listingExecJobs struct {
	*fakeExecJobs
	views map[string][]execjob.HostedView
}

func (l *listingExecJobs) List(owner string) ([]execjob.HostedView, int) {
	return l.views[owner], len(l.views[owner])
}

// compactionState lists only in-flight children and running exec jobs: a
// settled child whose report was delivered and terminal jobs are omitted.
func TestCompactionStateListsOnlyLiveChildrenAndRunningJobs(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	parent, finished := settledPair(t, h)
	live, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "live work", Tier: "small", Authority: "workdir-write"})
	view := func(id, state string) execjob.HostedView {
		return execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: id, Owner: parent, Tool: "exec.shell", State: state}}
	}
	h.runner.BindExecJobs(&listingExecJobs{fakeExecJobs: newFakeExecJobs(), views: map[string][]execjob.HostedView{
		parent: {view("job-running", execjob.HostedRunning), view("job-exited", execjob.HostedExited)},
	}})
	st := h.runner.compactionState(parent)(time.Time{})
	if len(st.ChildrenFinished) != 0 {
		t.Fatalf("finished children listed: %v", st.ChildrenFinished)
	}
	if len(st.ChildrenInFlight) != 1 || !strings.Contains(st.ChildrenInFlight[0], AgentAddress(live)) {
		t.Fatalf("in flight = %v, want only %s", st.ChildrenInFlight, live)
	}
	if slices.ContainsFunc(st.ChildrenInFlight, func(s string) bool { return strings.Contains(s, AgentAddress(finished)) }) {
		t.Fatalf("settled child %s listed in flight: %v", finished, st.ChildrenInFlight)
	}
	if len(st.ExecJobs) != 1 || !strings.HasPrefix(st.ExecJobs[0], "job-running ") {
		t.Fatalf("exec jobs = %v, want only the running job", st.ExecJobs)
	}
}
