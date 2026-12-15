package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestPendingCompactionT0RecordUnknownFieldRoundTrip(t *testing.T) {
	t.Parallel()
	zeroSends := uint64(0)
	rec := Record{
		ReplyID: "lead-pending-compact",
		WSKey:   "ws-key-pending-compact",
		Lead:    true,
		Backend: BackendClaude,
		Model:   "sonnet",
		PendingCompaction: &PendingCompaction{
			Note:              "## Checkpoint\nimplementing phase 1\n",
			RestoreBundle:     true,
			Resume:            true,
			ResumeInternal:    true,
			Origin:            wslive.TriggerManual,
			RotatedAfterSends: &zeroSends,
		},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an older daemon reading into a Record-shaped unknown-field map
	// (record.go:236-289), mutating an unrelated field, and rewriting the JSON.
	var oldMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &oldMap); err != nil {
		t.Fatal(err)
	}
	if _, ok := oldMap["pending_compaction"]; !ok {
		t.Fatalf("marshaled record missing pending_compaction: %s", raw)
	}
	oldMap["model"] = json.RawMessage(`"opus"`)
	rewritten, err := json.Marshal(oldMap)
	if err != nil {
		t.Fatal(err)
	}

	var reopened Record
	if err := json.Unmarshal(rewritten, &reopened); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened.PendingCompaction, rec.PendingCompaction) {
		t.Fatalf("reopened PendingCompaction = %+v, want %+v", reopened.PendingCompaction, rec.PendingCompaction)
	}
	if reopened.PendingCompaction.RotatedAfterSends == nil || *reopened.PendingCompaction.RotatedAfterSends != 0 {
		t.Fatalf("reopened RotatedAfterSends = %v, want pointer to 0", reopened.PendingCompaction.RotatedAfterSends)
	}
	if reopened.Model != "opus" {
		t.Fatalf("reopened Model = %q, want opus", reopened.Model)
	}
}

func TestWSManagedLeadRotationRealProtocolRestartAndAuditStore(t *testing.T) {
	newFixture := func(t *testing.T) (*leadHarness, *wsauditstore.Store) {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		auditRoot := filepath.Join(t.TempDir(), "audit")
		store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		h.opts.AuditSink = store
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n\n## Direct Children\n\n- worker-1\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h, store
	}

	t.Run("resume_false_restart_before_first_prompt", func(t *testing.T) {
		h, store := newFixture(t)
		if err := os.WriteFile(filepath.Join(h.root, "notes.txt"), []byte("carry me forward\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		id, h1 := h.runLead("initial work")
		h.holders.out(h1,
			stateLine(HarnessRunning),
			initLine("claude-sid-1", "auto"),
			toolUseLine("u1-tool", "tu-pre-1"),
			toolResultLine("tu-pre-1"),
			replyLine("u1", "initial reply"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(id)

		recBefore := h.record(id)
		if recBefore.SessionID != "claude-sid-1" {
			t.Fatalf("SessionID before rotation = %q, want claude-sid-1", recBefore.SessionID)
		}

		resume := false
		res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt"))
		if res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}

		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		h.holders.mu.Lock()
		spec := h.holders.holders[h2].spec
		h.holders.mu.Unlock()
		if spec == nil || slices.Contains(spec.Argv, "--resume") {
			t.Fatalf("replacement holder args unexpectedly resumed old session: %+v", spec)
		}
		recRotated := h.record(id)
		if recRotated.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction persisted after rotation with resume=false")
		}
		if recRotated.PendingCompaction.Resume || !recRotated.PendingCompaction.RestoreBundle || recRotated.PendingCompaction.Origin != wslive.TriggerManual {
			t.Fatalf("unexpected PendingCompaction after rotation: %+v", recRotated.PendingCompaction)
		}
		if !strings.Contains(recRotated.PendingCompaction.Note, "implementing phase 1") {
			t.Fatalf("PendingCompaction.Note missing checkpoint prose: %q", recRotated.PendingCompaction.Note)
		}
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("unexpected prompt delivered before user follow-up with resume=false: %v", got)
		}

		// Restart daemon BEFORE the first prompt reaches the replacement session.
		// Real Claude stream-json emits init only after the first prompt arrives.
		h.restart()
		wait(t, "rejoin after restart", h.runner.rejoined)
		h.idle(id)

		recAfterRestart := h.record(id)
		if recAfterRestart.PendingCompaction == nil {
			t.Fatal("PendingCompaction lost across daemon restart")
		}
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("resume=false sent a prompt automatically on restart: %v", got)
		}

		h.send(id, "follow up after restart")
		eventually(t, "first prompt delivered to replacement after restart", func() bool {
			return len(h.userInputs(h2)) == 1
		})
		prompt := h.userInputs(h2)[0]
		for _, want := range []string{
			"## Hosted Session Restore",
			"cause=compaction",
			"implementing phase 1",
			"- notes.txt (1 line)",
			"follow up after restart",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-restart prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("generic restart restore overwrote compaction handoff:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Child agents in flight") || strings.Contains(prompt, "## Child agents finished") {
			t.Fatalf("duplicate child sections present with RestoreBundle:\n%s", prompt)
		}
		for _, forbid := range []string{"<dialog>", "<failed-tools>", "<file path=", "<exec-jobs>"} {
			if strings.Contains(prompt, forbid) {
				t.Fatalf("post-restart prompt unexpectedly contained %q:\n%s", forbid, prompt)
			}
		}

		eventually(t, "PendingCompaction cleared after delivery", func() bool {
			return h.record(id).PendingCompaction == nil
		})

		h.holders.out(h2,
			stateLine(HarnessRunning),
			initLine("claude-sid-2", "auto"),
			toolUseLine("u2-tool", "tu-post-2"),
			toolResultLine("tu-post-2"),
			replyLine("u2", "post-restart reply"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(id)
		if got := h.record(id).SessionID; got != "claude-sid-2" {
			t.Fatalf("SessionID after replacement turn = %q, want claude-sid-2", got)
		}

		if err := store.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		events, err := store.Events(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		cut := wsaudit.FindModelSeenCut(events)
		if !cut.HasCompaction {
			t.Fatalf("audit store missing compaction cut: %+v", events)
		}
		var prevSeq uint64
		preIdx, compactIdx, postIdx := -1, -1, -1
		for i, ev := range events {
			if ev.Seq <= prevSeq {
				t.Fatalf("non-monotonic audit seq at %d: %d <= %d", i, ev.Seq, prevSeq)
			}
			prevSeq = ev.Seq
			if ev.Kind == wsaudit.KindCompaction {
				if _, est := ev.Meta[wsaudit.MetaEstimated]; est {
					t.Fatalf("ws-managed compaction audit must not be estimated: %+v", ev.Meta)
				}
				if ev.Meta["mode"] != "ws" {
					t.Fatalf("compaction audit mode = %q, want ws", ev.Meta["mode"])
				}
				compactIdx = i
			}
			if ev.CallID == "tu-pre-1" && preIdx < 0 {
				preIdx = i
			}
			if ev.CallID == "tu-post-2" && postIdx < 0 {
				postIdx = i
			}
		}
		if !(preIdx >= 0 && compactIdx > preIdx && postIdx > compactIdx) {
			t.Fatalf("unexpected audit ordering across rotation+restart: pre=%d compact=%d post=%d (len=%d)", preIdx, compactIdx, postIdx, len(events))
		}
	})

	t.Run("resume_true_restart_before_continuation_delivery", func(t *testing.T) {
		h, _ := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Simulate a crash right after rotateExternalSession persisted
		// PendingCompaction{Resume: true} and before compactIdle dispatched the
		// standalone continuation.
		h.runner.Close()
		h.holders.restart()
		rec := h.record(id)
		if rec.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction on disk before restart")
		}
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.start()
		wait(t, "rejoin after restart", h.runner.rejoined)

		eventually(t, "standalone continuation delivered after restart", func() bool {
			return len(h.userInputs(h2)) == 1
		})
		prompt := h.userInputs(h2)[0]
		for _, want := range []string{
			"## Hosted Session Restore",
			"cause=compaction",
			"implementing phase 1",
			"Continue the work that was pending.",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-restart continuation prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("generic restart restore overwrote compaction continuation:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Child agents in flight") || strings.Contains(prompt, "## Child agents finished") {
			t.Fatalf("duplicate child sections present with RestoreBundle:\n%s", prompt)
		}
		eventually(t, "PendingCompaction cleared after continuation send", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})
}

func TestWSManagedLeadRotationReplacementHolderDiesBeforeFirstPrompt(t *testing.T) {
	newFixture := func(t *testing.T) *leadHarness {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h
	}

	t.Run("resume_false_dead_replacement_holder_starts_fresh_session", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		recAfterRotate := h.record(id)
		if recAfterRotate.SessionID != "" || recAfterRotate.SessionFile != "" {
			t.Fatalf("after committed rotation SessionID=%q SessionFile=%q, want both cleared", recAfterRotate.SessionID, recAfterRotate.SessionFile)
		}

		// Replacement holder dies before any prompt or KindSession arrives.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		h.start()
		wait(t, "rejoin after dead replacement holder", h.runner.rejoined)

		h.send(id, "next prompt after dead holder")
		var h3 string
		eventually(t, "third holder started on next prompt", func() bool {
			rec := h.record(id)
			h3 = rec.HolderID
			return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
		})
		spec := h.holders.spawned(h3)
		if slices.Contains(spec.Argv, "--resume") || slices.Contains(spec.Argv, "claude-sid-1") {
			t.Fatalf("relaunch after dead replacement holder resumed old session: argv=%v", spec.Argv)
		}
		prompt := h.userInputs(h3)[0]
		for _, want := range []string{"## Hosted Session Restore", "cause=compaction", "implementing phase 1", "next prompt after dead holder"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("prompt missing %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "cause=restart") {
			t.Fatalf("prompt unexpectedly used cause=restart:\n%s", prompt)
		}
		eventually(t, "PendingCompaction cleared after delivery", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})

	t.Run("resume_true_dead_replacement_holder_starts_fresh_session", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Crash right after rotation with Resume=true and replacement holder dead.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		rec := h.record(id)
		if rec.PendingCompaction == nil {
			t.Fatal("expected PendingCompaction on disk")
		}
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.start()
		wait(t, "rejoin after dead replacement holder", h.runner.rejoined)

		var h3 string
		eventually(t, "third holder launched for standalone continuation", func() bool {
			r := h.record(id)
			h3 = r.HolderID
			return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
		})
		spec := h.holders.spawned(h3)
		if slices.Contains(spec.Argv, "--resume") || slices.Contains(spec.Argv, "claude-sid-1") {
			t.Fatalf("resume relaunch after dead replacement holder resumed old session: argv=%v", spec.Argv)
		}
		prompt := h.userInputs(h3)[0]
		for _, want := range []string{"## Hosted Session Restore", "cause=compaction", "implementing phase 1", "Continue the work that was pending."} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("continuation prompt missing %q:\n%s", want, prompt)
			}
		}
		eventually(t, "PendingCompaction cleared after continuation send", func() bool {
			return h.record(id).PendingCompaction == nil
		})
	})

	t.Run("resume_true_dead_replacement_holder_enforces_start_process_guards", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		recBefore := h.record(id)
		resume := false
		if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		var h2 string
		eventually(t, "replacement holder started", func() bool {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1
		})
		h.quiesce(id)

		// Dead replacement holder + profile now selects a different backend:
		// compactIdle must route through startProcess() and refuse to launch.
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(h2)
		rec := h.record(id)
		rec.Profile = "codex-lead"
		rec.PendingCompaction.Resume = true
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		spawnsBefore := h.holders.opCount("spawn:")
		h.start()
		wait(t, "rejoin after dead replacement holder with mismatched profile", h.runner.rejoined)

		eventually(t, "startProcess guard cleared PendingCompaction.Resume and recorded error", func() bool {
			r := h.record(id)
			st := h.state(id)
			return r.PendingCompaction != nil && !r.PendingCompaction.Resume && strings.Contains(st.Error, "resume after compaction:")
		})
		if got := h.holders.opCount("spawn:"); got != spawnsBefore {
			t.Fatalf("spawn count = %d, want %d (startProcess must refuse backend mismatch)", got, spawnsBefore)
		}
	})
}

func TestPendingCompactionDowngradeReopenDropsStaleHandoff(t *testing.T) {
	newFixture := func(t *testing.T) *leadHarness {
		t.Helper()
		h := newLeadHarness(t)
		builtin := BuiltinBackendRegistrations()[BackendClaude]
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = builtin.Catalog
		reg.NativeCompaction = builtin.NativeCompaction
		reg.Profiles = builtin.Profiles
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
		}
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		h.start()
		return h
	}

	for _, tc := range []struct {
		name          string
		resume        bool
		zeroWaterMark bool
		vanishHolder  bool
	}{
		{name: "resume_false_live_holder", resume: false},
		{name: "resume_true_live_holder", resume: true},
		{name: "resume_true_dead_holder", resume: true, vanishHolder: true},
		{name: "zero_sends_watermark", resume: true, zeroWaterMark: true, vanishHolder: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFixture(t)
			id, h1 := h.runLead("initial work")
			h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
			h.idle(id)

			recBefore := h.record(id)
			resume := false
			if res := h.runner.CompactWithSummary(recBefore.WSKey, "", &resume, testLeadSummary("notes.txt")); res.Status != "queued" {
				t.Fatalf("CompactWithSummary = %+v, want queued", res)
			}
			var h2 string
			eventually(t, "replacement holder started", func() bool {
				rec := h.record(id)
				h2 = rec.HolderID
				return h2 != "" && h2 != h1
			})
			h.quiesce(id)

			// Simulate 0.52.2 -> 0.52.0 -> 0.52.2: the older daemon preserved
			// unknown pending_compaction as T0, ran a newer turn (advancing
			// Sends), and persisted the record without clearing PendingCompaction.
			h.runner.Close()
			h.holders.restart()
			if tc.vanishHolder {
				h.holders.vanish(h2)
			}
			rec := h.record(id)
			if rec.PendingCompaction == nil || rec.PendingCompaction.RotatedAfterSends == nil {
				t.Fatalf("expected PendingCompaction with RotatedAfterSends, got %+v", rec.PendingCompaction)
			}
			if tc.zeroWaterMark {
				zero := uint64(0)
				rec.PendingCompaction.RotatedAfterSends = &zero
				rec.Sends = 1
			} else {
				if *rec.PendingCompaction.RotatedAfterSends != rec.Sends {
					t.Fatalf("RotatedAfterSends = %d, want %d", *rec.PendingCompaction.RotatedAfterSends, rec.Sends)
				}
				rec.Sends++
			}
			rec.PendingCompaction.Resume = tc.resume
			rec.SessionID = "claude-sid-2"
			if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
				t.Fatal(err)
			}

			spawnsBefore := h.holders.opCount("spawn:")
			h.start()
			wait(t, "rejoin after downgrade-reopen", h.runner.rejoined)
			h.quiesce(id)

			if after := h.record(id); after.PendingCompaction != nil {
				t.Fatalf("stale PendingCompaction was not cleared on startup: %+v", after.PendingCompaction)
			}

			var prompt string
			if tc.vanishHolder {
				// With no live holder and stale PendingCompaction dropped,
				// Resume=true must NOT spawn a holder or fire a continuation.
				if got := h.holders.opCount("spawn:"); got != spawnsBefore {
					t.Fatalf("stale Resume=%v spawned holder on startup: spawns=%d want %d", tc.resume, got, spawnsBefore)
				}
				h.send(id, "fresh prompt on 0.52.2")
				var h3 string
				eventually(t, "fresh prompt delivered on new holder with restart restore", func() bool {
					r := h.record(id)
					h3 = r.HolderID
					return h3 != "" && h3 != h1 && h3 != h2 && len(h.userInputs(h3)) == 1
				})
				prompt = h.userInputs(h3)[0]
				if !strings.Contains(prompt, "fresh prompt on 0.52.2") {
					t.Fatalf("prompt missing user input:\n%s", prompt)
				}
			} else {
				// A stale handoff is not resumable work. A live holder waits
				// for real input, with restart restore prepended lazily.
				c := h.runner.conv(id)
				eventually(t, "idle holder rejoined", func() bool {
					ready := false
					c.do(func() { ready = !c.replaying && !c.turn })
					return ready
				})
				if inputs := h.userInputs(h2); len(inputs) != 0 {
					t.Fatalf("stale handoff opened an unsolicited restore turn: %q", inputs)
				}
				h.send(id, "fresh prompt on 0.52.2")
				eventually(t, "fresh prompt delivered with restart restore", func() bool {
					return len(h.userInputs(h2)) == 1
				})
				prompt = h.userInputs(h2)[0]
				if !strings.Contains(prompt, "fresh prompt on 0.52.2") {
					t.Fatalf("prompt missing user input:\n%s", prompt)
				}
			}
			if !strings.Contains(prompt, "## Hosted Session Restore") || !strings.Contains(prompt, "cause=restart") {
				t.Fatalf("expected normal restart restore after dropping stale PendingCompaction:\n%s", prompt)
			}
			for _, forbidden := range []string{"cause=compaction", "implementing phase 1", "Continue the work that was pending."} {
				if strings.Contains(prompt, forbidden) {
					t.Fatalf("stale compaction content %q leaked into post-downgrade prompt:\n%s", forbidden, prompt)
				}
			}
		})
	}

	t.Run("restore_bundle_false_is_honored", func(t *testing.T) {
		h := newFixture(t)
		id, h1 := h.runLead("initial work")
		h.holders.out(h1, turnLines("claude-sid-1", "u1", "initial reply")...)
		h.idle(id)

		h.runner.Close()
		h.holders.restart()
		rec := h.record(id)
		sends := rec.Sends
		rec.PendingCompaction = &PendingCompaction{
			Note:              "plain compaction checkpoint without bundle",
			RestoreBundle:     false,
			Resume:            false,
			Origin:            wslive.TriggerManual,
			RotatedAfterSends: &sends,
		}
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}

		h.start()
		wait(t, "rejoin with RestoreBundle=false", h.runner.rejoined)
		h.send(id, "user follow-up")
		eventually(t, "follow-up prompt delivered", func() bool {
			return len(h.userInputs(h1)) == 2
		})
		prompt := h.userInputs(h1)[1]
		if !strings.Contains(prompt, "plain compaction checkpoint without bundle") || !strings.Contains(prompt, "user follow-up") {
			t.Fatalf("prompt missing expected handoff/user text:\n%s", prompt)
		}
		if strings.Contains(prompt, "## Hosted Session Restore") || strings.Contains(prompt, "cause=compaction") {
			t.Fatalf("RestoreBundle=false still injected restore bundle:\n%s", prompt)
		}
	})
}
