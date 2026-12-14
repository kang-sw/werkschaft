package mcp

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestReviewStampConcurrentDuplicate(t *testing.T) {
	t.Parallel()

	root := reviewStampTestRepo(t, "develop")
	base := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	runGit(t, root, "commit", "--allow-empty", "-m", "head")
	head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	s, key := reviewStampTestServer(t, root)
	defer s.Close()
	start := make(chan struct{})
	results := make(chan string, 2)
	var workers sync.WaitGroup
	workers.Add(2)
	for i := 0; i < 2; i++ {
		go func(id int) {
			defer workers.Done()
			<-start
			results <- callToolWithKey(t, s, id, key, "review.stamp", map[string]any{"base": base, "head": head, "verdict": "pass", "ref": "review"})
		}(i + 1)
	}
	close(start)
	workers.Wait()
	appended, duplicate := 0, 0
	for i := 0; i < 2; i++ {
		out := <-results
		switch {
		case strings.Contains(out, "stamped review ledger:"):
			appended++
		case strings.Contains(out, "review ledger already records") && strings.Contains(out, "nothing written"):
			duplicate++
		default:
			t.Fatalf("unexpected response: %s", out)
		}
	}
	if appended != 1 || duplicate != 1 {
		t.Fatalf("appended=%d duplicate=%d", appended, duplicate)
	}
	raw, err := os.ReadFile(wsreview.LedgerPath(root))
	if err != nil {
		t.Fatal(err)
	}
	entries := wsreview.ParseEntries(string(raw))
	want := wsreview.Entry{Base: base, Head: head, Verdict: "pass", Ref: "review"}
	if len(entries) != 1 || entries[0] != want {
		t.Fatalf("entries=%+v", entries)
	}
}
