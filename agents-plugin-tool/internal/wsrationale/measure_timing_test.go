//go:build timing

package wsrationale

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// TestMeasureUncachedScanSplit reports the uncached pathless scan cost split
// into the git walk, the ticket scan, and record build + assemble (BM25) for
// the repository at WS_RATIONALE_MEASURE_ROOT. It never asserts a duration.
func TestMeasureUncachedScanSplit(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	prev := scanTimeout
	scanTimeout = 0 // measure the whole walk, not the 20s guard
	t.Cleanup(func() { scanTimeout = prev })
	runner := wsgit.ExecRunner{}
	for run := 1; run <= 3; run++ {
		start := time.Now()
		commits, truncated, err := scanCommits(context.Background(), runner, root, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		gitDur := time.Since(start)
		start = time.Now()
		tickets, err := scanTickets(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		ticketDur := time.Since(start)
		start = time.Now()
		records, err := buildRecords(context.Background(), commits, tickets)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := assemble(context.Background(), records, Options{Query: "cache sqlite rationale"}, "", ""); err != nil {
			t.Fatal(err)
		}
		assembleDur := time.Since(start)
		t.Logf("run %d: git_walk=%s commits=%d truncated=%v scan_tickets=%s tickets=%d build+assemble(bm25)=%s records=%d",
			run, gitDur, len(commits), truncated, ticketDur, len(tickets), assembleDur, len(records))
	}
}
