package wslive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestOutputRateLogIdleAccounting(t *testing.T) {
	for _, mode := range []string{"unchanged", "growth", "replacement", "missing", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			dir := t.TempDir()
			l := NewOutputRateLog(dir)
			l.idle.queue = q
			t.Cleanup(func() { _ = l.Close() })
			rate := &OutputRate{OutputTps: 25, At: 1}
			appendIdleLogMust(t, l.Append(rate))
			count := l.bytes
			l.maxBytes = count * 3
			path, previous := OutputRatePath(dir), filepath.Join(dir, outputRatePreviousName)
			raw := appendIdleLogRaw(t, path)
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			if l.bytes != count || !l.prepared || l.file != nil {
				t.Fatal("idle close reset accounting")
			}
			want := count * 2
			switch mode {
			case "growth":
				appendIdleLogMust(t, os.WriteFile(path, bytes.Repeat(raw, 5), 0600))
			case "replacement":
				appendIdleLogMust(t, os.Rename(path, previous))
				appendIdleLogMust(t, os.WriteFile(path, bytes.Repeat(raw, 5), 0600))
				want = count // Reconciled physical bytes force exactly one rotation.
			case "missing":
				appendIdleLogMust(t, os.Remove(path))
				want = count
			case "truncated":
				appendIdleLogMust(t, os.WriteFile(path, []byte{'\n'}, 0600))
				stamp, err := wsstate.StatPath(path)
				appendIdleLogMust(t, err)
				if stamp.ID != l.idleLog.stamp.ID || stamp.Size >= l.idleLog.stamp.Size {
					t.Fatal("fixture did not truncate the same identity")
				}
				want = count + 1
			}
			rate.At = 2
			appendIdleLogMust(t, l.Append(rate))
			if l.bytes != want || l.idleLog.stamp != nil || l.idle.entry == nil {
				t.Fatalf("reopen accounting=%d want=%d", l.bytes, want)
			}
			if mode == "replacement" {
				if got := appendIdleLogRaw(t, previous); !bytes.Equal(got, bytes.Repeat(raw, 5)) {
					t.Fatal("replacement was not reconciled before rotation")
				}
			} else if _, err := os.Stat(previous); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unchanged or small replacement unexpectedly rotated: %v", err)
			}
			got, err := ReadOutputRate(dir)
			if err != nil || got == nil || *got != *rate {
				t.Fatalf("recovered rate=%+v error=%v", got, err)
			}
			clock.advance(appendIdleTTL)
			appendIdleLogMust(t, q.expire(clock.now()))
			appendIdleLogMust(t, l.Close())
			appendIdleLogMust(t, l.Close())
			if l.prepared || l.bytes != 0 || l.idleLog.stamp != nil || appendIdleTestQueueLen(q) != 0 {
				t.Fatal("explicit close after idle did not reset accounting/capture")
			}
			l.maxBytes = 1 << 20
			physical := int64(len(appendIdleLogRaw(t, path)))
			appendIdleLogMust(t, l.Append(rate))
			if l.bytes != physical+count {
				t.Fatal("explicitly closed log did not seed physical size on reopen")
			}
		})
	}
}

func TestOutputRateLogIdleFailedWriteRefreshesUse(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	l := NewOutputRateLog(t.TempDir())
	l.idle.queue = q
	t.Cleanup(func() { _ = l.Close() })
	rate := &OutputRate{OutputTps: 25, At: 1}
	appendIdleLogMust(t, l.Append(rate))
	count, entry := l.bytes, l.idle.entry
	appendIdleLogMust(t, l.file.Close())
	clock.advance(time.Minute)
	if err := l.Append(rate); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write error=%v", err)
	}
	if !l.idle.used.Equal(clock.now()) || l.idle.entry != entry || l.bytes != count {
		t.Fatal("failed write did not refresh last use")
	}
	clock.advance(time.Minute)
	appendIdleLogMust(t, q.expire(clock.now()))
	if l.file == nil {
		t.Fatal("failed write was treated as idle")
	}
	if err := l.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("explicit close error=%v", err)
	}
	if l.file != nil || l.idle.entry != nil || l.prepared || l.bytes != 0 || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("close error retained handle/accounting")
	}
}
