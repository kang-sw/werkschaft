package wsconvidx

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestDisplayTextStripsOnlyReplySeparators(t *testing.T) {
	const raw = "first\n<ws:split/>\n```\n<ws:split/>\n```"
	rec := wslive.RingEntry{Kind: wslive.RingReply, Text: raw}
	if got := DisplayText(rec); got != "first\n```\n<ws:split/>\n```" {
		t.Errorf("reply display text = %q", got)
	}
	rec.Kind = wslive.RingUser
	if got := DisplayText(rec); got != raw {
		t.Errorf("user display text = %q", got)
	}
}

func TestReplySnippetsProjectRawIndexedMarkdownOnReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// The row's representation matches the raw Markdown stored by older
	// binaries. Blank boundaries prevent the first tick from pairing with
	// the later code span before projection.
	const raw = "opening `\n\n<ws:split/>\n\nneedle `\n<ws:split/>\nliteral `"
	rec := makeRingRec("0001000-001-a", wslive.RingReply, 1000, raw)
	if err := st.ReconcileSession(ctx, "archived", "/workspace", []wslive.RingRecord{rec}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hits, err := st.Search(ctx, SearchParams{Query: "needle", SessionID: "archived"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || strings.Count(hits[0].Snippet, "<ws:split/>") != 1 {
		t.Fatalf("search should omit the separator and keep the literal code: %+v", hits)
	}
	history, err := st.History(ctx, HistoryParams{SessionID: "archived"})
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Items) != 1 || strings.Count(history.Items[0].Preview, "<ws:split/>") != 1 {
		t.Fatalf("history should omit the separator and keep the literal code: %+v", history)
	}
}
