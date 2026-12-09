package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func rewriteExactSizeSameMtime(t *testing.T, path string, prefix []byte) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	origSize := int(st.Size())
	origMod := st.ModTime()
	if len(prefix) > origSize {
		t.Fatalf("prefix %d exceeds original size %d", len(prefix), origSize)
	}
	buf := make([]byte, origSize)
	copy(buf, prefix)
	if len(prefix) < origSize {
		// Pad remaining bytes while preserving exact total file length.
		for i := len(prefix); i < origSize; i++ {
			buf[i] = '\n'
		}
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, origMod, origMod); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != st.Size() || !after.ModTime().Equal(origMod) {
		t.Fatalf("in-place rewrite did not preserve size/mtime: size %d->%d mtime %v->%v",
			st.Size(), after.Size(), origMod, after.ModTime())
	}
}

func assertNoArchiveAndRawIntact(t *testing.T, s *Store, seg1Path string, origSeg1 []byte) {
	t.Helper()
	gotRaw, err := os.ReadFile(seg1Path)
	if err != nil || !bytes.Equal(gotRaw, origSeg1) {
		t.Fatalf("seg 1 RAW changed or unlinked: err=%v match=%v", err, bytes.Equal(gotRaw, origSeg1))
	}
	entries, err := os.ReadDir(filepath.Join(s.opts.ArchiveRoot, "sess"))
	if err == nil && len(entries) != 0 {
		t.Fatalf("unexpected archive files created after sibling mutation: %v", entries)
	}
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read archive dir: %v", err)
	}
}

func TestRetentionHeaderWarmDiskMutationDetectedAcrossPasses(t *testing.T) {
	mutations := []struct {
		name      string
		wantNewer bool
		mutate    func(t *testing.T, s *Store, seg2Path string)
	}{
		{
			name: "corrupt_rewrite",
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				if err := os.WriteFile(seg2Path, []byte("not json header\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:      "truncate_header_unreadable_version",
			wantNewer: true,
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				// First 12 bytes (`{"t":"h","v"`) have t:"h" with unreadable version -> fail closed as newer.
				if err := os.Truncate(seg2Path, 12); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "truncate_header_v1_torn",
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				// First 24 bytes (`{"t":"h","v":1,"session"`) have readable v:1 but torn line -> non-newer failure.
				if err := os.Truncate(seg2Path, 24); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:      "newer_v2_replace",
			wantNewer: true,
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				tmp := seg2Path + ".replace.tmp"
				if err := os.WriteFile(tmp, []byte(`{"t":"h","v":2,"session":"sess","state":{}}`+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if runtime.GOOS == "windows" {
					// Release only the cached segment reader. Keep the live store,
					// ring index and warmed retention validation state intact.
					windowWriter(t, s, func() error {
						info := s.sessions["sess"]
						info.mu.Lock()
						defer info.mu.Unlock()
						r := info.ring
						r.view.Lock()
						defer r.view.Unlock()
						rd := r.readers[2]
						if rd == nil {
							return fmt.Errorf("missing cached segment 2 reader")
						}
						rd.mu.Lock()
						refs := rd.refs
						rd.mu.Unlock()
						if refs != 1 {
							return fmt.Errorf("segment 2 reader still borrowed: refs=%d", refs)
						}
						delete(r.readers, 2)
						rd.release()
						return nil
					})
				}
				if err := os.Rename(tmp, seg2Path); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:      "newer_v2_same_size_same_mtime",
			wantNewer: true,
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				rewriteExactSizeSameMtime(t, seg2Path, []byte(`{"v":2,"t":"h","session":"sess","state":{}}`+"\n"))
			},
		},
		{
			name: "corrupt_same_size_same_mtime",
			mutate: func(t *testing.T, s *Store, seg2Path string) {
				rewriteExactSizeSameMtime(t, seg2Path, []byte("corrupt-in-place-same-size-same-mtime\n"))
			},
		},
	}

	for _, tc := range mutations {
		for _, viaPass := range []bool{false, true} {
			mode := "standalone_freezeSegment"
			if viaPass {
				mode = "retentionPass"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				s, _ := seedMultiSegmentSession(t, 3, nil)
				seg1Path := filepath.Join(s.opts.Root, "sess", segmentName(1))
				seg2Path := filepath.Join(s.opts.Root, "sess", segmentName(2))
				origSeg1, err := os.ReadFile(seg1Path)
				if err != nil {
					t.Fatal(err)
				}

				var seg1 retainedSegment
				windowWriter(t, s, func() error {
					info := s.sessions["sess"]
					s.retentionStarted = true
					// Warm validate all 3 segments through both retentionPass and freezeRingReadable.
					s.retentionPass()
					if err := s.freezeRingReadable(info); err != nil {
						return err
					}
					entries, _ := s.segments.snapshot("sess")
					for _, e := range entries {
						if e.raw && e.id.seq == 1 {
							seg1 = e
						}
					}
					if !seg1.raw || !seg1.sealed {
						return fmt.Errorf("missing sealed RAW seg 1: %+v", entries)
					}
					return nil
				})

				// Mutate sibling seg 2 directly on disk between passes (seg 1 untouched).
				tc.mutate(t, s, seg2Path)

				windowWriter(t, s, func() error {
					info := s.sessions["sess"]
					if viaPass {
						s.limits.RawBytes = 1
						s.retentionPass()
						if !info.evictFailed {
							return fmt.Errorf("retentionPass did not fail closed after sibling mutation")
						}
					} else {
						err := s.freezeSegment(seg1.id)
						if err == nil {
							return fmt.Errorf("freezeSegment(seg1) succeeded after sibling seg2 mutation")
						}
						if tc.wantNewer && !errors.Is(err, ErrNewerFormat) {
							return fmt.Errorf("expected ErrNewerFormat, got %v", err)
						}
					}
					if tc.wantNewer && !info.newer {
						return fmt.Errorf("newer sibling mutation did not set info.newer=true")
					}
					if !tc.wantNewer && info.newer {
						return fmt.Errorf("corrupt non-newer mutation set info.newer=true")
					}
					if info.retentionHeaders != nil {
						return fmt.Errorf("pass-scoped header cache leaked after failed pass")
					}
					return nil
				})
				assertNoArchiveAndRawIntact(t, s, seg1Path, origSeg1)
			})
		}
	}
}

func TestRetentionHeaderWarmReconcileArchiveMutationRetryKeepsRaw(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	raw = append(raw, bytes.Repeat([]byte("\n"), (64<<10)+17-len(raw))...)
	archiveFreeze(t, s, first.id)
	seg := archiveEntry(t, s, first.id)
	archiveRestoreRaw(t, s, first, raw)

	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archPath := filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName)
	if err := os.WriteFile(archPath, gzBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, log := openTest(t, root, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
	})
	rawPath := filepath.Join(root, "sess", segmentName(1))

	// Pass 1: clean verification succeeds, unlink fails (deferred unlink).
	windowWriter(t, reopened, func() error {
		reopened.retentionStarted = true
		origRemove := removeFile
		defer func() { removeFile = origRemove }()
		removeFile = func(path string) error {
			if filepath.Base(path) == segmentName(1) {
				return errors.New("injected unlink lock")
			}
			return origRemove(path)
		}
		reopened.reconcileArchives()
		info := reopened.sessions["sess"]
		if !info.evictFailed {
			return fmt.Errorf("expected evictFailed after deferred unlink")
		}
		if info.retentionHeaders != nil {
			return fmt.Errorf("verified proof survived reconcileArchives exit")
		}
		return nil
	})

	// Externally corrupt the archive in-place with EXACT same size and restored mtime
	// between reconcile passes.
	rewriteExactSizeSameMtime(t, archPath, []byte("corrupt-gzip-same-size-same-mtime"))

	// Pass 2: retry reconciliation must NOT trust stale pass-1 verified proof;
	// it must re-verify from disk, fail closed, log "RAW kept", and preserve RAW.
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		info.evictFailed = false
		reopened.reconcileArchives()
		if !info.evictFailed {
			return fmt.Errorf("retry reconcileArchives did not fail closed on corrupted archive")
		}
		if info.retentionHeaders != nil {
			return fmt.Errorf("reconcileArchives leaked cache after failed retry")
		}
		return nil
	})

	if !strings.Contains(log.String(), "RAW kept") {
		t.Fatalf("missing RAW kept log on corrupted retry: %s", log.String())
	}
	if !archiveEntry(t, reopened, first.id).raw {
		t.Fatalf("corrupted archive retry unlinked RAW")
	}
	gotRaw, err := os.ReadFile(rawPath)
	if err != nil || !bytes.Equal(gotRaw, raw) {
		t.Fatalf("RAW altered or missing after corrupted archive retry: err=%v", err)
	}
}
