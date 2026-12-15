package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestLegacyChildMailAdmissionFailedMigrationRetry(t *testing.T) {
	paths := wsmailbox.Paths{Config: wsconfig.Options{ConfigHome: t.TempDir()}, State: wsstate.Options{CacheHome: t.TempDir()}}
	persistent, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := persistent.Close(); err != nil {
			t.Error(err)
		}
	})
	store := paths.Store()
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := legacyRecordJSON(t, baseLegacyRecord("retrychild", dir, map[string]any{
		"turn_mark": 9,
		"pending_reports": []legacyPendingReport{
			{ID: "one", Result: TurnResult{Status: TurnDone, Message: "same"}},
			{ID: "two", Result: TurnResult{Status: TurnDone, Message: "same"}},
			{Result: TurnResult{Status: TurnDone, Message: "same"}},
			{Result: TurnResult{Status: TurnDone, Message: "same"}},
		},
		"held_turn": TurnResult{Status: TurnFailed, Message: "held"},
		"last_turn": legacyPendingReport{Mark: 1, Result: TurnResult{Status: TurnDone, Message: "raw"}},
		"report_id": "raw-id",
	}))
	rec, err := decodeRecord("fixture", "retrychild", raw)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: blocked, ChildMailStore: func() wsmailbox.Store { return store }})
	records := []Record{rec, {ReplyID: leadParent.ReplyID}}
	open, _ := r.drainLegacyChildMail(records, slices.Clone(records), nil)
	if !hasLegacyChildMailKeys(open[0].unknown) {
		t.Fatal("failed migration discarded payload")
	}
	claim := func(want int) {
		t.Helper()
		if err := store.Update("test-claim", func(tx *wsmailbox.Tx) error {
			mail, err := tx.ClaimQueue("", leadParent.ReplyID, false)
			if err == nil && len(mail) != want {
				return fmt.Errorf("claimed %d, want %d", len(mail), want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	claim(6)
	reply, err := store.LoadReply()
	if err != nil || len(reply.Queues) < 6 {
		t.Fatalf("missing retry witnesses: %+v, %v", reply, err)
	}
	r.opts.Dir = dir
	calls := 0
	r.opts.ChildMailStore = func() wsmailbox.Store { calls++; return store }
	open, _ = r.drainLegacyChildMail(open, open, nil)
	if calls != 7 {
		t.Fatalf("store calls = %d, want six admissions and one batch finalize", calls)
	}
	claim(0)
	if hasLegacyChildMailKeys(open[0].unknown) {
		t.Fatal("successful migration retained payload")
	}
	if open[0].LastTurn == nil || open[0].LastTurn.Mark != 9 || open[0].LastTurn.Result.Status != TurnFailed {
		t.Fatalf("held metadata overwritten: %+v", open[0].LastTurn)
	}
	reply, err = store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	for key := range reply.Queues {
		if strings.HasPrefix(key, "!remote-admission:") {
			t.Fatalf("witness retained: %s", key)
		}
	}
}

func TestLegacyChildMailAdmissionRetainedSuffix(t *testing.T) {
	paths := wsmailbox.Paths{Config: wsconfig.Options{ConfigHome: t.TempDir()}, State: wsstate.Options{CacheHome: t.TempDir()}}
	persistent, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := persistent.Close(); err != nil {
			t.Error(err)
		}
	})
	store := paths.Store()
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := wsmailbox.Paths{State: wsstate.Options{CacheHome: blocked}}.Store()
	raw := legacyRecordJSON(t, baseLegacyRecord("suffixchild", dir, map[string]any{
		"pending_reports": []legacyPendingReport{
			{ID: "duplicate", Result: TurnResult{Status: TurnDone, Message: "same"}},
			{Result: TurnResult{Status: TurnDone, Message: "same"}},
			{Result: TurnResult{Status: TurnDone, Message: "same"}},
			{ID: "duplicate", Result: TurnResult{Status: TurnDone, Message: "same"}},
			{Result: TurnResult{Status: TurnDone, Message: "same"}},
		},
		"held_turn": TurnResult{Status: TurnDone, Message: "same"},
	}))
	rec, err := decodeRecord("fixture", "suffixchild", raw)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	r := NewRunner(Options{Dir: dir, ChildMailStore: func() wsmailbox.Store {
		calls++
		if calls == 3 {
			return bad
		}
		return store
	}})
	records := []Record{rec, {ReplyID: leadParent.ReplyID}}
	open, _ := r.drainLegacyChildMail(records, slices.Clone(records), nil)
	var suffix []legacyPendingReport
	if err := json.Unmarshal(open[0].unknown[legacyKeyPendingReports], &suffix); err != nil || len(suffix) != 3 {
		t.Fatalf("retained suffix: %+v, %v", suffix, err)
	}
	if err := store.Update("test-claim", func(tx *wsmailbox.Tx) error {
		mail, err := tx.ClaimQueue("", leadParent.ReplyID, false)
		if err == nil && len(mail) != 2 {
			return fmt.Errorf("first claim: %d", len(mail))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r.opts.ChildMailStore = func() wsmailbox.Store { return store }
	open, _ = r.drainLegacyChildMail(open, slices.Clone(open), nil)
	if hasLegacyChildMailKeys(open[0].unknown) {
		t.Fatal("retry retained payload")
	}
	if err := store.Update("test-claim", func(tx *wsmailbox.Tx) error {
		mail, err := tx.ClaimQueue("", leadParent.ReplyID, false)
		if err == nil && len(mail) != 3 {
			return fmt.Errorf("retry claim: %d, want two IDless suffix entries and held only", len(mail))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	for key := range reply.Queues {
		if strings.HasPrefix(key, "!remote-admission:") {
			t.Fatalf("witness retained: %s", key)
		}
	}
}

type parkedPeekingMail struct {
	*peekingMail
}

func newParkedPeekingMail() *parkedPeekingMail {
	return &parkedPeekingMail{peekingMail: newPeekingMail()}
}

func (m *parkedPeekingMail) WatchParked(_, _ string, _ func()) func() {
	return func() {}
}

func legacyRecordJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal legacy record: %v", err)
	}
	return raw
}

func baseLegacyRecord(id, root string, extra map[string]any) map[string]any {
	rec := map[string]any{
		"schema_version": 1,
		"reply_id":       id,
		"profile":        "agent-worker-claude",
		"backend":        BackendClaude,
		"root":           root,
		"ws_session_key": "key-" + id,
		"created_at":     "2026-12-14T00:00:00Z",
		"parent": map[string]any{
			"kind":     ParentLead,
			"reply_id": leadParent.ReplyID,
		},
		"turn_mark": 1,
		"sends":     1,
	}
	for k, v := range extra {
		rec[k] = v
	}
	return rec
}

func seedSQLiteRecords(t *testing.T, store *wsmeta.Store, rawByID map[string][]byte) *wsmeta.Snapshot {
	t.Helper()
	ctx := context.Background()
	for id, raw := range rawByID {
		if err := store.PutRecord(ctx, id, "", raw); err != nil {
			t.Fatalf("PutRecord(%s): %v", id, err)
		}
	}
	snap, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	return snap
}

func readSQLiteRecordMembers(t *testing.T, store *wsmeta.Store, id string) map[string]json.RawMessage {
	t.Helper()
	ar, ok, err := store.Record(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("store.Record(%s): ok=%v err=%v", id, ok, err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(ar.JSON, &members); err != nil {
		t.Fatalf("unmarshal sqlite record(%s): %v", id, err)
	}
	return members
}

func assertLegacyKeysStripped(t *testing.T, members map[string]json.RawMessage, id string) {
	t.Helper()
	for _, k := range []string{"pending_reports", "held_turn", "durable_held_report_id", "report_id", "last_reported_turn"} {
		if _, ok := members[k]; ok {
			t.Fatalf("%s retained legacy key %q in persisted JSON", id, k)
		}
	}
}

func startRunnerOverStore(t *testing.T, opts Options, store *wsmeta.Store, snap *wsmeta.Snapshot) *Runner {
	t.Helper()
	r := NewRunner(opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := r.WaitStartupLoaded(ctx); err != nil {
		t.Fatalf("WaitStartupLoaded: %v", err)
	}
	return r
}

func TestLegacyChildMailStartupDrainsHeldPendingSameIDAndPreservesUnknownKeys(t *testing.T) {
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	drainWakeHard(sub)

	dir := wstestutil.CanonicalTempDir(t)
	root := wstestutil.CanonicalTempDir(t)
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
	}); err != nil {
		t.Fatalf("Cutover: %v", err)
	}

	snap := seedSQLiteRecords(t, store, map[string][]byte{
		"childheld": legacyRecordJSON(t, baseLegacyRecord("childheld", root, map[string]any{
			"held_turn":          map[string]any{"status": TurnDone, "message": "held result"},
			"report_id":          "old-r1",
			"last_reported_turn": map[string]any{"mark": 1},
			"custom_ext":         map[string]any{"version": 7},
		})),
		"childpend": legacyRecordJSON(t, baseLegacyRecord("childpend", root, map[string]any{
			"turn_mark": 2,
			"sends":     2,
			"pending_reports": []map[string]any{
				{"id": "p1", "mark": 1, "result": map[string]any{"status": TurnDone, "message": "pending one"}},
				{"id": "p2", "mark": 2, "result": map[string]any{"status": TurnFailed, "error": "boom", "message": "partial"}},
			},
		})),
		"childsame": legacyRecordJSON(t, baseLegacyRecord("childsame", root, map[string]any{
			"pending_reports": []map[string]any{
				{"id": "dup-1", "mark": 1, "result": map[string]any{"id": "childsame", "status": TurnDone, "message": "same id msg"}},
			},
			"held_turn":              map[string]any{"id": "childsame", "status": TurnDone, "message": "same id msg"},
			"durable_held_report_id": "dup-1",
		})),
	})

	// Shared rec.unknown value-copy isolation check: cloning must leave the original map intact.
	var preCopy Record
	if err := json.Unmarshal(snap.Records["childheld"].JSON, &preCopy); err != nil {
		t.Fatal(err)
	}
	sharedAlias := preCopy

	got := &reports{}
	r1 := startRunnerOverStore(t, Options{
		Dir:       dir,
		ChildMail: got.add,
	}, store, snap)

	wstestutil.WaitSignal(t, "legacy startup drain wakes stdio mailbox", sub.Hard())

	byChild := map[string][]string{}
	for _, m := range got.lead() {
		if m.env.From != "" || !strings.HasPrefix(m.env.ReplyTo, wsmailbox.ReplyIDPrefix) || m.env.Label != "" {
			t.Fatalf("unexpected envelope attribution: %+v", m)
		}
		sender := strings.TrimPrefix(m.env.ReplyTo, wsmailbox.ReplyIDPrefix)
		byChild[sender] = append(byChild[sender], m.env.Content)
	}
	if !slices.Equal(byChild["childheld"], []string{"held result"}) {
		t.Fatalf("childheld mails = %q", byChild["childheld"])
	}
	if !slices.Equal(byChild["childpend"], []string{"pending one", "turn failed: boom\n\npartial"}) {
		t.Fatalf("childpend mails = %q", byChild["childpend"])
	}
	if !slices.Equal(byChild["childsame"], []string{"same id msg"}) {
		t.Fatalf("childsame mails (same durable ID overlap) = %q", byChild["childsame"])
	}

	heldRec, ok := r1.RecordByReplyID("childheld")
	if !ok || heldRec.LastTurn == nil || heldRec.LastTurn.Mark != 1 || heldRec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("childheld updated record = %+v (ok=%v)", heldRec, ok)
	}
	for _, id := range []string{"childheld", "childpend", "childsame"} {
		members := readSQLiteRecordMembers(t, store, id)
		assertLegacyKeysStripped(t, members, id)
		if id == "childheld" {
			if string(members["custom_ext"]) != `{"version":7}` {
				t.Fatalf("unrelated unknown key lost/corrupted: %s", members["custom_ext"])
			}
		}
	}

	// Verify shared unknown map on pre-migration value copies was not mutated in place.
	if _, stillHas := sharedAlias.unknown[legacyKeyHeldTurn]; !stillHas {
		t.Fatal("shared unknown map on pre-migration Record copy was mutated")
	}
	if openOut, _ := r1.drainLegacyChildMail([]Record{preCopy}, []Record{sharedAlias}, nil); len(openOut) != 1 {
		t.Fatalf("drainLegacyChildMail len = %d", len(openOut))
	} else if _, stillHas := preCopy.unknown[legacyKeyHeldTurn]; !stillHas {
		t.Fatal("drainLegacyChildMail mutated shared unknown map in place instead of cloning")
	} else if _, stripped := openOut[0].unknown[legacyKeyHeldTurn]; stripped {
		t.Fatal("drainLegacyChildMail did not strip legacy key from cloned output")
	}

	r1.Close()

	// Second startup must produce zero redelivery.
	snap2, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("store.Load(2): %v", err)
	}
	got2 := &reports{}
	r2 := startRunnerOverStore(t, Options{
		Dir:       dir,
		ChildMail: got2.add,
	}, store, snap2)
	if len(got2.list()) != 0 {
		t.Fatalf("second startup redelivered legacy mail: %+v", got2.list())
	}
	r2.Close()
}

// Legacy settlement atomically replaced held_turn, so identical textual results
// in pending_reports and held_turn are distinct turns unless they share the
// same durable ID (different durable IDs or absent durable ID are distinct).
func TestLegacyChildMailDistinctHeldAndPendingWithIdenticalText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		pending       []map[string]any
		held          map[string]any
		durableHeldID string
		wantCount     int
	}{
		{
			name: "different_durable_ids",
			pending: []map[string]any{
				{"id": "rep-1", "mark": 1, "result": map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"}},
			},
			held:          map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"},
			durableHeldID: "rep-2",
			wantCount:     2,
		},
		{
			name: "no_durable_id",
			pending: []map[string]any{
				{"id": "rep-1", "mark": 1, "result": map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"}},
			},
			held:      map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"},
			wantCount: 2,
		},
		{
			name: "distinct_pending_ids_identical_text",
			pending: []map[string]any{
				{"id": "rep-1", "mark": 1, "result": map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"}},
				{"id": "rep-2", "mark": 2, "result": map[string]any{"id": "childsame", "status": TurnDone, "message": "identical output"}},
			},
			wantCount: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := wstestutil.CanonicalTempDir(t)
			root := wstestutil.CanonicalTempDir(t)
			store, err := wsmeta.Open(dir, wsmeta.Options{})
			if err != nil {
				t.Fatalf("wsmeta.Open: %v", err)
			}
			wstestutil.CloseBeforeTempDir(t, store.Close)
			if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
				Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
			}); err != nil {
				t.Fatalf("Cutover: %v", err)
			}

			extra := map[string]any{
				"turn_mark":       2,
				"sends":           2,
				"pending_reports": tc.pending,
			}
			if tc.held != nil {
				extra["held_turn"] = tc.held
			}
			if tc.durableHeldID != "" {
				extra["durable_held_report_id"] = tc.durableHeldID
			}
			snap := seedSQLiteRecords(t, store, map[string][]byte{
				"childsame": legacyRecordJSON(t, baseLegacyRecord("childsame", root, extra)),
			})

			got := &reports{}
			r := startRunnerOverStore(t, Options{
				Dir:       dir,
				ChildMail: got.add,
			}, store, snap)
			defer r.Close()

			mails := got.lead()
			if len(mails) != tc.wantCount {
				t.Fatalf("got %d mails, want %d distinct deliveries for identical text (%s): %+v", len(mails), tc.wantCount, tc.name, mails)
			}
			for i, m := range mails {
				if m.env.ReplyTo != wsmailbox.ReplyIDPrefix+"childsame" || m.env.Content != "identical output" {
					t.Fatalf("mail[%d] = %+v", i, m)
				}
			}
		})
	}
}

func TestLegacyChildMailOrphanAndClosedParentStripsKeysWithoutDelivery(t *testing.T) {
	t.Parallel()
	dir := wstestutil.CanonicalTempDir(t)
	root := wstestutil.CanonicalTempDir(t)
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
	}); err != nil {
		t.Fatalf("Cutover: %v", err)
	}

	// Closed external lead registration on disk.
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		ReplyID: "extclosed",
		Project: root,
		EndedAt: "2026-12-14T01:00:00Z",
	}); err != nil {
		t.Fatalf("WriteRegistration: %v", err)
	}

	mail := newPeekingMail()
	timers := &debounceTimers{}

	// Seed: closed lead parent, ended external lead parent, missing conversation parent,
	// and an open conversation parent (which MUST receive + flush).
	snap := seedSQLiteRecords(t, store, map[string][]byte{
		"closedlead": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "closedlead",
			"profile":        "lead-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-closedlead",
			"created_at":     "2026-12-14T00:00:00Z",
			"closed_at":      "2026-12-14T01:00:00Z",
			"lead":           true,
		}),
		"childclosedlead": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "childclosedlead",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-childclosedlead",
			"created_at":     "2026-12-14T00:00:00Z",
			"parent":         map[string]any{"kind": ParentLead, "reply_id": "closedlead"},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "dropped closed lead"},
			"pending_reports": []map[string]any{
				{"id": "p1", "result": map[string]any{"status": TurnDone, "message": "dropped pending"}},
			},
			"report_id":   "r1",
			"custom_keep": "yes",
		}),
		"childendedext": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "childendedext",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-childendedext",
			"created_at":     "2026-12-14T00:00:00Z",
			"parent":         map[string]any{"kind": ParentLead, "reply_id": "extclosed"},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "dropped ext"},
		}),
		"childorphan": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "childorphan",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-childorphan",
			"created_at":     "2026-12-14T00:00:00Z",
			"parent":         map[string]any{"kind": ParentConversation, "reply_id": "missingparent"},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "dropped orphan"},
			"report_id":      "r-orphan",
			"custom_keep":    "still-here",
		}),
		"openconv": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "openconv",
			"profile":        "chat",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-openconv",
			"created_at":     "2020-01-01T00:00:00Z",
			"parent":         map[string]any{"kind": ParentLead, "reply_id": leadParent.ReplyID},
		}),
		"childopenconv": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "childopenconv",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-childopenconv",
			"created_at":     "2026-12-14T00:00:00Z",
			"parent":         map[string]any{"kind": ParentConversation, "reply_id": "openconv"},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "delivered to open parent"},
		}),
	})

	// Seed a debounced child message in openconv's mailbox before startup so
	// flushDrainedLegacyParents proves startup flushes the parent's debounce.
	mail.deliverFrom("key-openconv", "childopenconv", "prior child mail")

	writeStructured(t, filepath.Join(root, ".ws-workflow", "config.json"), map[string]string{
		ProfilePrefix + "chat": `{"backend":"claude"}`,
	})
	backend := &fakeBackend{}
	cfg := testConfig(t)
	lookup := func(file string) (string, error) { return file, nil }
	backends := map[string]BackendRegistration{
		BackendClaude: {
			Backend:       backend,
			Permission:    builtinPermission(BackendClaude),
			Lifecycle:     builtinLifecycle(BackendClaude),
			WorkerCapable: true,
			WorkerProfile: AgentWorkerProfile(BackendClaude),
			WorkerHTTPMCP: true,
		},
	}
	wsmcp := func(r string) (MCPCommand, error) {
		return MCPCommand{Command: "/bin/ws-mcp", Args: []string{"serve", "--stdio", "--root", r}}, nil
	}

	recipientKeys := map[string]string{"openconv": "key-openconv"}
	got := &reports{}
	r := startRunnerOverStore(t, Options{
		Dir:            dir,
		Backends:       backends,
		Config:         cfg,
		Keys:           &fakeKeys{},
		WSMCP:          wsmcp,
		lookPath:       lookup,
		binaryResolver: stubHarnessResolver(lookup),
		Mail:           mail,
		mailDebounce:   debounceWindow,
		Timer:          timers.start,
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			_ = got.childMailRecorder.add(recipient, env, hold)
			if hold != nil {
				hold.Enqueued()
			}
			if key := recipientKeys[recipient]; key != "" {
				sender, _ := strings.CutPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
				mail.deliverFrom(key, sender, env.Content)
			}
			return nil
		},
	}, store, snap)

	mails := got.forRecipient("openconv")
	if len(mails) != 1 || mails[0].recipient != "openconv" || mails[0].env.Content != "delivered to open parent" {
		t.Fatalf("unexpected delivered mails = %+v", got.list())
	}

	if rec, ok := r.RecordByReplyID("openconv"); !ok || rec.ClosedAt != "" {
		t.Fatalf("aged migrated parent expired: ok=%v rec=%+v", ok, rec)
	}

	// Open parent should flush its mailbox via flushDrainedLegacyParents and take both messages in one turn.
	proc := backend.waitProc(t, 0)
	sent := proc.nextSent(t)
	if !strings.Contains(sent, "prior child mail") || !strings.Contains(sent, "delivered to open parent") {
		t.Fatalf("openconv flushed turn = %q, want both prior and legacy child mail", sent)
	}
	if waiting := mail.waiting("key-openconv"); len(waiting) != 0 {
		t.Fatalf("openconv mailbox still has waiting mail: %q", waiting)
	}
	proc.reply("openconv settled")
	wstestutil.Wait(t, "openconv turn settled", func() (bool, string) {
		rec, ok := r.RecordByReplyID("openconv")
		return ok && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone,
			fmt.Sprintf("ok=%v rec=%+v", ok, rec)
	})

	for _, id := range []string{"childclosedlead", "childendedext", "childorphan", "childopenconv"} {
		members := readSQLiteRecordMembers(t, store, id)
		assertLegacyKeysStripped(t, members, id)
	}
	if string(readSQLiteRecordMembers(t, store, "childclosedlead")["custom_keep"]) != `"yes"` {
		t.Fatal("childclosedlead lost custom_keep")
	}
	if string(readSQLiteRecordMembers(t, store, "childorphan")["custom_keep"]) != `"still-here"` {
		t.Fatal("childorphan lost custom_keep")
	}

	r.Close()
	snap2, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("store.Load(2): %v", err)
	}
	got2 := &childMailRecorder{}
	r2 := startRunnerOverStore(t, Options{
		Dir:            dir,
		Backends:       backends,
		Config:         cfg,
		Keys:           &fakeKeys{},
		WSMCP:          wsmcp,
		lookPath:       lookup,
		binaryResolver: stubHarnessResolver(lookup),
		ChildMail:      got2.add,
	}, store, snap2)
	if len(got2.list()) != 0 {
		t.Fatalf("second startup redelivered mail: %+v", got2.list())
	}
	r2.Close()
}

func TestLegacyChildMailExpiryBeforeColdPark(t *testing.T) {
	t.Parallel()
	dir := wstestutil.CanonicalTempDir(t)
	root := wstestutil.CanonicalTempDir(t)
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
	}); err != nil {
		t.Fatalf("Cutover: %v", err)
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-20 * 24 * time.Hour).Format(time.RFC3339)
	freshAt := now.Add(-1 * time.Hour).Format(time.RFC3339)

	// Both records have sends=1, turn_mark=1, last_turn=nil, and held_turn set.
	// Without drainLegacyChildMail running first, neither is quiet/parkable/expirable.
	snap := seedSQLiteRecords(t, store, map[string][]byte{
		"expiredchild": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "expiredchild",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-expiredchild",
			"created_at":     expiredAt,
			"last_active_at": expiredAt,
			"parent":         map[string]any{"kind": ParentLead, "reply_id": leadParent.ReplyID},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "expired held"},
			"report_id":      "r-exp",
		}),
		"freshchild": legacyRecordJSON(t, map[string]any{
			"schema_version": 1,
			"reply_id":       "freshchild",
			"profile":        "agent-worker-claude",
			"backend":        BackendClaude,
			"root":           root,
			"ws_session_key": "key-freshchild",
			"created_at":     freshAt,
			"last_active_at": freshAt,
			"parent":         map[string]any{"kind": ParentLead, "reply_id": leadParent.ReplyID},
			"turn_mark":      1,
			"sends":          1,
			"held_turn":      map[string]any{"status": TurnDone, "message": "fresh held"},
			"report_id":      "r-fresh",
		}),
	})

	got := &reports{}
	r := startRunnerOverStore(t, Options{
		Dir:              dir,
		Now:              func() time.Time { return now },
		ParkIdleChildren: true,
		Mail:             newParkedPeekingMail(),
		ChildMail:        got.add,
	}, store, snap)

	mails := got.lead()
	if len(mails) != 2 {
		t.Fatalf("got %d startup mails, want 2: %+v", len(mails), mails)
	}
	if st, err := r.Get("expiredchild"); err != nil || st.Status != StatusClosed {
		t.Fatalf("expiredchild state = %+v, err=%v; want closed before cold-park", st, err)
	}
	if r.isParked("expiredchild") || r.residentConv("expiredchild") {
		t.Fatalf("expiredchild parked=%v resident=%v, want false/false", r.isParked("expiredchild"), r.residentConv("expiredchild"))
	}
	if !r.isParked("freshchild") || r.residentConv("freshchild") {
		t.Fatalf("freshchild parked=%v resident=%v, want true/false", r.isParked("freshchild"), r.residentConv("freshchild"))
	}
	if st, err := r.Get("freshchild"); err != nil || st.Status != StatusIdle {
		t.Fatalf("freshchild state = %+v, err=%v; want idle parked", st, err)
	}
	freshMembers := readSQLiteRecordMembers(t, store, "freshchild")
	assertLegacyKeysStripped(t, freshMembers, "freshchild")
	// Verify retainStartupClosed(all) did not restore the pre-migration parked record in memory.
	freshRec, ok := r.RecordByReplyID("freshchild")
	if !ok || freshRec.LastTurn == nil || freshRec.LastTurn.Mark != 1 || freshRec.LastTurn.Result.Status != TurnDone || hasLegacyChildMailKeys(freshRec.unknown) {
		t.Fatalf("freshchild RecordByReplyID = %+v (ok=%v, unknown=%v), want LastTurn{1, done} and stripped unknown", freshRec, ok, freshRec.unknown)
	}
	freshMem, ok := r.memoryRecordOf("freshchild")
	if !ok || freshMem.LastTurn == nil || freshMem.LastTurn.Mark != 1 || freshMem.LastTurn.Result.Status != TurnDone || hasLegacyChildMailKeys(freshMem.unknown) {
		t.Fatalf("freshchild memoryRecordOf = %+v (ok=%v, unknown=%v), want LastTurn{1, done} and stripped unknown", freshMem, ok, freshMem.unknown)
	}
	r.mu.Lock()
	freshClosed, inClosed := r.closed["freshchild"]
	r.mu.Unlock()
	if !inClosed || freshClosed.LastTurn == nil || freshClosed.LastTurn.Mark != 1 || freshClosed.LastTurn.Result.Status != TurnDone || hasLegacyChildMailKeys(freshClosed.unknown) {
		t.Fatalf("freshchild r.closed = %+v (inClosed=%v, unknown=%v), want LastTurn{1, done} and stripped unknown", freshClosed, inClosed, freshClosed.unknown)
	}

	r.Close()
	snap2, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("store.Load(2): %v", err)
	}
	got2 := &reports{}
	r2 := startRunnerOverStore(t, Options{
		Dir:              dir,
		Now:              func() time.Time { return now },
		ParkIdleChildren: true,
		Mail:             newParkedPeekingMail(),
		ChildMail:        got2.add,
	}, store, snap2)
	if len(got2.list()) != 0 {
		t.Fatalf("second startup redelivered mail: %+v", got2.list())
	}
	r2.Close()
}

func TestLegacyChildMailPartialEnqueueRetry(t *testing.T) {
	t.Parallel()
	type stepSpec struct {
		name               string
		failAtCall         int // 1-based call index on first startup that fails
		wantFirstDelivered []string
		wantFirstRetained  []string // legacy keys expected to remain after first startup
		wantRetryDelivered []string
	}
	cases := []stepSpec{
		{
			name:               "fail_first_preserves_all",
			failAtCall:         1,
			wantFirstDelivered: nil,
			wantFirstRetained:  []string{legacyKeyPendingReports, legacyKeyHeldTurn, legacyKeyReportID, legacyKeyLastReportedTurn},
			wantRetryDelivered: []string{"pending one", "pending two", "held final"},
		},
		{
			name:               "fail_second_pending_keeps_remaining_and_held",
			failAtCall:         2,
			wantFirstDelivered: []string{"pending one"},
			wantFirstRetained:  []string{legacyKeyPendingReports, legacyKeyHeldTurn},
			wantRetryDelivered: []string{"pending two", "held final"},
		},
		{
			name:               "fail_held_after_pending_succeeds",
			failAtCall:         3,
			wantFirstDelivered: []string{"pending one", "pending two"},
			wantFirstRetained:  []string{legacyKeyHeldTurn},
			wantRetryDelivered: []string{"held final"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := wstestutil.CanonicalTempDir(t)
			root := wstestutil.CanonicalTempDir(t)
			store, err := wsmeta.Open(dir, wsmeta.Options{})
			if err != nil {
				t.Fatalf("wsmeta.Open: %v", err)
			}
			wstestutil.CloseBeforeTempDir(t, store.Close)
			if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
				Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
			}); err != nil {
				t.Fatalf("Cutover: %v", err)
			}

			snap := seedSQLiteRecords(t, store, map[string][]byte{
				"retrykid": legacyRecordJSON(t, baseLegacyRecord("retrykid", root, map[string]any{
					"turn_mark": 3,
					"sends":     3,
					"pending_reports": []map[string]any{
						{"id": "p1", "mark": 1, "result": map[string]any{"status": TurnDone, "message": "pending one"}},
						{"id": "p2", "mark": 2, "result": map[string]any{"status": TurnDone, "message": "pending two"}},
					},
					"held_turn":          map[string]any{"status": TurnDone, "message": "held final"},
					"report_id":          "r-retry",
					"last_reported_turn": map[string]any{"mark": 1},
					"keep_unknown":       "ok",
				})),
			})

			var mu sync.Mutex
			var firstAttempt []string
			callNum := 0
			r1 := startRunnerOverStore(t, Options{
				Dir: dir,
				ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
					mu.Lock()
					defer mu.Unlock()
					callNum++
					if callNum == tc.failAtCall {
						return errors.New("transient mailbox error")
					}
					firstAttempt = append(firstAttempt, env.Content)
					return nil
				},
			}, store, snap)

			if !slices.Equal(firstAttempt, tc.wantFirstDelivered) {
				t.Fatalf("firstAttempt = %q, want %q", firstAttempt, tc.wantFirstDelivered)
			}
			members1 := readSQLiteRecordMembers(t, store, "retrykid")
			if string(members1["keep_unknown"]) != `"ok"` {
				t.Fatalf("keep_unknown = %s", members1["keep_unknown"])
			}
			for _, k := range tc.wantFirstRetained {
				if _, ok := members1[k]; !ok {
					t.Fatalf("expected %q to remain retained after partial failure", k)
				}
			}
			for _, k := range legacyChildMailKeys {
				if !slices.Contains(tc.wantFirstRetained, k) {
					if _, ok := members1[k]; ok {
						t.Fatalf("unexpected retained legacy key %q after partial failure", k)
					}
				}
			}
			if tc.name == "fail_second_pending_keeps_remaining_and_held" {
				var remaining []legacyPendingReport
				if err := json.Unmarshal(members1[legacyKeyPendingReports], &remaining); err != nil {
					t.Fatal(err)
				}
				if len(remaining) != 1 || remaining[0].ID != "p2" {
					t.Fatalf("remaining pending_reports = %+v, want only p2", remaining)
				}
			}
			r1.Close()

			// Second startup succeeds and delivers only the unsent remainder.
			snap2, err := store.Load(context.Background())
			if err != nil {
				t.Fatalf("store.Load(2): %v", err)
			}
			got2 := &reports{}
			r2 := startRunnerOverStore(t, Options{
				Dir:       dir,
				ChildMail: got2.add,
			}, store, snap2)
			var retryTexts []string
			for _, m := range got2.lead() {
				retryTexts = append(retryTexts, m.env.Content)
			}
			if !slices.Equal(retryTexts, tc.wantRetryDelivered) {
				t.Fatalf("retry delivered = %q, want %q", retryTexts, tc.wantRetryDelivered)
			}
			members2 := readSQLiteRecordMembers(t, store, "retrykid")
			assertLegacyKeysStripped(t, members2, "retrykid")
			if string(members2["keep_unknown"]) != `"ok"` {
				t.Fatalf("keep_unknown after retry = %s", members2["keep_unknown"])
			}
			if rec2, ok := r2.RecordByReplyID("retrykid"); !ok || rec2.LastTurn == nil || rec2.LastTurn.Mark != 3 || rec2.LastTurn.Result.Status != TurnDone {
				t.Fatalf("record after retry = %+v (ok=%v)", rec2, ok)
			}
			r2.Close()

			// Third startup: zero redelivery.
			snap3, err := store.Load(context.Background())
			if err != nil {
				t.Fatalf("store.Load(3): %v", err)
			}
			got3 := &reports{}
			r3 := startRunnerOverStore(t, Options{
				Dir:       dir,
				ChildMail: got3.add,
			}, store, snap3)
			if len(got3.list()) != 0 {
				t.Fatalf("third startup redelivered mail: %+v", got3.list())
			}
			r3.Close()
		})
	}
}

// TestLegacyChildMailHistoricalLeadRetry covers the old publish-before-callback
// window, including a startup rewrite while the parent cannot be read.
func TestLegacyChildMailHistoricalLeadRetry(t *testing.T) {
	for _, failure := range []string{"registration", "callback"} {
		t.Run(failure, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			root := wstestutil.CanonicalTempDir(t)
			store, err := wsmeta.Open(dir, wsmeta.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.CloseBeforeTempDir(t, store.Close)
			if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord}}); err != nil {
				t.Fatal(err)
			}
			raw := legacyRecordJSON(t, baseLegacyRecord("historical", root, map[string]any{
				"report_id": "outstanding", "last_reported_turn": "previous",
				"last_turn":  map[string]any{"mark": 1, "result": map[string]any{"status": TurnDone, "message": "original body"}},
				"custom_ext": map[string]any{"keep": true},
			}))
			snap := seedSQLiteRecords(t, store, map[string][]byte{"historical": raw})
			if failure == "registration" {
				path := wsdashboard.RegistrationPath(dir, leadParent.ReplyID)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			attempts := &reports{}
			r := startRunnerOverStore(t, Options{Dir: dir, ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
				_ = attempts.add(recipient, env, hold)
				return errors.New("retry")
			}}, store, snap)
			r.Close()
			wantAttempts := 1
			if failure == "registration" {
				wantAttempts = 0
			}
			if len(attempts.list()) != wantAttempts {
				t.Fatalf("enqueue attempts = %d, want %d", len(attempts.list()), wantAttempts)
			}
			members := readSQLiteRecordMembers(t, store, "historical")
			if !strings.Contains(string(members["last_turn"]), "original body") || string(members["report_id"]) != `"outstanding"` || string(members["custom_ext"]) != `{"keep":true}` {
				t.Fatalf("retry lost original data: %s", members)
			}
			if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: leadParent.ReplyID, Project: root}); err != nil {
				t.Fatal(err)
			}
			snap, err = store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got := &reports{}
			r2 := startRunnerOverStore(t, Options{Dir: dir, ChildMail: got.add}, store, snap)
			r2.Close()
			mails := got.lead()
			if len(mails) != 1 || mails[0].env.Content != "original body" {
				t.Fatalf("recovered mails: %+v", mails)
			}
			members = readSQLiteRecordMembers(t, store, "historical")
			assertLegacyKeysStripped(t, members, "historical")
			assertHistoricalSettlementJSON(t, members, TurnDone)
			snap, err = store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			second := &reports{}
			r3 := startRunnerOverStore(t, Options{Dir: dir, ChildMail: second.add}, store, snap)
			r3.Close()
			if len(second.list()) != 0 {
				t.Fatalf("post-retry startup delivered: %+v", second.list())
			}

		})
	}
}

func TestLegacyChildMailHistoricalLeadSelection(t *testing.T) {
	for _, tc := range []struct {
		name, reported, body, terminalError string
		duplicate                           bool
		want                                int
	}{
		{"outstanding", "previous", "result", "", false, 1},
		{"terminal-error", "previous", "", "terminal failure", false, 1},
		{"delivered-error", "report", "", "terminal failure", false, 0},
		{"delivered", "report", "result", "", false, 0},
		{"stub", "previous", "", "", false, 0},
		{"pending", "previous", "result", "", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			root := wstestutil.CanonicalTempDir(t)
			store, err := wsmeta.Open(dir, wsmeta.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.CloseBeforeTempDir(t, store.Close)
			if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord}}); err != nil {
				t.Fatal(err)
			}
			status := TurnDone
			if tc.terminalError != "" {
				status = TurnFailed
			}
			// Literal JSON names match the 0.55.7 persisted Go fields.
			extra := map[string]any{
				"custom_ext": map[string]any{"keep": true},
				"report_id":  "report", "last_reported_turn": tc.reported,
				"last_turn": map[string]any{"mark": 1, "result": map[string]any{"id": "selection", "status": status, "message": tc.body, "error": tc.terminalError}},
			}
			if tc.duplicate {
				extra["pending_reports"] = []map[string]any{{"id": "report", "mark": 1, "result": map[string]any{"id": "selection", "status": status, "message": tc.body}}}
			}
			snap := seedSQLiteRecords(t, store, map[string][]byte{"selection": legacyRecordJSON(t, baseLegacyRecord("selection", root, extra))})
			got := &reports{}
			r := startRunnerOverStore(t, Options{Dir: dir, ChildMail: got.add}, store, snap)
			r.Close()
			if mails := got.lead(); len(mails) != tc.want {
				t.Fatalf("mails = %+v, want %d", mails, tc.want)
			}

			if mails := got.lead(); tc.want == 1 {
				want := tc.body
				if tc.terminalError != "" {
					want = "turn failed: " + tc.terminalError
				}
				if mails[0].env.Content != want {
					t.Fatalf("body = %q, want %q", mails[0].env.Content, want)
				}
			}
			members := readSQLiteRecordMembers(t, store, "selection")
			assertLegacyKeysStripped(t, members, "selection")
			assertHistoricalSettlementJSON(t, members, status)
			snap, err = store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			second := &reports{}
			r2 := startRunnerOverStore(t, Options{Dir: dir, ChildMail: second.add}, store, snap)
			r2.Close() // Startup completion and Close join potential migration posters.
			if len(second.list()) != 0 {
				t.Fatalf("second startup delivered: %+v", second.list())
			}

		})
	}
}

// Check the wire shape without decoding into the narrowed production stamp.
func assertHistoricalSettlementJSON(t *testing.T, members map[string]json.RawMessage, status string) {
	t.Helper()
	var stamp map[string]json.RawMessage
	if err := json.Unmarshal(members["last_turn"], &stamp); err != nil {
		t.Fatal(err)
	}
	if len(stamp) != 2 || string(stamp["mark"]) != "1" {
		t.Fatalf("last_turn = %s", members["last_turn"])
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(stamp["result"], &result); err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || string(result["status"]) != fmt.Sprintf("%q", status) {
		t.Fatalf("result = %s", stamp["result"])
	}
	if string(members["custom_ext"]) != `{"keep":true}` {
		t.Fatalf("unknown field = %s", members["custom_ext"])
	}
}

func TestLegacyChildMailBookkeepingSkipsUnreadableRegistration(t *testing.T) {
	for _, kind := range []string{"empty", "delivered", "lead", "nonchild", "outstanding"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := wsdashboard.RegistrationPath(dir, leadParent.ReplyID)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
				t.Fatal(err)
			}
			extra := map[string]any{"report_id": "same", "last_reported_turn": "same", "custom_ext": true}
			if kind != "empty" {
				extra["last_turn"] = legacyPendingReport{Mark: 1, Result: TurnResult{Status: TurnDone, Message: "body"}}
			}
			if kind == "outstanding" || kind == "lead" || kind == "nonchild" {
				extra["last_reported_turn"] = "previous"
				extra["pending_reports"] = []legacyPendingReport{{ID: "pending", Result: TurnResult{Status: TurnDone, Message: "pending"}}}
			}
			rec, err := decodeRecord("fixture", "bookkeeping", legacyRecordJSON(t, baseLegacyRecord("bookkeeping", dir, extra)))
			if err != nil {
				t.Fatal(err)
			}
			if kind == "lead" {
				rec.Lead = true
			}
			if kind == "nonchild" {
				rec.Parent = nil
			}
			var logs strings.Builder
			r := NewRunner(Options{Dir: dir, Log: &logs,
				ChildMailStore: func() wsmailbox.Store { t.Fatal("unexpected store access"); return wsmailbox.Store{} },
			})
			open, parents := r.drainLegacyChildMail([]Record{rec}, []Record{rec}, nil)
			if len(parents) != 0 {
				t.Fatalf("drained parents = %v", parents)
			}
			if kind == "outstanding" {
				if !hasLegacyChildMailKeys(open[0].unknown) || !strings.Contains(logs.String(), "read parent registration") {
					t.Fatalf("lost retry: %+v, %s", open[0].unknown, logs.String())
				}
				return
			}
			if hasLegacyChildMailKeys(open[0].unknown) {
				t.Fatalf("bookkeeping retained: %+v", open[0].unknown)
			}
			if strings.Contains(logs.String(), "read parent registration") {
				t.Fatalf("bookkeeping read registry: %s", logs.String())
			}
			if string(open[0].unknown["custom_ext"]) != "true" {
				t.Fatal("lost unrelated key")
			}
		})
	}
}
