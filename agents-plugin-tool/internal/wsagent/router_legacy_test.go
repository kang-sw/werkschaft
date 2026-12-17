package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A downgrade must be safe even if the current daemon never runs its exit
// hooks. Read the live disk image before stopping the runner. The codec in
// board_sidecar_legacy_test.go is frozen from 521dce3afc, before SilentReport.
func (f *silentFixture) legacyImage(t *testing.T, w silentWorker) preSidecarRecord {
	t.Helper()
	f.quiet(t)
	if _, err := os.Stat(wsdashboard.SessionDir(f.dir, w.c.id)); !os.IsNotExist(err) {
		t.Fatalf("discoverable explorer session: %v", err)
	}
	raw, err := readRecordFile(wsdashboard.SessionDir(f.dir, f.lead.ReplyID))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{w.c.id, w.token, w.hello.Env[EnvAgentSessionKey], "which file?"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("silent work persisted in the Lead record")
		}
	}
	var old preSidecarRecord
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if !old.Lead || old.ReplyID != f.lead.ReplyID || old.TurnOpen || old.DurableTurn != nil || len(old.Queued)+len(old.Mail)+len(old.Reports) != 0 {
		t.Fatal("legacy reader found recoverable work")
	}
	return old
}

func TestSilentReportLegacyReopen(t *testing.T) {
	for _, stage := range []string{"active", "completed", "abnormal"} {
		t.Run(stage, func(t *testing.T) {
			f := newSilentFixture(t)
			w := f.explore(t)
			switch stage {
			case "completed":
				w.p.reply("private result")
				silentReceipt(t, w.receipt, w.c.id, TurnDone, "private result")
			case "abnormal":
				w.p.exit()
				silentReceipt(t, w.receipt, w.c.id, TurnInterrupted, "")
				f.gone(t, w)
			}
			old := f.legacyImage(t, w)
			f.runner.Close()
			if stage == "active" {
				silentReceipt(t, w.receipt, w.c.id, TurnInterrupted, "")
			}
			f.gone(t, w)
			f.legacyImage(t, w)
			// Feed the successor the prior reader's rewrite of the pre-shutdown
			// snapshot, so orderly shutdown cannot erase a pending delivery.
			old.Label = "legacy edit"
			path := recordPath(wsdashboard.SessionDir(f.dir, old.ReplyID))
			if err := os.WriteFile(path, mustJSON(t, old), 0600); err != nil {
				t.Fatal(err)
			}
			if got := f.legacyImage(t, w); got.Label != old.Label {
				t.Fatal("legacy edit lost")
			}
			f.start()
			wstestutil.WaitSignal(t, "successor recovery", f.runner.rejoined)
			if rec, ok := f.runner.RecordByReplyID(old.ReplyID); !ok || rec.Label != old.Label {
				t.Fatal("successor did not load the rewritten Lead")
			}
			if _, ok := f.runner.RecordByReplyID(w.c.id); ok {
				t.Fatal("successor restored a silent child")
			}
			f.gone(t, w)
			f.legacyImage(t, w)
			if f.backend.startCount() != 1 {
				t.Fatal("successor woke a process")
			}
		})
	}
}

func TestSilentReportDurableReopen(t *testing.T) {
	e := newHopTestEnv(t, false, nil)
	h := e.h
	lead, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	f := &silentFixture{h, h.runner.resident(lead.ID).record(), e.got}
	w := f.explore(t)
	if w.c.record().DurableTurn == nil {
		t.Fatal("fixture did not exercise durable submission")
	}
	ctx := context.Background()
	check := func(db *wsmeta.Store) wsmeta.DurableAgentRecord {
		t.Helper()
		f.legacyImage(t, w)
		rows, err := db.DurableAgentRecords(ctx)
		if err != nil || len(rows) != 1 || rows[0].ReplyID != lead.ID {
			t.Fatalf("expected only the Lead in durable storage: records=%d err=%v", len(rows), err)
		}
		return rows[0]
	}
	row := check(f.runner.durableRecords)
	w.p.exit()
	silentReceipt(t, w.receipt, w.c.id, TurnInterrupted, "")
	f.gone(t, w)
	check(f.runner.durableRecords)
	f.runner.Close()
	db, err := wsmeta.Open(f.dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	check(db)
	var old preSidecarRecord
	if err := json.Unmarshal(row.JSON, &old); err != nil {
		t.Fatal(err)
	}
	old.Label = "older scheduler"
	row.JSON = mustJSON(t, old)
	if err := db.PutDurableAgentRecord(ctx, row); err != nil {
		t.Fatal(err)
	}
	check(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	f.start()
	wstestutil.WaitSignal(t, "durable restart", f.runner.rejoined)
	check(f.runner.durableRecords)
	if rec, ok := f.runner.RecordByReplyID(lead.ID); !ok || rec.Label != old.Label {
		t.Fatal("lost unrelated edit on durable restart")
	}
	f.gone(t, w)
}
