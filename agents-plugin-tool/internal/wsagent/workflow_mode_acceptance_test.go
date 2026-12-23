package wsagent

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeAcceptanceLifecycleBothResumePolicies pins the two
// ResumeReappliesInstructions policy classes against the launch capture:
// a stamped lead keeps its captured mode on resume and on MCP reattach
// under BOTH classes (Claude/Pi/Werk reapply other instructions; Codex/AgY
// do not), a legacy or untrusted stamp reads the wsflow baseline without
// synthesizing a persisted stamp, and session-id/file provenance updates
// fold only into a stamp that already validates.
func TestWorkflowModeAcceptanceLifecycleBothResumePolicies(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "wsflow")
	runner := &Runner{opts: Options{Config: cfg, Log: io.Discard}}

	// The registered policy table itself: both classes exist as declared.
	regs := BuiltinBackendRegistrations()
	wantReapply := map[string]bool{
		BackendClaude: true, BackendPiRPC: true, BackendWerk: true,
		BackendCodex: false, BackendAgy: false,
	}
	for backend, want := range wantReapply {
		reg, ok := regs[backend]
		if !ok {
			t.Fatalf("backend %q missing from builtin registrations", backend)
		}
		if got := reg.Lifecycle.ResumeReappliesInstructions; got != want {
			t.Fatalf("%s ResumeReappliesInstructions = %v, want %v", backend, got, want)
		}
	}

	for backend := range wantReapply {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			stamped := Record{ReplyID: "reply-1", Backend: backend, HolderID: "holder-1", SessionID: "sess-1", SessionFile: "sess-1.jsonl", Root: root}
			stampWorkflowMode(&stamped, wsflowmode.ModeVanilla, "holder-1", "sess-1", "sess-1.jsonl")

			capture := func(rec Record, attach bool) (wsflowmode.ModeID, bool) {
				c := &conv{r: runner}
				got := c.captureWorkflowMode(rec, attach)
				return got, c.workflowModeStampEligible
			}
			// Resume (genuine, session recorded): captured vanilla wins
			// over live wsflow config under both policy classes.
			if got, eligible := capture(stamped, false); got != wsflowmode.ModeVanilla || !eligible {
				t.Fatalf("%s resume capture = %q eligible=%v, want vanilla/true", backend, got, eligible)
			}
			// Reattach: same target, never stamp-eligible, explicit
			// target must not leak into the attach.
			c := &conv{r: runner, workflowModeTarget: wsflowmode.ModeWSFlow}
			if got := c.captureWorkflowMode(stamped, true); got != wsflowmode.ModeVanilla || c.workflowModeStampEligible {
				t.Fatalf("%s attach capture = %q eligible=%v, want vanilla/false", backend, got, c.workflowModeStampEligible)
			}
			// Legacy unstamped resume: logical wsflow baseline, no
			// synthesized stamp (raw stamp stays empty).
			legacy := stamped
			legacy.WorkflowModeApplied = ""
			legacy.WorkflowModeBinding = nil
			if got, eligible := capture(legacy, false); got != wsflowmode.ModeWSFlow || eligible {
				t.Fatalf("%s legacy resume = %q eligible=%v, want wsflow/false", backend, got, eligible)
			}
			if legacy.WorkflowModeApplied != "" {
				t.Fatalf("%s legacy stamp synthesized: %q", backend, legacy.WorkflowModeApplied)
			}
			// Untrusted: session-file contradiction defeats the stamp
			// even though holder and session id match.
			untrusted := stamped
			b := *untrusted.WorkflowModeBinding
			b.SessionFile = "other.jsonl"
			untrusted.WorkflowModeBinding = &b
			if got, eligible := capture(untrusted, false); got != wsflowmode.ModeWSFlow || eligible {
				t.Fatalf("%s untrusted resume = %q eligible=%v, want wsflow/false", backend, got, eligible)
			}
			// Provenance after holder retirement: the matching session
			// file alone still validates the captured mode on resume.
			retired := stamped
			retired.HolderID = ""
			retired.SessionID = ""
			if got, eligible := capture(retired, false); got != wsflowmode.ModeVanilla || !eligible {
				t.Fatalf("%s file-provenance resume = %q eligible=%v, want vanilla/true", backend, got, eligible)
			}
		})
	}

	// SessionID updates fold into a validating binding (holder match,
	// no session captured at launch) but never launder an untrusted one.
	late := workflowModeAcceptanceRecord("wmlate", BackendPiRPC)
	lateBinding := *late.WorkflowModeBinding
	lateBinding.SessionID = ""
	late.WorkflowModeBinding = &lateBinding
	late.SessionID = ""
	late.noteWorkflowSessionID("sess-9")
	late.SessionID = "sess-9"
	if late.WorkflowModeBinding.SessionID != "sess-9" || appliedWorkflowMode(late) != wsflowmode.ModeVanilla {
		t.Fatalf("late session fold = binding %q applied %q, want sess-9/vanilla", late.WorkflowModeBinding.SessionID, appliedWorkflowMode(late))
	}
	untrusted := workflowModeAcceptanceRecord("wmuntrusted", BackendCodex)
	untrusted.HolderID = ""
	untrusted.SessionID = ""
	untrusted.SessionFile = ""
	untrusted.noteWorkflowSessionID("sess-2")
	untrusted.SessionID = "sess-2"
	if untrusted.WorkflowModeBinding.SessionID != "sess-1" || appliedWorkflowMode(untrusted) != wsflowmode.ModeWSFlow {
		t.Fatalf("untrusted fold laundered stamp: binding %q applied %q", untrusted.WorkflowModeBinding.SessionID, appliedWorkflowMode(untrusted))
	}
}

// workflowModeAcceptanceLead starts a Git-backed fake Claude lead under
// leadCompaction (ws or native compaction policy) with a mode-marker
// manual renderer and a restore bundle carrying a fresh-catalog sentinel,
// one turn running.
func workflowModeAcceptanceLead(t *testing.T, initial string, leadCompaction string) (*Runner, *wsCompactBackend, *conv, string) {
	t.Helper()
	root := t.TempDir()
	initGitRepo(t, root)
	runner, b, id := newWSCompactTestRunnerWith(t, root, BackendClaude, leadCompaction, nil, func(opts *Options) {
		if initial != "" && initial != "wsflow" {
			setWorkflowMode(t, opts.Config, wsconfig.ScopeGlobal, initial)
		}
		opts.LeadManualWithMode = func(_, _, _ string, mode wsflowmode.ModeID) (string, error) {
			return "MANUAL-MODE-" + string(mode) + "-MARKER", nil
		}
		opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
			return "<ws-restore cause=\"compaction\">\nFRESH-RESTORE-CATALOG-SENTINEL\n<tool-catalog hash=\"freshhash\">\n</tool-catalog>\n</ws-restore>\n", nil
		}
	}, nil)
	if _, err := runner.Send(id, "hello acceptance"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "acceptance initial send", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	c := runner.conv(id)
	if c == nil {
		t.Fatal("no conv for acceptance lead")
	}
	b.latest().events <- Event{SessionID: "sess-acc-1"}
	waitWSCompact(t, "acceptance turn running", func() bool {
		var turn bool
		c.do(func() { turn = c.turn })
		return turn
	})
	return runner, b, c, id
}

func acceptanceInstructions(t *testing.T, c *conv) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.dir, "instructions.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestWorkflowModeAcceptanceBidirectionalForcedRotation drives the real
// apply admission + rotation dispatch in both directions under both
// compaction.lead_mode policies (ws and native): the regenerated
// instructions.md carries the new mode's manual only, the first genuine
// send on the replacement process carries the fresh restore catalog, a
// later config revert is a fresh mismatch (stamp retained, no spurious
// re-rotation), and the projected State agrees throughout.
func TestWorkflowModeAcceptanceBidirectionalForcedRotation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		initial  string
		target   string
		leadMode string
	}{
		{"wsflow-to-vanilla-ws", "wsflow", "vanilla", wsconfig.CompactionModeWS},
		{"wsflow-to-vanilla-native", "wsflow", "vanilla", wsconfig.CompactionModeNative},
		{"vanilla-to-wsflow-ws", "vanilla", "wsflow", wsconfig.CompactionModeWS},
		{"vanilla-to-wsflow-native", "vanilla", "wsflow", wsconfig.CompactionModeNative},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, b, c, id := workflowModeAcceptanceLead(t, tc.initial, tc.leadMode)
			if got := appliedWorkflowMode(c.record()); got != wsflowmode.ModeID(tc.initial) {
				t.Fatalf("launch stamp = %q, want %s", got, tc.initial)
			}
			if text := acceptanceInstructions(t, c); !strings.Contains(text, "MANUAL-MODE-"+tc.initial+"-MARKER") {
				t.Fatalf("launch instructions.md missing %s manual:\n%s", tc.initial, text)
			}

			setModeGlobal(t, runner, tc.target)
			got, err := runner.ApplyWorkflowMode(id, tc.target, true)
			if err != nil || got.Status != "queued" || got.FromMode != tc.initial || got.ToMode != tc.target {
				t.Fatalf("admission = %+v err=%v", got, err)
			}
			b.latest().events <- Event{TurnEnd: true}
			waitWSCompact(t, "forced rotation landed", func() bool {
				starts, _, _ := b.snapshot()
				return len(starts) == 2 && appliedWorkflowMode(c.record()) == wsflowmode.ModeID(tc.target)
			})
			c.do(func() {})
			if text := acceptanceInstructions(t, c); !strings.Contains(text, "MANUAL-MODE-"+tc.target+"-MARKER") || strings.Contains(text, "MANUAL-MODE-"+tc.initial+"-MARKER") {
				t.Fatalf("rotated instructions.md incoherent:\n%s", text)
			}
			rec := c.record()
			if rec.PendingWorkflowMode != nil {
				t.Fatalf("intent survived rotation: %+v", rec.PendingWorkflowMode)
			}

			// First genuine send on the replacement process resolves the
			// fresh restore bundle (catalog included) exactly once.
			if _, err := runner.Send(id, "after rotation input"); err != nil {
				t.Fatal(err)
			}
			p2 := b.latest()
			waitWSCompact(t, "first send after rotation", func() bool {
				sends, _ := p2.sent()
				for _, s := range sends {
					if strings.Contains(s, "after rotation input") {
						return true
					}
				}
				return false
			})
			sends, _ := p2.sent()
			var delivered string
			for _, s := range sends {
				if strings.Contains(s, "after rotation input") {
					delivered = s
				}
			}
			if strings.Count(delivered, "FRESH-RESTORE-CATALOG-SENTINEL") != 1 {
				t.Fatalf("first send = %q, want fresh restore catalog exactly once", delivered)
			}

			// Restore-after-config-change: reverting the configured mode
			// leaves the applied stamp in place as a fresh mismatch —
			// no auto re-rotation, State projects stale.
			p2.events <- Event{TurnEnd: true}
			waitWSCompact(t, "post-rotation turn settled", func() bool {
				st, err := runner.Get(id)
				return err == nil && st.Status == StatusIdle
			})
			setModeGlobal(t, runner, tc.initial)
			runner.RefreshWorkflowModes()
			waitWSCompact(t, "state projects revert mismatch", func() bool {
				st, err := runner.Get(id)
				return err == nil && st.WorkflowModeApplied == tc.target &&
					st.WorkflowModeEffective == tc.initial && st.WorkflowModeStale
			})
			c.do(func() {})
			if got := appliedWorkflowMode(c.record()); got != wsflowmode.ModeID(tc.target) {
				t.Fatalf("stamp after config revert = %q, want %s retained", got, tc.target)
			}
			st, err := runner.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if st.WorkflowModeApplied != tc.target || st.WorkflowModeEffective != tc.initial || !st.WorkflowModeStale {
				t.Fatalf("state after revert = applied %q effective %q stale %v, want %s/%s/true",
					st.WorkflowModeApplied, st.WorkflowModeEffective, st.WorkflowModeStale, tc.target, tc.initial)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				t.Fatalf("config revert spawned %d starts, want 2 (no spurious re-rotation)", len(starts))
			}
		})
	}
}

// TestWorkflowModeAcceptanceConcurrentAdmissionCoalesces admits the same
// forced apply from many goroutines at once: every caller is acknowledged
// against the one accepted target, a conflicting expected mode is a busy
// 409 (never an overwrite), and exactly one rotation runs.
func TestWorkflowModeAcceptanceConcurrentAdmissionCoalesces(t *testing.T) {
	runner, b, c, id := workflowModeAcceptanceLead(t, "wsflow", wsconfig.CompactionModeWS)
	setModeGlobal(t, runner, "vanilla")

	const callers = 8
	var wg sync.WaitGroup
	results := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := runner.ApplyWorkflowMode(id, "vanilla", true)
			if err == nil && (got.Status != "queued" || got.ToMode != "vanilla") {
				err = fmt.Errorf("admission = %+v", got)
			}
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	// One accepted intent, still the original stamp.
	rec := c.record()
	if rec.PendingWorkflowMode == nil || rec.PendingWorkflowMode.Target != wsflowmode.ModeVanilla {
		t.Fatalf("accepted intent = %+v", rec.PendingWorkflowMode)
	}
	if appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("stamp moved at admission: %q", rec.WorkflowModeApplied)
	}
	// A conflicting admission is busy, never an overwrite.
	setModeGlobal(t, runner, "wsflow")
	_, err := runner.ApplyWorkflowMode(id, "wsflow", true)
	requestErr(t, err, http.StatusConflict, "conversation_busy")
	setModeGlobal(t, runner, "vanilla")

	b.latest().events <- Event{TurnEnd: true}
	waitWSCompact(t, "coalesced rotation landed once", func() bool {
		starts, _, _ := b.snapshot()
		return len(starts) == 2 && appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	starts, _, _ := b.snapshot()
	if len(starts) != 2 {
		t.Fatalf("concurrent admissions produced %d starts, want exactly 2", len(starts))
	}
}

// TestWorkflowModeAcceptanceStartFailureRetainsPriorStamp fails the
// replacement process start mid-rotation: the prior applied stamp and
// instructions.md stay intact and the dead intent is cleared.
func TestWorkflowModeAcceptanceStartFailureRetainsPriorStamp(t *testing.T) {
	runner, b, c, id := workflowModeAcceptanceLead(t, "wsflow", wsconfig.CompactionModeWS)
	setModeGlobal(t, runner, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	b.mu.Lock()
	b.failStartAt = 2
	b.mu.Unlock()
	b.latest().events <- Event{TurnEnd: true}
	waitWSCompact(t, "failed rotation settled", func() bool {
		rec := c.record()
		return rec.PendingWorkflowMode == nil && appliedWorkflowMode(rec) == wsflowmode.ModeWSFlow
	})
	c.do(func() {})
	rec := c.record()
	if rec.WorkflowModeApplied != "wsflow" {
		t.Fatalf("stamp after start failure = %q, want wsflow retained", rec.WorkflowModeApplied)
	}
	if text := acceptanceInstructions(t, c); !strings.Contains(text, "MANUAL-MODE-wsflow-MARKER") {
		// instructions.md is rewritten for the accepted target before
		// the start attempt, so it can name the failed target until the
		// next launch; the retained stamp (asserted above) is what the
		// next capture renders from. Prove the self-heal: a fresh send
		// relaunches under the retained wsflow stamp and rewrites the
		// file back to the wsflow manual.
		b.mu.Lock()
		b.failStartAt = 0
		b.mu.Unlock()
		if _, err := runner.Send(id, "retry after failed rotation"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "retry launch rewrites instructions", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			raw, err := os.ReadFile(filepath.Join(c.dir, "instructions.md"))
			return err == nil && strings.Contains(string(raw), "MANUAL-MODE-wsflow-MARKER")
		})
	}
}
