package wsext

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fixtureProjector struct {
	cache    *CacheStore
	fault    error
	calls    int
	events   []ProjectionEvent
	readBack int
}

func (p *fixtureProjector) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE projected(plugin TEXT,key TEXT,body TEXT,PRIMARY KEY(plugin,key))`)
	return err
}
func (*fixtureProjector) Validate(kind string, key map[string]string, data map[string]any) error {
	if data["body"] == "invalid" {
		return errors.New("bad body")
	}
	return nil
}
func (p *fixtureProjector) OnUpsert(ctx context.Context, tx *sql.Tx, plugin string, r ProjectedRecord) ([]ProjectionEvent, error) {
	p.calls++
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO projected VALUES(?,?,?)`, plugin, r.Key["note_id"], r.Data["body"]); err != nil {
		return nil, err
	}
	if p.fault != nil {
		fault := p.fault
		p.fault = nil
		return []ProjectionEvent{{Kind: "discarded"}}, fault
	}
	return []ProjectionEvent{{Kind: "upsert", Payload: r.Key["note_id"]}}, nil
}
func (*fixtureProjector) OnTombstone(ctx context.Context, tx *sql.Tx, plugin, kind string, key map[string]string, now int64) ([]ProjectionEvent, error) {
	_, err := tx.ExecContext(ctx, `DELETE FROM projected WHERE plugin=? AND key=?`, plugin, key["note_id"])
	return []ProjectionEvent{{Kind: "tombstone"}}, err
}
func (*fixtureProjector) OnDeletePlugin(ctx context.Context, tx *sql.Tx, plugin string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM projected WHERE plugin=?`, plugin)
	return err
}
func (p *fixtureProjector) AfterCommit(plugin string, events []ProjectionEvent) {
	p.events = append(p.events, events...)
	err := p.cache.WithReadTx(context.Background(), func(_ context.Context, tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FROM projected`).Scan(&p.readBack)
	})
	if err != nil {
		panic(err)
	}
}
func projectorFixture(t *testing.T) (*CacheStore, *fixtureProjector) {
	t.Helper()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Close() })
	registerTestNoteType(t, cache)
	p := &fixtureProjector{cache: cache}
	if err := cache.RegisterProjector(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return cache, p
}
func fixtureNote(id, body string) CacheUpsertRecord {
	return CacheUpsertRecord{Type: "test_note", Key: map[string]any{"bucket": "b", "note_id": id}, Data: map[string]any{"body": body}}
}
func TestProjectorValidationAtomicitySnapshotAndAfterCommit(t *testing.T) {
	cache, p := projectorFixture(t)
	// A blocked callback would prevent this completion signal; the bounded wait
	// diagnoses mutex reentry without relying on a scheduling observation window.
	done := make(chan struct{})
	var res CacheUpsertResult
	var err error
	go func() {
		defer close(done)
		res, err = cache.Upsert(context.Background(), "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{fixtureNote("a", "valid"), fixtureNote("bad", "invalid"), fixtureNote("b", "valid")}})
	}()
	wstestutil.WaitSignal(t, "AfterCommit can read the shared handle", done)
	if err != nil || res.Applied != 2 || len(res.Rejected) != 1 || res.Rejected[0].Index != 1 {
		t.Fatalf("upsert=%+v %v", res, err)
	}
	if p.readBack != 2 || len(p.events) != 2 {
		t.Fatalf("events/read=%+v %d", p.events, p.readBack)
	}
	if _, found, err := cache.GetRecord(context.Background(), "demo-ext", "test_note", fixtureNote("bad", "").Key); err != nil || found {
		t.Fatalf("invalid record written: %t %v", found, err)
	}
	_, err = cache.Upsert(context.Background(), "demo-ext", CacheUpsertParams{Mode: CacheUpsertModeReplaceSnapshot, Scope: map[string]any{"type": "test_note", "bucket": "b"}, Records: []CacheUpsertRecord{fixtureNote("a", "kept")}})
	if err != nil {
		t.Fatal(err)
	}
	if p.readBack != 1 || len(p.events) != 4 || p.events[3].Kind != "tombstone" {
		t.Fatalf("snapshot=%+v read=%d", p.events, p.readBack)
	}
	if err := cache.DeletePluginData(context.Background(), "demo-ext"); err != nil {
		t.Fatal(err)
	}
	if err := cache.WithReadTx(context.Background(), func(_ context.Context, tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM projected`).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("uninstall left %d", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Obtain a real driver SQLITE_BUSY error without altering production retry code.
func fixtureBusy(t *testing.T) error {
	t.Helper()
	uri := wssqlite.FileURI(filepath.Join(t.TempDir(), "busy.sqlite"))
	a, err := sql.Open("sqlite", uri)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := sql.Open("sqlite", uri)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := a.Exec(`CREATE TABLE busy(n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	tx, err := a.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO busy VALUES(1)`); err != nil {
		t.Fatal(err)
	}
	_, err = b.Exec(`INSERT INTO busy VALUES(2)`)
	if !isSQLiteBusy(err) {
		t.Fatalf("want SQLITE_BUSY got %v", err)
	}
	return err
}
func TestProjectorReplayPublishesOnlyCommittedAttempt(t *testing.T) {
	cache, p := projectorFixture(t)
	p.fault = fixtureBusy(t)
	if _, err := cache.Upsert(context.Background(), "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{fixtureNote("a", "value")}}); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 || len(p.events) != 1 || p.events[0].Kind != "upsert" || p.readBack != 1 {
		t.Fatalf("replay calls=%d events=%+v rows=%d", p.calls, p.events, p.readBack)
	}
	p.fault = errors.New("injected SQL failure")
	if _, err := cache.Upsert(context.Background(), "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{fixtureNote("b", "value")}}); err == nil {
		t.Fatal("want rollback")
	}
	if len(p.events) != 1 {
		t.Fatalf("rollback emitted events: %+v", p.events)
	}
	if _, found, err := cache.GetRecord(context.Background(), "demo-ext", "test_note", fixtureNote("b", "").Key); err != nil || found {
		t.Fatalf("rollback record=%t %v", found, err)
	}
}
func TestCoreWorkspaceParamsJSON(t *testing.T) {
	for _, p := range []any{SyncNowParams{}, HistoryFetchParams{}} {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "workspace_id") {
			t.Fatalf("empty workspace not omitted: %s", raw)
		}
	}
	for _, p := range []any{SyncNowParams{WorkspaceID: "workspace"}, HistoryFetchParams{WorkspaceID: "workspace"}} {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err = json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["workspace_id"] != "workspace" {
			t.Fatalf("workspace missing: %s", raw)
		}
	}
}

func TestSnapshotRejectedReplacementPreservesRecordAndProjection(t *testing.T) {
	cache, _ := projectorFixture(t)
	ctx := context.Background()
	original := fixtureNote("a", "original")
	if _, err := cache.Upsert(ctx, "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{original}}); err != nil {
		t.Fatal(err)
	}
	for _, data := range []map[string]any{
		{"unknown_column": "bad"},
		{"body": "invalid"},
	} {
		replacement := fixtureNote("a", "")
		replacement.Data = data
		res, err := cache.Upsert(ctx, "demo-ext", CacheUpsertParams{
			Mode:    CacheUpsertModeReplaceSnapshot,
			Scope:   map[string]any{"type": "test_note", "bucket": "b"},
			Records: []CacheUpsertRecord{replacement},
		})
		if err != nil || res.Applied != 0 || len(res.Rejected) != 1 {
			t.Fatalf("rejected snapshot = %+v, %v", res, err)
		}
		row, found, err := cache.GetRecord(ctx, "demo-ext", "test_note", original.Key)
		if err != nil || !found || row.Tombstone || row.Data["body"] != "original" {
			t.Fatalf("prior row = %+v, found=%v, err=%v", row, found, err)
		}
		if err := cache.WithReadTx(ctx, func(_ context.Context, tx *sql.Tx) error {
			var body string
			if err := tx.QueryRow("SELECT body FROM projected WHERE plugin=? AND key=?", "demo-ext", "a").Scan(&body); err != nil {
				return err
			}
			if body != "original" {
				return fmt.Errorf("projection body = %q", body)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
