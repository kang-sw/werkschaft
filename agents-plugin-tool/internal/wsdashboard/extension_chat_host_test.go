package wsdashboard

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsext"
)

func TestDaemonChatRegistrationAndInstalledSnapshotSafety(t *testing.T) {
	for _, state := range []string{"missing", "invalid", "empty", "installed"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
			cache, err := wsext.OpenCache(dir, wsext.CacheOptions{CheckpointIdle: -1})
			if err != nil {
				t.Fatal(err)
			}
			if err = wschat.Register(ctx, cache, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			for _, plugin := range []string{"keep-chat", "gone-chat"} {
				result, err := cache.Upsert(ctx, plugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{{Type: "chat.message", Key: map[string]any{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m"}, Data: map[string]any{"ts_ms": 1, "text_md": "old"}}}})
				if err != nil || result.Applied != 1 {
					t.Fatalf("seed=%+v %v", result, err)
				}
				if err = cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, `INSERT INTO chat_drawers(drawer_id,plugin_id,domain,label,created_at_ms,updated_at_ms) VALUES(?,?,'chat','saved',1,1)`, plugin, plugin)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			// Simulate an older binary uninstall: it deletes ext_records but cannot
			// know the new projection or host-owned tables.
			if err = cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `DELETE FROM ext_records WHERE plugin_id='gone-chat'`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err = cache.Close(); err != nil {
				t.Fatal(err)
			}
			path, err := wsext.StatePath(opts)
			if err != nil {
				t.Fatal(err)
			}
			switch state {
			case "invalid":
				err = os.WriteFile(path, []byte("{"), 0600)
			case "empty":
				err = os.WriteFile(path, []byte(`{"schema_version":1,"plugins":{}}`), 0600)
			case "installed":
				var store *wsext.StateStore
				store, err = wsext.OpenStateStore(opts)
				if err == nil {
					_, _, err = store.EnsurePlugin("keep-chat", false)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			d := &Daemon{dir: dir, config: &ConfigBackend{Options: opts}, log: io.Discard}
			d.openExtensions(&logs)
			defer d.closeExtensions()
			if d.ExtCache() == nil {
				t.Fatalf("cache missing: %s", logs.String())
			}
			if state != "invalid" && d.ExtChat() == nil {
				t.Fatalf("service missing: %s", logs.String())
			}
			for _, table := range []string{"chat_messages", "chat_drawers"} {
				for _, plugin := range []string{"keep-chat", "gone-chat"} {
					var count int
					if err = d.ExtCache().WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE plugin_id=?", plugin).Scan(&count)
					}); err != nil {
						t.Fatal(err)
					}
					want := 1
					if state == "installed" && plugin == "gone-chat" {
						want = 0
					}
					if count != want {
						t.Fatalf("%s/%s=%d want %d; logs=%s", table, plugin, count, want, logs.String())
					}
				}
			}
			// A new chat upsert after startup must already have both registry and hook.
			result, err := d.ExtCache().Upsert(ctx, "keep-chat", wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{{Type: "chat.user", Key: map[string]any{"workspace_id": "w", "ext_user_id": "u"}, Data: map[string]any{"display_name": "User"}}}})
			if err != nil || result.Applied != 1 {
				t.Fatalf("registered upsert=%+v %v", result, err)
			}
			users, err := wschat.NewStore(d.ExtCache()).Users(ctx, wschat.UserQuery{PluginID: "keep-chat", WorkspaceID: "w"})
			if err != nil || len(users) != 1 {
				t.Fatalf("projection not registered before adapter startup: %+v %v", users, err)
			}
		})
	}
}
