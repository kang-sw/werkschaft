package wslive

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type unreadableWatermarkEntry struct{ os.DirEntry }

func (e unreadableWatermarkEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrPermission }

func TestRingWatermarkFingerprint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	if got, err := RingWatermarkFingerprint(dir); got != "empty" || err != nil {
		t.Fatalf("missing: %q %v", got, err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := RingWatermarkFingerprint(dir); got != "empty" || err != nil {
		t.Fatalf("empty: %q %v", got, err)
	}
	file := filepath.Join(dir, "seg-0000000000000001.jsonl")
	if err := os.WriteFile(file, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	fp, err := RingWatermarkFingerprint(dir)
	if err != nil || fp == "empty" {
		t.Fatalf("fingerprint: %q %v", fp, err)
	}
	after := wsstate.FileIOCounters()
	for _, op := range []string{"open", "open_file", "read_file"} {
		if after["file_io_"+op] != before["file_io_"+op] {
			t.Fatalf("fingerprint opened file: %s", op)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ringWatermarkEntries([]os.DirEntry{unreadableWatermarkEntry{entries[0]}}); got != "" || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("partial listing accepted: %q %v", got, err)
	}
	if err := os.WriteFile(file, []byte("append changes size"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := RingWatermarkFingerprint(dir)
	if err != nil || fp == changed {
		t.Fatalf("append missed: %v", err)
	}
	// Same-size modification must still change the generation.
	stamp := time.Unix(100, 0)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	modified, err := RingWatermarkFingerprint(dir)
	if err != nil || modified == changed {
		t.Fatalf("mtime missed: %v", err)
	}
	if err := os.Rename(file, filepath.Join(dir, "seg-0000000000000002.jsonl")); err != nil {
		t.Fatal(err)
	}
	rotated, err := RingWatermarkFingerprint(dir)
	if err != nil || modified == rotated {
		t.Fatalf("rotation missed: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "seg-0000000000000002.jsonl")); err != nil {
		t.Fatal(err)
	}
	if got, err := RingWatermarkFingerprint(dir); err != nil || got != "empty" {
		t.Fatalf("prune: %q %v", got, err)
	}
	if err := os.WriteFile(dir+"-file", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := RingWatermarkFingerprint(dir + "-file"); err == nil || got != "" {
		t.Fatalf("bad directory: %q %v", got, err)
	}
}
