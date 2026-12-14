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

// countdownContext advances cancellation at deterministic loop checkpoints.
type countdownContext struct {
	context.Context
	remaining int
	err       error
	cancel    context.CancelFunc
}

func newCountdownContext(after int, err error) *countdownContext {
	ctx, cancel := context.WithCancel(context.Background())
	return &countdownContext{ctx, after, err, cancel}
}
func (c *countdownContext) Err() error {
	if c.remaining <= 0 {
		c.cancel()
		return c.err
	}
	c.remaining--
	return nil
}

func TestPostLoadCancellation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ai-docs", "tickets", "idea")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= ticketScanCtxStride; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("260101-idea-item-%03d.md", i)), []byte("## Decisions\n- choice\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commits := make([]rawCommit, ctxCheckStride+1)
	tickets := make([]rawTicket, ctxCheckStride+1)
	records := make([]Record, ctxCheckStride+1)
	tokens := make([]string, ctxCheckStride+1)
	for i := range commits {
		commits[i] = rawCommit{hash: fmt.Sprintf("%040x", i+1), body: "## AI Context\n- choice\n"}
		tickets[i] = rawTicket{stem: fmt.Sprintf("260101-idea-t%03d", i), body: "## Decisions\n- choice\n"}
		tokens[i] = fmt.Sprintf("tok%04d", i)
	}
	doc := []Record{{Text: strings.Join(tokens, " ")}}
	scan := func(ctx context.Context) error { _, err := scanTickets(ctx, root); return err }
	build := func(c []rawCommit, ts []rawTicket) func(context.Context) error {
		return func(ctx context.Context) error { _, err := buildRecords(ctx, c, ts); return err }
	}
	bm := func(rs []Record) func(context.Context) error {
		return func(ctx context.Context) error { _, err := newBM25(ctx, rs); return err }
	}
	assembly := func(rs []Record, q string) func(context.Context) error {
		return func(ctx context.Context) error { _, err := assemble(ctx, rs, Options{Query: q}, "", ""); return err }
	}
	// Budgets pass earlier checkpoints; assertions concern cancellation, not
	// the exact number of Err calls. Empty documents isolate the record stride
	// from token checks (including j=0 in every nonempty document).
	for _, tc := range []struct {
		name  string
		after int
		want  error
		run   func(context.Context) error
	}{
		{"scan_entry", 0, context.Canceled, scan},
		{"scan_mid_loop", 2, context.DeadlineExceeded, scan},
		{"build_entry", 0, context.Canceled, build(commits[:1], nil)},
		{"build_mid_commit", 2, context.DeadlineExceeded, build(commits, nil)},
		{"build_mid_ticket", 3, context.Canceled, build(commits[:1], tickets)},
		{"bm_entry", 0, context.Canceled, bm(records[:1])},
		{"bm_mid_record_loop", 2, context.DeadlineExceeded, bm(records)},
		{"bm_mid_token_loop", 3, context.Canceled, bm(doc)},
		{"bm_mid_idf_loop", 5, context.DeadlineExceeded, bm(doc)},
		{"assemble_entry", 0, context.Canceled, assembly(records[:1], "")},
		{"assemble_mid_filter", 2, context.DeadlineExceeded, assembly(records, "")},
		{"assemble_bm_propagation", 1, context.Canceled, assembly(doc, "alpha")},
		{"assemble_post_filter", 2, context.Canceled, assembly(records[:1], "")},
		{"assemble_post_group", 3, context.DeadlineExceeded, assembly(records[:1], "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(newCountdownContext(tc.after, tc.want)); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// postLoadCancelingSource cancels on acquisition without git or timers.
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

		src := postLoadCancelingSource{commits: []Commit{{Hash: strings.Repeat("1", 40), Date: "2026-01-01", Subject: "feat: seed", Body: "## AI Context\n- seed\n"}},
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

	bg := context.Background()
	underlying := errors.New("stage failed")
	ctx := func(err error) context.Context { return newCountdownContext(0, err) }
	for _, tc := range []struct {
		name             string
		parent, scan     context.Context
		input, want      error
		contains, absent []string
	}{
		{"parent_cancel_same", ctx(context.Canceled), bg, context.Canceled, context.Canceled, nil, []string{"timed out"}},
		{"parent_cancel_other", ctx(context.Canceled), bg, underlying, context.Canceled, nil, []string{"timed out"}},
		{"parent_deadline", ctx(context.DeadlineExceeded), ctx(context.DeadlineExceeded), context.DeadlineExceeded, context.DeadlineExceeded, []string{"since", "paths"}, []string{"20s"}},
		{"scan_deadline", bg, ctx(context.DeadlineExceeded), context.DeadlineExceeded, context.DeadlineExceeded, []string{"20s", "since", "paths"}, nil},
		{"wrapped_deadline", bg, bg, fmt.Errorf("wrapped: %w", context.DeadlineExceeded), context.DeadlineExceeded, []string{"since", "paths"}, nil},
		{"ordinary", bg, bg, underlying, underlying, []string{underlying.Error()}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyScanError(tc.parent, tc.scan, 20*time.Second, tc.input)
			if !errors.Is(got, tc.want) || !errors.Is(got, tc.input) {
				t.Fatalf("got %v; want %v and %v", got, tc.want, tc.input)
			}
			for _, text := range tc.contains {
				if !strings.Contains(got.Error(), text) {
					t.Fatalf("%q missing %q", got, text)
				}
			}
			for _, text := range tc.absent {
				if strings.Contains(got.Error(), text) {
					t.Fatalf("%q contains %q", got, text)
				}
			}
			if tc.name == "ordinary" && got != underlying {
				t.Fatal("ordinary error changed")
			}
		})
	}
}

func TestBM25NumericalScoreParity(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// Corpus: 4 records with distinct lengths, frequencies, and a non-matching record.
	records := []Record{
		{Kind: "commit", Hash: strings.Repeat("1", 40), Date: "2026-01-01", Subject: "alpha", Text: "alpha beta"},
		{Kind: "ticket", Stem: "260101-feat-a", Section: "Decisions", Status: "ready", Date: "2026-01-02", Subject: "gamma", Text: "alpha alpha delta epsilon"},
		{Kind: "commit", Hash: strings.Repeat("2", 40), Date: "2026-01-03", Subject: "zeta", Text: "alpha theta iota kappa lambda mu"},
		{Kind: "commit", Hash: strings.Repeat("3", 40), Date: "2026-01-04", Subject: "unrelated", Text: "omega psi chi"},
	}

	stats, err := newBM25(ctx, records)
	if err != nil {
		t.Fatalf("newBM25: %v", err)
	}

	// Pinned legacy scores: lengths [3,5,7,4], alpha df=3, gamma df=1.
	if math.Abs(stats.avgdl-4.75) > 1e-12 {
		t.Fatalf("avgdl = %v", stats.avgdl)
	}
	qTokens := tokenize("alpha gamma")
	wantScores := []float64{0.547119730518863, 1.661870644617121, 0.2987778087502808, 0}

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

	// Assembly retains full-corpus IDF across date filtering.
	for _, since := range []string{"2026-01-01", "2026-01-02"} {
		res, err := assemble(ctx, records, Options{Query: "alpha gamma"}, since, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Threads) != 2 || res.Threads[0].Stem != "260101-feat-a" {
			t.Fatalf("threads = %+v", res.Threads)
		}
		expected := []float64{wantScores[1], wantScores[2]}
		if since == "2026-01-01" {
			expected = append(expected, wantScores[0])
		}
		var got []float64
		for _, th := range res.Threads {
			for _, rec := range th.Records {
				got = append(got, rec.Score)
			}
		}
		if len(got) != len(expected) {
			t.Fatalf("scores = %v, want %v", got, expected)
		}
		for i := range got {
			if math.Abs(got[i]-expected[i]) > 1e-12 {
				t.Fatalf("scores = %v, want %v", got, expected)
			}
		}
	}

}

func TestBM25TieParity(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// All four records have identical docTokens ("signal parity") so their BM25
	// scores are bit-identical. Relevance ordering must break ties by Date desc,
	// then Pointer() asc.
	records := []Record{
		{Kind: "commit", Hash: strings.Repeat("d", 40), Date: "2026-01-02", Subject: "signal", Text: "parity", Stems: []string{"260101-stem-d"}},
		{Kind: "commit", Hash: strings.Repeat("b", 40), Date: "2026-01-02", Subject: "signal", Text: "parity", Stems: []string{"260101-stem-b"}},
		{Kind: "commit", Hash: strings.Repeat("c", 40), Date: "2026-01-03", Subject: "signal", Text: "parity", Stems: []string{"260101-stem-c"}},
		{Kind: "ticket", Stem: "260101-stem-a", Section: "Decisions", Status: "ready", Date: "2026-01-02", Subject: "signal", Text: "parity"},
	}

	want := []string{"260101-stem-c", "260101-stem-a", "260101-stem-b", "260101-stem-d"}
	for _, limit := range []int{0, 2} {
		t.Run(fmt.Sprintf("limit_%d", limit), func(t *testing.T) {
			res, err := assemble(ctx, records, Options{Query: "signal parity", Order: "relevance", Limit: limit}, "", "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, th := range res.Threads {
				got = append(got, th.Stem)
				if math.Abs(th.Records[0].Score-0.2107210313156527) > 1e-12 {
					t.Fatalf("score = %v", th.Records[0].Score)
				}
				if th.Records[0].Score != res.Threads[0].Records[0].Score {
					t.Fatal("scores no longer tie exactly")
				}
			}
			expected := want
			if limit > 0 {
				expected = want[:limit]
			}
			if !reflect.DeepEqual(got, expected) {
				t.Fatalf("order = %v, want %v", got, expected)
			}
		})
	}
}
