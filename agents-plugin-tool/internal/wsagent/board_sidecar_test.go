package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestBoardSidecarBindingReopen(t *testing.T) {
	h := newLeadHarness(t)
	open := func() *wsmeta.Store {
		t.Helper()
		store, err := wsmeta.Open(h.dir, wsmeta.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		})
		return store
	}
	ctx := context.Background()
	store := open()
	_, err := store.Cutover(ctx, wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord}})
	if err != nil {
		t.Fatal(err)
	}
	const leadKey = "lead-board-reopen"
	const future = `{"id":9007199254740993,"items":[true,null]}`
	id := wsmailbox.ReplyID(leadKey)
	// A legacy writer creates the original hosted lead. No sidecar fields yet.
	old := preSidecarRecord{SchemaVersion: 1, Root: h.root, Lead: true, ReplyID: id, WSKey: leadKey, Backend: BackendClaude, Profile: LeadProfileClaude, CreatedAt: "2026-12-14T00:00:00Z", unknown: map[string]json.RawMessage{"future": []byte(future)}}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	snap := seedSQLiteRecords(t, store, map[string][]byte{id: raw})
	r := startRunnerOverStore(t, h.opts, store, snap)
	c := r.resident(id)
	if c == nil || c.record().BoardSidecarEnabled || c.record().BoardSidecarKey != "" {
		t.Fatal("old lead did not open with executor disabled")
	}
	const child = "new-executor-child"
	if r.BindBoardSidecar(leadKey, "", child) == nil {
		t.Fatal("bound a disabled lead")
	}
	if err := c.update(func(rec *Record) { rec.BoardSidecarEnabled = true }); err != nil {
		t.Fatal(err)
	}
	if err := r.BindBoardSidecar(leadKey, "", child); err != nil {
		t.Fatal(err)
	}
	if r.BindBoardSidecar(leadKey, "stale", "") == nil || c.record().BoardSidecarKey != child {
		t.Fatal("stale rollback cleared the winner")
	}
	if err := r.BindBoardSidecar(leadKey, child, ""); err != nil || c.record().BoardSidecarKey != "" {
		t.Fatalf("failed admission rollback: %v", err)
	}
	if err := r.BindBoardSidecar(leadKey, "", child); err != nil {
		t.Fatal(err)
	}
	if r.BindBoardSidecar(leadKey, "", "stale") == nil {
		t.Fatal("stale admission replaced the winner")
	}
	c.do(func() { c.onPersistRecord = func(Record) error { return errors.New("injected write failure") } })
	err = r.BindBoardSidecar(leadKey, child, "unwritten")
	c.do(func() { c.onPersistRecord = nil })
	if err == nil || c.record().BoardSidecarKey != child {
		t.Fatal("published failed CAS")
	}
	r.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = open()
	row, ok, err := store.Record(ctx, id)
	if err != nil || !ok {
		t.Fatalf("missing SQLite record: %v", err)
	}
	var legacy preSidecarRecord
	if err := json.Unmarshal(row.JSON, &legacy); err != nil {
		t.Fatal(err)
	}
	if string(legacy.unknown["board_sidecar_enabled"]) != "true" || string(legacy.unknown["board_sidecar_key"]) != `"new-executor-child"` || string(legacy.unknown["future"]) != future {
		t.Fatalf("legacy read: %s", row.JSON)
	}
	legacy.Label = "old writer"
	rewritten, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	// The previous SQLite writer patches a known row. Also require that the
	// entire re-encoded document preserved the unknown fields before diffing.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rewritten, &fields); err != nil {
		t.Fatal(err)
	}
	for k, v := range legacy.unknown {
		if string(fields[k]) != string(v) {
			t.Fatalf("legacy codec lost %s", k)
		}
	}
	patch, err := wsmeta.DiffJSONObjects(row.JSON, rewritten)
	if err != nil || len(patch) == 0 {
		t.Fatalf("legacy edit: %v", err)
	}
	if err := store.PatchRecord(ctx, id, patch); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = open()
	snap, err = store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r = startRunnerOverStore(t, h.opts, store, snap)
	rec, ok := r.RecordByReplyID(id)
	if !ok || rec.Label != "old writer" || !rec.BoardSidecarEnabled || rec.BoardSidecarKey != child || rec.ClosedAt != "" || string(rec.unknown["future"]) != future {
		t.Fatal("new startup lost the live binding, old edit or unrelated metadata")
	}
	if err := r.BindBoardSidecar(leadKey, child, "successor"); err != nil {
		t.Fatal(err)
	}
	r.Close()
	members := readSQLiteRecordMembers(t, store, id)
	if string(members["board_sidecar_key"]) != `"successor"` || string(members["label"]) != `"old writer"` || string(members["future"]) != future {
		t.Fatalf("new rewrite: %s", members)
	}
}
