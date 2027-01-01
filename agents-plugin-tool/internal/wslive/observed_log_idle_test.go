package wslive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newObservedLogIdleFixture(t *testing.T) (*ObservedLog, *appendIdleQueue, *appendIdleTestClock) {
	t.Helper()
	q, clock := newAppendIdleTestQueue()
	l := NewObservedLog(t.TempDir())
	l.idle.queue, l.now = q, clock.now
	t.Cleanup(func() { _ = l.Close() })
	return l, q, clock
}

func TestObservedLogIdleWriteAttempts(t *testing.T) {
	for _, mode := range []string{"success", "failure", "partial"} {
		t.Run(mode, func(t *testing.T) {
			l, q, clock := newObservedLogIdleFixture(t)
			failure := errors.New("write failed")
			calls := 0
			l.writeFile = func(f *os.File, b []byte) (int, error) {
				calls++
				if calls == 2 {
					switch mode {
					case "failure":
						return 0, failure
					case "partial":
						return f.Write(b[:5])
					}
				}
				return f.Write(b)
			}
			appendLog(t, l, logRecord("", 0, "first"))
			count, entry := l.bytes, l.idle.entry
			clock.advance(time.Minute)
			next := logRecord("", 1, "next")
			batch, err := frameObserved([]ObservedRecord{next})
			appendIdleLogMust(t, err)
			err = l.Append([]ObservedRecord{next})
			written := int64(len(batch))
			switch mode {
			case "failure":
				written = 0
				if !errors.Is(err, failure) {
					t.Fatalf("failed write error=%v", err)
				}
			case "partial":
				written = 5
				if !errors.Is(err, io.ErrShortWrite) {
					t.Fatalf("partial write error=%v", err)
				}
			default:
				appendIdleLogMust(t, err)
			}
			if l.bytes != count+written || !l.idle.used.Equal(clock.now()) || l.idle.entry != entry {
				t.Fatal("write attempt lost accounting or last use")
			}
			clock.advance(time.Minute)
			appendIdleLogMust(t, q.expire(clock.now()))
			if l.file == nil {
				t.Fatal("write attempt did not extend TTL")
			}
			clock.advance(time.Minute)
			appendIdleLogMust(t, q.expire(clock.now()))
			if l.file != nil {
				t.Fatal("write attempt did not eventually expire")
			}
			last := logRecord("", 2, "last")
			appendLog(t, l, last)
			got := readLog(t, l.dir)
			if got[len(got)-1] != last {
				t.Fatal("reopen failed to isolate torn write")
			}
		})
	}
}

func TestObservedLogIdleRetryAndFold(t *testing.T) {
	for _, mode := range []string{"read", "replace"} {
		t.Run(mode, func(t *testing.T) {
			l, q, clock := newObservedLogIdleFixture(t)
			first, next := logRecord("first", 0, strings.Repeat("m", 800)), logRecord("second", 1, "next")
			firstFrame, _ := frameObserved([]ObservedRecord{first})
			nextFrame, _ := frameObserved([]ObservedRecord{next})
			l.maxBytes = int64(len(firstFrame) + len(nextFrame)/2)
			failure := errors.New("rotation unavailable")
			fail, reads, replaces := true, 0, 0
			l.readFile = func(path string) ([]byte, error) {
				reads++
				if fail && mode == "read" {
					return nil, failure
				}
				return wsstate.ReadFileShared(path)
			}
			l.replace = func(src, dst string) error {
				replaces++
				if fail && mode == "replace" {
					return failure
				}
				return wsstate.ReplaceFileOnce(src, dst)
			}
			appendLog(t, l, first)
			appendLog(t, l, next)
			if !l.staleDue || l.retryAt <= l.bytes {
				t.Fatal("fixture did not defer failed rotation")
			}
			count, retry, priorReads, priorReplaces := l.bytes, l.retryAt, reads, replaces
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			if l.bytes != count || l.retryAt != retry || !l.staleDue {
				t.Fatal("idle close changed retry state")
			}
			fail = false
			last := logRecord("third", 2, "last")
			lastFrame, _ := frameObserved([]ObservedRecord{last})
			appendLog(t, l, last)
			if l.bytes != count+int64(len(lastFrame)) || l.retryAt != retry || reads != priorReads || replaces != priorReplaces {
				t.Fatal("unchanged idle reopen retried rotation or replaced logical accounting")
			}
			want := []ObservedRecord{first, next, last}
			if got := readLog(t, l.dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
				t.Fatal("idle retry changed fold")
			}
			// Reach the retained retry threshold, then prove compaction still works.
			for l.bytes < retry {
				appendLog(t, l, last)
			}
			appendLog(t, l, last)
			if replaces != priorReplaces+1 || l.retryAt != 0 {
				t.Fatal("retained retry threshold never recovered")
			}
			if got := readLog(t, l.dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
				t.Fatal("recovered compaction changed fold")
			}
		})
	}
}

func TestObservedLogIdleCompactedSnapshotAccounting(t *testing.T) {
	l, q, clock := newObservedLogIdleFixture(t)
	l.maxBytes = 1 << 20
	var want []ObservedRecord
	for i, agent := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		want = append(want, logRecord(agent, i, "model"))
	}
	appendLog(t, l, want...)
	rotations := 0
	l.replace = func(src, dst string) error { rotations++; return wsstate.ReplaceFileOnce(src, dst) }
	l.maxBytes = 500
	next := logRecord("next", 8, "third")
	want = append(want, next)
	appendLog(t, l, next)
	if rotations != 1 || len(appendIdleLogRaw(t, ObservedLogPath(l.dir))) <= int(l.maxBytes) || l.bytes >= l.maxBytes {
		t.Fatal("fixture needs an oversized recovery snapshot excluded from logical bytes")
	}
	for i := 0; i < 2; i++ {
		count := l.bytes
		clock.advance(appendIdleTTL)
		appendIdleLogMust(t, q.expire(clock.now()))
		if l.file != nil || l.bytes != count {
			t.Fatal("idle close changed logical bytes")
		}
		next = logRecord("last", 9+i, "last")
		want = append(want, next)
		appendLog(t, l, next)
		if rotations != 1 || l.bytes >= l.maxBytes {
			t.Fatal("idle reopen counted snapshot and repeated rotation")
		}
	}
	if got := readLog(t, l.dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
		t.Fatal("idle cycles changed compacted fold")
	}
}

func TestObservedLogIdleReplacementAccounting(t *testing.T) {
	for _, mode := range []string{"replacement", "missing", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			l, q, clock := newObservedLogIdleFixture(t)
			l.maxBytes = 1
			rotations := 0
			l.replace = func(src, dst string) error { rotations++; return errors.New("rotation unavailable") }
			first, second := logRecord("a", 0, "first"), logRecord("b", 1, "second")
			appendLog(t, l, first)
			appendLog(t, l, second)
			if rotations != 1 || l.retryAt == 0 || !l.staleDue {
				t.Fatal("fixture did not retain failed-rotation accounting")
			}
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			captured := *l.idleLog.stamp
			path := ObservedLogPath(l.dir)
			external := logRecord("external", 2, strings.Repeat("x", 100))
			raw, _ := frameObserved([]ObservedRecord{external})
			switch mode {
			case "replacement":
				appendIdleLogMust(t, os.Rename(path, filepath.Join(l.dir, observedLogPreviousName)))
				appendIdleLogMust(t, os.WriteFile(path, raw, 0600))
			case "missing":
				appendIdleLogMust(t, os.Remove(path))
			case "truncated":
				appendIdleLogMust(t, os.WriteFile(path, []byte{'\n'}, 0600))
				stamp, err := wsstate.StatPath(path)
				appendIdleLogMust(t, err)
				if stamp.ID != captured.ID || stamp.Size >= captured.Size {
					t.Fatal("fixture did not truncate the same identity")
				}
			}
			last := logRecord("last", 3, "last")
			appendLog(t, l, last)
			batch, _ := frameObserved([]ObservedRecord{last})
			if l.bytes != int64(len(batch)) || l.retryAt != 0 || l.staleDue || rotations != 1 || l.idleLog.stamp != nil {
				t.Fatal("replacement retained stale counter or immediately rotated")
			}
			want := []ObservedRecord{last}
			if mode == "replacement" {
				want = []ObservedRecord{first, second, external, last}
			}
			if got := readLog(t, l.dir); !reflect.DeepEqual(logModels(got), logModels(want)) {
				t.Fatal("replacement append changed surviving fold")
			}
		})
	}
}

func TestObservedLogIdleStalledWriterSkipsSweep(t *testing.T) {
	l, q, clock := newObservedLogIdleFixture(t)
	entered, release, writeDone, sweepDone := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	calls := 0
	l.writeFile = func(f *os.File, b []byte) (int, error) {
		calls++
		if calls == 2 {
			close(entered)
			<-release
		}
		return f.Write(b)
	}
	appendLog(t, l, logRecord("", 0, "first"))
	other := newAppendIdleLogFixture(t, q, "rate")
	appendIdleLogMust(t, other.append(0))
	var writeErr, sweepErr error
	sweepStarted := false
	t.Cleanup(func() {
		unblock.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "stalled append joined", writeDone)
		if sweepStarted {
			wstestutil.WaitSignal(t, "stalled-writer sweep joined", sweepDone)
		}
	})
	go func() { writeErr = l.Append([]ObservedRecord{logRecord("", 1, "next")}); close(writeDone) }()
	wstestutil.WaitSignal(t, "real writer entered writeFile under log mutex", entered)
	clock.advance(appendIdleTTL)
	sweepStarted = true
	go func() { sweepErr = q.expire(clock.now()); close(sweepDone) }()
	wstestutil.WaitSignal(t, "sweep completes with real writer stalled", sweepDone)
	appendIdleLogMust(t, sweepErr)
	if *other.file != nil || appendIdleTestQueueLen(q) != 1 {
		t.Fatal("busy writer blocked another session's expiry")
	}
	appendIdleLogMust(t, other.append(1))
	unblock.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "real writer completes", writeDone)
	appendIdleLogMust(t, writeErr)
	appendIdleLogMust(t, q.expire(clock.now()))
	if l.file == nil || !l.idle.used.Equal(clock.now()) {
		t.Fatal("completed write was expired using stale last use")
	}
	clock.advance(appendIdleTTL)
	appendIdleLogMust(t, q.expire(clock.now()))
	if l.file != nil || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("skipped log was never revisited")
	}
}
