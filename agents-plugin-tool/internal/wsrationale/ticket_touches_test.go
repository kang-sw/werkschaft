package wsrationale

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestTicketTouchOwnership(t *testing.T) {
	const (
		a   = "260101-feat-alpha"
		b   = "260102-feat-beta"
		doc = "ai-docs/tickets/ready/" + b + ".md"
		src = "src/sample.go"
	)
	root := initRepo(t)
	// A is mentioned first. Only B's document changes, and the pickaxe
	// token appears solely in the source file.
	hash := commitFixture(t, root, "2026-01-03", map[string]string{
		doc: "# Beta\n",
		src: "const Token = \"MAGICTOKEN\"\n",
	}, "introduce token\n\n## AI Context\n- cites "+a+" before "+b+"\n- second bullet\n")

	for _, mode := range []struct {
		name  string
		opts  Options
		paths []string
	}{
		{"normal", Options{}, []string{doc, src}},
		{"site", Options{Site: src + "#L1"}, []string{src}},
		{"pickaxe", Options{Pickaxe: "MAGICTOKEN"}, []string{src}},
	} {
		for _, filter := range []struct {
			name                  string
			stems                 []string
			exclude, owner, other string
		}{
			{"default", nil, "", b, a},
			{"both", []string{a, b}, "", b, a},
			{"onlyA", []string{a}, "", a, b},
			{"excludeB", nil, b, a, b},
		} {
			t.Run(mode.name+"/"+filter.name, func(t *testing.T) {
				opts := mode.opts
				opts.Detail, opts.Kinds = DetailFull, []string{"commit"}
				opts.Stems, opts.ExcludeStem = filter.stems, filter.exclude
				got := JSON(query(t, root, opts)).(jsonResult)
				if len(got.Threads) != 1 || got.Threads[0].Stem == nil || *got.Threads[0].Stem != filter.owner {
					t.Fatalf("want one thread owned by %s, got %+v", filter.owner, got.Threads)
				}
				th := got.Threads[0]
				if len(th.Records) != 2 || !slices.Equal(th.Paths, mode.paths) {
					t.Fatalf("want two records with thread paths %v, got %+v", mode.paths, th)
				}
				for _, r := range th.Records {
					if r.Pointer != hash || r.Paths == nil || !slices.Equal(*r.Paths, mode.paths) ||
						r.Stems == nil || !slices.Equal(*r.Stems, []string{b, a}) || !slices.Equal(r.OtherStems, []string{filter.other}) {
						t.Fatalf("wrong projected record for %s: %+v", hash, r)
					}
				}
			})
		}
	}
}

func TestProjectedThreadLimitOwnership(t *testing.T) {
	const (
		src = "src/sample.go"
		b   = "260101-feat-beta"
		c   = "260101-feat-charlie"
	)
	// Every commit changes line 1 and the token count. The projected logs
	// suggest four distinct owners. Full diffs resolve them to B/B/C/C.
	root := initRepo(t)
	var hashes []string
	for i, owner := range []string{c, c, b, b} {
		hash := commitFixture(t, root, fmt.Sprintf("2026-01-0%d", i+1), map[string]string{
			src:                                      strings.Repeat("MAGICTOKEN ", i+1) + "\n",
			"ai-docs/tickets/ready/" + owner + ".md": fmt.Sprintf("revision %d\n", i),
		}, fmt.Sprintf("change\n\n## AI Context\n- mentions 260101-feat-ref%d before %s\n", i, owner))
		hashes = append(hashes, hash)
	}
	wantCursor := "2026-01-03|" + strings.TrimSpace(gitOut(t, root, "show", "-s", "--format=%ct", hashes[2])) + "|" + hashes[2]
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"site", Options{Site: src + "#L1"}},
		{"pickaxe", Options{Pickaxe: "MAGICTOKEN"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Limit = 1
			for i, owner := range []string{b, c} {
				res := query(t, root, opts)
				page := pageRecords(res)
				if len(res.Threads) != 1 || res.Threads[0].Stem != owner || len(page) != 2 ||
					page[0].Hash != hashes[3-2*i] || page[1].Hash != hashes[2-2*i] {
					t.Fatalf("page %d: wrong projected ownership: %+v", i, res)
				}
				var notes []string
				var cursor string
				if i == 0 {
					notes = append(notes, "1 threads past limit")
					cursor = wantCursor
				}
				if opts.Site != "" {
					notes = append(notes, "renames not followed")
				}
				if res.Truncated != (i == 0) || res.NextBefore != cursor || !slices.Equal(res.Omitted, notes) {
					t.Fatalf("page %d: wrong continuation or counts: %+v", i, res)
				}
				opts.Before = res.NextBefore
			}
		})
	}
}

type ticketTouchRunner struct {
	log     string
	calls   [][]string
	touched map[string]string
	onBatch func(int) error
}

func (r *ticketTouchRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	if !slices.Contains(args, "--no-walk=unsorted") {
		return []byte(r.log), nil
	}
	r.calls = append(r.calls, args)
	if r.onBatch != nil {
		if err := r.onBatch(len(r.calls)); err != nil {
			return nil, err
		}
	}
	var out strings.Builder
	for _, arg := range args {
		if fullCommitOID.MatchString(arg) {
			out.WriteString(recSep + arg + "\n\nsrc/file.go\n")
			if stem := r.touched[arg]; stem != "" {
				out.WriteString("ai-docs/tickets/ready/" + stem + ".md\n")
			}
		}
	}
	return []byte(out.String()), nil
}

func TestTicketTouchPageBatch(t *testing.T) {
	const multi = "## AI Context\n- 260101-feat-alpha and 260102-feat-beta\n"
	commits := []rawCommit{
		{hash: fixtureHash(0), date: "2026-01-04", body: multi + "- second bullet\n"},
		{hash: fixtureHash(1), date: "2026-01-03", body: "## AI Context\n- 260101-feat-alpha\n"},
		{hash: fixtureHash(2), date: "2026-01-02", body: multi},
		{hash: fixtureHash(3), date: "2026-01-01", body: multi + "- cites 260103-feat-gamma\n"},
	}
	ctx := context.Background()
	runner := &ticketTouchRunner{touched: map[string]string{
		fixtureHash(0): "260102-feat-beta",
		fixtureHash(3): "260103-feat-gamma",
	}}
	got, err := assembleProjected(ctx, runner, "", commits, Options{Limit: 2}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	// Resolve the entire filtered tail, skipping the single-stem commit
	// and requesting only one lookup for the two bullets at the head.
	if len(runner.calls) != 1 {
		t.Fatalf("ticket lookup calls: %v", runner.calls)
	}
	args := runner.calls[0]
	var hashes []string
	for _, arg := range args {
		if fullCommitOID.MatchString(arg) {
			hashes = append(hashes, arg)
		}
	}
	if !slices.Contains(args, "--no-walk=unsorted") || !slices.Contains(args, "--diff-merges=first-parent") ||
		!slices.Equal(hashes, []string{fixtureHash(0), fixtureHash(2), fixtureHash(3)}) {
		t.Fatalf("wrong ticket lookup batch: %v", args)
	}
	beta, ok := threadByStem(got, "260102-feat-beta")
	if !ok || len(got.Threads) != 2 || !slices.Equal(got.Omitted, []string{"1 threads past limit"}) ||
		len(beta.Records) != 2 || beta.Records[0].Hash != fixtureHash(0) || beta.Records[1].Hash != fixtureHash(0) {
		t.Fatalf("touch evidence crossed commit boundaries: %+v", got.Threads)
	}
	alpha, ok := threadByStem(got, "260101-feat-alpha")
	if !ok || len(alpha.Records) != 2 || alpha.Records[0].Hash != fixtureHash(1) || alpha.Records[1].Hash != fixtureHash(2) {
		t.Fatalf("lost first-mention fallback: %+v", got.Threads)
	}
	if _, err := assembleProjected(ctx, plainLogRunner{err: context.Canceled}, "", commits, Options{}, "", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup cancellation lost: %v", err)
	}
	if _, err := assembleProjected(ctx, plainLogRunner{}, "", commits, Options{}, "", ""); err == nil {
		t.Fatal("accepted missing lookup output")
	}
}

func TestProjectedTicketTouchBatches(t *testing.T) {
	const owner = "260101-feat-owner"
	var log strings.Builder
	var hashes []string
	touched := map[string]string{}
	for i := range 151 {
		hash := fixtureHash(i)
		hashes = append(hashes, hash)
		touched[hash] = owner
		body := fmt.Sprintf("## AI Context\n- 260101-feat-ref%d cites %s\n- second bullet\n", i, owner)
		log.WriteString(formatStreamCommit(hash, "2026-01-01", "change", body, "src/file.go"))
	}
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"site", Options{Site: "src/file.go#L1", Limit: 1}},
		{"pickaxe", Options{Pickaxe: "token", Limit: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &ticketTouchRunner{log: log.String(), touched: touched}
			res, err := Query(context.Background(), runner, t.TempDir(), tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if res.ScannedCommits != len(hashes) || len(res.Threads) != 1 || res.Threads[0].Stem != owner ||
				totalRecords(res) != 2*len(hashes) || res.Truncated || res.NextBefore != "" {
				t.Fatalf("scanned=%d threads=%d records=%d omitted=%v cursor=%q",
					res.ScannedCommits, len(res.Threads), totalRecords(res), res.Omitted, res.NextBefore)
			}
			var lookedUp []string
			for i, args := range runner.calls {
				start := len(lookedUp)
				for _, arg := range args {
					if fullCommitOID.MatchString(arg) {
						lookedUp = append(lookedUp, arg)
					}
				}
				if n := len(lookedUp) - start; n == 0 || n > 100 {
					t.Fatalf("lookup %d sent %d hashes, want 1..100", i, n)
				}
			}
			if !slices.Equal(lookedUp, hashes) {
				t.Fatalf("expected one lookup per distinct hash, got %d across %d batches", len(lookedUp), len(runner.calls))
			}
		})
	}
	// The first successful batch must never escape as a partial result.
	failure := errors.New("ticket diff unavailable")
	for _, want := range []error{context.Canceled, failure} {
		t.Run(want.Error(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runner := &ticketTouchRunner{log: log.String(), touched: touched}
			runner.onBatch = func(batch int) error {
				if batch != 2 {
					return nil
				}
				if want == context.Canceled {
					cancel()
					return nil
				}
				return failure
			}
			res, err := Query(ctx, runner, t.TempDir(), Options{Site: "src/file.go#L1", Limit: 1})
			if !errors.Is(err, want) || len(runner.calls) != 2 || len(res.Threads) != 0 || res.NextBefore != "" {
				t.Fatalf("batches=%d threads=%d cursor=%q error=%v", len(runner.calls), len(res.Threads), res.NextBefore, err)
			}
		})
	}
}
