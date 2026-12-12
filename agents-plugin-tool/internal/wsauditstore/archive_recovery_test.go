package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func archiveRestoreRaw(t *testing.T, s *Store, seg retainedSegment, raw []byte) {
	t.Helper()
	path := filepath.Join(s.opts.Root, seg.id.dir, segmentName(seg.id.seq))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	at := seg.sealTime()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveStartupReconcilesInterruptedUnlink(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	archiveRestoreRaw(t, s, first, raw) // crash after rename, before RAW unlink
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, nil)
	seg := archiveEntry(t, reopened, first.id)
	if seg.raw || !bytes.Equal(archiveBody(t, reopened, seg), raw) {
		t.Fatalf("duplicate not reconciled: %+v", seg)
	}
	if _, err := os.Stat(filepath.Join(root, "sess", segmentName(1))); !os.IsNotExist(err) {
		t.Fatalf("interrupted RAW unlink not completed: %v", err)
	}
	windowWriter(t, reopened, func() error {
		if reopened.total != reopened.sessions["sess"].bytes+seg.archiveSize {
			return fmt.Errorf("dual copy counted after unlink: %d", reopened.total)
		}
		return nil
	})
}

func TestArchiveStartupCorruptionKeepsGoodRaw(t *testing.T) {
	tests := []struct {
		name     string
		truncate int
		size     int
		valid    bool
	}{
		{name: "bad-header"},
		{name: "valid-short-final-chunk", size: (32 << 10) + 17, valid: true},
		{name: "valid-exact-buffer-multiple", size: 2 * (32 << 10), valid: true},
	}
	for missing := 1; missing <= 8; missing++ {
		tests = append(tests, struct {
			name     string
			truncate int
			size     int
			valid    bool
		}{name: fmt.Sprintf("missing-trailer-%d", missing), truncate: missing})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, first, raw := archiveSeed(t, nil)
			archiveFreeze(t, s, first.id)
			seg := archiveEntry(t, s, first.id)
			if tc.size > 0 {
				// Blank JSONL lines preserve the ring while setting an exact size.
				raw = append(raw, bytes.Repeat([]byte("\n"), tc.size-len(raw))...)
			}
			archiveRestoreRaw(t, s, first, raw)
			var compressed bytes.Buffer
			gz := gzip.NewWriter(&compressed)
			if _, err := gz.Write(raw); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			body := compressed.Bytes()
			if tc.truncate > 0 {
				body = body[:len(body)-tc.truncate]
				reader, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := io.ReadAll(reader)
				if err != io.ErrUnexpectedEOF || !bytes.Equal(decoded, raw) {
					t.Fatalf("fixture must decode all RAW with truncated trailer: %v", err)
				}
				if err := reader.Close(); err != nil {
					t.Fatal(err)
				}
			} else if !tc.valid {
				body = []byte("corrupt gzip")
			}
			path := filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName)
			if err := os.WriteFile(path, body, 0o600); err != nil {
				t.Fatal(err)
			}
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, log := openTest(t, root, nil)
			seg = archiveEntry(t, reopened, first.id)
			actual, err := os.ReadFile(filepath.Join(root, "sess", segmentName(1)))
			if tc.valid {
				if seg.raw || !os.IsNotExist(err) || !bytes.Equal(archiveBody(t, reopened, seg), raw) {
					t.Fatalf("valid gzip not reconciled: %+v err=%v log=%s", seg, err, log.String())
				}
			} else {
				if !seg.raw || !strings.Contains(log.String(), "RAW kept") {
					t.Fatalf("corrupt gzip removed RAW: %+v log=%s", seg, log.String())
				}
				if err != nil || !bytes.Equal(actual, raw) {
					t.Fatalf("good RAW changed: %v", err)
				}
			}
		})
	}
}

func TestArchiveReconciliationCloseFailureKeepsGoodRaw(t *testing.T) {
	for _, target := range []string{"archive", "RAW"} {
		t.Run(target, func(t *testing.T) {
			s, first, raw := archiveSeed(t, nil)
			archiveFreeze(t, s, first.id)
			seg := archiveEntry(t, s, first.id)
			archiveRestoreRaw(t, s, first, raw)
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, log := openTest(t, root, func(o *Options) {
				o.DeferFirstSweep = true
				o.IdleCheckInterval = -1
			})
			rawPath := filepath.Join(root, "sess", segmentName(1))
			faultPath := rawPath
			if target == "archive" {
				faultPath = filepath.Join(reopened.opts.ArchiveRoot, "sess", seg.archiveName)
			}
			originalClose := closeFile
			// Mutate and restore the seam on the writer after inventory has joined;
			// no background sweeps or idle unloads can race with this fixture.
			t.Cleanup(func() {
				windowWriter(t, reopened, func() error { closeFile = originalClose; return nil })
			})
			fault := errors.New("injected " + target + " close failure")
			windowWriter(t, reopened, func() error {
				closeFile = func(f *os.File) error {
					err := originalClose(f)
					if f.Name() == faultPath {
						return errors.Join(err, fault)
					}
					return err
				}
				defer func() { closeFile = originalClose }()
				// Prove this is the verifier's close error, independent of guards.
				if err := reopened.verifyArchive(seg, rawPath); !errors.Is(err, fault) {
					return fmt.Errorf("close failure not returned: %v", err)
				}
				reopened.retentionStarted = true
				reopened.reconcileArchives()
				return nil
			})
			if !archiveEntry(t, reopened, first.id).raw || !strings.Contains(log.String(), fault.Error()) || !strings.Contains(log.String(), "RAW kept") {
				t.Fatalf("close failure not rejected: %s", log.String())
			}
			actual, err := os.ReadFile(rawPath)
			if err != nil || !bytes.Equal(actual, raw) {
				t.Fatalf("good RAW changed: %v", err)
			}
		})
	}
}

func TestArchiveStartupDefersUnlinkUntilRegistrySweep(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	archiveRestoreRaw(t, s, first, raw)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.DeferFirstSweep = true })
	if !archiveEntry(t, reopened, first.id).raw {
		t.Fatal("duplicate unlinked before registry startup")
	}
	if err := reopened.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if archiveEntry(t, reopened, first.id).raw {
		t.Fatal("duplicate not unlinked after registry startup")
	}
}

func TestArchiveInventorySkipsBodiesAndCleansOnlyOwnedTemps(t *testing.T) {
	root := tempRoot(t)
	archive := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-archive")
	dir := filepath.Join(archive, "cold")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := segmentIdentity{"cold", 1, time.Now().UnixNano()}
	name := archiveName(id, strings.Repeat("b", 32))
	path := filepath.Join(dir, name)
	// A sparse, deliberately invalid gzip proves scan memory/I/O depends on
	// filenames and sizes rather than decoded (or compressed) body volume.
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	temp := archiveTempPrefix + strings.Repeat("a", 32) + ".tmp"
	for _, name := range []string{temp, "keep.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := wsstate.FileIOCounters()
	s, _ := openTest(t, root, func(o *Options) { o.DeferFirstSweep = true })
	after := wsstate.FileIOCounters()
	if n := after["file_io_open_file"] - before["file_io_open_file"]; n != 0 {
		t.Fatalf("inventory opened %d archive bodies", n)
	}
	if n := after["file_io_read_file_once"] - before["file_io_read_file_once"]; n != 0 {
		t.Fatalf("inventory read %d bodies", n)
	}
	entries, _ := s.segments.snapshot("cold")
	if len(entries) != 1 || entries[0].rawSize != -1 || entries[0].archiveSize != 1<<30 {
		t.Fatalf("metadata=%+v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, temp)); !os.IsNotExist(err) {
		t.Fatalf("temp survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.tmp")); err != nil {
		t.Fatalf("foreign temp removed: %v", err)
	}
	windowWriter(t, s, func() error {
		if s.sessions["cold"] == nil || s.total != 1<<30 {
			return fmt.Errorf("archive-only discovery/accounting: total=%d", s.total)
		}
		return nil
	})
	if err := s.DeleteSession(context.Background(), "cold"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("explicit deletion left archive: %v", err)
	}
}

func TestArchiveRenameCollisionNeverOverwrites(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	seg := archiveEntry(t, s, first.id)
	path := filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	archiveRestoreRaw(t, s, first, raw)
	windowWriter(t, s, func() error {
		old := archiveUnique
		defer func() { archiveUnique = old }()
		archiveUnique = func() (string, error) { return archivePattern.FindStringSubmatch(seg.archiveName)[3], nil }
		before := s.total
		if _, _, err := s.writeArchive(first, filepath.Join(s.opts.Root, "sess", segmentName(1))); err == nil {
			return fmt.Errorf("existing final name was replaced")
		}
		if s.total != before {
			return fmt.Errorf("collision cleanup changed total: %d -> %d", before, s.total)
		}
		return nil
	})
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, original) {
		t.Fatalf("collision overwrote archive: %v", err)
	}
}

// baselineOldEvents mirrors a4bdc88c3 ring_recover.go listSegments/recover:
// recognize only seg-%016d.jsonl and replay unchanged schema-1 event lines.
// It deliberately does not use archive metadata or decode gzip.
func baselineOldEvents(t *testing.T, dir string) []wsaudit.Envelope {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var events []wsaudit.Envelope
	for _, file := range files {
		if !segmentPattern.MatchString(file.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range bytes.Split(raw, []byte{'\n'}) {
			var ln line
			if json.Unmarshal(record, &ln) == nil && ln.T == lineEvent && ln.Event != nil {
				events = append(events, *ln.Event)
			}
		}
	}
	return events
}

func TestArchiveDowngradeRawTrimSweepAndSequenceReuse(t *testing.T) {
	for _, dormant := range []bool{false, true} {
		t.Run(fmt.Sprintf("dormant=%v", dormant), func(t *testing.T) {
			var s *Store
			var first retainedSegment
			var original []byte
			if !dormant {
				s, first, original = archiveSeed(t, nil)
				archiveFreeze(t, s, first.id)
			} else {
				clock := &fakeClock{now: time.Now().Add(time.Hour)}
				s, _ = openTest(t, tempRoot(t), dormantOptions(clock))
				dormantPressure(t, s)
				retentionPayload(t, s, "sess", 1, false)
				dormantFinalize(t, s, "sess", 1)
				clock.Advance(dormancyGrace)
				s.MarkRunnersKnown()
				retentionRun(t, s)
				entries, _ := s.segments.snapshot("sess")
				for _, seg := range entries {
					if seg.archiveName != "" {
						first = seg
					}
				}
				if first.id.seq != 1 || first.raw {
					t.Fatal("dormant path did not freeze data")
				}
				original = archiveBody(t, s, first)
			}
			root, archive := s.opts.Root, s.opts.ArchiveRoot
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "sess")
			wantOld := 1
			if dormant {
				wantOld = 0
			}
			if old := baselineOldEvents(t, dir); len(old) != wantOld || (len(old) > 0 && old[0].Kind != wsaudit.KindCompaction) {
				t.Fatalf("old RAW reader=%+v", old)
			}
			if dormant {
				current, _ := openTest(t, root, nil)
				loaded(t, current, "sess")
				rec := current.Recover("sess", "holder:1")
				page, err := current.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10, MaxBytes: mib})
				if err != nil || len(page.Events) != 1 || rec.MaxSeq != 1 || rec.Boundary != 1 {
					t.Fatalf("new reader display/recovery: %+v %+v %v", page, rec, err)
				}
				if err := current.Close(); err != nil {
					t.Fatal(err)
				}
			}
			// Base ring_write.go dropOldest/trimTo delete recognized RAW names only.
			// Recreate an older RAW segment to exercise that exact os.Remove action.
			archiveRestoreRaw(t, s, first, original)
			if err := os.Remove(filepath.Join(dir, segmentName(1))); err != nil {
				t.Fatal(err)
			}
			// Base store_evict.go sweep -> removeRing(info,true) -> forgetRing does
			// removeAll(<Root>/<dir>), including every unrecognized file in that dir.
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			reopened, _ := openTest(t, root, nil)
			if got := archiveEntry(t, reopened, first.id); got.raw || !bytes.Equal(archiveBody(t, reopened, got), original) {
				t.Fatal("downgrade lost frozen bytes")
			}
			windowWriter(t, reopened, func() error {
				if reopened.sessions["sess"] == nil {
					return fmt.Errorf("archive-only session undiscoverable")
				}
				return nil
			})
			// No old archive ledger may seed a newly recreated RAW generation.
			if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
				t.Fatal(err)
			}
			if rec := reopened.Recover("sess", "holder:1"); rec.MaxSeq != 0 || rec.Boundary != 0 {
				t.Fatalf("old generation ledger leaked: %+v", rec)
			}
			newClock := &fakeClock{now: first.sealTime().Add(time.Hour)}
			windowWriter(t, reopened, func() error { reopened.opts.Now = newClock.Now; return nil })
			event := sourced("sess", 1, wsaudit.KindToolResult)
			event.Out = "new generation body"
			mustAppend(t, reopened, event)
			mustAppend(t, reopened, sourced("sess", 2, wsaudit.KindCompaction))
			flush(t, reopened)
			entries, _ := reopened.segments.snapshot("sess")
			var current retainedSegment
			for _, seg := range entries {
				if seg.raw && seg.id.seq == 1 {
					current = seg
				}
			}
			if current.id.seal == first.id.seal || current.id.dir == "" {
				t.Fatalf("sequence reset reused generation: %+v", entries)
			}
			archiveFreeze(t, reopened, current.id)
			entries, _ = reopened.segments.snapshot("sess")
			var archives int
			for _, seg := range entries {
				if seg.archiveName != "" {
					archives++
				}
			}
			if archives != 2 || !bytes.Equal(archiveBody(t, reopened, archiveEntry(t, reopened, first.id)), original) {
				t.Fatalf("generation collision: %+v", entries)
			}
			if got := archiveEntry(t, reopened, current.id); !bytes.Contains(archiveBody(t, reopened, got), []byte("new generation body")) {
				t.Fatal("new generation body missing")
			}
			if err := reopened.DeleteSession(context.Background(), "sess"); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{dir, filepath.Join(archive, "sess")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("explicit delete left %s: %v", path, err)
				}
			}
		})
	}
}
