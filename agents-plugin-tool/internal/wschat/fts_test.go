package wschat

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestFTSVisibleTextAndLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	chatUpsert(t, cache, "test-chat", chatRecord("chat.workspace", "", map[string]any{"display_name": "Workspace"}), chatRecord("chat.conversation", "c", map[string]any{"display_name": "Chat", "kind": "dm"}))
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"ts_ms": 1, "text_md": "don't a & b <tag>"}))
	check := func() {
		t.Helper()
		for query, want := range map[string]int{"don't": 1, "a & b": 1, "<tag>": 1, "39": 0, "amp": 0, "lt": 0, "gt": 0} {
			page, err := store.Search(ctx, SearchQuery{Query: query})
			if err != nil || len(page.Hits) != want {
				t.Fatalf("query=%q hits=%+v err=%v", query, page, err)
			}
		}
		msg, ok, err := store.Message(ctx, "test-chat", "w", "c", "m")
		if err != nil || !ok || msg.TextMD != "don&#39;t a &amp; b &lt;tag&gt;" || msg.PlainFallback != "don&#39;t a &amp; b &lt;tag&gt;" {
			t.Fatalf("display=%+v found=%t err=%v", msg, ok, err)
		}
	}
	check()
	// Recreate the old external-content FTS and its triggers, without touching
	// projected displays or retained source. This is an existing Phase 2 DB.
	legacy := projectionDDL[strings.Index(projectionDDL, "CREATE VIRTUAL TABLE IF NOT EXISTS chat_messages_fts"):strings.Index(projectionDDL, "CREATE TABLE IF NOT EXISTS chat_users")]
	for _, prefix := range []string{"new.", "old."} {
		for _, column := range []string{"plain_fallback", "text_md"} {
			raw := prefix + column
			escaped := raw
			for _, pair := range [][2]string{{"&#39;", "'"}, {"&#34;", "\""}, {"&lt;", "<"}, {"&gt;", ">"}, {"&amp;", "&"}} {
				escaped = "replace(" + escaped + ", '" + pair[0] + "', '" + strings.ReplaceAll(pair[1], "'", "''") + "')"
			}
			legacy = strings.ReplaceAll(legacy, escaped, raw)
		}
	}
	testSQL(t, cache, `DROP TRIGGER chat_messages_ai; DROP TRIGGER chat_messages_ad; DROP TRIGGER chat_messages_au; DROP TABLE chat_messages_fts;`)
	testSQL(t, cache, legacy)
	testSQL(t, cache, `INSERT INTO chat_messages_fts(chat_messages_fts) VALUES('rebuild')`)
	old, err := store.Search(ctx, SearchQuery{Query: "39"})
	if err != nil || len(old.Hits) != 1 {
		t.Fatalf("legacy fixture=%+v %v", old, err)
	}
	p := NewProjector(nil, nil, nil)
	for i := 0; i < 2; i++ {
		if err := cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error { return p.Migrate(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
		check()
	}
	// Older binaries issue CREATE IF NOT EXISTS and ordinary writes. Their
	// connection has no custom SQL function, and the upgraded triggers persist.
	testSQL(t, cache, legacy)
	testSQL(t, cache, `UPDATE chat_messages SET updated_at_ms=updated_at_ms+1 WHERE ext_msg_id='m'`)
	check()
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"text_md": "replacement"}))
	for _, query := range []string{"don't", "39", "amp"} {
		page, err := store.Search(ctx, SearchQuery{Query: query})
		if err != nil || len(page.Hits) != 0 {
			t.Fatalf("stale index %q: %+v %v", query, page, err)
		}
	}
	testSQL(t, cache, `DELETE FROM chat_messages WHERE ext_msg_id='m'`)
	page, err := store.Search(ctx, SearchQuery{Query: "replacement"})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("deleted index=%+v %v", page, err)
	}
}
