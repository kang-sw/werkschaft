package wsrationale

import (
	"context"
	"errors"
	"slices"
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

type ticketTouchRunner struct {
	calls [][]string
}

func (r *ticketTouchRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, args)
	return []byte(recSep + fixtureHash(0) + "\n\nai-docs/tickets/ready/260102-feat-beta.md\n" +
		recSep + fixtureHash(2) + "\n\nsrc/file.go\n"), nil
}

func TestTicketTouchPageBatch(t *testing.T) {
	const multi = "## AI Context\n- 260101-feat-alpha and 260102-feat-beta\n"
	commits := []rawCommit{
		{hash: fixtureHash(0), date: "2026-01-04", body: multi + "- second bullet\n"},
		{hash: fixtureHash(1), date: "2026-01-03", body: "## AI Context\n- 260101-feat-alpha\n"},
		{hash: fixtureHash(2), date: "2026-01-02", body: multi},
		{hash: fixtureHash(3), date: "2026-01-01", body: multi},
	}
	ctx := context.Background()
	runner := &ticketTouchRunner{}
	got, err := assembleProjected(ctx, runner, "", commits, Options{Limit: 4}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	// One batch, one entry per multi-stem hash, no single-stem or later page.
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
		!slices.Equal(hashes, []string{fixtureHash(0), fixtureHash(2)}) {
		t.Fatalf("wrong ticket lookup batch: %v", args)
	}
	beta, ok := threadByStem(got, "260102-feat-beta")
	if !ok || len(beta.Records) != 2 || beta.Records[0].Hash != fixtureHash(0) || beta.Records[1].Hash != fixtureHash(0) {
		t.Fatalf("touch evidence crossed commit boundaries: %+v", got.Threads)
	}
	if _, err := assembleProjected(ctx, plainLogRunner{err: context.Canceled}, "", commits, Options{}, "", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup cancellation lost: %v", err)
	}
	if _, err := assembleProjected(ctx, plainLogRunner{}, "", commits, Options{}, "", ""); err == nil {
		t.Fatal("accepted missing lookup output")
	}
}
