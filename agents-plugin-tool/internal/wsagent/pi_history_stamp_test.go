package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type retiredPiStampFixture struct {
	dir, session, archive string
	rec                   Record
	now                   time.Time
	store                 *wsmeta.Store
}

func newRetiredPiStampFixture(t *testing.T) *retiredPiStampFixture {
	t.Helper()
	dir := t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	f := &retiredPiStampFixture{dir: dir, store: store, now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	f.rec = Record{ReplyID: "pistamped", Backend: BackendPi, Lead: true, Root: dir, ClosedAt: "2026-01-01T00:00:00Z"}
	f.session = wsdashboard.SessionDir(dir, f.rec.ReplyID)
	f.archive = filepath.Join(dir, retiredPiHistoryDir, f.rec.ReplyID)
	if err := os.MkdirAll(filepath.Join(f.session, "pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"registration.json": `{"label":"old"}`, wslive.SnapshotName: `{"status":"old"}`, retiredPiSessionFile: "{\"type\":\"session\"}\n"} {
		if err := os.WriteFile(filepath.Join(f.session, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := wslive.AppendRing(wslive.RingDir(f.session), []wslive.RingEntry{{Kind: "reply", Text: "initial"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(f.rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutRecord(context.Background(), f.rec.ReplyID, "", raw); err != nil {
		t.Fatal(err)
	}
	f.ageSources(t, f.now.Add(-3*time.Second))
	return f
}

func (f *retiredPiStampFixture) ageSources(t *testing.T, at time.Time) {
	t.Helper()
	if err := filepath.WalkDir(f.session, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		return os.Chtimes(path, at, at)
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *retiredPiStampFixture) runner(t *testing.T) *Runner {
	t.Helper()
	snap, err := f.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: f.dir, Now: func() time.Time { return f.now }})
	r.SetMeta(f.store, snap)
	t.Cleanup(r.Close)
	return r
}

func retiredPiIODelta(before map[string]int64) map[string]int64 {
	after := wsstate.FileIOCounters()
	for key, value := range before {
		after[key] -= value
	}
	return after
}

func retiredPiArchiveReadOps(delta map[string]int64) int64 {
	var total int64
	for key, value := range delta {
		if strings.Contains(key, "wsagent/pi_history_archive.go:") {
			total += value
		}
	}
	return total
}

func TestRetiredPiStampRestartSkipsArchiveIO(t *testing.T) {
	f := newRetiredPiStampFixture(t)
	first := f.runner(t)
	if err := first.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if !first.piArchiveStamps[f.rec.ReplyID].PiHardlinked {
		t.Skip("fixture filesystem does not support hard links")
	}
	first.Close()
	next := f.runner(t)
	before := wsstate.FileIOCounters()
	next.restoreRetiredPiHistory()
	restore := retiredPiIODelta(before)
	if restore["file_io_read_dir"] != 2 || restore["file_io_stat"] != 0 || restore["file_io_lstat"] != 0 || restore["file_io_read_file"] != 0 {
		t.Fatalf("restore should list archive and sessions once: %+v", restore)
	}
	if !next.piCompleteArchives[f.rec.ReplyID] {
		t.Fatal("complete archive not verified")
	}
	before = wsstate.FileIOCounters()
	if err := next.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	hot := retiredPiIODelta(before)
	if retiredPiArchiveReadOps(hot) != 0 || hot["file_io_read_file"] != 0 {
		t.Fatalf("fast path touched archive/read bytes: %+v", hot)
	}
	// Same archive and sources, with the cache removed, exercises the cold compare.
	next.piArchiveStamps = map[string]wsmeta.RetiredPiArchiveStamp{}
	before = wsstate.FileIOCounters()
	if err := next.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	cold := retiredPiIODelta(before)
	if cold["file_io_total"] <= hot["file_io_total"] || retiredPiArchiveReadOps(cold) == 0 {
		t.Fatalf("no measured reduction: hot=%+v cold=%+v", hot, cold)
	}
	t.Logf("unchanged archive verification wrapper ops: unstamped=%d stamped=%d; restore=%d (two ReadDir, zero Stat)", cold["file_io_total"], hot["file_io_total"], restore["file_io_total"])
}

func TestRetiredPiStampFallsBack(t *testing.T) {
	for _, mode := range []string{"jsonl append", "jsonl replacement", "jsonl same stat replacement", "snapshot append", "ring append", "ring segment", "racy same size", "missing archive", "staged only", "holder", "unclosed", "copied jsonl", "record changed"} {
		t.Run(mode, func(t *testing.T) {
			f := newRetiredPiStampFixture(t)
			first := f.runner(t)
			if err := first.archiveRetiredPiHistory(f.rec); err != nil {
				t.Fatal(err)
			}
			first.Close()
			rec := f.rec
			var wantFile string
			var wantBytes []byte
			switch mode {
			case "jsonl append", "snapshot append":
				name := retiredPiSessionFile
				if mode == "snapshot append" {
					name = wslive.SnapshotName
				}
				path := filepath.Join(f.session, name)
				file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteString("extra\n")
				closeErr := file.Close()
				if err != nil || closeErr != nil {
					t.Fatalf("append: %v / %v", err, closeErr)
				}
				wantFile, wantBytes = name, []byte("extra")
			case "jsonl replacement":
				path := filepath.Join(f.session, retiredPiSessionFile)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				wantFile, wantBytes = retiredPiSessionFile, []byte("replacement Pi session with different bytes\n")
				if err := os.WriteFile(path, wantBytes, 0o600); err != nil {
					t.Fatal(err)
				}
			case "jsonl same stat replacement":
				path := filepath.Join(f.session, retiredPiSessionFile)
				old, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				wantFile, wantBytes = retiredPiSessionFile, []byte(strings.Replace(string(old), "session", "replace", 1))
				if len(wantBytes) != len(old) {
					t.Fatal("fixture changed size")
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, wantBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "ring append":
				if err := wslive.AppendRing(wslive.RingDir(f.session), []wslive.RingEntry{{Kind: "reply", Text: "rollback append"}}); err != nil {
					t.Fatal(err)
				}
			case "ring segment":
				path := filepath.Join(wslive.RingDir(f.session), "seg-0000000000000002.jsonl")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			case "racy same size":
				// Matching stat data with different bytes must still force a full
				// comparison when verification is within the two-second window.
				at := f.now.Add(-time.Second)
				f.ageSources(t, at)
				first = f.runner(t)
				if err := first.archiveRetiredPiHistory(f.rec); err != nil {
					t.Fatal(err)
				}
				first.Close()
				wantFile, wantBytes = "registration.json", []byte(`{"label":"new"}`)
				path := filepath.Join(f.session, wantFile)
				if err := os.WriteFile(path, wantBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			case "missing archive", "staged only":
				if err := os.RemoveAll(f.archive); err != nil {
					t.Fatal(err)
				}
				if mode == "staged only" {
					if err := os.Mkdir(f.archive+stagedPiHistorySuffix, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			case "holder":
				rec.HolderID = "surviving-holder"
			case "unclosed":
				rec.ClosedAt = ""
			case "record changed":
				rec.Label = "new label"
			case "copied jsonl":
				// Copies cannot rely on hard-link propagation even with matching stats.
				stamp := first.piArchiveStamps[f.rec.ReplyID]
				stamp.PiHardlinked = false
				if err := f.store.PutRetiredPiArchive(context.Background(), stamp); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "holder" || mode == "unclosed" {
				// Match even the changed record digest: only the eligibility guard may
				// prevent the fast path, rather than an incidental record hash mismatch.
				normalized := rec
				normalized.SchemaVersion = recordSchemaVersion
				raw, err := json.MarshalIndent(normalized, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				stamp := first.piArchiveStamps[f.rec.ReplyID]
				stamp.RecordSHA256 = fmt.Sprintf("%x", sha256.Sum256(append(raw, byte(10))))
				if err := f.store.PutRetiredPiArchive(context.Background(), stamp); err != nil {
					t.Fatal(err)
				}
			}
			next := f.runner(t)
			next.restoreRetiredPiHistory()
			if mode == "missing archive" || mode == "staged only" {
				if next.piCompleteArchives[f.rec.ReplyID] {
					t.Fatal("remnant marked as complete")
				}
			}
			before := wsstate.FileIOCounters()
			if err := next.archiveRetiredPiHistory(rec); err != nil {
				t.Fatal(err)
			}
			delta := retiredPiIODelta(before)
			if retiredPiArchiveReadOps(delta) == 0 {
				t.Fatalf("%s used fast path: %+v", mode, delta)
			}
			if !next.piCompleteArchives[f.rec.ReplyID] {
				t.Fatal("successful archive not marked complete")
			}
			if _, err := os.Stat(recordPath(f.archive)); err != nil {
				t.Fatalf("archive not restored: %v", err)
			}
			if wantFile != "" {
				saved, err := os.ReadFile(filepath.Join(f.archive, wantFile))
				if err != nil || !strings.Contains(string(saved), string(wantBytes)) {
					t.Fatalf("archive %s = %q, want %q, %v", wantFile, saved, wantBytes, err)
				}
			}
			if mode == "ring append" {
				entries, err := wslive.ReadRing(wslive.RingDir(f.archive))
				if err != nil || len(entries) != 2 || entries[1].Text != "rollback append" {
					t.Fatalf("archive ring = %+v, %v", entries, err)
				}
			}
		})
	}
}

func TestRetiredPiStampCleanBoundary(t *testing.T) {
	const verified = int64(10 * time.Second)
	for _, age := range []time.Duration{time.Second, 2*time.Second - time.Nanosecond, 2 * time.Second, 3 * time.Second, -time.Second} {
		for _, kind := range []string{"registration", "snapshot", "pi", "ring"} {
			stamp := wsmeta.RetiredPiArchiveStamp{VerifiedAt: verified}
			mtime := verified - int64(age)
			switch kind {
			case "registration":
				stamp.RegistrationPresent, stamp.RegistrationMtime = true, mtime
			case "snapshot":
				stamp.SnapshotPresent, stamp.SnapshotMtime = true, mtime
			case "pi":
				stamp.PiPresent, stamp.PiMtime = true, mtime
			case "ring":
				stamp.RingLatestName, stamp.RingLatestMtime = "segment", mtime
			}
			if got := retiredPiStampClean(stamp); got != (age >= 2*time.Second) {
				t.Errorf("%s age %s: clean=%t", kind, age, got)
			}
		}
	}
}

func TestRetiredPiStampPurgeClearsCache(t *testing.T) {
	f := newRetiredPiStampFixture(t)
	r := f.runner(t)
	if err := r.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if err := r.PrepareWorktreeHistoryPurge(f.dir, map[string]bool{f.rec.ReplyID: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.session); err != nil {
		t.Fatal(err)
	}
	r.CompleteWorktreeHistoryPurge(f.dir)
	stamps, err := f.store.RetiredPiArchives(context.Background())
	if err != nil || len(stamps) != 0 || len(r.piArchiveStamps) != 0 || len(r.piCompleteArchives) != 0 {
		t.Fatalf("purge caches = %+v / %+v / %+v, %v", stamps, r.piArchiveStamps, r.piCompleteArchives, err)
	}
}

func TestRetiredPiStampRecoveryFailureIsNotComplete(t *testing.T) {
	f := newRetiredPiStampFixture(t)
	r := f.runner(t)
	if err := r.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.archive, f.archive+previousPiHistorySuffix); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.archive, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := f.runner(t)
	next.restoreRetiredPiHistory()
	if next.piCompleteArchives[f.rec.ReplyID] {
		t.Fatal("failed recovery marked as complete")
	}
	if !next.piArchiveIDs[f.rec.ReplyID] {
		t.Fatal("failed archive lost purge membership")
	}
}

func TestRetiredPiStampSegmentAppend(t *testing.T) {
	f := newRetiredPiStampFixture(t)
	ring := wslive.RingDir(f.session)
	if err := os.RemoveAll(ring); err != nil {
		t.Fatal(err)
	}
	appendSegment := func(text string) {
		t.Helper()
		unpin := wslive.PinRing(ring)
		if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: "reply", Text: text}}); err != nil {
			_ = unpin()
			t.Fatal(err)
		}
		if err := unpin(); err != nil {
			t.Fatal(err)
		}
	}
	appendSegment("initial segment")
	f.ageSources(t, f.now.Add(-3*time.Second))
	r := f.runner(t)
	if err := r.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if r.piArchiveStamps[f.rec.ReplyID].RingSegmentCount != 1 {
		t.Fatal("segment stamp missing")
	}
	next := f.runner(t)
	next.restoreRetiredPiHistory()
	before := wsstate.FileIOCounters()
	if err := next.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if delta := retiredPiIODelta(before); retiredPiArchiveReadOps(delta) != 0 {
		t.Fatalf("unchanged segment did not skip archive: %+v", delta)
	}
	appendSegment("appended segment")
	before = wsstate.FileIOCounters()
	if err := next.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	if delta := retiredPiIODelta(before); retiredPiArchiveReadOps(delta) == 0 {
		t.Fatalf("segment append used fast path: %+v", delta)
	}
	saved, err := wslive.ReadRing(wslive.RingDir(f.archive))
	if err != nil || len(saved) != 2 || saved[1].Text != "appended segment" {
		t.Fatalf("archived segment = %+v, %v", saved, err)
	}
	// A rollback writer adds legacy entries beside segments. Keep full
	// verification even when later legacy retention leaves the same count.
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: "reply", Text: "legacy rollback"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := retiredPiSourceFingerprint(f.session); err == nil {
		t.Fatal("mixed independently writable ring formats accepted by one latest-file stamp")
	}
	if err := next.archiveRetiredPiHistory(f.rec); err != nil {
		t.Fatal(err)
	}
	saved, err = wslive.ReadRing(wslive.RingDir(f.archive))
	if err != nil || len(saved) != 3 || saved[2].Text != "legacy rollback" {
		t.Fatalf("archived rollback = %+v, %v", saved, err)
	}
}
