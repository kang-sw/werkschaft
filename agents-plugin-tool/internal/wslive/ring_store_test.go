package wslive

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func setRingAfterReadDirMissingHook(t *testing.T, fn func(dir string)) {
	t.Helper()
	orig := ringAfterReadDirMissing
	ringAfterReadDirMissing = fn
	t.Cleanup(func() { ringAfterReadDirMissing = orig })
}

func TestReadRingDirEntriesConcurrentMkdirBetweenReadDirAndStat(t *testing.T) {
	callers := []struct {
		name string
		call func(dir string) error
	}{
		{
			name: "ReadRingRecordsForReconcile",
			call: func(dir string) error {
				_, err := ReadRingRecordsForReconcile(dir)
				return err
			},
		},
		{
			name: "RingFingerprint",
			call: func(dir string) error {
				_, err := RingFingerprint(dir)
				return err
			},
		},
		{
			name: "RingWatermarkFingerprint",
			call: func(dir string) error {
				_, err := RingWatermarkFingerprint(dir)
				return err
			},
		},
		{
			name: "RingNames",
			call: func(dir string) error {
				_, err := RingNames(dir)
				return err
			},
		},
		{
			name: "ReadRing",
			call: func(dir string) error {
				_, err := ReadRing(dir)
				return err
			},
		},
	}

	for _, tc := range callers {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "ring")
			hookCalls := 0
			setRingAfterReadDirMissingHook(t, func(d string) {
				hookCalls++
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Errorf("MkdirAll(%q): %v", d, err)
				}
			})
			if err := tc.call(dir); err != nil {
				t.Fatalf("%s failed across concurrent MkdirAll: %v", tc.name, err)
			}
			if hookCalls != 1 {
				t.Fatalf("hookCalls = %d, want 1", hookCalls)
			}
		})
	}

	t.Run("ReadRingReturnsConcurrentlyWrittenEntry", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "ring")
		stepRingClock(t)
		setRingAfterReadDirMissingHook(t, func(d string) {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Errorf("MkdirAll(%q): %v", d, err)
				return
			}
			if err := AppendRing(d, []RingEntry{{Kind: RingUser, Origin: OriginTerminal, Text: "concurrent"}}); err != nil {
				t.Errorf("AppendRing(%q): %v", d, err)
			}
		})
		records, err := ReadRing(dir)
		if err != nil {
			t.Fatalf("ReadRing: %v", err)
		}
		if len(records) != 1 || records[0].Text != "concurrent" {
			t.Fatalf("records = %+v, want single concurrent entry", records)
		}
	})
}

func TestReadRingDirEntriesRegularFileReturnsError(t *testing.T) {
	t.Run("ExistingRegularFile", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "ring")
		if err := os.WriteFile(path, []byte("not-a-dir"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadRing(path); err == nil {
			t.Fatal("ReadRing on regular file succeeded, want error")
		}
		if _, err := ReadRingRecordsForReconcile(path); err == nil {
			t.Fatal("ReadRingRecordsForReconcile on regular file succeeded, want error")
		}
		if _, err := RingFingerprint(path); err == nil {
			t.Fatal("RingFingerprint on regular file succeeded, want error")
		}
		if _, err := RingWatermarkFingerprint(path); err == nil {
			t.Fatal("RingWatermarkFingerprint on regular file succeeded, want error")
		}
		if _, err := RingNames(path); err == nil {
			t.Fatal("RingNames on regular file succeeded, want error")
		}
	})

	// Simulates Windows where ReadDir on a regular file reports ErrNotExist:
	// Stat sees !info.IsDir() and must still fail rather than treating it as missing.
	t.Run("RegularFileAppearingBeforeStat", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "ring")
		setRingAfterReadDirMissingHook(t, func(d string) {
			if err := os.WriteFile(d, []byte("not-a-dir"), 0o600); err != nil {
				t.Errorf("WriteFile(%q): %v", d, err)
			}
		})
		if _, err := ReadRing(path); err == nil {
			t.Fatal("ReadRing with regular file appearing before Stat succeeded, want error")
		}
	})
}

func TestReadRingDirEntriesAbsentDirectoryAndHappyPathIO(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "missing-ring")
	if recs, err := ReadRing(absent); err != nil || len(recs) != 0 {
		t.Fatalf("ReadRing(absent) = %v, %v; want empty, nil", recs, err)
	}
	if recs, err := ReadRingRecordsForReconcile(absent); err != nil || len(recs) != 0 {
		t.Fatalf("ReadRingRecordsForReconcile(absent) = %v, %v; want empty, nil", recs, err)
	}
	if fp, err := RingFingerprint(absent); err != nil || len(fp) != 0 {
		t.Fatalf("RingFingerprint(absent) = %v, %v; want empty, nil", fp, err)
	}
	if wf, err := RingWatermarkFingerprint(absent); err != nil || wf != "empty" {
		t.Fatalf("RingWatermarkFingerprint(absent) = %q, %v; want empty, nil", wf, err)
	}
	if names, err := RingNames(absent); err != nil || len(names) != 0 {
		t.Fatalf("RingNames(absent) = %v, %v; want empty, nil", names, err)
	}

	// Happy path must not perform any extra Stat calls.
	dir := filepath.Join(t.TempDir(), "ring")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if recs, err := ReadRing(dir); err != nil || len(recs) != 0 {
		t.Fatalf("ReadRing(empty) = %v, %v; want empty, nil", recs, err)
	}
	after := wsstate.FileIOCounters()
	if got := after["file_io_stat"] - before["file_io_stat"]; got != 0 {
		t.Fatalf("happy-path ReadRing performed %d Stat calls, want 0", got)
	}
}
