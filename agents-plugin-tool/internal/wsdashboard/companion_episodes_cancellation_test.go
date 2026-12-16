package wsdashboard

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// database/sql checks Done even when the connection is immediately available.
// With no contention only Err (admission) should reach the caller's context.
type episodeSQLProbe struct {
	context.Context
	doneCalls atomic.Int32
}

func (c *episodeSQLProbe) Done() <-chan struct{} {
	c.doneCalls.Add(1)
	return c.Context.Done()
}

func openEpisodeProbeStore(t *testing.T, opts CompanionEpisodesOptions) *CompanionEpisodesStore {
	t.Helper()
	dir := t.TempDir()
	opts.CheckpointIdle = -1
	store, err := OpenCompanionEpisodes(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close episodes: %v", err)
		}
		// A leaked SQLite statement can prevent removal on Windows.
		if err := os.Remove(store.Path()); err != nil {
			t.Errorf("remove episodes database: %v", err)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove episodes directory: %v", err)
		}
	})
	return store
}

func TestCompanionEpisodesStartupShieldAfterBusyDeadline(t *testing.T) {
	var probe episodeSQLProbe
	store := openEpisodeProbeStore(t, CompanionEpisodesOptions{
		beforeSQLiteOpen: func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
			deadline, ok := ctx.Deadline()
			if !ok || ctx.Done() == nil || ctx.Err() != nil || busyUntil.IsZero() || !deadline.After(busyUntil) {
				t.Errorf("init deadline = %v, err = %v, busy deadline = %v", deadline, ctx.Err(), busyUntil)
			}
			probe.Context = ctx
			return &probe, time.Unix(1, 0)
		},
	})
	if probe.Context == nil {
		t.Fatal("startup hook was not called")
	}
	if n := probe.doneCalls.Load(); n != 0 {
		t.Fatalf("startup consulted caller Done %d times", n)
	}
	if count, err := store.CountEpisodes(context.Background()); err != nil || count != 0 {
		t.Fatalf("migrated episode count = %d, err = %v", count, err)
	}
}

func TestCompanionEpisodesCancelledStartup(t *testing.T) {
	dir := t.TempDir()
	var probe episodeSQLProbe
	store, err := OpenCompanionEpisodes(dir, CompanionEpisodesOptions{
		beforeSQLiteOpen: func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			probe.Context = cancelled
			return &probe, busyUntil
		},
	})
	if store != nil {
		_ = store.Close()
		t.Fatal("opened episodes with cancelled initialization")
	}
	if !errors.Is(err, context.Canceled) || probe.doneCalls.Load() != 0 {
		t.Fatalf("cancelled startup = %v, Done calls = %d", err, probe.doneCalls.Load())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

func TestCompanionEpisodesRuntimeDriverShield(t *testing.T) {
	store := openEpisodeProbeStore(t, CompanionEpisodesOptions{})
	caller, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &episodeSQLProbe{Context: caller}

	episode, err := store.AddEpisode(ctx, CompanionEpisodeInput{ProjectKey: "alpha", Summary: "checkpoint"})
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"", "alpha"} {
		for _, query := range []string{"", "checkpoint"} {
			rows, err := store.SearchEpisodes(ctx, CompanionEpisodeQuery{ProjectKey: project, Query: query})
			if err != nil || len(rows) != 1 || rows[0].ID != episode.ID {
				t.Fatalf("search %q in %q = %+v, err = %v", query, project, rows, err)
			}
		}
	}
	if projects, err := store.ListProjects(ctx); err != nil || len(projects) != 1 || projects[0] != "alpha" {
		t.Fatalf("projects = %v, err = %v", projects, err)
	}
	if n, err := store.PruneEpisodes(ctx, CompanionEpisodePruneOptions{ID: episode.ID}); err != nil || n != 1 {
		t.Fatalf("pruned = %d, err = %v", n, err)
	}
	if n, err := store.CountEpisodes(ctx); err != nil || n != 0 {
		t.Fatalf("remaining episodes = %d, err = %v", n, err)
	}

	item, err := store.AddPending(ctx, SoulPendingInput{SoulID: "sample", Content: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	for _, soul := range []string{"", "sample"} {
		if n, err := store.CountPending(ctx, soul); err != nil || n != 1 {
			t.Fatalf("pending count for %q = %d, err = %v", soul, n, err)
		}
		if rows, err := store.ListPending(ctx, soul); err != nil || len(rows) != 1 || rows[0].ID != item.ID {
			t.Fatalf("pending for %q = %+v, err = %v", soul, rows, err)
		}
	}
	if got, found, err := store.GetPending(ctx, item.ID); err != nil || !found || got.Content != "draft" {
		t.Fatalf("pending = %+v, found = %v, err = %v", got, found, err)
	}
	if deleted, err := store.DeletePending(ctx, item.ID); err != nil || !deleted {
		t.Fatalf("deleted pending = %v, err = %v", deleted, err)
	}
	if n := ctx.doneCalls.Load(); n != 0 {
		t.Fatalf("runtime SQL consulted caller Done %d times", n)
	}
}

func TestCompanionEpisodesCancelledAdmission(t *testing.T) {
	store := openEpisodeProbeStore(t, CompanionEpisodesOptions{})
	caller, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := &episodeSQLProbe{Context: caller}
	check := func(op string, err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s = %v, want context.Canceled", op, err)
		}
		if n := ctx.doneCalls.Swap(0); n != 0 {
			t.Errorf("%s reached SQL with a cancelled context (%d Done calls)", op, n)
		}
	}
	_, err := store.AddEpisode(ctx, CompanionEpisodeInput{Summary: "rejected"})
	check("AddEpisode", err)
	_, err = store.SearchEpisodes(ctx, CompanionEpisodeQuery{})
	check("SearchEpisodes", err)
	_, err = store.ListProjects(ctx)
	check("ListProjects", err)
	_, err = store.CountEpisodes(ctx)
	check("CountEpisodes", err)
	_, err = store.PruneEpisodes(ctx, CompanionEpisodePruneOptions{All: true})
	check("PruneEpisodes", err)
	_, err = store.AddPending(ctx, SoulPendingInput{Content: "rejected"})
	check("AddPending", err)
	_, err = store.ListPending(ctx, "")
	check("ListPending", err)
	_, _, err = store.GetPending(ctx, 1)
	check("GetPending", err)
	_, err = store.DeletePending(ctx, 1)
	check("DeletePending", err)
	_, err = store.CountPending(ctx, "")
	check("CountPending", err)
}
