package wsrationalecache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func requireRevListMaxCount(t *testing.T, calls [][]string, wantMaxCount int) {
	t.Helper()
	wantArg := fmt.Sprintf("--max-count=%d", wantMaxCount)
	found := false
	for _, c := range calls {
		if len(c) == 0 || c[0] != "rev-list" {
			continue
		}
		for _, a := range c[1:] {
			if a == wantArg {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("no rev-list call had %s; calls=%v", wantArg, calls)
	}
}

func assertServedWindow(t *testing.T, src wsrationale.CommitSource, root string, q wsrationale.CommitQuery, want []wsrationale.Commit, wantTruncatedAt int) {
	t.Helper()
	got, ok, err := src.Commits(context.Background(), root, q)
	if err != nil || !ok {
		t.Fatalf("Commits(%+v): ok=%v err=%v", q, ok, err)
	}
	if got.TruncatedAt != wantTruncatedAt {
		t.Fatalf("Commits(%+v): TruncatedAt=%d, want %d", q, got.TruncatedAt, wantTruncatedAt)
	}
	if len(got.Commits) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got.Commits, want) {
		t.Fatalf("Commits(%+v) mismatch:\n got  %v\n want %v", q, hashes(got.Commits), hashes(want))
	}
}

func requireWindowOIDSearch(t *testing.T, ctx context.Context, st *store, query string, args []any) {
	t.Helper()
	rows, err := st.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	indexed := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
		if strings.Contains(detail, "SCAN commits") {
			t.Fatalf("unexpected full scan: %s", detail)
		}
		if strings.Contains(detail, "SEARCH commits") && strings.Contains(detail, "(oid=?)") {
			indexed = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !indexed {
		t.Fatalf("expected an indexed OID search, plan=%v", plan)
	}
}

func TestIndexedWindowBatches(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	st, err := openStore(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if err := st.syncShallow(ctx, noShallow); err != nil {
		t.Fatal(err)
	}
	// Thousands of unrelated rows qualify by date. A timestamp index
	// scan would visit all of them for every batch.
	if _, err := st.db.ExecContext(ctx, `WITH RECURSIVE other(i) AS (
		VALUES(1) UNION ALL SELECT i+1 FROM other WHERE i < 10000
	) INSERT INTO commits(oid, parent_count, author_date, committer_ts, committer_tz, subject, body, path_ids)
	SELECT printf('%040x', i), 0, '', 200, '', '', '', x'' FROM other`); err != nil {
		t.Fatal(err)
	}
	const since int64 = 100
	window := make([]wsrationale.Commit, pathBatch+3)
	for i := range window {
		// Descending OIDs make the expected order independent of index order.
		window[i] = wsrationale.Commit{Hash: fmt.Sprintf("%040x", 20000-i), CommitterUnix: since - 1}
	}
	window[0].CommitterUnix = since + 1
	window[pathBatch-1].CommitterUnix = since
	window[pathBatch+1].CommitterUnix = since
	if err := st.insert(ctx, noShallow, window); err != nil {
		t.Fatal(err)
	}
	order := hashes(window)
	state := headState{fp: noShallow, order: order, pos: orderIndex(order), truncatedAt: len(order)}
	for _, batch := range [][]string{order[:pathBatch], order[pathBatch:]} {
		args := make([]any, len(batch))
		for i, oid := range batch {
			args[i] = oid
		}
		requireWindowOIDSearch(t, ctx, st, windowSQL("oid", len(batch), false), args)
		requireWindowOIDSearch(t, ctx, st, windowSQL(commitColumns, len(batch), false), args)
		requireWindowOIDSearch(t, ctx, st, windowSQL(commitColumns, len(batch), true), append(args, since))
	}
	if gap, err := st.missing(ctx, order, state.pos); err != nil || len(gap) != 0 {
		t.Fatalf("complete window gap=%v err=%v", gap, err)
	}
	for _, filter := range []bool{false, true} {
		want := window
		if filter {
			want = filterSince(window, since)
		}
		got, ok, err := st.load(ctx, state, filter, since)
		if err != nil || !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("filter=%v got %d rows, want %d in rev-list order, ok=%v err=%v", filter, len(got), len(want), ok, err)
		}
	}
	// Both missing rows are outside the date filter. The coverage check
	// must still reject the snapshot, including a gap in the short batch.
	gaps := []string{order[1], order[pathBatch]}
	if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid IN (?, ?)", gaps[0], gaps[1]); err != nil {
		t.Fatal(err)
	}
	if got, err := st.missing(ctx, order, state.pos); err != nil || !reflect.DeepEqual(got, gaps) {
		t.Fatalf("missing=%v want=%v err=%v", got, gaps, err)
	}
	if got, ok, err := st.load(ctx, state, true, since); err != nil || ok || got != nil {
		t.Fatalf("incomplete filtered window rows=%d ok=%v err=%v", len(got), ok, err)
	}
}

func TestHistoryWindowBelowAndAtMaxHistoryCommits(t *testing.T) {
	const maxHistory = 5
	cases := []struct {
		name  string
		count int
	}{
		{name: "below", count: 4},
		{name: "exact", count: 5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := initRepo(t)
			for i := 1; i <= tc.count; i++ {
				// Use a non-monotonic date on commit 3 to verify rev-list order.
				day := i + 1
				if i == 3 {
					day = 1
				}
				commitOn(t, root, fmt.Sprintf("2026-06-%02d", day), map[string]string{"f.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
			}
			want := expectedCommits(t, root)
			since := want[1].CommitterUnix

			t.Run("inline", func(t *testing.T) {
				cacheHome := t.TempDir()
				m := newTestManager(t, cacheHome, Options{MaxHistoryCommits: maxHistory, DeltaLimit: 10, ChunkSize: 2})
				r := &countingRunner{}
				src := m.Source(r)

				assertServedWindow(t, src, root, wsrationale.CommitQuery{}, want, 0)
				requireRevListMaxCount(t, r.calls, maxHistory+1)
				assertServedWindow(t, src, root, wsrationale.CommitQuery{Since: "2026-06-01", SinceUnix: since}, filterSince(want, since), 0)

				if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 1 {
					t.Fatalf("complete_tips count = %d, want 1", n)
				}
			})

			t.Run("warm", func(t *testing.T) {
				cacheHome := t.TempDir()
				m := newTestManager(t, cacheHome, Options{MaxHistoryCommits: maxHistory, DeltaLimit: 10, ChunkSize: 2})
				r := &countingRunner{}
				if err := m.Warm(context.Background(), r, root); err != nil {
					t.Fatalf("Warm: %v", err)
				}
				requireRevListMaxCount(t, r.calls, maxHistory+1)
				if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 1 {
					t.Fatalf("complete_tips count = %d, want 1", n)
				}

				r.reset()
				src := m.Source(r)
				assertServedWindow(t, src, root, wsrationale.CommitQuery{}, want, 0)
				assertServedWindow(t, src, root, wsrationale.CommitQuery{Since: "2026-06-01", SinceUnix: since}, filterSince(want, since), 0)
				if stdins := r.logStdins(); len(stdins) != 0 {
					t.Fatalf("warm reads ran git log %d times, want 0", len(stdins))
				}
			})
		})
	}
}

func TestHistoryWindowAboveMaxHistoryCommits(t *testing.T) {
	const maxHistory = 4
	root := initRepo(t)
	// c1, c2 fall outside the 4-commit window; c3..c6 form the window.
	// c5 has an earlier date than c4 to verify exact rev-list order.
	commitOn(t, root, "2026-07-01", map[string]string{"a.txt": "1"}, "c1\n")
	commitOn(t, root, "2026-07-02", map[string]string{"a.txt": "2"}, "c2\n")
	commitOn(t, root, "2026-07-03", map[string]string{"a.txt": "3"}, "c3\n")
	commitOn(t, root, "2026-07-05", map[string]string{"a.txt": "4"}, "c4\n")
	commitOn(t, root, "2026-07-04", map[string]string{"a.txt": "5"}, "c5\n")
	commitOn(t, root, "2026-07-06", map[string]string{"a.txt": "6"}, "c6\n")

	wantAll := expectedCommits(t, root)
	wantWindow := wantAll[:maxHistory]
	since := wantWindow[2].CommitterUnix // c4 (2026-07-05): excludes c5 (2026-07-04) and c3 (2026-07-03)
	sinceFuture := wantWindow[0].CommitterUnix + 86400

	t.Run("inline", func(t *testing.T) {
		cacheHome := t.TempDir()
		m := newTestManager(t, cacheHome, Options{MaxHistoryCommits: maxHistory, DeltaLimit: 10, ChunkSize: 2})
		r := &countingRunner{}
		src := m.Source(r)

		assertServedWindow(t, src, root, wsrationale.CommitQuery{}, wantWindow, maxHistory)
		requireRevListMaxCount(t, r.calls, maxHistory+1)
		assertServedWindow(t, src, root, wsrationale.CommitQuery{Since: "2026-07-05", SinceUnix: since}, filterSince(wantWindow, since), maxHistory)
		assertServedWindow(t, src, root, wsrationale.CommitQuery{Since: "2026-07-07", SinceUnix: sinceFuture}, nil, maxHistory)

		if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 0 {
			t.Fatalf("complete_tips count = %d, want 0 in capped mode", n)
		}
	})

	t.Run("warm", func(t *testing.T) {
		cacheHome := t.TempDir()
		m := newTestManager(t, cacheHome, Options{MaxHistoryCommits: maxHistory, DeltaLimit: 10, ChunkSize: 2})
		r := &countingRunner{}
		if err := m.Warm(context.Background(), r, root); err != nil {
			t.Fatalf("Warm: %v", err)
		}
		requireRevListMaxCount(t, r.calls, maxHistory+1)
		if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 0 {
			t.Fatalf("complete_tips count = %d, want 0 after capped Warm", n)
		}

		r.reset()
		src := m.Source(r)
		assertServedWindow(t, src, root, wsrationale.CommitQuery{}, wantWindow, maxHistory)
		assertServedWindow(t, src, root, wsrationale.CommitQuery{Since: "2026-07-05", SinceUnix: since}, filterSince(wantWindow, since), maxHistory)
		if stdins := r.logStdins(); len(stdins) != 0 {
			t.Fatalf("warm reads ran git log %d times, want 0", len(stdins))
		}
	})
}

func TestHistoryWindowNoCappedTipsWhenOldTipExists(t *testing.T) {
	t.Run("same_head_existing_tip", func(t *testing.T) {
		cacheHome := t.TempDir()
		root := initRepo(t)
		for i := 1; i <= 6; i++ {
			commitOn(t, root, fmt.Sprintf("2026-08-%02d", i), map[string]string{"a.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
		}
		wantWindow := expectedCommits(t, root)[:4]

		uncapped := newTestManager(t, cacheHome, Options{MaxHistoryCommits: 20, DeltaLimit: 20})
		if err := uncapped.Warm(context.Background(), wsgit.ExecRunner{}, root); err != nil {
			t.Fatalf("uncapped Warm: %v", err)
		}
		dir := cloneDir(t, cacheHome, root)
		if n := tipCount(t, uncapped, dir); n != 1 {
			t.Fatalf("uncapped complete_tips = %d, want 1", n)
		}

		capped := newTestManager(t, cacheHome, Options{MaxHistoryCommits: 4, TrimBatch: 10, DeltaLimit: 20})
		assertServedWindow(t, capped.Source(wsgit.ExecRunner{}), root, wsrationale.CommitQuery{}, wantWindow, 4)
		if err := capped.Warm(context.Background(), wsgit.ExecRunner{}, root); err != nil {
			t.Fatalf("capped Warm: %v", err)
		}
		if n := tipCount(t, capped, dir); n != 1 {
			t.Fatalf("complete_tips = %d, want 1 (no new capped tip)", n)
		}
	})

	t.Run("head_advances_past_ceiling", func(t *testing.T) {
		cacheHome := t.TempDir()
		root := initRepo(t)
		for i := 1; i <= 4; i++ {
			commitOn(t, root, fmt.Sprintf("2026-08-%02d", i), map[string]string{"a.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
		}
		capped := newTestManager(t, cacheHome, Options{MaxHistoryCommits: 4, TrimBatch: 10, DeltaLimit: 20})
		if err := capped.Warm(context.Background(), wsgit.ExecRunner{}, root); err != nil {
			t.Fatalf("initial Warm: %v", err)
		}
		dir := cloneDir(t, cacheHome, root)
		if n := tipCount(t, capped, dir); n != 1 {
			t.Fatalf("initial complete_tips = %d, want 1", n)
		}

		commitOn(t, root, "2026-08-05", map[string]string{"a.txt": "5"}, "c5\n")
		head6 := commitOn(t, root, "2026-08-06", map[string]string{"a.txt": "6"}, "c6\n")
		wantWindow := expectedCommits(t, root)[:4]

		assertServedWindow(t, capped.Source(wsgit.ExecRunner{}), root, wsrationale.CommitQuery{}, wantWindow, 4)
		if err := capped.Warm(context.Background(), wsgit.ExecRunner{}, root); err != nil {
			t.Fatalf("capped Warm: %v", err)
		}

		h, err := capped.acquire(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		defer capped.release(h)
		var headTips int
		if err := h.st.db.QueryRow("SELECT COUNT(*) FROM complete_tips WHERE head = ?", head6).Scan(&headTips); err != nil {
			t.Fatal(err)
		}
		if headTips != 0 {
			t.Fatalf("complete_tips rows for capped head %s = %d, want 0", head6, headTips)
		}
		if n := tipCount(t, capped, dir); n != 1 {
			t.Fatalf("total complete_tips = %d, want 1", n)
		}
	})
}

type cancelAfterChunkReader struct {
	chunk1 []byte
	chunk2 []byte
	cancel context.CancelFunc
	step   int
	t      *testing.T
}

func (r *cancelAfterChunkReader) Read(p []byte) (int, error) {
	switch r.step {
	case 0:
		n := copy(p, r.chunk1)
		r.chunk1 = r.chunk1[n:]
		if len(r.chunk1) == 0 {
			r.step = 1
		}
		return n, nil
	case 1:
		r.cancel()
		r.step = 2
		n := copy(p, r.chunk2)
		r.chunk2 = r.chunk2[n:]
		if len(r.chunk2) == 0 {
			r.step = 3
		}
		return n, nil
	case 2:
		n := copy(p, r.chunk2)
		r.chunk2 = r.chunk2[n:]
		if len(r.chunk2) == 0 {
			r.step = 3
		}
		return n, nil
	default:
		r.t.Fatal("revList continued reading past canceled ctxCheckStride")
		return 0, io.EOF
	}
}

type streamFuncRunner struct {
	stream func(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error
}

func (r streamFuncRunner) RunGit(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("unexpected RunGit")
}

func (r streamFuncRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	return r.stream(ctx, root, consume, args...)
}

func TestCacheScanCancelRevList(t *testing.T) {
	t.Run("already_canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := revList(ctx, wsgit.ExecRunner{}, t.TempDir(), "HEAD", 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("revList canceled err = %v, want context.Canceled", err)
		}
	})

	t.Run("mid_stream", func(t *testing.T) {
		var chunk1 strings.Builder
		for i := 0; i < ctxCheckStride; i++ {
			fmt.Fprintf(&chunk1, "%040x\n", i+1)
		}
		chunk2 := fmt.Sprintf("%040x\n", ctxCheckStride+1)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		runner := streamFuncRunner{
			stream: func(_ context.Context, _ string, consume func(io.Reader) error, _ ...string) error {
				return consume(&cancelAfterChunkReader{
					chunk1: []byte(chunk1.String()),
					chunk2: []byte(chunk2),
					cancel: cancel,
					t:      t,
				})
			},
		}
		_, err := revList(ctx, runner, t.TempDir(), "HEAD", 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("revList mid-stream err = %v, want context.Canceled", err)
		}
	})
}

func TestCacheScanCancelLoadAllAndLoadSince(t *testing.T) {
	cacheHome := t.TempDir()
	root := initRepo(t)
	for i := 1; i <= 4; i++ {
		commitOn(t, root, fmt.Sprintf("2026-09-%02d", i), map[string]string{fmt.Sprintf("f%d.txt", i): "x"}, fmt.Sprintf("c%d\n", i))
	}
	m := newTestManager(t, cacheHome, Options{DeltaLimit: 10})
	if err := m.Warm(context.Background(), wsgit.ExecRunner{}, root); err != nil {
		t.Fatalf("Warm: %v", err)
	}

	head := runGit(t, root, nil, "rev-parse", "HEAD")
	order, _, err := m.window(context.Background(), wsgit.ExecRunner{}, root, head)
	if err != nil {
		t.Fatalf("window: %v", err)
	}
	pos := orderIndex(order)

	dir := cloneDir(t, cacheHome, root)
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer m.release(h)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if err := h.st.read(context.Background(), func(conn *sql.Conn) error {
		gotAll, ok, err := loadAll(canceled, conn, order, pos, &loadBudget{})
		if !errors.Is(err, context.Canceled) || ok || gotAll != nil {
			t.Fatalf("loadAll canceled = (%v, %v, %v), want (nil, false, context.Canceled)", gotAll, ok, err)
		}
		gotSince, err := loadSince(canceled, conn, order, pos, 0, &loadBudget{})
		if !errors.Is(err, context.Canceled) || gotSince != nil {
			t.Fatalf("loadSince canceled = (%v, %v), want (nil, context.Canceled)", gotSince, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("store read: %v", err)
	}

	src := m.Source(wsgit.ExecRunner{})
	for _, q := range []wsrationale.CommitQuery{{}, {Since: "2026-09-01", SinceUnix: 1}} {
		if _, ok, err := src.Commits(canceled, root, q); !errors.Is(err, context.Canceled) || ok {
			t.Fatalf("Source.Commits(%+v) canceled = (ok=%v, err=%v), want (false, context.Canceled)", q, ok, err)
		}
	}
}
