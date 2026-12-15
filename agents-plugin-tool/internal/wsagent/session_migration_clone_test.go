package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func seedCloneCopies(t *testing.T, h *leadHarness, stores *fakeMigrationStores) string {
	t.Helper()
	src := h.lead(BackendClaude, LeadOptions{}).ID
	stores.agendas = map[string]string{h.runner.resident(src).record().WSKey: "agenda"}
	stores.boards = map[string]string{src: "board"}
	stores.attachments = map[string][]string{src: {"diagram.png"}}
	return src
}

// v0.55.8 runner_startup.go:169-223 discovers private records, the live
// metadata snapshot, or sessions/<id>/agent.json in file-backed mode.
// No admission filter in the current runner can protect these readers.
func assertCloneUnpublished(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	assertNotExist(t, wsdashboard.SessionDir(h.dir, id))
	ctx := context.Background()
	if store := h.runner.meta; store != nil {
		snap, err := store.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := snap.Records[id]; ok {
			t.Fatalf("legacy startup discovers %s", id)
		}
		if _, found, err := store.Record(ctx, id); found || err != nil {
			t.Fatalf("common record %s: found=%v err=%v", id, found, err)
		}
		if _, found, err := store.DurableAgentRecord(ctx, id); found || err != nil {
			t.Fatalf("private record %s: found=%v err=%v", id, found, err)
		}
	}
}

func readCloneStage(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

func restoreCloneStage(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationCloneFileStartup(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	stores := &fakeMigrationStores{}
	h.opts.SessionMigration = stores
	h.start()
	src := seedCloneCopies(t, h, stores)
	partial := interruptStagedClone(t, h, stores, src, 3)
	h.restart()
	assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, partial.ReplyID))
	assertCloneUnpublished(t, h, partial.ReplyID)
	if _, err := h.runner.Get(partial.ReplyID); !errors.Is(err, errUnknown) || !h.runner.residentConv(src) {
		t.Fatalf("file-backed restart admitted partial clone or lost source: %v", err)
	}
}

func TestMigrationClonePreservesUncertainStage(t *testing.T) {
	for _, change := range []string{"digest", "unknown file", "torn journal", "unknown field", "missing journal", "missing copy", "session directory", "redirect", "publishing"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			h, stores, store := startMigrationMetaHarness(t)
			src := seedCloneCopies(t, h, stores)
			rec := interruptStagedClone(t, h, stores, src, 3)
			dir := filepath.Join(h.dir, cloneStageRoot, rec.ReplyID)
			session := wsdashboard.SessionDir(h.dir, rec.ReplyID)
			journal := filepath.Join(dir, cloneCreation)
			var err error
			switch change {
			case "digest":
				err = os.WriteFile(filepath.Join(dir, "2"), []byte("changed"), 0600)
			case "unknown file":
				err = os.WriteFile(filepath.Join(dir, "extra"), []byte("keep"), 0600)
			case "missing copy":
				err = os.Remove(filepath.Join(dir, "2"))
			case "missing journal":
				err = os.Remove(journal)
			case "torn journal":
				err = os.WriteFile(journal, []byte(readCloneStage(t, dir)[cloneCreation]+"{"), 0600)
			case "unknown field":
				raw := readCloneStage(t, dir)[cloneCreation]
				err = os.WriteFile(journal, []byte("{\"future\":true,"+raw[1:]), 0600)
			case "redirect":
				putMoveTombstone(t, store, rec.ReplyID, src)
			case "publishing":
				err = os.Rename(journal, filepath.Join(dir, clonePublishing))
			case "session directory":
				if err := os.Mkdir(session, 0700); err != nil {
					t.Fatal(err)
				}
				err = os.WriteFile(filepath.Join(session, "keep"), []byte("user data"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := readCloneStage(t, dir)
			restartMigrationMetaRunner(t, h, store)
			if got := readCloneStage(t, dir); !maps.Equal(before, got) || len(stores.discardCalls) != 0 {
				t.Fatalf("ambiguous stage changed: before=%v after=%v discards=%v", before, got, stores.discardCalls)
			}
			if change == "redirect" {
				if tomb, ok, err := store.SessionRedirect(context.Background(), rec.ReplyID); err != nil || !ok || tomb.TargetReplyID != src {
					t.Fatalf("redirect changed: %+v err=%v", tomb, err)
				}
			}
			if change == "session directory" {
				if raw, err := os.ReadFile(filepath.Join(session, "keep")); err != nil || string(raw) != "user data" {
					t.Fatalf("session changed: %s %v", raw, err)
				}
			} else {
				assertCloneUnpublished(t, h, rec.ReplyID)
			}
		})
	}
}

func TestMigrationClonePublishingSurvivesPurge(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	src := seedCloneCopies(t, h, stores)
	gate, rec := pauseStagedClone(t, h, stores, src, 3)
	dir := filepath.Join(h.dir, cloneStageRoot, rec.ReplyID)
	files := readCloneStage(t, dir)
	if res, err := gate.finish(t); err != nil || res.ReplyID != rec.ReplyID {
		t.Fatalf("publish: %+v %v", res, err)
	}
	h.runner.Close()
	assertNotExist(t, dir)
	// Recreate the cut after the final insert but before stage removal.
	restoreCloneStage(t, dir, files)
	if err := os.Rename(filepath.Join(dir, cloneCreation), filepath.Join(dir, clonePublishing)); err != nil {
		t.Fatal(err)
	}
	published := readCloneStage(t, dir)
	restartMigrationMetaRunner(t, h, store)
	if !h.runner.residentConv(rec.ReplyID) || !maps.Equal(published, readCloneStage(t, dir)) {
		t.Fatal("published clone not admitted or publication evidence discarded")
	}
	h.runner.Close()
	if err := store.DeleteSession(context.Background(), rec.ReplyID); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wsdashboard.SessionDir(h.dir, rec.ReplyID)); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckCloneDestination(context.Background(), rec.ReplyID); err != nil {
		t.Fatalf("purge left identity: %v", err)
	}
	restartMigrationMetaRunner(t, h, store)
	assertCloneUnpublished(t, h, rec.ReplyID)
	if !maps.Equal(published, readCloneStage(t, dir)) || len(stores.discardCalls) != 0 || stores.agendas[rec.WSKey] != "agenda" || stores.boards[rec.ReplyID] != "board" {
		t.Fatal("purge made a published stage eligible for deletion")
	}
}

func TestMigrationCloneDurablePublication(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	h.runner.Close()
	reg := h.opts.Backends[BackendClaude]
	reg.ProcessKind = ProcessDurable
	h.opts.Backends[BackendClaude] = reg
	restartMigrationMetaRunner(t, h, store)
	src := seedCloneCopies(t, h, stores)
	gate, rec := pauseStagedClone(t, h, stores, src, 1)
	// Exercise an incidental flush on the provisional actor. A normal
	// durable write would make this identity visible to the old runner.
	c := h.runner.resident(rec.ReplyID)
	var writeErr error
	var registered bool
	if !c.do(func() {
		writeErr = c.update(func(next *Record) { next.LastActiveAt = next.CreatedAt })
		registered = c.writeRegistration()
	}) || writeErr != nil || registered {
		t.Fatalf("staged flush registered=%v err=%v", registered, writeErr)
	}
	assertCloneUnpublished(t, h, rec.ReplyID)
	if res, err := gate.finish(t); err != nil || res.ReplyID != rec.ReplyID {
		t.Fatalf("publish: %+v %v", res, err)
	}
	ctx := context.Background()
	if _, ok, err := store.Record(ctx, rec.ReplyID); err != nil || ok {
		t.Fatalf("unexpected common authority: found=%v err=%v", ok, err)
	}
	row, found, err := store.DurableAgentRecord(ctx, rec.ReplyID)
	var ready Record
	if err != nil || !found || json.Unmarshal(row.JSON, &ready) != nil || ready.CloneIncomplete || ready.WSKey != rec.WSKey || ready.MigrationNotice == nil || ready.PendingCompaction == nil {
		t.Fatalf("private publication: found=%v row=%s err=%v", found, row.JSON, err)
	}
	assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, rec.ReplyID))
	restartMigrationMetaRunner(t, h, store)
	if !h.runner.residentConv(rec.ReplyID) || h.runner.migrationRecoveryPending(rec.ReplyID) {
		t.Fatal("completed durable clone unavailable after restart")
	}
}
