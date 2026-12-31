package wsagent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func BenchmarkRecordPersistNoOp(b *testing.B) {
	dir := b.TempDir()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := store.Close(); err != nil {
			b.Error(err)
		}
	})
	ctx := context.Background()
	if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord}}); err != nil {
		b.Fatal(err)
	}
	snap, err := store.Load(ctx)
	if err != nil {
		b.Fatal(err)
	}
	r := &Runner{opts: Options{Dir: dir, Log: io.Discard}, convs: map[string]*conv{}}
	r.SetMeta(store, snap)
	c := &conv{r: r, dir: filepath.Join(dir, "sessions", "recordbench"), rec: Record{
		SchemaVersion: recordSchemaVersion, ReplyID: "recordbench", Backend: BackendClaude,
		Profile: "worker", Root: filepath.Join(dir, "workspace"), Listed: true,
		CreatedAt: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Model:     "fixture-model", Effort: "medium", Label: strings.Repeat("metadata ", 32),
		SessionID: "fixture-native-session", HolderID: "fixture-holder", HolderSeq: 41, Sends: 7,
		MCPEnv: map[string]string{}, ExtChatAccess: []string{"fixture-chat", "fixture-bridge"},
	}}
	for i := 0; i < 16; i++ {
		c.rec.MCPEnv[fmt.Sprintf("FIXTURE_%02d", i)] = strings.Repeat("metadata-value-", 8)
	}
	r.convs[c.rec.ReplyID] = c
	// persistRecord owns the record snapshot and requires wmu, never mu.
	// Initial put and the first no-op both precede measurement.
	for i := 0; i < 2; i++ {
		c.wmu.Lock()
		err := c.persistRecord()
		c.wmu.Unlock()
		if err != nil {
			b.Fatal(err)
		}
	}
	before, found, err := store.Record(ctx, c.rec.ReplyID)
	if err != nil || !found || len(before.JSON) == 0 {
		b.Fatalf("initialized SQLite record: found=%v err=%v", found, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.wmu.Lock()
		err := c.persistRecord()
		c.wmu.Unlock()
		if err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after, found, err := store.Record(ctx, c.rec.ReplyID)
	if err != nil || !found || after.Deltas != before.Deltas || !bytes.Equal(after.JSON, before.JSON) {
		b.Fatalf("no-op changed durable state: found=%v err=%v", found, err)
	}
	b.ReportMetric(float64(len(before.JSON)), "record_bytes")
}
