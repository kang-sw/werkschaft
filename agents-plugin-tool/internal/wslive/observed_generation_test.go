package wslive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestObservedGenerationLocalAppendAndNoop(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	before, unrelated := ObservedGeneration(dir), ObservedGeneration(other)
	log := NewObservedLog(dir)
	defer log.Close()
	if err := log.Append(nil); err != nil {
		t.Fatal(err)
	}
	oversized := logRecord("", 0, strings.Repeat("m", observedLineCap+1))
	if err := log.Append([]ObservedRecord{oversized}); err != nil {
		t.Fatal(err)
	}
	if got := ObservedGeneration(dir); got != before {
		t.Fatalf("no-op append advanced generation: %d -> %d", before, got)
	}
	appendLog(t, log, logRecord("", 1, "first"))
	first := ObservedGeneration(dir)
	appendLog(t, log, logRecord("", 2, "second"))
	if first <= before || ObservedGeneration(dir) <= first {
		t.Fatal("successful appends did not advance generation")
	}
	if got := ObservedGeneration(filepath.Join(dir, ".")); got != ObservedGeneration(dir) {
		t.Fatal("equivalent session paths have different tokens")
	}
	if got := ObservedGeneration(other); got != unrelated {
		t.Fatal("local append invalidated unrelated session")
	}
	ioBefore := wsstate.FileIOCounters()
	for i := 0; i < 100; i++ {
		ObservedGeneration(dir)
	}
	ioAfter := wsstate.FileIOCounters()
	for _, op := range []string{"stat", "read_file", "read_dir"} {
		if delta := ioAfter["file_io_"+op] - ioBefore["file_io_"+op]; delta != 0 {
			t.Fatalf("generation reads performed %s=%d", op, delta)
		}
	}
}

func TestObservedGenerationPartialWriteErrors(t *testing.T) {
	for _, explicitError := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit-error=%t", explicitError), func(t *testing.T) {
			dir := t.TempDir()
			log := NewObservedLog(dir)
			defer log.Close()
			appendLog(t, log, logRecord("", 0, "first"))
			before := ObservedGeneration(dir)
			info, err := os.Stat(ObservedLogPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("injected partial append")
			log.writeFile = func(f *os.File, batch []byte) (int, error) {
				n, err := f.Write(batch[:len(batch)/2])
				if err == nil && explicitError {
					err = failure
				}
				return n, err
			}
			err = log.Append([]ObservedRecord{logRecord("", 1, "partial")})
			want := error(io.ErrShortWrite)
			if explicitError {
				want = failure
			}
			if !errors.Is(err, want) {
				t.Fatalf("partial write=%v, want %v", err, want)
			}
			after, err := os.Stat(ObservedLogPath(dir))
			if err != nil || after.Size() <= info.Size() || ObservedGeneration(dir) <= before {
				t.Fatalf("partial write did not expire evidence: stat=%v generation=%d -> %d", err, before, ObservedGeneration(dir))
			}
		})
	}
}

func TestObservedGenerationRotationErrorPaths(t *testing.T) {
	for _, path := range []string{"reopen", "snapshot-short-write", "append-after-rotation"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			log := NewObservedLog(dir)
			defer log.Close()
			log.maxBytes = 1
			appendLog(t, log, logRecord("", 0, "first"))
			before := ObservedGeneration(dir)
			failure := errors.New("injected post-rotation write")
			if path == "reopen" {
				log.replace = func(src, dst string) error {
					if err := wsstate.ReplaceFileOnce(src, dst); err != nil {
						return err
					}
					return os.Mkdir(src, 0700)
				}
			} else {
				writes := 0
				log.writeFile = func(f *os.File, batch []byte) (int, error) {
					writes++
					if path == "snapshot-short-write" || writes == 2 {
						n, err := f.Write(batch[:len(batch)/2])
						if err == nil && path == "append-after-rotation" {
							err = failure
						}
						return n, err
					}
					return f.Write(batch)
				}
			}
			err := log.Append([]ObservedRecord{logRecord("", 1, "second")})
			if err == nil {
				t.Fatal("fixture did not reach post-rotation error")
			}
			if path == "snapshot-short-write" && !errors.Is(err, io.ErrShortWrite) {
				t.Fatalf("snapshot error=%v", err)
			}
			if path == "append-after-rotation" && !errors.Is(err, failure) {
				t.Fatalf("append error=%v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, ObservedLogPreviousName)); err != nil {
				t.Fatalf("rotation never changed segment paths: %v", err)
			}
			if got := ObservedGeneration(dir); got <= before {
				t.Fatalf("post-rotation error left generation unchanged: %d -> %d", before, got)
			}
		})
	}
}

func TestObservedGenerationBoundingExpiresEvictedAndAbsentTokens(t *testing.T) {
	dir := t.TempDir()
	old, absent := filepath.Join(dir, "old"), filepath.Join(dir, "never-written")
	bumpObservedGeneration(old)
	oldToken, absentToken := ObservedGeneration(old), ObservedGeneration(absent)
	for i := 0; i <= observedGenerationLimit; i++ {
		bumpObservedGeneration(filepath.Join(dir, fmt.Sprint(i)))
		observedWrites.Lock()
		size := len(observedWrites.byDir)
		observedWrites.Unlock()
		if size > observedGenerationLimit {
			t.Fatalf("generation table entries=%d, limit=%d", size, observedGenerationLimit)
		}
	}
	if got := ObservedGeneration(old); got <= oldToken {
		t.Fatalf("evicted session retained old token: %d -> %d", oldToken, got)
	}
	if got := ObservedGeneration(absent); got <= absentToken {
		t.Fatalf("absent session retained old token after bounding: %d -> %d", absentToken, got)
	}
	before := ObservedGeneration(old)
	bumpObservedGeneration(old)
	if got := ObservedGeneration(old); got <= before {
		t.Fatalf("reinserted generation went backwards: %d -> %d", before, got)
	}
}
