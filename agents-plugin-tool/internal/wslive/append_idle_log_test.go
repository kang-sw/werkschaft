package wslive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type appendIdleLogFixture struct {
	file    **os.File
	bytes   *int64
	idle    *appendIdleHandle
	log     *appendIdleLog
	path    string
	append  func(int) error
	open    func() error
	close   func() error
	read    func()
	retryAt *int64
}

func newAppendIdleLogFixture(t *testing.T, q *appendIdleQueue, kind string) appendIdleLogFixture {
	t.Helper()
	dir := t.TempDir()
	before := wsstate.FileIOCounters()["file_io_total"]
	registered := appendIdleTestQueueLen(q)
	var f appendIdleLogFixture
	if kind == "observed" {
		l := NewObservedLog(dir)
		l.idle.queue, l.now = q, q.now
		f = appendIdleLogFixture{file: &l.file, bytes: &l.bytes, idle: &l.idle, log: &l.idleLog, retryAt: &l.retryAt,
			path: ObservedLogPath(dir), close: l.Close,
			append: func(n int) error { return l.Append([]ObservedRecord{logRecord("", n, "model")}) },
			open:   func() error { l.mu.Lock(); defer l.mu.Unlock(); return l.ensureOpen(q.now()) },
			read:   func() { readLog(t, dir) }}
	} else {
		l := NewOutputRateLog(dir)
		l.idle.queue = q
		f = appendIdleLogFixture{file: &l.file, bytes: &l.bytes, idle: &l.idle, log: &l.idleLog,
			path: OutputRatePath(dir), close: l.Close,
			append: func(n int) error { return l.Append(&OutputRate{OutputTps: 25, At: int64(n + 1)}) },
			open:   func() error { l.mu.Lock(); defer l.mu.Unlock(); return l.ensureOpen() },
			read: func() {
				if _, err := ReadOutputRate(dir); err != nil {
					t.Fatal(err)
				}
			}}
	}
	if got := wsstate.FileIOCounters()["file_io_total"]; got != before || *f.file != nil || appendIdleTestQueueLen(q) != registered {
		t.Fatal("constructor performed I/O or registered a handle")
	}
	t.Cleanup(func() { _ = f.close() })
	return f
}

func appendIdleLogMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func appendIdleLogRaw(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	appendIdleLogMust(t, err)
	return b
}

func assertClosedFileHandle(t *testing.T, f *os.File, msg string) {
	t.Helper()
	if _, err := f.Stat(); !isClosedHandleStatErr(err) {
		t.Fatalf("%s: stat err = %v", msg, err)
	}
	if err := f.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("%s: repeat close err = %v, want os.ErrClosed", msg, err)
	}
}

func TestAppendIdleLogLazyOpenAndUse(t *testing.T) {
	for _, kind := range []string{"observed", "rate"} {
		t.Run(kind, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newAppendIdleLogFixture(t, q, kind)
			appendIdleLogMust(t, os.Mkdir(f.path, 0700))
			if err := f.append(0); err == nil || *f.file != nil || f.idle.entry != nil || appendIdleTestQueueLen(q) != 0 {
				t.Fatalf("failed open retained a handle: %v", err)
			}
			appendIdleLogMust(t, os.Remove(f.path))
			appendIdleLogMust(t, f.open())
			if !f.idle.used.Equal(clock.now()) || f.idle.entry == nil || len(appendIdleLogRaw(t, f.path)) != 0 {
				t.Fatal("successful open without a write did not register last use")
			}
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			if *f.file != nil || f.idle.entry != nil {
				t.Fatal("open-only handle did not expire")
			}
			appendIdleLogMust(t, f.append(0))
			clock.advance(10 * time.Second)
			before := wsstate.FileIOCounters()["file_io_total"]
			appendIdleLogMust(t, f.append(1))
			if got := wsstate.FileIOCounters()["file_io_total"] - before; got != 1 {
				t.Fatalf("warm append I/O = %d, want one write", got)
			}
			used := clock.now()
			clock.advance(appendIdleTTL - time.Nanosecond)
			f.read()
			appendIdleLogMust(t, q.expire(clock.now()))
			if *f.file == nil || !f.idle.used.Equal(used) {
				t.Fatal("read changed last use or write did not refresh it")
			}
			clock.advance(time.Nanosecond)
			appendIdleLogMust(t, q.expire(clock.now()))
			if *f.file != nil || appendIdleTestQueueLen(q) != 0 {
				t.Fatal("read postponed idle expiry")
			}
		})
	}
}

func TestAppendIdleLogCaptureFailureAndCursor(t *testing.T) {
	for _, kind := range []string{"observed", "rate"} {
		t.Run(kind, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newAppendIdleLogFixture(t, q, kind)
			failure := errors.New("capture failed")
			fail, calls := true, 0
			f.log.statHandle = func(h *os.File) (wsstate.FileStamp, error) {
				calls++
				if fail {
					return wsstate.FileStamp{}, failure
				}
				return wsstate.StatHandle(h)
			}
			appendIdleLogMust(t, f.append(0))
			file, entry, used, count := *f.file, f.idle.entry, f.idle.used, *f.bytes
			for i := 1; i < appendIdleBatch; i++ {
				newAppendIdleTestWriter(t, q)
			}
			tail := newAppendIdleLogFixture(t, q, kind)
			appendIdleLogMust(t, tail.append(0))
			clock.advance(appendIdleTTL)
			if err := q.expire(clock.now()); !errors.Is(err, failure) || !strings.Contains(err.Error(), "stat idle append handle") {
				t.Fatalf("capture error = %v", err)
			}
			if *f.file != file || f.idle.entry != entry || !f.idle.used.Equal(used) || *f.bytes != count || f.log.stamp != nil || *tail.file == nil {
				t.Fatal("failed capture changed writer state or exceeded inspected budget")
			}
			if _, err := wsstate.StatHandle(file); err != nil {
				t.Fatal("capture failure closed handle:", err)
			}
			fail = false
			appendIdleLogMust(t, q.expire(clock.now()))
			if *tail.file != nil || *f.file != nil || calls != 2 || appendIdleTestQueueLen(q) != 0 {
				t.Fatal("cursor failed to reach tail and retry retained capture")
			}
		})
	}
}

func TestAppendIdleLogCloseFailureClearsHandle(t *testing.T) {
	for _, kind := range []string{"observed", "rate"} {
		t.Run(kind, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newAppendIdleLogFixture(t, q, kind)
			failure := errors.New("idle close failed")
			f.log.idleClose = func(h *os.File) error { return errors.Join(h.Close(), failure) }
			appendIdleLogMust(t, f.append(0))
			old, count := *f.file, *f.bytes
			clock.advance(appendIdleTTL)
			if err := q.expire(clock.now()); !errors.Is(err, failure) {
				t.Fatalf("close error = %v", err)
			}
			if *f.file != nil || f.idle.entry != nil || appendIdleTestQueueLen(q) != 0 || *f.bytes != count || f.log.stamp == nil {
				t.Fatal("close error retained released handle or lost accounting/capture")
			}
			assertClosedFileHandle(t, old, "actual handle was not closed")
			appendIdleLogMust(t, q.expire(clock.now()))
			appendIdleLogMust(t, f.append(1))
			if f.log.stamp != nil || f.idle.entry == nil || *f.bytes <= count {
				t.Fatal("close failure prevented lazy reopen")
			}
		})
	}
}

func TestAppendIdleLogReopenStatFailureRetainsCapture(t *testing.T) {
	for _, kind := range []string{"observed", "rate"} {
		t.Run(kind, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newAppendIdleLogFixture(t, q, kind)
			failure := errors.New("reopen stat failed")
			fail := false
			var reopened *os.File
			f.log.statHandle = func(h *os.File) (wsstate.FileStamp, error) {
				if fail {
					reopened = h
					return wsstate.FileStamp{}, failure
				}
				return wsstate.StatHandle(h)
			}
			appendIdleLogMust(t, f.append(0))
			var retry int64
			if f.retryAt != nil {
				retry = *f.bytes + 1000
				*f.retryAt = retry
			}
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			stamp, count, raw := f.log.stamp, *f.bytes, appendIdleLogRaw(t, f.path)
			fail = true
			writes := wsstate.FileIOCounters()["file_io_write"]
			if err := f.append(1); !errors.Is(err, failure) || !strings.Contains(err.Error(), "stat reopened append handle") {
				t.Fatalf("reopen error = %v", err)
			}
			if *f.file != nil || f.idle.entry != nil || appendIdleTestQueueLen(q) != 0 || f.log.stamp != stamp || *f.bytes != count {
				t.Fatal("failed reopen retained new handle or destroyed retry evidence")
			}
			if f.retryAt != nil && *f.retryAt != retry {
				t.Fatal("failed reopen changed rotation retry threshold")
			}
			if reopened == nil {
				t.Fatal("reopen stat was not attempted")
			}
			assertClosedFileHandle(t, reopened, "failed reopen handle leaked")
			if !bytes.Equal(raw, appendIdleLogRaw(t, f.path)) || wsstate.FileIOCounters()["file_io_write"] != writes {
				t.Fatal("failed reopen wrote under unverified accounting")
			}
			fail = false
			appendIdleLogMust(t, f.append(1))
			if f.log.stamp != nil || f.idle.entry == nil || *f.bytes <= count {
				t.Fatal("reopen retry lost capture/accounting")
			}
			if f.retryAt != nil && *f.retryAt != retry {
				t.Fatal("successful unchanged reopen lost rotation retry threshold")
			}
		})
	}
}

func TestAppendIdleLogConcurrentLifecycle(t *testing.T) {
	for _, kind := range []string{"observed", "rate"} {
		t.Run(kind, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newAppendIdleLogFixture(t, q, kind)
			start, done := make(chan struct{}), make(chan struct{})
			errs := make(chan error, 3)
			var wg sync.WaitGroup
			for _, work := range []func(int) error{f.append, func(int) error { return f.close() }, func(int) error { clock.advance(appendIdleTTL); return q.expire(clock.now()) }} {
				wg.Add(1)
				go func(work func(int) error) {
					defer wg.Done()
					<-start
					for i := 0; i < 32; i++ {
						if err := work(i); err != nil {
							errs <- err
							return
						}
					}
				}(work)
			}
			go func() { wg.Wait(); close(done); close(errs) }()
			t.Cleanup(func() { wstestutil.WaitSignal(t, "concurrent log lifecycle joined", done) })
			close(start)
			wstestutil.WaitSignal(t, "concurrent log lifecycle completed", done)
			for err := range errs {
				t.Fatal(err)
			}
			appendIdleLogMust(t, f.append(32))
			if kind == "observed" {
				if got := readLog(t, filepath.Dir(f.path)); len(got) != 33 {
					t.Fatalf("concurrent lifecycle recovered %d records, want 33", len(got))
				}
			} else {
				got, err := ReadOutputRate(filepath.Dir(f.path))
				if err != nil || got == nil || got.At != 33 {
					t.Fatalf("concurrent lifecycle recovered rate=%+v error=%v", got, err)
				}
			}
			appendIdleLogMust(t, f.close())
			if appendIdleTestQueueLen(q) != 0 {
				t.Fatal("explicit close retained registration")
			}
		})
	}
}
