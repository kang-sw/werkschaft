package wspricingcache_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

func TestSQLiteRecoveryAndUnchangedChecksCommitNothing(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var commits atomic.Int32
	storeOpts := wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}}
	store, err := wsmeta.Open(dir, storeOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	c := newClock()
	var requests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			return response(200, payload(7), `"persisted"`), nil
		}
		if r.Header.Get("If-None-Match") != `"persisted"` {
			t.Error("restart lost conditional ETag")
		}
		return response(304, "", ""), nil
	})
	opts := wspricingcache.Options{Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer}
	m := wspricingcache.New(ctx, opts)
	cancel, done := run(t, m)
	timer := c.next(t, 24*time.Hour)
	cost(t, m.Catalog(), 7)
	if commits.Load() != 1 {
		t.Fatalf("changed payload commits=%d, want 1", commits.Load())
	}
	c.advance(24*time.Hour, timer)
	c.next(t, 24*time.Hour)
	if commits.Load() != 1 {
		t.Fatal("304 added a WAL commit")
	}
	cancel()
	await(t, done)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := wsmeta.Open(dir, storeOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	opts.Store = reopened
	restarted := wspricingcache.New(ctx, opts)
	cost(t, restarted.Catalog(), 7)
	if restarted.Catalog().Metadata().AsOf != initialAsOf {
		t.Fatal("restart lost original asOf")
	}
	cancelRestart, doneRestart := run(t, restarted)
	c.next(t, 24*time.Hour)
	cancelRestart()
	await(t, doneRestart)
	if requests.Load() != 3 || commits.Load() != 1 {
		t.Fatalf("requests=%d commits=%d, want 3/1", requests.Load(), commits.Load())
	}
	for i := 0; i < 1000; i++ {
		cost(t, restarted.Catalog(), 7)
	}
	if commits.Load() != 1 {
		t.Fatal("projection added WAL writes")
	}
}
