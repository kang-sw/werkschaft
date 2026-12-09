package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func incompressiblePayload(seed uint64, size int) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ "
	out := make([]byte, size)
	x := seed*0x9e3779b97f4a7c15 + 0xbf58476d1ce4e5b9
	for i := range out {
		x ^= x >> 30
		x *= 0xbf58476d1ce4e5b9
		x ^= x >> 27
		x *= 0x94d049bb133111eb
		x ^= x >> 31
		out[i] = alphabet[x%uint64(len(alphabet))]
	}
	return string(out)
}

func archiveSeedLarge(t *testing.T, events int, payloadBytes int) (*Store, retainedSegment, []byte) {
	t.Helper()
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
	})
	var seq uint64
	for i := 0; i < events; i++ {
		seq++
		it := sourced("sess", seq, wsaudit.KindToolResult)
		it.Out = incompressiblePayload(seq, payloadBytes)
		mustAppend(t, s, it)
	}
	if err := s.Finalize(context.Background(), "sess", "holder:1", seq); err != nil {
		t.Fatal(err)
	}
	seq++
	mustAppend(t, s, sourced("sess", seq, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	var first retainedSegment
	for _, seg := range entries {
		if seg.id.seq == 1 {
			first = seg
		}
	}
	if !first.sealed || !first.raw || first.id.seal == 0 {
		t.Fatalf("no sealed first segment: %+v", entries)
	}
	raw, err := os.ReadFile(filepath.Join(s.opts.Root, "sess", segmentName(1)))
	if err != nil {
		t.Fatal(err)
	}
	return s, first, raw
}

func TestArchiveWriteBufferBoundedWritesAndExactAccounting(t *testing.T) {
	cases := []struct {
		name         string
		events       int
		payloadBytes int
		wantMulti    bool
	}{
		{name: "small-single-flush", events: 1, payloadBytes: 64, wantMulti: false},
		{name: "large-multi-chunk", events: 16, payloadBytes: 64 << 10, wantMulti: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				s     *Store
				first retainedSegment
				raw   []byte
			)
			if tc.wantMulti {
				s, first, raw = archiveSeedLarge(t, tc.events, tc.payloadBytes)
			} else {
				s, first, raw = archiveSeed(t, nil)
			}
			var chunkSizes []int
			var otherWrites int
			windowWriter(t, s, func() error {
				oldWrite := writeFile
				defer func() { writeFile = oldWrite }()
				writeFile = func(f *os.File, b []byte) (int, error) {
					if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
						chunkSizes = append(chunkSizes, len(b))
					} else {
						otherWrites++
					}
					return oldWrite(f, b)
				}
				before := wsstate.FileIOCounters()
				if err := s.freezeSegment(first.id); err != nil {
					return err
				}
				after := wsstate.FileIOCounters()
				if otherWrites != 1 {
					return fmt.Errorf("non-archive writes=%d want 1 (freeze checkpoint)", otherWrites)
				}
				writeDelta := after["file_io_write"] - before["file_io_write"]
				if writeDelta != int64(len(chunkSizes)+otherWrites) {
					return fmt.Errorf("file_io_write delta=%d != archive(%d)+checkpoint(%d)", writeDelta, len(chunkSizes), otherWrites)
				}
				return nil
			})

			seg := archiveEntry(t, s, first.id)
			st, err := os.Stat(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName))
			if err != nil {
				t.Fatal(err)
			}
			var sum int64
			for i, n := range chunkSizes {
				if n <= 0 || n > archiveWriteBufferBytes {
					t.Fatalf("chunk[%d] size=%d outside (0, %d]", i, n, archiveWriteBufferBytes)
				}
				if i < len(chunkSizes)-1 && n != archiveWriteBufferBytes {
					t.Fatalf("non-final chunk[%d] size=%d want full %d", i, n, archiveWriteBufferBytes)
				}
				sum += int64(n)
			}
			wantWrites := int((st.Size() + archiveWriteBufferBytes - 1) / archiveWriteBufferBytes)
			if len(chunkSizes) != wantWrites {
				t.Fatalf("writes=%d want %d (compressed=%d, chunks=%v)", len(chunkSizes), wantWrites, st.Size(), chunkSizes)
			}
			if tc.wantMulti && len(chunkSizes) < 2 {
				t.Fatalf("expected multi-chunk archive >256KiB, got compressed=%d writes=%d", st.Size(), len(chunkSizes))
			}
			if !tc.wantMulti && len(chunkSizes) != 1 {
				t.Fatalf("expected single buffered write, got %d (%v)", len(chunkSizes), chunkSizes)
			}
			if seg.raw || seg.archiveSize != st.Size() || sum != st.Size() {
				t.Fatalf("byte accounting mismatch: seg=%+v stat=%d sum=%d", seg, st.Size(), sum)
			}
			if !bytes.Equal(archiveBody(t, s, seg), raw) {
				t.Fatal("decompressed archive bytes differ from RAW")
			}
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				if s.total != info.bytes+seg.archiveSize {
					return fmt.Errorf("total=%d want RAW(%d)+archive(%d)", s.total, info.bytes, seg.archiveSize)
				}
				return nil
			})
			baselineWrites := countUnbufferedGzipWrites(t, raw)
			t.Logf("%s: raw=%d compressed=%d unbuffered_archive_writes=%d buffered_archive_writes=%d (total_file_io_write_with_checkpoint=%d) chunks=%v",
				tc.name, len(raw), st.Size(), baselineWrites, len(chunkSizes), len(chunkSizes)+otherWrites, chunkSizes)
		})
	}
}

type countOnlyWriter struct {
	writes int
}

func (c *countOnlyWriter) Write(p []byte) (int, error) {
	c.writes++
	return len(p), nil
}

func countUnbufferedGzipWrites(t *testing.T, raw []byte) int {
	t.Helper()
	var cw countOnlyWriter
	gz := gzip.NewWriter(&cw)
	if _, err := io.CopyBuffer(gz, bytes.NewReader(raw), make([]byte, 32<<10)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return cw.writes
}

func TestArchiveWriteBufferStrictCloseFlushCloseRenameOrder(t *testing.T) {
	s, first, raw := archiveSeedLarge(t, 12, 64<<10)
	var events []string
	var ioBefore, ioAfter map[string]int64
	windowWriter(t, s, func() error {
		oldWrite, oldClose, oldRename, oldRemove := writeFile, closeFile, archiveRename, removeFile
		defer func() {
			writeFile, closeFile, archiveRename, removeFile = oldWrite, oldClose, oldRename, oldRemove
		}()
		writeFile = func(f *os.File, b []byte) (int, error) {
			if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
				events = append(events, fmt.Sprintf("write:%d", len(b)))
			}
			return oldWrite(f, b)
		}
		closeFile = func(f *os.File) error {
			switch base := filepath.Base(f.Name()); {
			case strings.HasPrefix(base, archiveTempPrefix):
				events = append(events, "close-temp")
			case base == segmentName(1) && len(events) > 0 && events[len(events)-1] == "close-temp":
				events = append(events, "close-src")
			}
			return oldClose(f)
		}
		archiveRename = func(from, to string) error {
			events = append(events, "rename")
			return oldRename(from, to)
		}
		removeFile = func(path string) error {
			if filepath.Base(path) == segmentName(1) {
				events = append(events, "unlink-raw")
			}
			return oldRemove(path)
		}
		ioBefore = wsstate.FileIOCounters()
		if err := s.freezeSegment(first.id); err != nil {
			return err
		}
		ioAfter = wsstate.FileIOCounters()
		return nil
	})

	seg := archiveEntry(t, s, first.id)
	wantWrites := int((seg.archiveSize + archiveWriteBufferBytes - 1) / archiveWriteBufferBytes)
	if len(events) != wantWrites+4 {
		t.Fatalf("unexpected lifecycle events=%v", events)
	}
	for i := 0; i < wantWrites; i++ {
		if !strings.HasPrefix(events[i], "write:") {
			t.Fatalf("event[%d]=%q expected write before close-temp: %v", i, events[i], events)
		}
	}
	if events[wantWrites] != "close-temp" || events[wantWrites+1] != "close-src" || events[wantWrites+2] != "rename" || events[wantWrites+3] != "unlink-raw" {
		t.Fatalf("lifecycle order=%v", events)
	}
	if got := ioAfter["file_io_write"] - ioBefore["file_io_write"]; got != int64(wantWrites+1) {
		t.Fatalf("file_io_write=%d want %d (archive=%d + checkpoint=1)", got, wantWrites+1, wantWrites)
	}
	if got := ioAfter["file_io_rename"] - ioBefore["file_io_rename"]; got != 1 {
		t.Fatalf("file_io_rename=%d want 1", got)
	}
	if got := ioAfter["file_io_remove"] - ioBefore["file_io_remove"]; got != 1 {
		t.Fatalf("file_io_remove=%d want 1", got)
	}
	if !bytes.Equal(archiveBody(t, s, seg), raw) {
		t.Fatal("archive bytes mismatch")
	}
}

func TestArchiveWriteBufferFlushAndCloseFaultsPreserveRaw(t *testing.T) {
	faults := []struct {
		name       string
		large      bool
		failRemove bool
	}{
		{name: "flush-small-error"},
		{name: "flush-small-cleanup-error", failRemove: true},
		{name: "flush-partial-multi-chunk", large: true},
		{name: "flush-partial-multi-chunk-cleanup-error", large: true, failRemove: true},
		{name: "close-temp-error", large: true},
		{name: "close-temp-cleanup-error", large: true, failRemove: true},
		{name: "gzip-close-write-error", large: true},
		{name: "rename-after-flush-close-error", large: true},
	}

	for _, tc := range faults {
		t.Run(tc.name, func(t *testing.T) {
			var (
				s        *Store
				first    retainedSegment
				original []byte
			)
			if tc.large {
				s, first, original = archiveSeedLarge(t, 12, 64<<10)
			} else {
				s, first, original = archiveSeed(t, nil)
			}
			rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))

			windowWriter(t, s, func() error {
				before := s.total
				oldWrite, oldClose, oldRename, oldRemove := writeFile, closeFile, archiveRename, removeFile
				defer func() {
					writeFile, closeFile, archiveRename, removeFile = oldWrite, oldClose, oldRename, oldRemove
				}()

				var (
					tempCloses  int
					renameCalls int
					writeCalls  int
					writtenDisk int64
					injected    = errors.New("injected " + tc.name)
				)

				archiveRename = func(from, to string) error {
					renameCalls++
					return oldRename(from, to)
				}

				if tc.failRemove {
					removeFile = func(path string) error {
						if strings.HasPrefix(filepath.Base(path), archiveTempPrefix) {
							return fs.ErrPermission
						}
						return oldRemove(path)
					}
				}

				switch tc.name {
				case "flush-small-error", "flush-small-cleanup-error":
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							return 0, injected
						}
						return oldWrite(f, b)
					}
				case "flush-partial-multi-chunk", "flush-partial-multi-chunk-cleanup-error":
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							if writeCalls == 2 {
								partial := min(1234, len(b))
								n, _ := oldWrite(f, b[:partial])
								writtenDisk += int64(n)
								return n, injected
							}
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
				case "gzip-close-write-error":
					// Trigger error on the 1st writeFile (during copy/flush) and verify
					// gzip.Close/cleanup never skips error handling or renames.
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							if writeCalls == 1 {
								return 0, injected
							}
						}
						return oldWrite(f, b)
					}
				case "close-temp-error", "close-temp-cleanup-error", "rename-after-flush-close-error":
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
					if tc.name == "rename-after-flush-close-error" {
						archiveRename = func(from, to string) error {
							renameCalls++
							return injected
						}
					}
				}

				closeFile = func(f *os.File) error {
					if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
						tempCloses++
						err := oldClose(f)
						if tc.name == "close-temp-error" || tc.name == "close-temp-cleanup-error" {
							return errors.Join(err, injected)
						}
						return err
					}
					return oldClose(f)
				}

				err := s.freezeSegment(first.id)
				if !errors.Is(err, injected) {
					return fmt.Errorf("freeze error=%v want %v", err, injected)
				}
				wantRenames := 0
				if tc.name == "rename-after-flush-close-error" {
					wantRenames = 1
				}
				if renameCalls != wantRenames {
					return fmt.Errorf("archiveRename called %d times want %d", renameCalls, wantRenames)
				}
				if tempCloses != 1 {
					return fmt.Errorf("temp closeFile calls=%d want 1", tempCloses)
				}
				if !s.sessions["sess"].evictFailed {
					return errors.New("evictFailed not set on failed freeze")
				}
				raw, readErr := os.ReadFile(rawPath)
				if readErr != nil || !bytes.Equal(raw, original) {
					return fmt.Errorf("RAW damaged after fault: err=%v", readErr)
				}
				seg := archiveEntry(t, s, first.id)
				if seg.archiveName != "" || !seg.raw {
					return fmt.Errorf("failed freeze published archive: %+v", seg)
				}
				archiveDir := filepath.Join(s.opts.ArchiveRoot, "sess")
				entries, readDirErr := os.ReadDir(archiveDir)
				if readDirErr != nil && !errors.Is(readDirErr, fs.ErrNotExist) {
					return readDirErr
				}
				if tc.failRemove {
					if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), archiveTempPrefix) {
						return fmt.Errorf("expected 1 leftover temp file, got %v", entries)
					}
					if len(s.archiveTemps) != 1 {
						return fmt.Errorf("archiveTemps=%v want 1", s.archiveTemps)
					}
					if s.total != before+writtenDisk {
						return fmt.Errorf("total=%d want before(%d)+writtenDisk(%d)", s.total, before, writtenDisk)
					}
					// Restore seams and verify reconciliation cleans up the temp and restores accounting.
					writeFile, closeFile, archiveRename, removeFile = oldWrite, oldClose, oldRename, oldRemove
					s.reconcileArchives()
					if len(s.archiveTemps) != 0 || s.total != before {
						return fmt.Errorf("reconcile failed: temps=%v total=%d before=%d", s.archiveTemps, s.total, before)
					}
				} else {
					if len(entries) != 0 {
						return fmt.Errorf("leftover archive files after cleanup: %v", entries)
					}
					if len(s.archiveTemps) != 0 || s.total != before {
						return fmt.Errorf("accounting not restored: temps=%v total=%d before=%d", s.archiveTemps, s.total, before)
					}
				}

				// Retry after clearing faults succeeds cleanly.
				writeFile, closeFile, archiveRename, removeFile = oldWrite, oldClose, oldRename, oldRemove
				s.sessions["sess"].evictFailed = false
				if err := s.freezeSegment(first.id); err != nil {
					return fmt.Errorf("retry freeze failed: %v", err)
				}
				return nil
			})

			seg := archiveEntry(t, s, first.id)
			if seg.raw || !bytes.Equal(archiveBody(t, s, seg), original) {
				t.Fatalf("retry archive mismatch: %+v", seg)
			}
		})
	}
}

func TestArchiveWriteBufferNoExtraIOOnGzipCloseError(t *testing.T) {
	// Construct a payload whose compressed size crosses 256KiB only on gz.Close
	// so writeFile fails during gz.Close, then verify buf.Flush does not issue
	// an extra writeFile after the sticky write error.
	// 4 events * 64 KiB -> ~256 KiB RAW -> ~175 KiB compressed; 7 events * 64 KiB -> ~300 KiB compressed.
	// Use 6 events * 64 KiB (~260-270 KiB compressed) so gz.Close crosses 256KiB if possible,
	// and assert regardless that once writeFile returns an error, zero further writeFile calls occur.
	s, first, original := archiveSeedLarge(t, 6, 64<<10)
	rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
	windowWriter(t, s, func() error {
		before := s.total
		oldWrite, oldRename := writeFile, archiveRename
		defer func() { writeFile, archiveRename = oldWrite, oldRename }()
		var callsAfterFail int
		failed := false
		injected := errors.New("write error")
		writeFile = func(f *os.File, b []byte) (int, error) {
			if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
				if failed {
					callsAfterFail++
					return 0, injected
				}
				failed = true
				return 0, injected
			}
			return oldWrite(f, b)
		}
		renameCalls := 0
		archiveRename = func(from, to string) error {
			renameCalls++
			return oldRename(from, to)
		}
		err := s.freezeSegment(first.id)
		if !errors.Is(err, injected) {
			return fmt.Errorf("err=%v want %v", err, injected)
		}
		if callsAfterFail != 0 {
			return fmt.Errorf("writeFile called %d times after initial write failure", callsAfterFail)
		}
		if renameCalls != 0 || s.total != before {
			return fmt.Errorf("renameCalls=%d total=%d before=%d", renameCalls, s.total, before)
		}
		raw, readErr := os.ReadFile(rawPath)
		if readErr != nil || !bytes.Equal(raw, original) {
			return fmt.Errorf("RAW damaged: %v", readErr)
		}
		return nil
	})
}

func TestArchiveWriteBufferJoinedCloseErrorsAndSourceCloseFaults(t *testing.T) {
	cases := []struct {
		name       string
		large      bool
		failRemove bool
	}{
		{name: "flush-plus-temp-close-small"},
		{name: "flush-plus-temp-close-multi-chunk", large: true},
		{name: "copy-plus-src-plus-temp-close"},
		{name: "src-close-before-rename-error", large: true},
		{name: "src-close-before-rename-cleanup-error", large: true, failRemove: true},
		{name: "temp-close-plus-src-close-error", large: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				s        *Store
				first    retainedSegment
				original []byte
			)
			if tc.large {
				s, first, original = archiveSeedLarge(t, 12, 64<<10)
			} else {
				s, first, original = archiveSeed(t, nil)
			}
			rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))

			windowWriter(t, s, func() error {
				before := s.total
				oldCopy, oldWrite, oldClose, oldRename, oldRemove := archiveCopy, writeFile, closeFile, archiveRename, removeFile
				defer func() {
					archiveCopy, writeFile, closeFile, archiveRename, removeFile = oldCopy, oldWrite, oldClose, oldRename, oldRemove
				}()

				var (
					copyErr      = errors.New("injected copy error")
					flushErr     = errors.New("injected flush error")
					tempCloseErr = errors.New("injected temp close error")
					srcCloseErr  = errors.New("injected source close error")
					wantErrs     []error
					tempCloses   int
					srcCloses    int
					renameCalls  int
					writeCalls   int
					writtenDisk  int64
					srcOpened    bool
				)

				archiveRename = func(from, to string) error {
					renameCalls++
					return oldRename(from, to)
				}

				if tc.failRemove {
					removeFile = func(path string) error {
						if strings.HasPrefix(filepath.Base(path), archiveTempPrefix) {
							return fs.ErrPermission
						}
						return oldRemove(path)
					}
				}

				switch tc.name {
				case "flush-plus-temp-close-small":
					wantErrs = []error{flushErr, tempCloseErr}
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							return 0, flushErr
						}
						return oldWrite(f, b)
					}
				case "flush-plus-temp-close-multi-chunk":
					wantErrs = []error{flushErr, tempCloseErr}
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							writeCalls++
							if writeCalls == 2 {
								partial := min(777, len(b))
								n, _ := oldWrite(f, b[:partial])
								writtenDisk += int64(n)
								return n, flushErr
							}
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
				case "copy-plus-src-plus-temp-close":
					wantErrs = []error{copyErr, srcCloseErr, tempCloseErr}
					archiveCopy = func(dst io.Writer, src io.Reader) (int64, error) {
						n, _ := io.CopyN(dst, src, 16)
						return n, copyErr
					}
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
				case "src-close-before-rename-error", "src-close-before-rename-cleanup-error":
					wantErrs = []error{srcCloseErr}
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
				case "temp-close-plus-src-close-error":
					wantErrs = []error{tempCloseErr, srcCloseErr}
					writeFile = func(f *os.File, b []byte) (int, error) {
						if strings.HasPrefix(filepath.Base(f.Name()), archiveTempPrefix) {
							n, err := oldWrite(f, b)
							writtenDisk += int64(n)
							return n, err
						}
						return oldWrite(f, b)
					}
				}

				// Note: readableArchiveSource and freezeRingReadable open/close RAW via readHead
				// before writeArchive opens src. Track src after the temp file is created.
				oldCopyWrap := archiveCopy
				archiveCopy = func(dst io.Writer, src io.Reader) (int64, error) {
					srcOpened = true
					return oldCopyWrap(dst, src)
				}

				closeFile = func(f *os.File) error {
					base := filepath.Base(f.Name())
					if strings.HasPrefix(base, archiveTempPrefix) {
						tempCloses++
						err := oldClose(f)
						if tc.name != "src-close-before-rename-error" && tc.name != "src-close-before-rename-cleanup-error" {
							return errors.Join(err, tempCloseErr)
						}
						return err
					}
					if srcOpened && f.Name() == rawPath {
						srcCloses++
						err := oldClose(f)
						if tc.name == "copy-plus-src-plus-temp-close" ||
							tc.name == "src-close-before-rename-error" ||
							tc.name == "src-close-before-rename-cleanup-error" ||
							tc.name == "temp-close-plus-src-close-error" {
							return errors.Join(err, srcCloseErr)
						}
						return err
					}
					return oldClose(f)
				}

				err := s.freezeSegment(first.id)
				if err == nil {
					return errors.New("expected freeze error")
				}
				for _, want := range wantErrs {
					if !errors.Is(err, want) {
						return fmt.Errorf("freeze error=%v missing %v", err, want)
					}
				}
				if renameCalls != 0 {
					return fmt.Errorf("archiveRename called %d times on fault", renameCalls)
				}
				if tempCloses != 1 {
					return fmt.Errorf("temp closeFile calls=%d want 1 (no double close)", tempCloses)
				}
				if srcCloses != 1 {
					return fmt.Errorf("source closeFile calls=%d want 1 (no double close)", srcCloses)
				}
				raw, readErr := os.ReadFile(rawPath)
				if readErr != nil || !bytes.Equal(raw, original) {
					return fmt.Errorf("RAW damaged: %v", readErr)
				}
				seg := archiveEntry(t, s, first.id)
				if seg.archiveName != "" || !seg.raw {
					return fmt.Errorf("failed freeze published archive: %+v", seg)
				}
				archiveDir := filepath.Join(s.opts.ArchiveRoot, "sess")
				entries, readDirErr := os.ReadDir(archiveDir)
				if readDirErr != nil && !errors.Is(readDirErr, fs.ErrNotExist) {
					return readDirErr
				}
				if tc.failRemove {
					if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), archiveTempPrefix) {
						return fmt.Errorf("expected 1 leftover temp file, got %v", entries)
					}
					if s.total != before+writtenDisk {
						return fmt.Errorf("total=%d want before(%d)+writtenDisk(%d)", s.total, before, writtenDisk)
					}
					archiveCopy, writeFile, closeFile, archiveRename, removeFile = oldCopy, oldWrite, oldClose, oldRename, oldRemove
					s.reconcileArchives()
					if len(s.archiveTemps) != 0 || s.total != before {
						return fmt.Errorf("reconcile failed: temps=%v total=%d before=%d", s.archiveTemps, s.total, before)
					}
				} else {
					if len(entries) != 0 {
						return fmt.Errorf("leftover archive files: %v", entries)
					}
					if len(s.archiveTemps) != 0 || s.total != before {
						return fmt.Errorf("accounting mismatch: temps=%v total=%d before=%d", s.archiveTemps, s.total, before)
					}
				}

				archiveCopy, writeFile, closeFile, archiveRename, removeFile = oldCopy, oldWrite, oldClose, oldRename, oldRemove
				s.sessions["sess"].evictFailed = false
				if err := s.freezeSegment(first.id); err != nil {
					return fmt.Errorf("retry freeze failed: %v", err)
				}
				return nil
			})

			seg := archiveEntry(t, s, first.id)
			if seg.raw || !bytes.Equal(archiveBody(t, s, seg), original) {
				t.Fatalf("retry archive mismatch: %+v", seg)
			}
		})
	}
}
