package wscodeindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Readers racing a writer's refreshes and GC batches on one clone see each
// file at one whole version, never return a version older than one a
// finished search already returned (including a deleted file's rows), and
// never fail. The writer hints a.go and then b.go, so a search that takes
// the hints in between may see a.go one version ahead of b.go, never more.
// Run it under -race. The clone queue serializes every search's refresh and
// query with the writer and each GC batch; queue_timing_test.go (-tags
// timing) records why queries are not moved outside it.
func TestManagerReadersRaceRefreshAndGC(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	version := func(v int) (a, b string) {
		a = fmt.Sprintf("package a\n\nfunc Ver%dAlpha() {}\n\nfunc Ver%dBeta() {}\n", v, v)
		if v%2 == 0 {
			b = fmt.Sprintf("package a\n\nfunc Ver%dGamma() {}\n", v)
		}
		return a, b
	}
	// mixed lists the rows of a.go at version va and b.go at vb.
	mixed := func(va, vb int) []string {
		out := []string{fmt.Sprintf("a.go:Ver%dAlpha", va), fmt.Sprintf("a.go:Ver%dBeta", va)}
		if vb%2 == 0 {
			out = append(out, fmt.Sprintf("b.go:Ver%dGamma", vb))
		}
		sort.Strings(out)
		return out
	}
	expected := func(v int) []string { return mixed(v, v) }
	a0, b0 := version(0)
	repo := newGitRepo(t, map[string]string{"a.go": a0, "b.go": b0})
	opts := h.opts(repo)
	opts.OpenDirty = os.Open
	q := Query{Pattern: "Ver", Limit: 100}
	query := func() ([]string, error) {
		res, err := h.m.Search(context.Background(), opts, q)
		if err != nil {
			return nil, err
		}
		names := rowNames(res)
		sort.Strings(names)
		return names, nil
	}
	got, err := query()
	if err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "cold", got, expected(0)...)

	// A second worktree, registered and then removed, gives GC a root to prune.
	gone := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), "gone"), env: repo.env}
	repo.git("worktree", "add", "-q", "-b", "gone", gone.root)
	goneOpts := h.opts(gone)
	if _, err := h.m.Search(context.Background(), goneOpts, q); err != nil {
		t.Fatal(err)
	}
	repo.git("worktree", "remove", "--force", gone.root)

	c := h.clone(h.shared)
	h.m.mu.Lock()
	c.refs++
	h.m.mu.Unlock()
	var (
		observed atomic.Int64 // newest version a finished search returned
		done     atomic.Bool
		wg       sync.WaitGroup
		gcRuns   atomic.Int32
	)
	// stop ends the readers and GC and waits for them, on success and on any
	// t.Fatal alike, so no goroutine outlives the test.
	stop := sync.OnceFunc(func() {
		done.Store(true)
		finished := make(chan struct{})
		go func() {
			wg.Wait()
			close(finished)
		}()
		wstestutil.WaitSignal(t, "readers and gc stopped", finished)
		h.m.release(c)
	})
	defer stop()
	reader := func(id int) {
		defer wg.Done()
		for first := true; first || !done.Load(); first = false {
			before := int(observed.Load())
			names, err := query()
			if err != nil {
				t.Errorf("reader %d: %v", id, err)
				return
			}
			v := -1
			if len(names) > 0 {
				fmt.Sscanf(strings.TrimPrefix(names[0], "a.go:Ver"), "%d", &v)
			}
			got := strings.Join(names, ",")
			// b.go may lag a.go by one version, unless that version is
			// older than one already observed.
			consistent := got == strings.Join(expected(v), ",") ||
				(v-1 >= before && got == strings.Join(mixed(v, v-1), ","))
			if v < before || !consistent {
				t.Errorf("reader %d: rows %q (a.go version %d) after version %d was observed; want each file at one version >= %d",
					id, names, v, before, before)
				return
			}
		}
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go reader(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for first := true; first || !done.Load(); first = false {
			if err := h.m.collect(context.Background(), c, repo.root); err != nil {
				t.Errorf("gc: %v", err)
				return
			}
			gcRuns.Add(1)
		}
	}()

	const versions = 12
	for v := 1; v <= versions && !t.Failed(); v++ {
		a, b := version(v)
		repo.write("a.go", a)
		if b == "" {
			repo.remove("b.go")
		} else {
			repo.write("b.go", b)
		}
		h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
		h.m.HintWrite(filepath.Join(repo.root, "b.go"), nil)
		got, err := query()
		if err != nil {
			t.Fatalf("writer version %d: %v", v, err)
		}
		assertStrings(t, fmt.Sprintf("writer version %d", v), got, expected(v)...)
		observed.Store(int64(v))
	}
	stop()
	if gcRuns.Load() == 0 {
		t.Fatal("no gc cycle ran during the race")
	}
	if n := countRows(t, c.db, `SELECT count(*) FROM worktrees WHERE root = ?`, gone.root); n != 0 {
		t.Fatalf("gc kept the removed worktree's row (%d)", n)
	}
}
