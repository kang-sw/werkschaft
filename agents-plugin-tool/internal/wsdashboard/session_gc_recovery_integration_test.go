package wsdashboard_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestSessionGCPrunedChildRestart(t *testing.T) {
	for _, mode := range []string{"ordinary", "removed-project", "durable", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			const parent, child, unknown = "gc-parent", "gc-child", "gc-unknown"
			wsdashboard.RunSessionGCPrunedChildRestart(t, wsmailbox.ReplyID(child), wsmailbox.ReplyID(parent), wsmailbox.ReplyID(unknown), mode,
				func(old time.Time) (func(context.Context, []string) map[string]bool, func(context.Context, time.Time, time.Duration, wsdashboard.SessionGCCheck) error, func()) {
					cache, root := t.TempDir(), t.TempDir()
					must := func(err error) {
						t.Helper()
						if err != nil {
							t.Fatal(err)
						}
					}
					for i, key := range []string{parent, child, unknown} {
						scope, parentKey := "delegate", ""
						if key == parent {
							scope = "lead"
						}
						if key == child {
							parentKey = parent
						}
						raw, err := json.Marshal(map[string]any{"schema_version": 2, "root": root, "scope": scope, "parent": parentKey, "harness": "codex"})
						must(err)
						dir := filepath.Join(cache, "sessions", key)
						must(os.MkdirAll(dir, 0700))
						path := filepath.Join(dir, "key.json")
						must(os.WriteFile(path, raw, 0600))
						at := old.Add(time.Duration(i) * time.Hour)
						must(os.Chtimes(path, at, at))
					}
					var records *mcp.SessionRecordCaches
					open := func() {
						records = mcp.NewSessionRecordCaches()
						must(records.BindSessions(cache))
						must(records.ImportSessions(context.Background()))
						for _, key := range []string{parent, child, unknown} {
							if records.SessionKeyAbsent(context.Background(), wsmailbox.ReplyID(key)) {
								t.Fatalf("imported key absent: %s", key)
							}
						}
					}
					open()
					t.Cleanup(func() { must(records.Close()) })
					absent := func(ctx context.Context, ids []string) map[string]bool { return records.AbsentSessionKeys(ctx, ids) }
					prune := func(ctx context.Context, now time.Time, retention time.Duration, check wsdashboard.SessionGCCheck) error {
						return records.PruneSessions(ctx, now, retention, check, nil)
					}
					restart := func() { must(records.Close()); open() }
					return absent, prune, restart
				})
		})
	}
}
