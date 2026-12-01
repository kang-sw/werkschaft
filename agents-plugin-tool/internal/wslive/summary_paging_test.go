package wslive

import (
	"testing"
)

func TestSummaryPagingPruningAndNoResurrection(t *testing.T) {
	dir := t.TempDir()
	store := &SummaryCommits{closed: map[string]bool{}, write: writeFrozenRing}
	entry := summaryTurnFixture()
	if err := store.Register(entry); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Retry(dir); err != nil {
		t.Fatal(err)
	}
	entries := make([]RingEntry, RingHistoryCap)
	for i := range entries {
		entries[i] = RingEntry{Kind: RingTurn, DurationMs: int64(i + 1)}
	}
	if err := AppendRing(dir, entries); err != nil {
		t.Fatal(err)
	}
	names, err := RingNames(dir)
	if err != nil || len(names) != RingHistoryCap {
		t.Fatalf("disk cap: %d %v", len(names), err)
	}
	page, err := ReadRingPage(dir, "", RingCap)
	if err != nil || len(page.Records) != 50 || page.End {
		t.Fatalf("live paging: %+v %v", page, err)
	}
	older, err := ReadRingPage(dir, page.Before, RingCap)
	if err != nil || len(older.Records) != 50 || older.Records[49].Name >= page.Before {
		t.Fatalf("older paging: %+v %v", older, err)
	}
	if err := store.Register(entry); err != nil {
		t.Fatal(err)
	}
	if n, err := store.Retry(dir); n != 0 || err != nil {
		t.Fatalf("pruned record resurrected: %d %v", n, err)
	}
}
