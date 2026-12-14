package wsrationale

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// countdownContext returns nil for the first cancelAfter Err() calls, then
// returns err once reached. It lets unit tests trigger cancellation at an
// exact loop stride without timers or sleeps.
type countdownContext struct {
	context.Context
	cancelAfter int
	calls       int
	err         error
	done        chan struct{}
	closed      bool
}

func newCountdownContext(cancelAfter int, err error) *countdownContext {
	return &countdownContext{
		Context:     context.Background(),
		cancelAfter: cancelAfter,
		err:         err,
		done:        make(chan struct{}),
	}
}

func (c *countdownContext) Err() error {
	c.calls++
	if c.calls > c.cancelAfter {
		if !c.closed {
			close(c.done)
			c.closed = true
		}
		return c.err
	}
	return nil
}

func (c *countdownContext) Done() <-chan struct{} {
	return c.done
}

// fixedErrContext is a deterministic context whose Err() always returns err.
type fixedErrContext struct {
	context.Context
	err error
}

func (c fixedErrContext) Err() error {
	return c.err
}

// writeTicketFixtures creates count minimal ticket files under root/ai-docs/tickets/idea.
func writeTicketFixtures(t *testing.T, root string, count int) {
	t.Helper()
	dir := filepath.Join(root, "ai-docs", "tickets", "idea")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("260101-idea-item-%03d.md", i)
		body := fmt.Sprintf("---\ntitle: \"Ticket %03d\"\n---\n\n## Decisions\n- decision %03d\n", i, i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
}

func TestPostLoadScanTicketsCancellation(t *testing.T) {
	root := t.TempDir()
	writeTicketFixtures(t, root, ticketScanCtxStride+1)

	t.Run("entry_canceled", func(t *testing.T) {
		ctx := newCountdownContext(0, context.Canceled)
		if _, err := scanTickets(ctx, root); !errors.Is(err, context.Canceled) {
			t.Fatalf("scanTickets(entry): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 1 {
			t.Fatalf("Err() calls = %d, want 1", ctx.calls)
		}
	})

	t.Run("mid_loop_deadline_exceeded", func(t *testing.T) {
		// Call 1: entry check; call 2: scanned==0; call 3: scanned==64.
		ctx := newCountdownContext(2, context.DeadlineExceeded)
		if _, err := scanTickets(ctx, root); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("scanTickets(mid-loop): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 3 {
			t.Fatalf("Err() calls = %d, want 3", ctx.calls)
		}
	})
}

func TestPostLoadBuildRecordsCancellation(t *testing.T) {
	makeCommits := func(n int) []rawCommit {
		out := make([]rawCommit, n)
		for i := 0; i < n; i++ {
			out[i] = rawCommit{
				hash:    fmt.Sprintf("%040x", i+1),
				date:    "2026-01-01",
				subject: fmt.Sprintf("feat: commit %d", i),
				body:    "## AI Context\n- choice\n",
			}
		}
		return out
	}
	makeTickets := func(n int) []rawTicket {
		out := make([]rawTicket, n)
		for i := 0; i < n; i++ {
			out[i] = rawTicket{
				stem:   fmt.Sprintf("260101-idea-t%03d", i),
				status: "idea",
				title:  fmt.Sprintf("Ticket %d", i),
				body:   "## Decisions\n- choice\n",
			}
		}
		return out
	}

	t.Run("entry_canceled", func(t *testing.T) {
		ctx := newCountdownContext(0, context.Canceled)
		if _, err := buildRecords(ctx, makeCommits(1), nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("buildRecords(entry): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 1 {
			t.Fatalf("Err() calls = %d, want 1", ctx.calls)
		}
	})

	t.Run("mid_commit_loop", func(t *testing.T) {
		// Call 1: entry; call 2: commit i=0; call 3: commit i=256.
		ctx := newCountdownContext(2, context.DeadlineExceeded)
		if _, err := buildRecords(ctx, makeCommits(ctxCheckStride+1), nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("buildRecords(commit loop): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 3 {
			t.Fatalf("Err() calls = %d, want 3", ctx.calls)
		}
	})

	t.Run("mid_ticket_loop", func(t *testing.T) {
		// Call 1: entry; call 2: commit i=0; call 3: ticket i=0; call 4: ticket i=256.
		ctx := newCountdownContext(3, context.Canceled)
		if _, err := buildRecords(ctx, makeCommits(1), makeTickets(ctxCheckStride+1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("buildRecords(ticket loop): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 4 {
			t.Fatalf("Err() calls = %d, want 4", ctx.calls)
		}
	})
}

func TestPostLoadNewBM25Cancellation(t *testing.T) {
	makeRecords := func(n int) []Record {
		out := make([]Record, n)
		for i := 0; i < n; i++ {
			out[i] = Record{
				Kind:    "commit",
				Hash:    fmt.Sprintf("%040x", i+1),
				Date:    "2026-01-01",
				Subject: "feat",
				Text:    "alpha",
			}
		}
		return out
	}

	distinctTokens := func(n int) string {
		parts := make([]string, n)
		for i := 0; i < n; i++ {
			parts[i] = fmt.Sprintf("tok%04d", i)
		}
		return strings.Join(parts, " ")
	}

	t.Run("entry_canceled", func(t *testing.T) {
		ctx := newCountdownContext(0, context.Canceled)
		if _, err := newBM25(ctx, makeRecords(1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("newBM25(entry): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 1 {
			t.Fatalf("Err() calls = %d, want 1", ctx.calls)
		}
	})

	t.Run("mid_record_loop", func(t *testing.T) {
		// Call 1: entry; call 2: record i=0; call 3: token j=0; call 4: record i=256.
		ctx := newCountdownContext(3, context.DeadlineExceeded)
		if _, err := newBM25(ctx, makeRecords(ctxCheckStride+1)); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("newBM25(record loop): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 4 {
			t.Fatalf("Err() calls = %d, want 4", ctx.calls)
		}
	})

	t.Run("mid_token_loop", func(t *testing.T) {
		recs := []Record{{
			Kind: "commit",
			Hash: strings.Repeat("a", 40),
			Date: "2026-01-01",
			Text: distinctTokens(ctxCheckStride + 1),
		}}
		// Call 1: entry; call 2: record i=0; call 3: token j=0; call 4: token j=256.
		ctx := newCountdownContext(3, context.Canceled)
		if _, err := newBM25(ctx, recs); !errors.Is(err, context.Canceled) {
			t.Fatalf("newBM25(token loop): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 4 {
			t.Fatalf("Err() calls = %d, want 4", ctx.calls)
		}
	})

	t.Run("mid_idf_loop", func(t *testing.T) {
		recs := []Record{{
			Kind: "commit",
			Hash: strings.Repeat("b", 40),
			Date: "2026-01-01",
			Text: distinctTokens(ctxCheckStride + 1),
		}}
		// Call 1: entry; call 2: i=0; call 3: j=0; call 4: j=256; call 5: termIdx=0; call 6: termIdx=256.
		ctx := newCountdownContext(5, context.DeadlineExceeded)
		if _, err := newBM25(ctx, recs); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("newBM25(idf loop): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 6 {
			t.Fatalf("Err() calls = %d, want 6", ctx.calls)
		}
	})
}

func TestPostLoadAssembleCancellation(t *testing.T) {
	makeRecords := func(n int) []Record {
		out := make([]Record, n)
		for i := 0; i < n; i++ {
			out[i] = Record{
				Kind:    "commit",
				Hash:    fmt.Sprintf("%040x", i+1),
				Date:    "2026-01-01",
				Subject: "feat",
				Text:    "alpha",
			}
		}
		return out
	}

	t.Run("entry_canceled", func(t *testing.T) {
		ctx := newCountdownContext(0, context.Canceled)
		if _, err := assemble(ctx, makeRecords(1), Options{}, "", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("assemble(entry): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 1 {
			t.Fatalf("Err() calls = %d, want 1", ctx.calls)
		}
	})

	t.Run("mid_filter_loop", func(t *testing.T) {
		// No query: skips newBM25. Call 1: entry; call 2: filter i=0; call 3: filter i=256.
		ctx := newCountdownContext(2, context.DeadlineExceeded)
		if _, err := assemble(ctx, makeRecords(ctxCheckStride+1), Options{}, "", ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("assemble(filter loop): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 3 {
			t.Fatalf("Err() calls = %d, want 3", ctx.calls)
		}
	})

	t.Run("propagates_newBM25_cancellation", func(t *testing.T) {
		// With query: call 1: assemble entry; call 2: newBM25 entry.
		ctx := newCountdownContext(1, context.Canceled)
		if _, err := assemble(ctx, makeRecords(1), Options{Query: "alpha"}, "", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("assemble(newBM25): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 2 {
			t.Fatalf("Err() calls = %d, want 2", ctx.calls)
		}
	})

	t.Run("post_filter_check", func(t *testing.T) {
		// No query, 1 record: call 1: entry; call 2: filter i=0; call 3: post-filter check.
		ctx := newCountdownContext(2, context.Canceled)
		if _, err := assemble(ctx, makeRecords(1), Options{}, "", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("assemble(post-filter): err=%v, want context.Canceled", err)
		}
		if ctx.calls != 3 {
			t.Fatalf("Err() calls = %d, want 3", ctx.calls)
		}
	})

	t.Run("post_group_check", func(t *testing.T) {
		// No query, 1 record: call 1: entry; call 2: filter i=0; call 3: post-filter; call 4: post-group.
		ctx := newCountdownContext(3, context.DeadlineExceeded)
		if _, err := assemble(ctx, makeRecords(1), Options{}, "", ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("assemble(post-group): err=%v, want context.DeadlineExceeded", err)
		}
		if ctx.calls != 4 {
			t.Fatalf("Err() calls = %d, want 4", ctx.calls)
		}
	})
}

// postLoadCancelingSource returns a non-empty CommitSet while canceling the
// caller's context, exercising Query's post-acquisition check and error
// classification without git execution or timers.
type postLoadCancelingSource struct {
	commits []Commit
	cancel  context.CancelFunc
}

func (s postLoadCancelingSource) Commits(_ context.Context, _ string, _ CommitQuery) (CommitSet, bool, error) {
	s.cancel()
	return CommitSet{Commits: s.commits}, true, nil
}

func TestPostLoadQueryAndClassifyScanError(t *testing.T) {
	t.Run("query_post_load_cancel_classified", func(t *testing.T) {
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		ctx, cancel := context.WithCancel(waitCtx)
		defer cancel()

		src := postLoadCancelingSource{
			commits: []Commit{{
				Hash:    strings.Repeat("1", 40),
				Date:    "2026-01-01",
				Subject: "feat: seed",
				Body:    "## AI Context\n- seed\n",
			}},
			cancel: cancel,
		}
		_, err := Query(ctx, &blockingMockRunner{}, t.TempDir(), Options{CommitSource: src})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Query: err=%v, want context.Canceled", err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "timed out") {
			t.Fatalf("canceled query misclassified as timeout: %q", err.Error())
		}
	})

	t.Run("classifyScanError_branches", func(t *testing.T) {
		bg := context.Background()
		underlying := errors.New("stage failed")

		// 1a. Parent canceled, err is already context.Canceled -> returned as-is.
		got := classifyScanError(fixedErrContext{Context: bg, err: context.Canceled}, bg, 20*time.Second, context.Canceled)
		if !errors.Is(got, context.Canceled) || strings.Contains(got.Error(), "timed out") {
			t.Fatalf("parent canceled (same err): got %v", got)
		}

		// 1b. Parent canceled, err is not context.Canceled -> wraps both err and context.Canceled.
		got = classifyScanError(fixedErrContext{Context: bg, err: context.Canceled}, bg, 20*time.Second, underlying)
		if !errors.Is(got, underlying) || !errors.Is(got, context.Canceled) {
			t.Fatalf("parent canceled (other err): got %v", got)
		}

		// 2. Parent deadline exceeded -> narrowing guidance without internal timeout duration.
		got = classifyScanError(fixedErrContext{Context: bg, err: context.DeadlineExceeded}, fixedErrContext{Context: bg, err: context.DeadlineExceeded}, 20*time.Second, context.DeadlineExceeded)
		if !errors.Is(got, context.DeadlineExceeded) || !strings.Contains(got.Error(), "since") || !strings.Contains(got.Error(), "paths") || strings.Contains(got.Error(), "20s") {
			t.Fatalf("parent deadline exceeded: got %q", got.Error())
		}

		// 3. Internal scanCtx deadline exceeded -> includes timeout duration and narrowing guidance.
		got = classifyScanError(bg, fixedErrContext{Context: bg, err: context.DeadlineExceeded}, 20*time.Second, context.DeadlineExceeded)
		if !errors.Is(got, context.DeadlineExceeded) || !strings.Contains(got.Error(), "20s") || !strings.Contains(got.Error(), "since") || !strings.Contains(got.Error(), "paths") {
			t.Fatalf("scanCtx deadline exceeded: got %q", got.Error())
		}

		// 4. Only err is DeadlineExceeded -> narrowing guidance.
		got = classifyScanError(bg, bg, 20*time.Second, fmt.Errorf("wrapped: %w", context.DeadlineExceeded))
		if !errors.Is(got, context.DeadlineExceeded) || !strings.Contains(got.Error(), "since") || !strings.Contains(got.Error(), "paths") {
			t.Fatalf("err deadline exceeded: got %q", got.Error())
		}

		// 5. Non-context error -> returned unchanged.
		got = classifyScanError(bg, bg, 20*time.Second, underlying)
		if !errors.Is(got, underlying) || got.Error() != underlying.Error() {
			t.Fatalf("non-context err: got %v, want %v", got, underlying)
		}
	})
}

func TestBM25NumericalScoreParity(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// Corpus: 4 records with distinct lengths, frequencies, and a non-matching record.
	records := []Record{
		{
			Kind:    "commit",
			Hash:    strings.Repeat("1", 40),
			Date:    "2026-01-01",
			Subject: "alpha",
			Text:    "alpha beta",
		},
		{
			Kind:    "ticket",
			Stem:    "260101-feat-a",
			Section: "Decisions",
			Status:  "ready",
			Date:    "2026-01-02",
			Subject: "gamma",
			Text:    "alpha alpha delta epsilon",
		},
		{
			Kind:    "commit",
			Hash:    strings.Repeat("2", 40),
			Date:    "2026-01-03",
			Subject: "zeta",
			Text:    "alpha theta iota kappa lambda mu",
		},
		{
			Kind:    "commit",
			Hash:    strings.Repeat("3", 40),
			Date:    "2026-01-04",
			Subject: "unrelated",
			Text:    "omega psi chi",
		},
	}

	stats, err := newBM25(ctx, records)
	if err != nil {
		t.Fatalf("newBM25: %v", err)
	}

	// Expected corpus statistics:
	// doc lengths: [3, 5, 7, 4] -> total = 19, avgdl = 4.75
	// df["alpha"] = 3, df["gamma"] = 1, N = 4
	wantAvgdl := 19.0 / 4.0
	if math.Abs(stats.avgdl-wantAvgdl) > 1e-12 {
		t.Fatalf("avgdl = %.15f, want %.15f", stats.avgdl, wantAvgdl)
	}
	expectedIDF := func(df int) float64 {
		return math.Log(1 + (4.0-float64(df)+0.5)/(float64(df)+0.5))
	}
	expectedScore := func(freqAlpha, freqGamma, dl int) float64 {
		termScore := func(f int, idf float64) float64 {
			if f == 0 {
				return 0
			}
			ff := float64(f)
			denom := ff + bm25K1*(1-bm25B+bm25B*float64(dl)/wantAvgdl)
			return idf * (ff * (bm25K1 + 1)) / denom
		}
		return termScore(freqAlpha, expectedIDF(3)) + termScore(freqGamma, expectedIDF(1))
	}

	qTokens := tokenize("alpha gamma")
	wantScores := []float64{
		expectedScore(2, 0, 3),
		expectedScore(2, 1, 5),
		expectedScore(1, 0, 7),
		0,
	}

	for i, rec := range records {
		got := stats.score(qTokens, rec)
		if math.Abs(got-wantScores[i]) > 1e-12 {
			t.Fatalf("score[%d] = %.15f, want %.15f", i, got, wantScores[i])
		}
	}

	if got := stats.score(nil, records[0]); got != 0 {
		t.Fatalf("empty query score = %v, want 0", got)
	}
	if got := stats.score(qTokens, Record{}); got != 0 {
		t.Fatalf("empty doc score = %v, want 0", got)
	}

	// Verify assemble uses full-corpus IDF even when filtered by since, and
	// preserves exact scores on surviving records.
	res, err := assemble(ctx, records, Options{Query: "alpha gamma"}, "2026-01-01", "")
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	if len(res.Threads) != 2 {
		t.Fatalf("threads = %d, want 2 (excluding zero-score record)", len(res.Threads))
	}
	// Ticket thread has highest score (matches alpha x2 + gamma).
	if res.Threads[0].Stem != "260101-feat-a" || math.Abs(res.Threads[0].Records[0].Score-wantScores[1]) > 1e-12 {
		t.Fatalf("top thread = %+v, want stem 260101-feat-a score %.15f", res.Threads[0], wantScores[1])
	}
	// Commit thread holds records[2] and records[0] sorted by time descending within the thread.
	commitThread := res.Threads[1]
	if len(commitThread.Records) != 2 {
		t.Fatalf("commit thread records = %d, want 2", len(commitThread.Records))
	}
	if math.Abs(commitThread.Records[0].Score-wantScores[2]) > 1e-12 || math.Abs(commitThread.Records[1].Score-wantScores[0]) > 1e-12 {
		t.Fatalf("commit thread scores = [%.15f, %.15f], want [%.15f, %.15f]",
			commitThread.Records[0].Score, commitThread.Records[1].Score, wantScores[2], wantScores[0])
	}
}

func TestBM25TieParity(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// All four records have identical docTokens ("signal parity") so their BM25
	// scores are bit-identical. Relevance ordering must break ties by Date desc,
	// then Pointer() asc.
	records := []Record{
		{
			Kind:    "commit",
			Hash:    strings.Repeat("d", 40),
			Date:    "2026-01-02",
			Subject: "signal",
			Text:    "parity",
			Stems:   []string{"260101-stem-d"},
		},
		{
			Kind:    "commit",
			Hash:    strings.Repeat("b", 40),
			Date:    "2026-01-02",
			Subject: "signal",
			Text:    "parity",
			Stems:   []string{"260101-stem-b"},
		},
		{
			Kind:    "commit",
			Hash:    strings.Repeat("c", 40),
			Date:    "2026-01-03",
			Subject: "signal",
			Text:    "parity",
			Stems:   []string{"260101-stem-c"},
		},
		{
			Kind:    "ticket",
			Stem:    "260101-stem-a",
			Section: "Decisions",
			Status:  "ready",
			Date:    "2026-01-02",
			Subject: "signal",
			Text:    "parity",
		},
	}

	res, err := assemble(ctx, records, Options{Query: "signal parity", Order: "relevance"}, "", "")
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}

	// Expected order:
	// 1. 260101-stem-c (date 2026-01-03)
	// 2. 260101-stem-a (date 2026-01-02, pointer "260101-stem-a#Decisions" < "bbbb...")
	// 3. 260101-stem-b (date 2026-01-02, pointer "bbbb..." < "dddd...")
	// 4. 260101-stem-d (date 2026-01-02, pointer "dddd...")
	wantStems := []string{"260101-stem-c", "260101-stem-a", "260101-stem-b", "260101-stem-d"}
	var gotStems []string
	var baseScore float64
	for i, th := range res.Threads {
		gotStems = append(gotStems, th.Stem)
		if i == 0 {
			baseScore = th.Records[0].Score
			if baseScore == 0 {
				t.Fatal("expected non-zero BM25 score")
			}
			continue
		}
		if th.Records[0].Score != baseScore {
			t.Fatalf("thread %d score = %.15f, want exact tie %.15f", i, th.Records[0].Score, baseScore)
		}
	}
	if !reflect.DeepEqual(gotStems, wantStems) {
		t.Fatalf("tie-break thread order = %v, want %v", gotStems, wantStems)
	}

	// Limit=2 must keep the top two tie-break winners deterministically.
	limited, err := assemble(ctx, records, Options{Query: "signal parity", Order: "relevance", Limit: 2}, "", "")
	if err != nil {
		t.Fatalf("assemble(limit=2): %v", err)
	}
	var gotLimited []string
	for _, th := range limited.Threads {
		gotLimited = append(gotLimited, th.Stem)
	}
	if !reflect.DeepEqual(gotLimited, wantStems[:2]) {
		t.Fatalf("limited tie-break order = %v, want %v", gotLimited, wantStems[:2])
	}
}
