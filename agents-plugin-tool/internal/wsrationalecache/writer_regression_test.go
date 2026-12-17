package wsrationalecache

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Wrap only this store's SQLite connections. A process-wide scalar function
// cannot be unregistered between runs. Pause after the real INSERT succeeds,
// while the row is still invisible to a second connection's WAL snapshot.
type insertConnector struct {
	base driver.Driver
	dsn  string
	hold *gate
}

func (c insertConnector) Driver() driver.Driver { return c.base }

func (c insertConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.base.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return insertConn{conn, conn.(driver.ExecerContext), conn.(driver.QueryerContext), c.hold}, nil
}

type insertConn struct {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
	hold *gate
}

func (c insertConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	if err != nil || !strings.HasPrefix(query, "INSERT OR IGNORE INTO commits(") {
		return stmt, err
	}
	return insertStmt{stmt, c.hold}, nil
}

type insertStmt struct {
	driver.Stmt
	hold *gate
}

func (s insertStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	result, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return result, s.hold.wait(ctx)
}

// holdCommitInsert pins the handle and returns a release that also verifies
// the holder's result. Failure cleanup releases it before joining any waiter.
func holdCommitInsert(t *testing.T, ctx context.Context, m *Manager, root string, mode writeMode) (*handle, *gate, func()) {
	t.Helper()
	h, err := m.acquire(ctx, cloneDir(t, m.opts.State.CacheHome, root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.release(h) })
	hold := newGate()
	st := h.st
	connector := insertConnector{st.db.Driver(), storeDSN(st.path), hold}
	if err := st.close(); err != nil {
		t.Fatal(err)
	}
	st.db = sql.OpenDB(connector)
	st.db.SetMaxOpenConns(maxOpenConns)
	st.db.SetMaxIdleConns(maxIdleConns)

	done := make(chan struct{})
	var holderErr error
	go func() {
		defer close(done)
		if mode == writeMaintenance {
			holderErr = m.Warm(ctx, nil, root)
			return
		}
		set, ok, err := m.Source(nil).Commits(ctx, root, wsrationale.CommitQuery{})
		if err != nil || !ok || len(set.Commits) != 1 {
			holderErr = fmt.Errorf("foreground holder rows=%d ok=%v err=%v", len(set.Commits), ok, err)
		}
	}()
	join := func() {
		hold.release()
		wstestutil.WaitSignal(t, "join INSERT holder", done)
	}
	t.Cleanup(join)
	wstestutil.WaitSignal(t, "real SQLite commit INSERT before COMMIT", hold.entered)
	st.writer.mu.Lock()
	owner, released := st.writer.owner, st.writer.released
	st.writer.mu.Unlock()
	if owner != mode || released != nil {
		t.Fatalf("writer owner=%d released=%v, want uncontended mode %d", owner, released, mode)
	}
	return h, hold, func() {
		join()
		if holderErr != nil {
			t.Fatalf("INSERT holder mode %d: %v", mode, holderErr)
		}
	}
}

// Finish the subprocess before parsing so cancellation in the consumer
// cannot be mistaken for Git returning a context error.
type flushRunner struct {
	countingRunner
	consumeErr error
}

func (r *flushRunner) StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	var buf bytes.Buffer
	err := r.countingRunner.StreamGitStdin(ctx, root, stdin, func(rd io.Reader) error {
		_, err := buf.ReadFrom(rd)
		return err
	}, args...)
	if err != nil {
		return err
	}
	r.consumeErr = consume(&buf)
	return r.consumeErr
}

// Pause immediately after sampling the caller's state at writer acquisition.
// The busy result must still yield to cancellation racing with that check.
// Cause carries the actual ShortTimeoutContext error when the test arms the
// deadline here, keeping Git and SQLite setup outside the timeout budget.
type flushContext struct {
	context.Context
	checked *gate
}

func (c *flushContext) Err() error {
	err := context.Cause(c.Context)
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:])
	frame, _ := runtime.CallersFrames(pcs[:]).Next()
	if err == nil && strings.HasSuffix(frame.Function, ".(*writerGate).acquire") {
		_ = c.checked.wait(c.Context)
	}
	return err
}

func TestForegroundFlushDuringWarm(t *testing.T) {
	for _, chunk := range []int{1, 2} {
		for _, tc := range []struct {
			name string
			want error
		}{
			{"live", nil},
			{"cancel", context.Canceled},
			{"deadline", context.DeadlineExceeded},
		} {
			t.Run(fmt.Sprintf("chunk_%d/%s", chunk, tc.name), func(t *testing.T) {
				root := makeRepo(t, 1)
				head := runGit(t, root, nil, "rev-parse", "HEAD")
				m := newTestManager(t, "", Options{ChunkSize: chunk})
				ctx, stop := wstestutil.WaitContext(t)
				defer stop()
				h, hold, finish := holdCommitInsert(t, ctx, m, root, writeMaintenance)
				caller, cancel := context.WithCancelCause(ctx)
				check := &flushContext{caller, newGate()}
				r := &flushRunner{}
				done := make(chan struct{})
				var set wsrationale.CommitSet
				var ok bool
				var err error
				go func() {
					defer close(done)
					set, ok, err = m.Source(r).Commits(check, root, wsrationale.CommitQuery{})
				}()
				defer func() {
					cancel(nil)
					check.checked.release()
					hold.release()
					wstestutil.WaitSignal(t, "join foreground flush", done)
				}()

				wstestutil.WaitSignal(t, "foreground flush at writer acquisition", check.checked.entered)
				m.mu.Lock()
				active := h.activeInserts
				m.mu.Unlock()
				if oids := fedOIDs(r.logStdins()); active != 2 || len(oids) != 1 || oids[0] != head {
					t.Fatalf("admitted inserts=%d log OIDs=%v, want both batches and only %s", active, oids, head)
				}
				switch tc.want {
				case context.Canceled:
					cancel(nil)
				case context.DeadlineExceeded:
					deadline, clear := wstestutil.ShortTimeoutContext(t, 100*time.Millisecond)
					defer clear()
					wstestutil.WaitSignal(t, "expire caller at flush", deadline.Done())
					cancel(deadline.Err())
				}
				check.checked.release()
				wstestutil.WaitSignal(t, "foreground reply before Warm release", done)
				if !errors.Is(err, tc.want) || ok || set.Commits != nil || set.TruncatedAt != 0 || ctx.Err() != nil {
					t.Fatalf("foreground rows=%d truncatedAt=%d ok=%v err=%v want=%v parent=%v", len(set.Commits), set.TruncatedAt, ok, err, tc.want, ctx.Err())
				}
				// Only chunk 1 flushes inside consume. Chunk 2 must return
				// successfully from consume and flush the partial batch later.
				var wantConsume error
				if chunk == 1 {
					wantConsume = errMaintenanceBusy
				}
				if !errors.Is(r.consumeErr, wantConsume) {
					t.Fatalf("consume err=%v, want %v", r.consumeErr, wantConsume)
				}
				finish()
			})
		}
	}
}

func TestForegroundWriterCancellation(t *testing.T) {
	for _, mode := range []string{"inline", "auxiliary"} {
		t.Run(mode, func(t *testing.T) {
			root := makeRepo(t, 1)
			head := runGit(t, root, nil, "rev-parse", "HEAD")
			m := newTestManager(t, "", Options{ChunkSize: 1})
			ctx, stop := wstestutil.WaitContext(t)
			defer stop()
			h, hold, finish := holdCommitInsert(t, ctx, m, root, writeInline)
			caller, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			r := &flushRunner{}
			var set wsrationale.CommitSet
			var ok bool
			var err error
			go func() {
				defer close(done)
				if mode == "auxiliary" {
					err = h.st.dropTip(caller, head)
					return
				}
				set, ok, err = m.Source(r).Commits(caller, root, wsrationale.CommitQuery{})
			}()
			defer func() {
				cancel()
				hold.release()
				wstestutil.WaitSignal(t, "join waiting writer", done)
			}()
			// The first contender creates released under the gate mutex.
			g := &h.st.writer
			wstestutil.Wait(t, "writer queued behind inline INSERT", func() (bool, string) {
				g.mu.Lock()
				defer g.mu.Unlock()
				return g.owner == writeInline && g.released != nil, "no waiter on inline writer"
			})
			cancel()
			wstestutil.WaitSignal(t, "canceled writer before holder release", done)
			if !errors.Is(err, context.Canceled) || ctx.Err() != nil || ok || set.Commits != nil || set.TruncatedAt != 0 {
				t.Fatalf("waiting writer rows=%d truncatedAt=%d ok=%v err=%v parent=%v", len(set.Commits), set.TruncatedAt, ok, err, ctx.Err())
			}
			if mode == "inline" && !errors.Is(r.consumeErr, context.Canceled) {
				t.Fatalf("queued flush returned %v, want context.Canceled", r.consumeErr)
			}
			finish()
		})
	}
}
