package wschat

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func chatTestCache(t *testing.T, projector *Projector) *wsext.CacheStore {
	t.Helper()
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, spec := range RecordTypes() {
		if err := cache.RegisterRecordType(spec); err != nil {
			t.Fatal(err)
		}
	}
	if projector != nil {
		if err := cache.RegisterProjector(context.Background(), projector); err != nil {
			t.Fatal(err)
		}
	}
	return cache
}
func chatRecord(kind, id string, data map[string]any) wsext.CacheUpsertRecord {
	key := map[string]any{"workspace_id": "w"}
	switch kind {
	case "chat.conversation":
		key["conv_id"] = id
	case "chat.message":
		key["conv_id"] = "c"
		key["ext_msg_id"] = id
	case "chat.user":
		key["ext_user_id"] = id
	case "chat.org_node":
		key["org_node_ext_id"] = id
	}
	return wsext.CacheUpsertRecord{Type: kind, Key: key, Data: data}
}
func chatUpsert(t *testing.T, cache *wsext.CacheStore, plugin string, records ...wsext.CacheUpsertRecord) {
	t.Helper()
	result, err := cache.Upsert(context.Background(), plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err != nil || len(result.Rejected) > 0 || result.Applied != len(records) {
		t.Fatalf("Upsert=(%+v,%v)", result, err)
	}
}
func testSQL(t *testing.T, cache *wsext.CacheStore, query string, args ...any) {
	t.Helper()
	if err := cache.WithTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
func testCount(t *testing.T, cache *wsext.CacheStore, table, plugin string) int {
	t.Helper()
	var count int
	if err := cache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE plugin_id=?", plugin).Scan(&count)
	}); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestProjectorValidationRejectsOnlyMalformedRecord(t *testing.T) {
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	result, err := cache.Upsert(context.Background(), "test-chat", wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{
		chatRecord("chat.message", "valid", map[string]any{"ts_ms": 0, "text_md": "good"}),
		chatRecord("chat.message", "negative", map[string]any{"ts_ms": -1}),
		chatRecord("chat.message", "metadata", map[string]any{"ts_ms": 0, "raw_meta_json": strings.Repeat(" ", 16385)}),
		chatRecord("chat.message", "subject", map[string]any{"ts_ms": 0, "mail_meta": map[string]any{"to": []string{}}}),
	}})
	if err != nil || result.Applied != 1 || len(result.Rejected) != 3 {
		t.Fatalf("result=%+v, err=%v", result, err)
	}
	for i, r := range result.Rejected {
		if r.Index != i+1 || r.Code != wsext.JSONRPCInvalidParams {
			t.Fatalf("rejection=%+v", r)
		}
	}
	if got := testCount(t, cache, "ext_records", "test-chat"); got != 1 {
		t.Fatalf("ext count=%d", got)
	}
	if got := testCount(t, cache, "chat_messages", "test-chat"); got != 1 {
		t.Fatalf("projection count=%d", got)
	}
}

func TestProjectorReconcilesPendingAndFailedOnlyAfterCommit(t *testing.T) {
	ctx := context.Background()
	var cache *wsext.CacheStore
	var kinds []string
	p := NewProjector(nil, nil, func(plugin string, events []wsext.ProjectionEvent) {
		// Reentrant read proves CacheStore releases its mutex before callbacks.
		if err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			var count int
			return tx.QueryRowContext(ctx, "SELECT count(*) FROM chat_messages").Scan(&count)
		}); err != nil {
			t.Error(err)
		}
		for _, event := range events {
			kinds = append(kinds, event.Kind)
		}
	})
	cache = chatTestCache(t, p)
	for _, state := range []string{"sending", "failed"} {
		client := "client-" + state
		testSQL(t, cache, `INSERT INTO chat_messages(plugin_id,workspace_ext_id,conversation_ext_id,ext_msg_id,client_msg_id,delivery_state,delivery_error,sort_key,updated_at_ms) VALUES('test-chat','w','c',?,?,?,?,?,0)`, "pending:"+client, client, state, "failure", SynthesizeSortKey(1, 0))
		chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "server-"+state, map[string]any{"ts_ms": 2, "client_msg_id": client, "text_md": "authoritative"}))
		if kinds[len(kinds)-1] != "message.reconciled" {
			t.Fatalf("events=%v", kinds)
		}
		msg, found, err := NewStore(cache).CommittedMessage(ctx, "test-chat", "w", "c", client)
		if err != nil || !found || msg.ExtMsgID != "server-"+state || msg.DeliveryState != "committed" {
			t.Fatalf("committed=(%+v,%v,%v)", msg, found, err)
		}
		chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "server-"+state, map[string]any{"reactions": []Reaction{{Emoji: "+1", Count: 1}}}))
	}
	if got := testCount(t, cache, "chat_messages", "test-chat"); got != 2 {
		t.Fatalf("message count=%d", got)
	}
	// Hooks return events but cannot publish a rolled-back transaction.
	before := len(kinds)
	err := cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := p.OnUpsert(ctx, tx, "test-chat", wsext.ProjectedRecord{Type: "chat.message", Key: map[string]string{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "rolled"}, Data: map[string]any{"ts_ms": 3}, UpdatedAt: 3})
		if err != nil {
			return err
		}
		return fmt.Errorf("force rollback")
	})
	if err == nil || len(kinds) != before {
		t.Fatalf("rollback err=%v events=%v", err, kinds)
	}
	if _, found, err := NewStore(cache).Message(ctx, "test-chat", "w", "c", "rolled"); err != nil || found {
		t.Fatalf("rolled back message=(%v,%v)", found, err)
	}
}

func TestProjectorBackfillIdempotenceOrphanPurgeAndT0(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, nil)
	for _, plugin := range []string{"keep", "orphan"} {
		chatUpsert(t, cache, plugin,
			chatRecord("chat.workspace", "", map[string]any{"display_name": "Workspace"}),
			chatRecord("chat.conversation", "c", map[string]any{"kind": "dm", "display_name": "DM"}),
			chatRecord("chat.message", "m", map[string]any{"ts_ms": 1, "text_md": "source"}),
			chatRecord("chat.user", "u", map[string]any{"display_name": "User"}),
			chatRecord("chat.org_node", "o", map[string]any{"display_name": "Org"}))
	}
	tomb := chatRecord("chat.workspace", "", nil)
	tomb.Tombstone = true
	chatUpsert(t, cache, "keep", tomb)
	// An old cache may contain records that predate projector validation.
	chatUpsert(t, cache, "keep", chatRecord("chat.message", "bad", map[string]any{"ts_ms": -1}))
	var logs []string
	p := NewProjector(nil, func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }, nil)
	if err := cache.RegisterProjector(ctx, p); err != nil {
		t.Fatal(err)
	}
	if len(logs) < 2 {
		t.Fatalf("missing invalid row / purge-skip logs: %v", logs)
	}
	if got := testCount(t, cache, "chat_messages", "keep"); got != 1 {
		t.Fatal(got)
	}
	if got := testCount(t, cache, "chat_messages", "orphan"); got != 1 {
		t.Fatal(got)
	}
	// Backfill preserved the tombstone, so all workspace children remain hidden.
	page, err := NewStore(cache).Messages(ctx, MessageQuery{PluginID: "keep", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("hidden backfill=(%+v,%v)", page, err)
	}
	testSQL(t, cache, "UPDATE chat_messages SET text_md='preserved' WHERE plugin_id='keep'")
	if err := cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error { return p.Migrate(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	var text, version string
	if err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT text_md FROM chat_messages WHERE plugin_id='keep'").Scan(&text); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='schema_version'").Scan(&version)
	}); err != nil {
		t.Fatal(err)
	}
	if text != "preserved" || version != "1" {
		t.Fatalf("text=%q schema=%q", text, version)
	}
	// Purge covers host-owned tables as well as every adapter projection.
	for _, plugin := range []string{"keep", "orphan"} {
		testSQL(t, cache, `INSERT INTO chat_conversation_host_prefs(plugin_id,workspace_ext_id,conversation_ext_id,agent_read_opt_in,updated_at_ms) VALUES(?,'w','c',1,0)`, plugin)
		testSQL(t, cache, `INSERT INTO chat_drawers(drawer_id,plugin_id,domain,label,created_at_ms,updated_at_ms) VALUES(?,?,'chat','Label',0,0)`, plugin, plugin)
		testSQL(t, cache, `INSERT INTO chat_proposals(proposal_id,plugin_id,workspace_ext_id,conversation_ext_id,kind,mode,status,payload_json,created_at_ms,updated_at_ms) VALUES(?,?,'w','c','message','draft','draft_saved','{}',0,0)`, plugin, plugin)
	}
	if err := cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return NewProjector([]string{"keep"}, nil, nil).Migrate(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	for _, table := range projectionTables {
		if got := testCount(t, cache, table, "orphan"); got != 0 {
			t.Fatalf("%s orphan count=%d", table, got)
		}
		if got := testCount(t, cache, table, "keep"); got != 1 {
			t.Fatalf("%s kept count=%d", table, got)
		}
	}
	if err := cache.DeletePluginData(ctx, "keep"); err != nil {
		t.Fatal(err)
	}
	for _, table := range projectionTables {
		if got := testCount(t, cache, table, "keep"); got != 0 {
			t.Fatalf("%s count after uninstall=%d", table, got)
		}
	}
}

// TestProjectorBackfillPagesMissingAndLegacyRows proves the bounded,
// rowid-keyset backfill spans multiple pages without ever needing the
// retained payloads of already-projected rows: missing rows are filled,
// a legacy message (ext_tags_json cleared) past the last page boundary is
// upgraded from its retained data, an already-projected row keeps its
// current display, malformed keys/data and invalid rows are skipped with
// a log line, a missing tombstone lands as a tombstone projection, and the
// orphan purge still runs after paging.
func TestProjectorBackfillPagesMissingAndLegacyRows(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, nil) // no projector yet: ext_records only
	const messages = 2*projectionBackfillPageSize + 17
	msgID := func(i int) string { return fmt.Sprintf("m%04d", i) }
	batch := []wsext.CacheUpsertRecord{
		chatRecord("chat.workspace", "", map[string]any{"display_name": "Workspace"}),
		chatRecord("chat.conversation", "c", map[string]any{"kind": "dm", "display_name": "DM"}),
	}
	flush := func() {
		if len(batch) > 0 {
			chatUpsert(t, cache, "keep", batch...)
			batch = batch[:0]
		}
	}
	for i := 0; i < messages; i++ {
		batch = append(batch, chatRecord("chat.message", msgID(i), map[string]any{
			"ts_ms":   int64(i + 1),
			"text_md": fmt.Sprintf("**bold %d** retained body", i),
		}))
		if len(batch) >= 64 {
			flush()
		}
	}
	flush()
	if err := cache.RegisterProjector(ctx, NewProjector(nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	if got := testCount(t, cache, "chat_messages", "keep"); got != messages {
		t.Fatalf("first backfill messages=%d, want %d", got, messages)
	}

	// Rows an older host could have left behind, appended after the seeded
	// history so the second migration also spans several pages.
	insertDirect := func(recordKey, keyJSON, dataJSON string, tombstone int) {
		t.Helper()
		testSQL(t, cache, `INSERT INTO ext_records(plugin_id,record_type,record_key,key_json,data_json,tombstone,indexed_text,updated_at) VALUES('keep','chat.message',?,?,?,?,'',1)`, recordKey, keyJSON, dataJSON, tombstone)
	}
	keyFor := func(extMsgID string) string {
		return fmt.Sprintf(`{"workspace_id":"w","conv_id":"c","ext_msg_id":%q}`, extMsgID)
	}
	insertDirect("direct-badkey", `{not-json`, `{}`, 0)                                            // malformed key: skipped, logged
	insertDirect("direct-baddata", keyFor("bad-data"), `{oops`, 0)                                 // malformed data: skipped, logged
	insertDirect("direct-late", keyFor("late-missing"), `{"ts_ms":9,"text_md":"late missing"}`, 0) // missing: projected
	insertDirect("direct-invalid", keyFor("late-invalid"), `{"ts_ms":-1,"text_md":"x"}`, 0)        // fails validation: skipped, logged
	insertDirect("direct-tomb", keyFor("late-tomb"), `{}`, 1)                                      // missing tombstone: projected as tombstone
	lastID := msgID(messages - 1)
	testSQL(t, cache, "UPDATE chat_messages SET ext_tags_json='' WHERE plugin_id='keep' AND ext_msg_id=?", lastID)               // legacy: needs markup upgrade
	testSQL(t, cache, "UPDATE chat_messages SET text_md='preserved-sentinel' WHERE plugin_id='keep' AND ext_msg_id=?", msgID(0)) // projected: must survive
	testSQL(t, cache, `INSERT INTO chat_messages(plugin_id,workspace_ext_id,conversation_ext_id,ext_msg_id,sort_key,updated_at_ms) VALUES('orphan','w','c','orphan-msg','',0)`)

	var logs []string
	p := NewProjector([]string{"keep"}, func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }, nil)
	if err := cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error { return p.Migrate(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{"invalid normalized key", "invalid record JSON"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("logs missing %q: %v", want, logs)
		}
	}
	if got := testCount(t, cache, "chat_messages", "keep"); got != messages+2 {
		t.Fatalf("messages=%d, want %d (late-missing + late-tomb)", got, messages+2)
	}
	if got := testCount(t, cache, "chat_messages", "orphan"); got != 0 {
		t.Fatalf("orphan messages=%d, want purged", got)
	}
	var text, extTags string
	var tomb int
	var skipped int
	if err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT text_md FROM chat_messages WHERE plugin_id='keep' AND ext_msg_id='late-missing'").Scan(&text); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT ext_tags_json FROM chat_messages WHERE plugin_id='keep' AND ext_msg_id=?", lastID).Scan(&extTags); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT tombstone FROM chat_messages WHERE plugin_id='keep' AND ext_msg_id='late-tomb'").Scan(&tomb); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM chat_messages WHERE plugin_id='keep' AND ext_msg_id IN ('bad-data','late-invalid')").Scan(&skipped)
	}); err != nil {
		t.Fatal(err)
	}
	if text != "late missing" {
		t.Fatalf("late-missing text=%q", text)
	}
	if extTags == "" {
		t.Fatalf("legacy %s was not markup-upgraded", lastID)
	}
	if tomb != 1 {
		t.Fatalf("late-tomb tombstone=%d, want 1", tomb)
	}
	if skipped != 0 {
		t.Fatalf("skipped rows projected=%d, want 0", skipped)
	}
	if err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT text_md FROM chat_messages WHERE plugin_id='keep' AND ext_msg_id=?", msgID(0)).Scan(&text)
	}); err != nil {
		t.Fatal(err)
	}
	if text != "preserved-sentinel" {
		t.Fatalf("already-projected row overwritten: text=%q", text)
	}
}
