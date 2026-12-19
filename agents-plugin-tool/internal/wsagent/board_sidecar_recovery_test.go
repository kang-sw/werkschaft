package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func recoveryChild(h *leadHarness, board, child string) Record {
	return Record{SchemaVersion: 1, Root: h.root, Backend: BackendClaude, Profile: AgentWorkerProfile(BackendClaude),
		CreatedAt: h.opts.Now().UTC().Format(time.RFC3339), WSKey: child, ReplyID: wsmailbox.ReplyID(child),
		Parent: &ParentRef{Kind: ParentLead, ReplyID: wsmailbox.ReplyID(board)}, SpawnerBackend: BackendClaude,
		Playbook: "whiteboard-executor", PlaybookCredential: &PlaybookCredential{Scope: "lead", Parented: true, SpawnerKey: board}}
}

func sidecarRow(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBoardSidecarChildRecordReopen(t *testing.T) {
	h := newLeadHarness(t)
	ctx := context.Background()
	db, _ := openCutoverTestMeta(t, h.dir)
	reopen := func() {
		t.Helper()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, _ = openCutoverTestMeta(t, h.dir)
	}
	const child = "sidecar-credential"
	id := wsmailbox.ReplyID(child)
	read := func(dst any) []byte {
		t.Helper()
		row, ok, err := db.Record(ctx, id)
		if err != nil || !ok {
			t.Fatalf("child row: found=%v err=%v", ok, err)
		}
		if err := json.Unmarshal(row.JSON, dst); err != nil {
			t.Fatal(err)
		}
		return row.JSON
	}
	// A pre-executor worker has no pending work or quota state on upgrade.
	old := preSidecarRecord{SchemaVersion: 1, Root: h.root, Backend: BackendClaude, Profile: AgentWorkerProfile(BackendClaude),
		ReplyID: id, WSKey: child, CreatedAt: h.opts.Now().UTC().Format(time.RFC3339), Label: "legacy"}
	seedSQLiteRecords(t, db, map[string][]byte{id: sidecarRow(t, old)})
	reopen()
	var rec Record
	read(&rec)
	if rec.Label != "legacy" || rec.BoardSidecarAdmissionKey != "" || rec.BoardSidecarInterruption != "" || rec.BoardSidecarRequest != "" || rec.BoardSidecarMark != 0 || rec.BoardSidecarJSON || rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 || rec.isBoardSidecar() {
		t.Fatal("legacy child acquired executor state")
	}
	// Exercise every additive member together so a dropped zero value cannot pass.
	rec = recoveryChild(h, "owner-key", child)
	rec.BoardSidecarRequest, rec.BoardSidecarMark, rec.BoardSidecarJSON = "request-a", 9007199254740993, true
	rec.BoardSidecarInterruption = `{"status":"partial","request_id":"request-a","results":{"plan":{"status":"partial","ids":[41],"panels":["p1"],"entries":["e3"]}}}`
	rec.BoardSidecarAdmissionKey = "child-" + strings.Repeat("a", 64)
	rec.BoardSidecarQuota, rec.BoardSidecarResetAt = true, 1900000000123
	if err := db.PutRecord(ctx, id, "", sidecarRow(t, rec)); err != nil {
		t.Fatal(err)
	}
	reopen()
	before := read(&old)
	old.Label = "old edit"
	rewritten := sidecarRow(t, old)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rewritten, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"board_sidecar_request": `"request-a"`, "board_sidecar_mark": "9007199254740993", "board_sidecar_json": "true",
		"board_sidecar_admission_key": string(sidecarRow(t, rec.BoardSidecarAdmissionKey)),
		"board_sidecar_interruption":  string(sidecarRow(t, rec.BoardSidecarInterruption)),
		"board_sidecar_quota":         "true", "board_sidecar_reset_at": "1900000000123",
	} {
		if string(old.unknown[key]) != want || string(fields[key]) != want {
			t.Fatalf("old codec lost %s: read %s wrote %s", key, old.unknown[key], fields[key])
		}
	}
	patch, err := wsmeta.DiffJSONObjects(before, rewritten)
	if err != nil || len(patch) == 0 {
		t.Fatalf("legacy patch: %v", err)
	}
	if err := db.PatchRecord(ctx, id, patch); err != nil {
		t.Fatal(err)
	}
	reopen()
	var got Record
	read(&got)
	if !got.BoardSidecarFor("owner-key", child) || got.Label != old.Label || got.BoardSidecarRequest != rec.BoardSidecarRequest ||
		boardSidecarInterruption(got) != rec.BoardSidecarInterruption || got.BoardSidecarAdmissionKey != rec.BoardSidecarAdmissionKey ||
		got.BoardSidecarMark != rec.BoardSidecarMark || !got.BoardSidecarJSON || !got.BoardSidecarQuota || got.BoardSidecarResetAt != rec.BoardSidecarResetAt {
		t.Fatal("new SQLite reader lost the old edit, lineage or recovery metadata")
	}
}

func TestBoardSidecarCheckpointFailure(t *testing.T) {
	h := newLeadHarness(t)
	rec := recoveryChild(h, "owner", "child")
	rec.BoardSidecarRequest = "current"
	c := &conv{rec: rec, dir: wsdashboard.SessionDir(h.dir, rec.ReplyID)}
	r := &Runner{convs: map[string]*conv{rec.ReplyID: c}}
	c.r = r
	c.onPersistRecord = func(Record) error { return fmt.Errorf("injected storage failure") }
	const report = "status: partial\nrequest_id: current\nplan: partial (41)"
	if err := r.CheckpointBoardSidecar("owner", "child", "current", report); err == nil ||
		c.record().BoardSidecarInterruption != report || !c.recordDirty {
		t.Fatalf("missing storage failure or lost dirty evidence: %v", err)
	}
	c.onPersistRecord = nil
	if err := r.CheckpointBoardSidecar("owner", "child", "stale", "other"); err == nil ||
		c.record().BoardSidecarInterruption != report {
		t.Fatal("stale request replaced pending evidence")
	}
	c.flushRecord()
	saved, err := readRecord(c.dir)
	if err != nil || c.recordDirty || boardSidecarInterruption(saved) != report {
		t.Fatalf("failed checkpoint did not survive retry: %v", err)
	}
	for _, invalid := range []string{"status: partial\nrequest_id: stale\nplan: partial (41)", "status: completed\nrequest_id: current\nplan: completed (41)"} {
		rec.BoardSidecarInterruption = invalid
		if got := boardSidecarInterruption(rec); !strings.HasPrefix(got, "status: failed\nrequest_id: current\n") {
			t.Fatalf("accepted stale or successful result: %s", got)
		}
	}
}

func TestBoardSidecarRestartSettlement(t *testing.T) {
	for _, mode := range []string{"queued", "open", "already claimed"} {
		t.Run(mode, func(t *testing.T) {
			h := newLeadHarness(t)
			mail := admissionStore(t)
			h.opts.ChildMailStore = func() wsmailbox.Store { return mail }
			h.opts.Mail = nil
			h.opts.ParkIdleChildren = true
			db, _ := openCutoverTestMeta(t, h.dir)
			rec := recoveryChild(h, "board-owner", "board-child")
			rec.BoardSidecarRequest, rec.BoardSidecarMark, rec.Sends = "pending-call", 7, 7
			if mode == "queued" {
				rec.Queued = []QueuedInput{{Text: boardSidecarDispatchNotice}}
				rec.PendingCompaction = &PendingCompaction{Resume: true}
			} else {
				rec.TurnOpen, rec.TurnMark, rec.TurnStartSeq, rec.BoardSidecarJSON = true, 7, 23, true
			}
			snap := seedSQLiteRecords(t, db, map[string][]byte{rec.ReplyID: sidecarRow(t, rec)})
			claim := func() []wsmailbox.Envelope {
				t.Helper()
				var out []wsmailbox.Envelope
				if err := mail.Update("claim", func(tx *wsmailbox.Tx) error {
					var err error
					out, err = tx.ClaimQueue("", rec.Parent.ReplyID, false)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return out
			}
			// A parent can drain the accepted result before the terminal child write.
			key := (&Runner{childMailScope: childAdmissionScope(h.dir)}).childSettlementKey(rec, rec.BoardSidecarMark)
			if mode == "already claimed" {
				env := wsmailbox.Envelope{ReplyTo: "id:" + rec.ReplyID, Content: "accepted result", SentAt: rec.CreatedAt}
				if ok, err := mail.AdmitOnce(key, rec.Parent.ReplyID, env, nil); err != nil || !ok {
					t.Fatalf("admit: %v %v", ok, err)
				}
				if got := claim(); len(got) != 1 || got[0].Content != env.Content {
					t.Fatalf("first claim: %+v", got)
				}
			}
			r := startRunnerOverStore(t, h.opts, db, snap)
			wstestutil.Wait(t, "interrupted executor checkpoint", func() (bool, string) {
				got, ok := r.RecordByReplyID(rec.ReplyID)
				return ok && got.LastTurn != nil, fmt.Sprintf("found=%v open=%v closed=%q", ok, got.TurnOpen, got.ClosedAt)
			})
			r.Close()
			requireAdmission(t, mail, key, false)
			got := claim()
			if mode == "already claimed" {
				if len(got) != 0 {
					t.Fatalf("duplicate interruption after claim: %+v", got)
				}
			} else {
				if len(got) != 1 || got[0].ReplyTo != "id:"+rec.ReplyID || !strings.HasPrefix(got[0].Content, "turn interrupted") || !strings.Contains(got[0].Content, "pending-call") || !strings.Contains(got[0].Content, "failed") {
					t.Fatalf("interruption: %+v", got)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, snap = openCutoverTestMeta(t, h.dir)
			r = startRunnerOverStore(t, h.opts, db, snap)
			after, ok := r.RecordByReplyID(rec.ReplyID)
			if !ok || after.ClosedAt != "" || after.BoardSidecarRequest != "" || after.BoardSidecarJSON || after.BoardSidecarMark != 0 || len(after.Queued) != 0 || after.PendingCompaction != nil || !r.isParked(rec.ReplyID) || r.resident(rec.ReplyID) != nil {
				t.Fatal("recovered worker did not reopen idle and parked")
			}
			requireChildStamp(t, after, 7, TurnInterrupted)
			r.Close()
			if got := claim(); len(got) != 0 {
				t.Fatalf("second restart replayed mail: %+v", got)
			}
		})
	}
}

func TestBoardSidecarQuotaAccountBoundary(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	r := &Runner{opts: Options{Now: func() time.Time { return now }}}
	old := Record{Backend: BackendClaude, Model: "spent", AccountSlotID: "original", BoardSidecarQuota: true, BoardSidecarResetAt: now.UnixMilli() + 1}
	if !r.sidecarExhausted(old) {
		t.Fatal("quota cleared before reset")
	}
	for _, tc := range []struct {
		backend, model, slot string
		allow                bool
	}{
		// Unchanged exhausted backend+slot+provider+model stays rejected.
		{BackendClaude, "spent", "original", false},
		// Manual same-backend rotation to a different healthy slot is allowed
		// even for the same model; routing never mutates the active slot.
		{BackendClaude, "spent", "another", true},
		{BackendClaude, "distinct", "another", true},
		{BackendClaude, "distinct", "original", true},
		{BackendCodex, "distinct", "different-backend", true},
	} {
		err := r.checkBoardSidecarReplacement(&old, tc.backend, "", tc.model, tc.slot)
		if (err == nil) != tc.allow {
			t.Errorf("candidate %+v: %v", tc, err)
		}
	}
	now = now.Add(time.Millisecond)
	if r.sidecarExhausted(old) {
		t.Fatal("quota still active at reset")
	}
}

func TestBoardSidecarLeadRotation(t *testing.T) {
	db, _ := openCutoverTestMeta(t, t.TempDir())
	env := newSwitchTestEnvWithStore(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendClaude]
		reg.Lifecycle.LeadCompactionWSOnly = true
		regs[BackendClaude] = reg
	}, db)
	st := env.createLead(BackendClaude, LeadOptions{})
	lead := env.runner.resident(st.ID)
	if err := lead.update(func(rec *Record) { rec.BoardSidecarEnabled = true }); err != nil {
		t.Fatal(err)
	}
	key := lead.record().WSKey
	const child = "bound-executor"
	if err := env.runner.BindBoardSidecar(key, "", child); err != nil {
		t.Fatal(err)
	}
	env.sendAndSettle(st.ID, "remember the panel", env.claude, "initial-session")
	resume := false
	if got := env.runner.Compact(key, "", &resume); got.Status != "queued" || !strings.Contains(got.Reason, "ws-managed") {
		t.Fatal(got)
	}
	wstestutil.Wait(t, "lead compaction checkpoint", func() (bool, string) {
		rec := lead.record()
		return rec.PendingCompaction != nil && rec.SessionID == "", rec.SessionID
	})
	check := func(backend string) {
		t.Helper()
		rec := env.diskRecord(st.ID)
		if !rec.BoardSidecarEnabled || rec.BoardSidecarKey != child || rec.WSKey != key || rec.Backend != backend {
			t.Fatalf("lost binding on %s", backend)
		}
	}
	check(BackendClaude)
	env.sendAndSettle(st.ID, "continue", env.claude, "next-session")
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatal(err)
	}
	check(BackendCodex)
}

func TestBoardSidecarDurableWaitingRetry(t *testing.T) {
	store := admissionStore(t)
	h, fallback, submitted := durableTurnHarness(t, nil)
	h.runner.Close()
	h.config.ChildMailStore = func() wsmailbox.Store { return store }
	h.config.heartbeat = time.Hour // Only the explicit heartbeat retries retirement.
	h.start()
	const board = "board-owner"
	parent := ParentRef{Kind: ParentLead, ReplyID: wsmailbox.ReplyID(board)}
	id := h.spawn("work", parent).ID
	input := nextDurableInput(t, submitted)
	c := h.settledLoop(id)
	rec := c.record()
	if rec.DurableTurn == nil || rec.DurableTurn.ID != input.ID || input.ID == "" {
		t.Fatal("missing durable turn identity")
	}
	key := h.runner.childTurnKey(rec)
	var prepared, released int
	owner := NewPersistentTurn(false, func(res TurnResult) TurnResult {
		prepared++
		res.Message = "keyed result"
		return res
	}, func() { released++ })
	var detached, settled bool
	var setupErr error
	c.do(func() {
		c.setStatus(func() { c.turn = false })
		c.owned = owner
		setupErr = c.update(func(next *Record) {
			next.Playbook = "whiteboard-executor"
			next.PlaybookCredential = &PlaybookCredential{Scope: "lead", Parented: true, SpawnerKey: board}
			next.BoardSidecarRequest, next.BoardSidecarMark = "pending-call", rec.TurnMark
		})
		c.onPersistRecord = func(next Record) error {
			if next.LastTurn != nil {
				if next.BoardSidecarRequest == "" {
					return errChildCheckpoint
				}
				detached = owner.Detach()
			}
			return nil
		}
		settled = c.settleOrRetry(TurnDone, "", rec.TurnMark)
		c.onPersistRecord = nil
	})
	if setupErr != nil || !detached || settled || prepared != 1 || released != 1 {
		t.Fatalf("setup=%v detached=%v settled=%v prepared=%d released=%d", setupErr, detached, settled, prepared, released)
	}
	saved := admissionRecord(t, h, id)
	requireChildStamp(t, saved, rec.TurnMark, TurnDone)
	if saved.BoardSidecarAdmissionKey != key || h.runner.childSettlementKey(saved, rec.TurnMark) != key {
		t.Fatal("lost original durable admission key after retiring input")
	}
	requireAdmission(t, store, key, true)
	claim := func() []wsmailbox.Envelope {
		t.Helper()
		var claimed []wsmailbox.Envelope
		if err := store.Update("claim", func(tx *wsmailbox.Tx) error {
			var err error
			claimed, err = tx.ClaimQueue("", parent.ReplyID, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return claimed
	}
	if got := claim(); len(got) != 1 || got[0].Content != "keyed result" {
		t.Fatalf("claim: %+v", got)
	}
	c.do(c.heartbeat)
	if after := admissionRecord(t, h, id); after.BoardSidecarAdmissionKey != "" || after.BoardSidecarRequest != "" {
		t.Fatal("retry did not retire delivery")
	}
	h.runner.Close()
	requireAdmission(t, store, key, false)
	if prepared != 1 || released != 1 || len(owner.Done()) != 0 || len(fallback.list()) != 0 || len(submitted) != 0 {
		t.Fatal("retry repeated delivery, callbacks or model work")
	}
	if got := claim(); len(got) != 0 {
		t.Fatalf("mail after retry: %+v", got)
	}
}
