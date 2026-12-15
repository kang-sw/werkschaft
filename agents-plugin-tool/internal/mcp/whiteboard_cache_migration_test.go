package mcp

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Keep the source connection open: the last committed board and bundle live
// in WAL, so copying just the SQLite main file cannot pass these assertions.
func cacheMigrationLegacy(t *testing.T, f *whiteboardFixture) (*wswhiteboard.BoardDB, wswhiteboard.MockupBundle) {
	t.Helper()
	f.s.sessions.boardRetirement = &whiteboardRetirement{sweep: func(string, func() (map[string]bool, bool)) {}}
	dir := legacyWhiteboardBoardDir(f.root, f.replyID())
	b, err := wswhiteboard.CreateBoardDB(dir, &wswhiteboard.State{Seq: 1}, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	w, err := zw.Create("index.html")
	if err != nil {
		t.Fatal(err)
	}
	const html = "<!doctype html><h1>WAL-only migration mockup</h1>"
	if _, err := io.WriteString(w, html); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data.Bytes())
	bundle := wswhiteboard.MockupBundle{EntryID: "e1", RootFile: "index.html", SHA256: hex.EncodeToString(sum[:]), Zip: data.Bytes(), ByteSize: int64(len(html)), FileCount: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := b.UpdateWithBundles(func(s *wswhiteboard.State) ([]wswhiteboard.MockupBundle, error) {
		s.Seq = 2
		s.EntrySeq = 1
		s.PanelCounter = 1
		s.Counter = 1
		s.Topics = []wswhiteboard.TopicDoc{{Name: "migration", Body: "committed in live WAL", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "migration", Recap: "WAL bundle", At: bundle.CreatedAt, Mockup: &wswhiteboard.MockupMeta{Root: bundle.RootFile, SHA256: bundle.SHA256}}}}}
		s.Items = []wswhiteboard.Item{{ID: 1, Class: "check", Topic: "migration", Title: "Keep WAL data", Status: wswhiteboard.StatusOpen, Changed: 2}}
		return []wswhiteboard.MockupBundle{bundle}, nil
	}); err != nil {
		t.Fatal(err)
	}
	// Existing folder-store migration may have created this old sentinel.
	// Removing it in the fixture pins that cache migration cannot recreate it.
	if err := os.Remove(filepath.Join(dir, "pending.json")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	// EXCLUSIVE locking can keep the shared-memory index in process. The
	// whole-tree snapshot below also covers -shm on hosts that create one.
	for _, suffix := range []string{"", "-wal"} {
		info, err := os.Stat(filepath.Join(dir, ".board.sqlite"+suffix))
		if err != nil || info.Size() == 0 {
			t.Fatalf("live SQLite%s fixture: %v, %v", suffix, info, err)
		}
	}
	return b, bundle
}

type cacheMigrationStamp struct {
	SHA256 [32]byte
	Size   int64
	Mtime  int64
	Mode   os.FileMode
}

func cacheMigrationTree(t *testing.T, dir string) map[string]cacheMigrationStamp {
	t.Helper()
	out := map[string]cacheMigrationStamp{}
	if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		stamp := cacheMigrationStamp{Size: info.Size(), Mtime: info.ModTime().UnixNano(), Mode: info.Mode()}
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			stamp.SHA256 = sha256.Sum256(data)
		}
		out[rel] = stamp
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func cacheMigrationUnchanged(t *testing.T, dir string, want map[string]cacheMigrationStamp) {
	t.Helper()
	if got := cacheMigrationTree(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy files changed (SHA256/size/mtime/mode):\n before: %#v\n after: %#v", want, got)
	}
}

func cacheMigrationMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no path %s: %v", path, err)
	}
}

func cacheMigrationRead(t *testing.T, stores *WhiteboardStores, root, id string) *wswhiteboard.State {
	t.Helper()
	var state *wswhiteboard.State
	if err := stores.useDirectory(stores.boardDirForReplyID(id), root, "", nil, true, func(slot *whiteboardSlot) error {
		if slot.board != nil {
			state = slot.board.State()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

func cacheMigrationAssertState(t *testing.T, state *wswhiteboard.State) {
	t.Helper()
	if state == nil || len(state.Topics) != 1 || state.Topics[0].Body != "committed in live WAL" || len(state.Items) != 1 || state.Items[0].ID != 1 {
		t.Fatalf("lost WAL board: %+v", state)
	}
}

func cacheMigrationAssertArchive(t *testing.T, data []byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var all bytes.Buffer
	for _, file := range zr.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(&all, r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(all.String(), "committed in live WAL") || !strings.Contains(all.String(), "Keep WAL data") {
		t.Fatalf("archive lost migrated topic/items: %s", all.String())
	}
}

func TestWhiteboardCacheMigrationEntryPointsPreserveLiveWALLegacy(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"readWhiteboard", "BoardArchive", "LookupMockup", "ReadMockupBundle", "SetBoardHold", "UserCloseBoardTopic"} {
		t.Run(name, func(t *testing.T) {
			f := newParallelWhiteboardFixture(t)
			_, wantBundle := cacheMigrationLegacy(t, f)
			legacy := legacyWhiteboardBoardDir(f.root, f.replyID())
			before := cacheMigrationTree(t, legacy)
			stores := f.s.sessions.boards
			src := NewDashboardSessionSource(stores)
			reg := wsdashboard.Registration{Project: f.root, ReplyID: f.replyID()}
			cacheMigrationMissing(t, f.pageDir())
			switch name {
			case "readWhiteboard":
				record, err := f.s.sessions.readWhiteboard(f.key)
				if err != nil {
					t.Fatal(err)
				}
				cacheMigrationAssertState(t, record.Whiteboard)
			case "BoardArchive":
				data, found, err := src.BoardArchive(reg)
				if err != nil || !found {
					t.Fatalf("archive: found=%v err=%v", found, err)
				}
				cacheMigrationAssertArchive(t, data)
			case "LookupMockup":
				meta, found, err := src.LookupMockup(reg, "e1")
				if err != nil || !found || meta.BoardDir != f.pageDir() || meta.RootFile != wantBundle.RootFile || meta.SHA256 != wantBundle.SHA256 {
					t.Fatalf("lookup: %+v found=%v err=%v", meta, found, err)
				}
			case "ReadMockupBundle":
				bundle, found, err := src.ReadMockupBundle(reg, "e1")
				if err != nil || !found || bundle.SHA256 != wantBundle.SHA256 || !bytes.Equal(bundle.Zip, wantBundle.Zip) {
					t.Fatalf("bundle: %+v found=%v err=%v", bundle, found, err)
				}
			case "SetBoardHold":
				ids, found, err := src.SetBoardHold(reg, 1, true)
				if err != nil || !found || !slices.Equal(ids, []int{1}) {
					t.Fatalf("hold: %v found=%v err=%v", ids, found, err)
				}
			case "UserCloseBoardTopic":
				result, found, err := src.UserCloseBoardTopic(reg, "migration", "")
				if err != nil || !found || !result.Changed || result.Topic != "migration" {
					t.Fatalf("close: %+v found=%v err=%v", result, found, err)
				}
			}
			state := cacheMigrationRead(t, stores, f.root, f.replyID())
			cacheMigrationAssertState(t, state)
			if name == "UserCloseBoardTopic" && !slices.Contains(state.ClosedTopics, "migration") {
				t.Fatal("close did not persist in cache")
			}
			bundle, found, err := src.ReadMockupBundle(reg, "e1")
			if err != nil || !found || !bytes.Equal(bundle.Zip, wantBundle.Zip) {
				t.Fatalf("migrated WAL mockup missing: found=%v err=%v", found, err)
			}
			cacheMigrationUnchanged(t, legacy, before)
			cacheMigrationMissing(t, filepath.Join(legacy, "pending.json"))
			if err := stores.Close(); err != nil {
				t.Fatal(err)
			}
			cacheMigrationUnchanged(t, legacy, before)
		})
	}
}

// Expire through the actual owner path after forcing its injected deadline
// into the past. No scheduler delay is needed to prove a cold reopen.
func cacheMigrationExpire(t *testing.T, stores *WhiteboardStores, id string) {
	t.Helper()
	dir := stores.boardDirForReplyID(id)
	stores.mu.Lock()
	slot := stores.slots[dir]
	if slot == nil {
		stores.mu.Unlock()
		t.Fatal("expected a held cache board")
	}
	if slot.timer != nil {
		slot.timer.Stop()
	}
	slot.due = time.Time{}
	stores.mu.Unlock()
	stores.expire(dir, slot)
	if stores.holdsDir(dir) {
		t.Fatal("idle expiry kept the slot")
	}
}

func TestWhiteboardCacheMigrationNeverRemigratesExistingCache(t *testing.T) {
	t.Parallel()
	for _, reopen := range []string{"held", "idle", "fresh-owner"} {
		for _, legacyState := range []string{"different", "corrupt-legacy-db", "corrupt-root", "deleted-root"} {
			t.Run(reopen+"/"+legacyState, func(t *testing.T) {
				f := newParallelWhiteboardFixture(t)
				legacy, _ := cacheMigrationLegacy(t, f)
				stores := f.s.sessions.boards
				cacheMigrationAssertState(t, cacheMigrationRead(t, stores, f.root, f.replyID()))
				if err := legacy.Update(func(s *wswhiteboard.State) error {
					s.Seq++
					s.Topics[0].Body = "stale legacy must never win"
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if err := legacy.Close(); err != nil {
					t.Fatal(err)
				}
				if legacyState == "corrupt-legacy-db" {
					if err := os.WriteFile(filepath.Join(legacyWhiteboardBoardDir(f.root, f.replyID()), ".board.sqlite"), []byte("not a SQLite database"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if legacyState == "corrupt-root" || legacyState == "deleted-root" {
					if err := os.RemoveAll(f.root); err != nil {
						t.Fatal(err)
					}
					if legacyState == "corrupt-root" {
						if err := os.WriteFile(f.root, []byte("root is now a regular file"), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				switch reopen {
				case "idle":
					cacheMigrationExpire(t, stores, f.replyID())
				case "fresh-owner":
					if err := stores.Close(); err != nil {
						t.Fatal(err)
					}
					stores = NewWhiteboardStores(stores.dashboardDir, nil)
					t.Cleanup(func() { _ = stores.Close() })
				}
				var legacyStats atomic.Int32
				stores.options.Observe = func(stage string) {
					if stage == "migrate-legacy-stat" {
						legacyStats.Add(1)
					}
				}
				for i := 0; i < 2; i++ {
					cacheMigrationAssertState(t, cacheMigrationRead(t, stores, f.root, f.replyID()))
					src := NewDashboardSessionSource(stores)
					data, found, err := src.BoardArchive(wsdashboard.Registration{Project: f.root, ReplyID: f.replyID()})
					if err != nil || !found {
						t.Fatalf("cached archive: found=%v err=%v", found, err)
					}
					cacheMigrationAssertArchive(t, data)
				}
				if got := legacyStats.Load(); got != 0 {
					t.Fatalf("cache hit consulted legacy %d times", got)
				}
			})
		}
	}
}

func TestWhiteboardCacheMigrationMissingBoardStaysLazy(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	stores := f.s.sessions.boards
	beforeExclude := excludeEntries(t, f.root)
	if record, err := f.s.sessions.readWhiteboard(f.key); err != nil || record.Whiteboard != nil {
		t.Fatalf("missing read: %+v, %v", record.Whiteboard, err)
	}
	called := false
	if stores.peekHeld(f.root, f.key, func(*wswhiteboard.BoardDB) { called = true }) || called {
		t.Fatal("peek created a board")
	}
	if got := stores.Revision(f.root, f.key); got != 0 {
		t.Fatalf("missing revision = %d", got)
	}
	src := NewDashboardSessionSource(stores)
	reg := wsdashboard.Registration{Project: f.root, ReplyID: f.replyID()}
	if _, found, err := src.BoardArchive(reg); err != nil || found {
		t.Fatalf("missing archive: found=%v err=%v", found, err)
	}
	if _, found, err := src.LookupMockup(reg, "e1"); err != nil || found {
		t.Fatalf("missing mockup: found=%v err=%v", found, err)
	}
	cacheMigrationMissing(t, stores.boardsRoot())
	cacheMigrationMissing(t, filepath.Join(f.root, "ai-docs", "whiteboards"))
	f.update(t, `<wb:topic name="created"><wb:log>cache only</wb:log></wb:topic>`)
	if _, err := os.Stat(filepath.Join(f.pageDir(), ".board.sqlite")); err != nil {
		t.Fatal(err)
	}
	cacheMigrationMissing(t, filepath.Join(f.root, "ai-docs", "whiteboards"))
	if got := excludeEntries(t, f.root); got != beforeExclude {
		t.Fatalf("mutation registered repo exclusion: %d -> %d", beforeExclude, got)
	}
}

func TestWhiteboardCacheMigrationFaultsLeaveRetryableStaging(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"migrate-crash-before-rename", "migrate-before-rename"} {
		t.Run(stage, func(t *testing.T) {
			f := newParallelWhiteboardFixture(t)
			cacheMigrationLegacy(t, f)
			legacy := legacyWhiteboardBoardDir(f.root, f.replyID())
			before := cacheMigrationTree(t, legacy)
			stores := f.s.sessions.boards
			crash := errors.New("interrupted migration")
			stores.options.Fault = func(at string) error {
				if at == stage {
					return crash
				}
				return nil
			}
			if _, err := f.s.sessions.readWhiteboard(f.key); !errors.Is(err, crash) {
				t.Fatalf("migration fault = %v", err)
			}
			cacheMigrationMissing(t, f.pageDir())
			cacheMigrationUnchanged(t, legacy, before)
			stages, err := filepath.Glob(filepath.Join(stores.boardsRoot(), "."+f.replyID()+".migrate-*"))
			if err != nil {
				t.Fatal(err)
			}
			wantStages := 0
			if stage == "migrate-crash-before-rename" {
				wantStages = 1
			}
			if len(stages) != wantStages {
				t.Fatalf("staging after %s: %v", stage, stages)
			}
			for _, path := range stages {
				ageTreeForTest(t, path, 90*24*time.Hour)
			}
			res := wswhiteboard.SweepArtifacts(stores.boardsRoot(), wswhiteboard.ArtifactGCOptions{Live: map[string]bool{"anotherlive": true}, LiveKnown: true})
			if res.RetiredBoards != 0 || res.Backups != 0 {
				t.Fatalf("staging classified as a board or backup: %+v", res)
			}
			cacheMigrationMissing(t, f.pageDir())
			stores.options.Fault = nil
			cacheMigrationAssertState(t, cacheMigrationRead(t, stores, f.root, f.replyID()))
			stages, err = filepath.Glob(filepath.Join(stores.boardsRoot(), "."+f.replyID()+".migrate-*"))
			if err != nil || len(stages) != 0 {
				t.Fatalf("retry left stale stages: %v err=%v", stages, err)
			}
			cacheMigrationUnchanged(t, legacy, before)
		})
	}
}

func TestWhiteboardCacheMigrationLegacySweepBusyDoesNotCreateFreshBoard(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	cacheMigrationLegacy(t, f)
	stores := f.s.sessions.boards
	legacy := legacyWhiteboardBoardDir(f.root, f.replyID())
	before := cacheMigrationTree(t, legacy)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	var sweepOK bool
	var sweepErr error
	go func() {
		defer close(done)
		sweepOK, sweepErr = stores.trySweepDir(legacy, func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "legacy sweep joined", done)
	})
	wstestutil.WaitSignal(t, "legacy sweep owns admission", entered)
	if _, err := f.s.sessions.readWhiteboard(f.key); !errors.Is(err, errWhiteboardLegacyBusy) {
		t.Fatalf("contended migration must return legacy busy, got %v", err)
	}
	cacheMigrationMissing(t, f.pageDir())
	cacheMigrationUnchanged(t, legacy, before)
	if got := stores.Revision(f.root, f.key); got != 0 {
		t.Fatalf("busy import created fresh board revision %d", got)
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "legacy sweep released", done)
	if !sweepOK || sweepErr != nil {
		t.Fatalf("sweep reservation: %v, %v", sweepOK, sweepErr)
	}
	record, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	cacheMigrationAssertState(t, record.Whiteboard)
	cacheMigrationUnchanged(t, legacy, before)
}

func TestWhiteboardCacheMigrationPinsLegacyDuringCopy(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	cacheMigrationLegacy(t, f)
	stores := f.s.sessions.boards
	legacy := legacyWhiteboardBoardDir(f.root, f.replyID())
	ageTreeForTest(t, legacy, 90*24*time.Hour)
	before := cacheMigrationTree(t, legacy)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	stores.options.Observe = func(stage string) {
		if stage == "migrate-before-rename" {
			close(entered)
			<-release
		}
	}
	var migrationErr error
	var migrated *wswhiteboard.State
	go func() {
		defer close(done)
		migrationErr = stores.useDirectory(stores.boardDirForReplyID(f.replyID()), f.root, "", nil, true, func(slot *whiteboardSlot) error {
			if slot.board != nil {
				migrated = slot.board.State()
			}
			return nil
		})
	}()
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "copy operation joined", done)
	})
	wstestutil.WaitSignal(t, "copy reached publication barrier", entered)
	if !stores.holdsDir(legacy) {
		t.Fatal("copy does not hold legacy admission")
	}
	called := false
	if ok, err := stores.trySweepDir(legacy, func() error { called = true; return nil }); ok || err != nil || called {
		t.Fatalf("legacy sweep admitted during copy: ok=%v called=%v err=%v", ok, called, err)
	}
	// Deliberately call retention with a dead-session census: the admission
	// guard, rather than the session's liveness, must protect this source.
	res := sweepWhiteboardArtifacts(filepath.Dir(legacy), func() (map[string]bool, bool) {
		return map[string]bool{"someotherlive": true}, true
	}, whiteboardSweepGuard{held: stores.holdsDir, exclusive: stores.trySweepDir}, nil, nil)
	if res.RetiredBoards != 0 {
		t.Fatalf("sweep removed in-flight source: %+v", res)
	}
	cacheMigrationMissing(t, f.pageDir())
	cacheMigrationUnchanged(t, legacy, before)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "copy published", done)
	if migrationErr != nil {
		t.Fatal(migrationErr)
	}
	cacheMigrationAssertState(t, migrated)
	cacheMigrationUnchanged(t, legacy, before)
}

func TestWhiteboardCacheMigrationBackgroundGCBothRootsUsesDaemonCensus(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	stores := f.s.sessions.boards
	legacyRoot := filepath.Dir(legacyWhiteboardBoardDir(f.root, f.replyID()))
	roots := []string{stores.boardsRoot(), legacyRoot}
	const old = 90 * 24 * time.Hour
	for _, root := range roots {
		retiredBoardForTest(t, root, "deadboard", old)
		retiredBoardForTest(t, root, f.replyID(), old)
		mustWrite(t, root, "deadboard.bak-1/meta.json", "{}")
		ageTreeForTest(t, filepath.Join(root, "deadboard.bak-1"), old)
		mustWrite(t, root, "unrelated/keep.txt", "keep")
	}
	type scan struct {
		dir   string
		live  map[string]bool
		known bool
		gc    wswhiteboard.ArtifactGCResult
	}
	scanned := make(chan scan, 4)
	guard := whiteboardSweepGuard{held: stores.holdsDir, exclusive: stores.trySweepDir}
	r := &whiteboardRetirement{sweep: func(dir string, live func() (map[string]bool, bool)) {
		ids, known := live()
		sweepRetiredWhiteboardPages(dir, live)
		res := sweepWhiteboardArtifacts(dir, live, guard, nil, nil)
		scanned <- scan{dir: dir, live: ids, known: known, gc: res}
	}}
	// The connection's empty session cache would make liveness unknown and
	// preserve dead boards. Both sweeps must use the owner's cache instead.
	connection := &sessionStore{boards: stores, cacheHome: t.TempDir(), boardRetirement: r}
	connection.retireWhiteboardPages(f.root)
	wstestutil.Wait(t, "cache and legacy retention finished", func() (bool, string) {
		return len(scanned) == 2, "waiting for two completed artifact scans"
	})
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		scan := <-scanned
		if !scan.known || !scan.live[f.replyID()] || scan.gc.RetiredBoards != 1 || scan.gc.Backups != 1 {
			t.Fatalf("wrong liveness/retention result: %+v", scan)
		}
		seen[scan.dir] = true
	}
	for _, root := range roots {
		if !seen[root] {
			t.Fatalf("missing background root %s: %v", root, seen)
		}
		cacheMigrationMissing(t, filepath.Join(root, "deadboard"))
		cacheMigrationMissing(t, filepath.Join(root, "deadboard.bak-1"))
		if _, err := os.Stat(filepath.Join(root, f.replyID(), ".board.sqlite")); err != nil {
			t.Fatalf("live board removed in %s: %v", root, err)
		}
		if got := string(readFileForTest(t, filepath.Join(root, "unrelated", "keep.txt"))); got != "keep" {
			t.Fatal("GC changed unrelated folder")
		}
	}
}

func TestWhiteboardCacheMigrationPreFolderRecordFallback(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	stores := f.s.sessions.boards
	want := &wswhiteboard.State{Seq: 7, Topics: []wswhiteboard.TopicDoc{{Name: "record", Body: "pre-folder session record"}}}
	var reads int
	read := func() (*wswhiteboard.State, error) { reads++; return want, nil }
	open := func() error {
		return stores.useLegacy(f.root, f.key, read, true, func(slot *whiteboardSlot) error {
			if slot.board == nil || slot.board.State().Seq != 7 || slot.board.State().Topics[0].Body != want.Topics[0].Body {
				t.Error("pre-folder legacy record was not imported")
			}
			return nil
		})
	}
	cacheMigrationMissing(t, stores.boardsRoot())
	if err := open(); err != nil {
		t.Fatal(err)
	}
	cacheMigrationMissing(t, filepath.Join(f.root, "ai-docs", "whiteboards"))
	cacheMigrationExpire(t, stores, f.replyID())
	if err := open(); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("legacy record reads = %d, want one import", reads)
	}
	if _, err := os.Stat(filepath.Join(f.pageDir(), ".board.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestWhiteboardCacheMigrationUnmigratedFolderStore(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.s.sessions.boardRetirement = &whiteboardRetirement{sweep: func(string, func() (map[string]bool, bool)) {}}
	legacyDir := legacyWhiteboardBoardDir(f.root, f.replyID())
	folder := wswhiteboard.FolderStore{Dir: legacyDir}
	if err := folder.Update(nil, func(s *wswhiteboard.State) error {
		s.Seq = 5
		s.Topics = []wswhiteboard.TopicDoc{{Name: "folder", Body: "unmigrated folder authority"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cacheMigrationMissing(t, filepath.Join(legacyDir, ".board.sqlite"))
	before := cacheMigrationTree(t, legacyDir)
	record, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil || record.Whiteboard == nil || record.Whiteboard.Seq != 5 || len(record.Whiteboard.Topics) != 1 || record.Whiteboard.Topics[0].Body != "unmigrated folder authority" {
		t.Fatalf("folder migration: %+v, %v", record.Whiteboard, err)
	}
	cacheMigrationUnchanged(t, legacyDir, before)
	cacheMigrationMissing(t, filepath.Join(legacyDir, ".board.sqlite"))
	if _, err := os.Stat(filepath.Join(f.pageDir(), ".board.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestWhiteboardCacheMigrationExistingDirectoryNeverFallsBackToLegacy(t *testing.T) {
	t.Parallel()
	for _, corrupt := range []bool{false, true} {
		name := "empty-cache-directory"
		if corrupt {
			name = "corrupt-cache-db"
		}
		t.Run(name, func(t *testing.T) {
			f := newParallelWhiteboardFixture(t)
			cacheMigrationLegacy(t, f)
			legacyDir := legacyWhiteboardBoardDir(f.root, f.replyID())
			before := cacheMigrationTree(t, legacyDir)
			if err := os.MkdirAll(f.pageDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if corrupt {
				mustWrite(t, f.pageDir(), ".board.sqlite", "broken cache must not be replaced by legacy")
			}
			var stats int
			stores := f.s.sessions.boards
			stores.options.Observe = func(stage string) {
				if stage == "migrate-legacy-stat" {
					stats++
				}
			}
			var hasBoard bool
			err := stores.useDirectory(f.pageDir(), f.root, "", nil, true, func(slot *whiteboardSlot) error {
				hasBoard = slot.board != nil
				return nil
			})
			if hasBoard || corrupt && err == nil || !corrupt && err != nil || stats != 0 {
				t.Fatalf("existing cache fell back: board=%v corrupt=%v err=%v legacyStats=%d", hasBoard, corrupt, err, stats)
			}
			cacheMigrationUnchanged(t, legacyDir, before)
			if corrupt {
				if got := string(readFileForTest(t, filepath.Join(f.pageDir(), ".board.sqlite"))); got != "broken cache must not be replaced by legacy" {
					t.Fatal("corrupt cache was overwritten")
				}
			} else {
				cacheMigrationMissing(t, filepath.Join(f.pageDir(), ".board.sqlite"))
			}
		})
	}
}

func TestWhiteboardCacheMigrationRetiredLegacyCannotResurrect(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	legacy, _ := cacheMigrationLegacy(t, f)
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	const retiredID = "retireddead"
	retired := legacyWhiteboardBoardDir(f.root, retiredID)
	if err := os.Rename(legacyWhiteboardBoardDir(f.root, f.replyID()), retired); err != nil {
		t.Fatal(err)
	}
	before := cacheMigrationTree(t, retired)
	stores := f.s.sessions.boards
	live, known := liveReplyIDsInCache(stores.cacheRoot())
	if !known || !live[f.replyID()] || live[retiredID] {
		t.Fatalf("retired fixture has no reliable daemon census: %v known=%v", live, known)
	}
	var stats atomic.Int32
	stores.options.Observe = func(stage string) {
		if stage == "migrate-legacy-stat" {
			stats.Add(1)
		}
	}
	reg := wsdashboard.Registration{Project: f.root, ReplyID: retiredID}
	if _, found, err := NewDashboardSessionSource(stores).BoardArchive(reg); err != nil || found {
		t.Fatalf("retired archive resurrected: found=%v err=%v", found, err)
	}
	if state := cacheMigrationRead(t, stores, f.root, retiredID); state != nil {
		t.Fatalf("direct directory open resurrected retired legacy: %+v", state)
	}
	if stats.Load() != 0 {
		t.Fatal("retired-session admission reached legacy stat")
	}
	cacheMigrationMissing(t, stores.boardDirForReplyID(retiredID))
	cacheMigrationUnchanged(t, retired, before)
}

func TestWhiteboardCacheMigrationRetiredLegacyEmptyCensusCannotResurrect(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	legacy, _ := cacheMigrationLegacy(t, f)
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	retiredID := f.replyID()
	legacyDir := legacyWhiteboardBoardDir(f.root, retiredID)
	before := cacheMigrationTree(t, legacyDir)
	stores := f.s.sessions.boards
	// Retire the last remaining session key while keeping the empty sessions/
	// store directory intact: GC still treats empty liveness as unknown, while
	// legacy migration must refuse to resurrect the retired board.
	sessionsDir := filepath.Join(stores.cacheRoot(), sessionsDirName)
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(sessionsDir, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if live, known := liveReplyIDsInCache(stores.cacheRoot()); known || live != nil {
		t.Fatalf("empty census must stay unknown for GC: %v known=%v", live, known)
	}
	if live, listed := listLiveReplyIDsInCache(stores.cacheRoot()); !listed || len(live) != 0 {
		t.Fatalf("empty census enumeration = %v listed=%v, want empty+true", live, listed)
	}
	var stats atomic.Int32
	stores.options.Observe = func(stage string) {
		if stage == "migrate-legacy-stat" {
			stats.Add(1)
		}
	}
	reg := wsdashboard.Registration{Project: f.root, ReplyID: retiredID}
	if _, found, err := NewDashboardSessionSource(stores).BoardArchive(reg); err != nil || found {
		t.Fatalf("empty-census archive resurrected: found=%v err=%v", found, err)
	}
	if state := cacheMigrationRead(t, stores, f.root, retiredID); state != nil {
		t.Fatalf("empty-census direct open resurrected retired legacy: %+v", state)
	}
	if stats.Load() != 0 {
		t.Fatal("empty-census retired admission reached legacy stat")
	}
	cacheMigrationMissing(t, stores.boardDirForReplyID(retiredID))
	cacheMigrationUnchanged(t, legacyDir, before)
}
