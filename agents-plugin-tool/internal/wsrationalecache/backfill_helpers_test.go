package wsrationalecache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// fakeClock is a race-safe injectable Options.Now.
type fakeClock struct{ ns atomic.Int64 }

func newFakeClock() *fakeClock {
	c := &fakeClock{}
	c.ns.Store(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func (c *fakeClock) Now() time.Time          { return time.Unix(0, c.ns.Load()) }
func (c *fakeClock) Advance(d time.Duration) { c.ns.Add(int64(d)) }

// syncBuffer is a goroutine-safe Options.Log.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// hookRunner is a countingRunner whose git log --stdin calls (one per
// backfill chunk) run before/after hooks with a 1-based call number.
type hookRunner struct {
	countingRunner
	logCalls atomic.Int32
	before   func(ctx context.Context, call int) error
	after    func(call int)
}

func (r *hookRunner) StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	call := int(r.logCalls.Add(1))
	if r.before != nil {
		if err := r.before(ctx, call); err != nil {
			r.record(args, "")
			return err
		}
	}
	err := r.countingRunner.StreamGitStdin(ctx, root, stdin, consume, args...)
	if r.after != nil {
		r.after(call)
	}
	return err
}

// gate blocks a hook until released; entered closes on first arrival.
type gate struct {
	entered, open       chan struct{}
	enterOnce, openOnce sync.Once
}

func newGate() *gate { return &gate{entered: make(chan struct{}), open: make(chan struct{})} }

func (g *gate) wait(ctx context.Context) error {
	g.enterOnce.Do(func() { close(g.entered) })
	select {
	case <-g.open:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gate) release() { g.openOnce.Do(func() { close(g.open) }) }

// blockFirst returns a before hook that holds chunk 1 at g.
func blockFirst(g *gate) func(context.Context, int) error {
	return func(ctx context.Context, call int) error {
		if call == 1 {
			return g.wait(ctx)
		}
		return nil
	}
}

// makeRepo creates a repository with n commits.
func makeRepo(t *testing.T, n int) string {
	t.Helper()
	root := initRepo(t)
	for i := 1; i <= n; i++ {
		commitOn(t, root, fmt.Sprintf("2026-09-%02d", (i-1)%28+1), map[string]string{"f.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
	}
	return root
}

// fedOIDs flattens every git log stdin in call order.
func fedOIDs(stdins []string) []string {
	var out []string
	for _, s := range stdins {
		out = append(out, strings.Fields(s)...)
	}
	return out
}

func leaseRows(t *testing.T, m *Manager, dir string) int {
	t.Helper()
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	var n int
	if err := h.st.db.QueryRow("SELECT COUNT(*) FROM leases").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func machineLeasePresent(t *testing.T, cacheHome string) bool {
	t.Helper()
	root, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(root, MachineLeaseName))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}
