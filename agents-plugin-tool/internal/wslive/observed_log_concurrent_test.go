package wslive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestObservedLogRotationFailuresDeferWithoutRetry(t *testing.T) {
	for _, kind := range []string{"read", "replace"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			l := NewObservedLog(dir)
			defer l.Close()
			first, next := logRecord("", 0, "model-a"), logRecord("", 1, "model-b")
			framed, err := frameObserved([]ObservedRecord{first, next})
			if err != nil {
				t.Fatal(err)
			}
			// Cross the limit on exactly the second append, independent of JSON size.
			l.maxBytes = int64(len(framed) - 1)
			appendLog(t, l, first)
			reads, replaces := 0, 0
			readPaths := map[string]int{}
			failure := errors.New("injected sharing violation")
			l.readFile = func(path string) ([]byte, error) {
				reads++
				readPaths[path]++
				if kind == "read" {
					return nil, failure
				}
				return wsstate.ReadFileShared(path)
			}
			l.replace = func(src, dst string) error { replaces++; return failure }
			before := l.bytes
			appendLog(t, l, next)
			if reads != 2 {
				t.Fatalf("read attempts=%d", reads)
			}
			for _, name := range []string{observedLogPreviousName, ObservedLogName} {
				if n := readPaths[filepath.Join(dir, name)]; n != 1 {
					t.Fatalf("%s read attempts=%d", name, n)
				}
			}
			want := 0
			if kind == "replace" {
				want = 1
			}
			if replaces != want {
				t.Fatalf("replace attempts=%d", replaces)
			}
			if !l.staleDue || l.retryAt != before+l.maxBytes {
				t.Fatalf("retry state: stale=%t retry=%d bytes before=%d", l.staleDue, l.retryAt, before)
			}
			if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, next})) {
				t.Fatalf("failed rotation lost append: %+v", got)
			}
			stat := logSiteCount("observed_log.go", "stat")
			appendLog(t, l, logRecord("", 2, "model-c"))
			if reads != 2 || replaces != want {
				t.Fatal("failed rotation retried before another segment's bytes")
			}
			if d := logSiteCount("observed_log.go", "stat") - stat; d != 1 {
				t.Fatalf("failure-triggered probe stats=%d", d)
			}
		})
	}
}

func TestObservedLogStaleHeldHandleReopensWithoutRotation(t *testing.T) {
	for _, mode := range []string{"interval", "backward", "failed-rotation", "missing"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			clock := time.Unix(1000, 0)
			a, b := NewObservedLog(dir), NewObservedLog(dir)
			defer a.Close()
			defer b.Close()
			a.now = func() time.Time { return clock }
			b.now = a.now
			a.maxBytes, b.maxBytes = 1, 1
			aReplaces, bReplaces := 0, 0
			a.replace = func(src, dst string) error { aReplaces++; return wsstate.ReplaceFileOnce(src, dst) }
			b.replace = func(src, dst string) error {
				bReplaces++
				if mode == "failed-rotation" {
					return errors.New("sharing")
				}
				return wsstate.ReplaceFileOnce(src, dst)
			}
			first, second := logRecord("a", 0, "model"), logRecord("b", 1, "model")
			appendLog(t, a, first)
			// Opening b may rotate once because it seeds the existing file size. Keep
			// its first open below the trigger so both handles name the same segment.
			b.maxBytes = 1 << 20
			appendLog(t, b, second)
			b.maxBytes = 1
			want := []ObservedRecord{first, second}
			if mode == "failed-rotation" {
				third := logRecord("b", 2, "model")
				appendLog(t, b, third)
				want = append(want, third)
				if bReplaces != 1 || !b.staleDue {
					t.Fatal("failed rotation not exercised")
				}
			}
			fourth := logRecord("a", 3, "model")
			appendLog(t, a, fourth)
			want = append(want, fourth)
			if aReplaces != 1 {
				t.Fatalf("held-handle rotation=%d", aReplaces)
			}
			old := b.file
			switch mode {
			case "interval":
				clock = clock.Add(observedLogStaleCheck)
			case "backward":
				clock = clock.Add(-time.Second)
			case "missing":
				// Preserve the active snapshot under previous, then remove its active
				// name. A missing path is also a stale handle and must be recreated.
				if err := wsstate.ReplaceFileOnce(ObservedLogPath(dir), filepath.Join(dir, observedLogPreviousName)); err != nil {
					t.Fatal(err)
				}
				clock = clock.Add(observedLogStaleCheck)
			}
			prior := bReplaces
			last := logRecord("b", 4, "model")
			appendLog(t, b, last)
			want = append(want, last)
			if bReplaces != prior || b.file == old {
				t.Fatalf("stale reopen rotated: replaces=%d prior=%d same handle=%t", bReplaces, prior, b.file == old)
			}
			batch, _ := frameObserved([]ObservedRecord{last})
			if b.bytes != int64(len(batch)) {
				t.Fatalf("stale reopen counter=%d want=%d", b.bytes, len(batch))
			}
			active, err := wsstate.ReadFileShared(ObservedLogPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, r := range parseObservedLines(active) {
				if observationKey(r) == observationKey(last) {
					found = true
				}
			}
			if !found {
				t.Fatal("append stayed on stale previous handle")
			}
			if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
				t.Fatalf("held handles changed fold: %+v", got)
			}
		})
	}
}

func TestObservedLogConcurrentWritersAndRotation(t *testing.T) {
	dir := t.TempDir()
	clock := time.Unix(1000, 0)
	a, b := NewObservedLog(dir), NewObservedLog(dir)
	defer a.Close()
	defer b.Close()
	a.now = func() time.Time { return clock }
	b.now = a.now
	a.maxBytes, b.maxBytes = 1<<20, 1<<20
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, l := range []*ObservedLog{a, b} {
		wg.Add(1)
		go func(i int, l *ObservedLog) {
			defer wg.Done()
			<-start
			for n := 0; n < 40; n++ {
				// Each record has its own agent, so compaction cannot discard repeats.
				r := logRecord(fmt.Sprintf("writer-%d-%d", i, n), n, "model")
				if err := l.Append([]ObservedRecord{r}); err != nil {
					errs <- err
					return
				}
			}
		}(i, l)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	// After the concurrent burst, each held writer rotates in turn. Its due
	// identity probe moves it onto the new active path before a later rotation.
	a.maxBytes = 1
	appendLog(t, a, logRecord("a-rotation", 100, "model"))
	clock = clock.Add(observedLogStaleCheck)
	b.maxBytes = 1
	appendLog(t, b, logRecord("b-reopen", 101, "model"))
	appendLog(t, b, logRecord("b-rotation", 102, "model"))
	got := readLog(t, dir)
	if len(got) != 83 {
		t.Fatalf("concurrent records=%d want=83", len(got))
	}
}

func TestObservedLogOnlyDocumentedLossWindowMayLoseRecord(t *testing.T) {
	dir := t.TempDir()
	a, b := NewObservedLog(dir), NewObservedLog(dir)
	defer a.Close()
	defer b.Close()
	clock := time.Unix(1000, 0)
	a.now = func() time.Time { return clock }
	b.now = a.now
	a.maxBytes, b.maxBytes = 1<<20, 1<<20
	first, second := logRecord("a", 0, "first"), logRecord("b", 1, "second")
	appendLog(t, a, first)
	appendLog(t, b, second)
	b.maxBytes = 1
	third := logRecord("b", 2, "third")
	appendLog(t, b, third) // a now holds previous
	lost := logRecord("loss-window", 3, "may-be-lost")
	outside := logRecord("b", 4, "outside")
	calls := 0
	b.replace = func(src, dst string) error {
		calls++
		// The fresh union was already read. This stale append enters previous
		// just before it is replaced, the explicitly accepted permanent-loss window.
		if err := a.Append([]ObservedRecord{lost}); err != nil {
			return err
		}
		return wsstate.ReplaceFileOnce(src, dst)
	}
	appendLog(t, b, outside)
	if calls != 1 {
		t.Fatalf("loss boundary calls=%d", calls)
	}
	got := readLog(t, dir)
	keys := map[string]bool{}
	for _, r := range got {
		keys[observationKey(r)] = true
	}
	for _, r := range []ObservedRecord{first, second, third, outside} {
		if !keys[observationKey(r)] {
			t.Fatalf("record outside loss window missing: %+v", r)
		}
	}
	if len(got) < 4 || len(got) > 5 {
		t.Fatalf("records=%d; only the injected loss is permitted", len(got))
	}
}

func TestObservedLogFailedReopenAfterRename(t *testing.T) {
	dir := t.TempDir()
	l := NewObservedLog(dir)
	defer l.Close()
	l.maxBytes = 1
	first, second := logRecord("", 0, "first"), logRecord("", 1, "second")
	appendLog(t, l, first)
	calls := 0
	l.replace = func(src, dst string) error {
		calls++
		if err := wsstate.ReplaceFileOnce(src, dst); err != nil {
			return err
		}
		// Refuse the reopen after the successful rename without an open seam.
		return os.Mkdir(src, 0700)
	}
	if err := l.Append([]ObservedRecord{second}); err == nil {
		t.Fatal("want reopen error")
	}
	if calls != 1 || l.file != nil {
		t.Fatalf("reopen failure: calls=%d file=%v", calls, l.file)
	}
	previous, err := wsstate.ReadFileShared(filepath.Join(dir, observedLogPreviousName))
	if err != nil || len(parseObservedLines(previous)) != 1 {
		t.Fatalf("crash recovery=%q err=%v", previous, err)
	}
	if err := os.Remove(ObservedLogPath(dir)); err != nil {
		t.Fatal(err)
	}
	appendLog(t, l, second)
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, second})) {
		t.Fatalf("lazy reopen lost fold: %+v", got)
	}
}

func TestObservedLogRepeatedInterruptedRotationsFromPreviousOnly(t *testing.T) {
	dir := t.TempDir()
	first := logRecord("", 0, "m-0")
	second := logRecord("", 1, "m-1")
	third := logRecord("", 2, "m-2")
	fourth := logRecord("", 3, "m-3")
	fifth := logRecord("", 4, "m-4")

	// Start from a previous-only store (as left by a crash between rename and snapshot write).
	if err := WriteObserved(dir, []ObservedRecord{first}); err != nil {
		t.Fatal(err)
	}
	if err := wsstate.ReplaceFileOnce(ObservedLogPath(dir), filepath.Join(dir, observedLogPreviousName)); err != nil {
		t.Fatal(err)
	}

	// Rotation 1: restarted writer appends second, then opening-snapshot write fails with 0 bytes.
	l1 := NewObservedLog(dir)
	l1.maxBytes = 1
	appendLog(t, l1, second)
	writes := 0
	l1.writeFile = func(f *os.File, b []byte) (int, error) {
		writes++
		if writes == 2 { // 1 = pre-append to active, 2 = opening snapshot after replace
			return 0, errors.New("injected snapshot write failure")
		}
		return f.Write(b)
	}
	if err := l1.Append([]ObservedRecord{third}); err == nil {
		t.Fatal("want opening-snapshot write error")
	}
	if err := l1.Close(); err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, second})) {
		t.Fatalf("round 1 lost fold: %+v", got)
	}

	// Rotation 2: restarted writer appends third, then opening-snapshot write tears mid-batch.
	l2 := NewObservedLog(dir)
	l2.maxBytes = 1
	appendLog(t, l2, third)
	writes = 0
	l2.writeFile = func(f *os.File, b []byte) (int, error) {
		writes++
		if writes == 2 {
			half := len(b) / 2
			n, _ := f.Write(b[:half])
			return n, io.ErrShortWrite
		}
		return f.Write(b)
	}
	if err := l2.Append([]ObservedRecord{fourth}); err == nil {
		t.Fatal("want short write error on opening snapshot")
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, second, third})) {
		t.Fatalf("round 2 lost fold: %+v", got)
	}

	// Rotation 3: restarted writer hits partial active (> maxBytes), pre-appends fold, and fails reopen after rename.
	l3 := NewObservedLog(dir)
	l3.maxBytes = 1
	l3.replace = func(src, dst string) error {
		if err := wsstate.ReplaceFileOnce(src, dst); err != nil {
			return err
		}
		return os.Mkdir(src, 0700)
	}
	if err := l3.Append([]ObservedRecord{fourth}); err == nil {
		t.Fatal("want reopen failure after rename")
	}
	if err := os.Remove(ObservedLogPath(dir)); err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, second, third})) {
		t.Fatalf("round 3 lost fold: %+v", got)
	}

	// Recovery append and clean rotation settle active with the full fold.
	l3.replace = nil
	appendLog(t, l3, fourth)
	appendLog(t, l3, fifth)
	if err := l3.Close(); err != nil {
		t.Fatal(err)
	}
	want := []ObservedRecord{first, second, third, fourth, fifth}
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
		t.Fatalf("final fold=%+v want=%+v", got, want)
	}
	activeRaw, err := wsstate.ReadFileShared(ObservedLogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if gotActive := parseObservedLines(activeRaw); !reflect.DeepEqual(logModels(gotActive), logModels(want)) {
		t.Fatalf("settled active does not hold full fold: %+v", gotActive)
	}
}

func TestObservedLogStaleHandleDuringRecoveryRotation(t *testing.T) {
	dir := t.TempDir()
	clock := time.Unix(1000, 0)
	stale := NewObservedLog(dir)
	defer stale.Close()
	rotator := NewObservedLog(dir)
	defer rotator.Close()
	stale.now = func() time.Time { return clock }
	rotator.now = stale.now
	stale.maxBytes = 1 << 20
	rotator.maxBytes = 1

	first := logRecord("stale", 0, "m-0")
	second := logRecord("rotator", 1, "m-1")
	staleRec := logRecord("stale", 2, "m-2")
	afterStale := logRecord("stale", 3, "m-3")

	appendLog(t, stale, first)
	appendLog(t, rotator, second)
	// Trigger rotator's rotation so stale now holds previous.
	third := logRecord("rotator", 4, "m-4")
	appendLog(t, rotator, third)

	// Stale appends to previous within the stale-check interval, then crosses its
	// own maxBytes so the next Append enters rotate with !activeCoversSnapshot.
	stale.maxBytes = 1
	appendLog(t, stale, staleRec)
	appendLog(t, stale, afterStale)

	want := []ObservedRecord{first, second, third, staleRec, afterStale}
	if got := readLog(t, dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
		t.Fatalf("stale recovery rotation lost records: %+v", got)
	}
}
