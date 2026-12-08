package wswhiteboard

import (
	"testing"
	"time"
)

func TestBoardNoticeRevisionMemoPreservesAuthorityHash(t *testing.T) {
	b := &BoardDB{state: &State{}}
	applyAt(t, b.state, bodies("A"), testNow)
	want := b.state.boardRevision()
	if got := b.noticeRevisionLocked(); got != want {
		t.Fatalf("memo hash = %q, want legacy %q", got, want)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = b.noticeRevisionLocked() }); allocs != 0 {
		t.Fatalf("unchanged authority hash allocated %.1f times", allocs)
	}
	old := b.state
	b.state = old.clone()
	b.state.appendEntry("A", Entry{Kind: EntrySystem, Text: "reconciliation"}, testNow.Add(time.Minute))
	if got := b.noticeRevisionLocked(); got != want {
		t.Fatal("system receipt changed legacy authority hash")
	}
	b.state = b.state.clone()
	applyAt(t, b.state, "<wb:topic name=\"A\" tickets=\"261112-feat-a\"/>", testNow.Add(2*time.Minute))
	if got := b.noticeRevisionLocked(); got == want || got != b.state.boardRevision() {
		t.Fatal("new immutable state did not invalidate cached authority hash")
	}
	// Archive replacement/reopen must not depend on a generation increment.
	b.state = old.clone()
	if got := b.noticeRevisionLocked(); got != want {
		t.Fatal("same-generation state replacement reused a different hash")
	}
}
