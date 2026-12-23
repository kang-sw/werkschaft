package wswhiteboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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

// primeNoticeMemoForTest locks, primes the committed memo, and returns its
// generation, revision, and state pointer.
func primeNoticeMemoForTest(t *testing.T, b *BoardDB) (uint64, string, *State) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	rev := b.noticeRevisionLocked()
	if rev != legacyFrozenBoardRevision(b.state) || rev != b.state.boardRevision() {
		t.Fatalf("primed memo %s disagrees with frozen/production revision", rev)
	}
	return b.authorityGeneration, rev, b.state
}

func assertMemoHitForTest(t *testing.T, b *BoardDB, wantGen uint64, wantRev string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.authorityGeneration != wantGen {
		t.Fatalf("authorityGeneration = %d, want unchanged %d", b.authorityGeneration, wantGen)
	}
	if b.noticeRevisionGeneration != wantGen || b.noticeRevision != wantRev || b.noticeRevisionState != b.state {
		t.Fatalf("memo not advanced as hit: gen=%d rev=%q sameState=%v", b.noticeRevisionGeneration, b.noticeRevision, b.noticeRevisionState == b.state)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = b.noticeRevisionLocked() }); allocs != 0 {
		t.Fatalf("memo hit rehashed: %.1f allocs/run", allocs)
	}
	if got := b.noticeRevisionLocked(); got != wantRev || got != legacyFrozenBoardRevision(b.state) {
		t.Fatalf("memo hit revision = %s, want %s / frozen %s", got, wantRev, legacyFrozenBoardRevision(b.state))
	}
}

// assertMemoInvalidatedForTest proves the memo was cleared by a generation
// bump, then recomputes and returns the new revision.
func assertMemoInvalidatedForTest(t *testing.T, b *BoardDB, prevGen uint64, prevRev string, wantChanged bool) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.authorityGeneration != prevGen+1 || b.noticeRevision != "" || b.noticeRevisionState != nil {
		t.Fatalf("memo not invalidated: authorityGen=%d (prev %d) rev=%q stateNil=%v", b.authorityGeneration, prevGen, b.noticeRevision, b.noticeRevisionState == nil)
	}
	got := b.noticeRevisionLocked()
	if got != legacyFrozenBoardRevision(b.state) || got != b.state.boardRevision() {
		t.Fatalf("recomputed revision %s disagrees with frozen/production", got)
	}
	if wantChanged && got == prevRev {
		t.Fatalf("authority commit kept revision %s", got)
	}
	if b.noticeRevisionGeneration != b.authorityGeneration || b.noticeRevisionState != b.state || b.noticeRevision != got {
		t.Fatalf("memo not repopulated after invalidation")
	}
	return got
}

func TestBoardNoticeRevisionMemoReceiptOnlyDBCommits(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, boardDBFixture())
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	gen, rev, state0 := primeNoticeMemoForTest(t, b)

	// Stale-receipt-only commit: a revision_receipts row moves, authority does not.
	if err := b.Update(func(s *State) error { s.StaleNudgeRevision = "receipt-only-1"; return nil }); err != nil {
		t.Fatal(err)
	}
	assertMemoHitForTest(t, b, gen, rev)
	if snap := b.State(); snap.StaleNudgeRevision != "receipt-only-1" || legacyFrozenBoardRevision(snap) != rev {
		t.Fatalf("stale-only commit snap receipt=%q frozen=%s want %s/receipt-only-1", snap.StaleNudgeRevision, legacyFrozenBoardRevision(snap), rev)
	}

	// System receipt entry commit: excluded entry, no marker, memo pointer advances.
	if err := b.Update(func(s *State) error {
		s.appendEntry("work", Entry{Kind: EntrySystem, Text: "Lead nudge sent: overdue", BoardNotice: json.RawMessage(`{"v":1,"stale_revision":"receipt-only-1"}`)}, testNow)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertMemoHitForTest(t, b, gen, rev)
	b.mu.Lock()
	advanced := b.noticeRevisionState != state0 && b.noticeRevisionState == b.state
	b.mu.Unlock()
	if !advanced {
		t.Fatal("receipt commit did not advance memo pointer to the new committed state")
	}
	snap := b.State()
	last := snap.Topics[0].Entries[len(snap.Topics[0].Entries)-1]
	if last.Kind != EntrySystem || len(last.BoardNotice) == 0 || snap.StaleNudgeRevision != "receipt-only-1" {
		t.Fatalf("receipt entry not committed: %+v stale=%q", last, snap.StaleNudgeRevision)
	}
	_ = b.Close()
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{}).State()
	if reopened.StaleNudgeRevision != "receipt-only-1" || legacyFrozenBoardRevision(reopened) != rev {
		t.Fatalf("receipt did not persist: stale=%q frozen=%s want %s", reopened.StaleNudgeRevision, legacyFrozenBoardRevision(reopened), rev)
	}
}

func TestBoardNoticeRevisionMemoMetadataAuthorityAndCarryForward(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, boardDBFixture())
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	gen, rev, _ := primeNoticeMemoForTest(t, b)

	// Metadata is authority: the generation bumps and the memo clears.
	if err := b.Update(func(s *State) error { s.MetadataRevision = 4; s.StaleNudgeRevision = "receipt-meta"; return nil }); err != nil {
		t.Fatal(err)
	}
	rev = assertMemoInvalidatedForTest(t, b, gen, rev, true)
	gen++
	if snap := b.State(); snap.MetadataRevision != 4 || snap.StaleNudgeRevision != "receipt-meta" || legacyFrozenBoardRevision(snap) != rev {
		t.Fatalf("metadata commit snap meta=%d stale=%q frozen=%s want rev %s", snap.MetadataRevision, snap.StaleNudgeRevision, legacyFrozenBoardRevision(snap), rev)
	}

	// Receipt-only commit whose work clears both receipt fields: commitLocked
	// carries the committed metadata and stale receipt forward, so the memo hits.
	if err := b.Update(func(s *State) error {
		s.MetadataRevision = 0
		s.StaleNudgeRevision = ""
		s.appendEntry("work", Entry{Kind: EntrySystem, Text: "reconciliation", BoardNotice: json.RawMessage(`{"stale_revision":"receipt-meta"}`)}, testNow)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertMemoHitForTest(t, b, gen, rev)
	if snap := b.State(); snap.MetadataRevision != 4 || snap.StaleNudgeRevision != "receipt-meta" {
		t.Fatalf("carry-forward lost receipts: meta=%d stale=%q", snap.MetadataRevision, snap.StaleNudgeRevision)
	}

	// Authority entry commit invalidates again.
	if err := b.Update(func(s *State) error {
		s.appendEntry("work", Entry{Kind: EntryAgent, Text: "log authority", At: "ignored"}, testNow.Add(time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rev = assertMemoInvalidatedForTest(t, b, gen, rev, true)
	if snap := b.State(); snap.MetadataRevision != 4 || snap.StaleNudgeRevision != "receipt-meta" || legacyFrozenBoardRevision(snap) != rev {
		t.Fatalf("authority commit snap meta=%d stale=%q frozen mismatch", snap.MetadataRevision, snap.StaleNudgeRevision)
	}
}

func TestBoardNoticeRevisionMemoLoadArchiveInvalidates(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, boardDBFixture())
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	gen, rev, _ := primeNoticeMemoForTest(t, b)

	loaded := boardDBFixture()
	loaded.Items[0].Title = "loaded-verify"
	loaded.Topics[0].Body = "loaded body"
	loaded.MetadataRevision = 9
	loadDir := t.TempDir()
	makeLegacyBoard(t, loadDir, loaded)
	zipBytes, err := (FolderStore{Dir: loadDir}).ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(zipPath, zipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.LoadArchive(zipPath, testNow); err != nil {
		t.Fatal(err)
	}
	loadedRev := assertMemoInvalidatedForTest(t, b, gen, rev, true)
	snap := b.State()
	if snap.Items[0].Title != "loaded-verify" || snap.Topics[0].Body != "loaded body" || snap.MetadataRevision != 9 || legacyFrozenBoardRevision(snap) != loadedRev {
		t.Fatalf("loaded snap title=%q body=%q meta=%d frozen=%s loadedRev=%s", snap.Items[0].Title, snap.Topics[0].Body, snap.MetadataRevision, legacyFrozenBoardRevision(snap), loadedRev)
	}
}

func TestBoardNoticeRevisionNotifyTxFailurePlansFromFailedWork(t *testing.T) {
	s := &State{}
	noticeTopic(t, s, "A", StateImplementing, 1, stateNow)
	failTx := false
	txErr := errors.New("simulated tx failure")
	b, err := CreateBoardDB(t.TempDir(), s, BoardDBOptions{Fault: func(stage string) error {
		if failTx && stage == "transaction-before-commit" {
			return txErr
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	gen, rev, _ := primeNoticeMemoForTest(t, b)
	before := b.State()
	_, beforeDBRev := b.Snapshot()
	at := stateNow.Add(2 * time.Minute)

	// Reconstruct the failed work through the same mutate step Notify runs:
	// send succeeds, the receipt lands on work, and the post-receipt plan is
	// what a tx failure must return.
	work := b.State()
	b.mu.Lock()
	dirs := make(map[string]string, len(b.topicDirs))
	for k, v := range b.topicDirs {
		dirs[k] = v
	}
	b.mu.Unlock()
	sent := 0
	preNext, changed, err := mutateBoardNoticeRevision(work, dirs, "lead", at, func() bool { return true }, func(string) error { sent++; return nil }, func() {}, b.hit, rev)
	if err != nil || !changed || sent != 1 {
		t.Fatalf("reconstruction mutate changed=%v sent=%d err=%v", changed, sent, err)
	}
	wantNext := work.planNotice("lead", dirs, at).next
	if wantNext.Equal(preNext) {
		t.Fatalf("scenario does not distinguish pre/post-receipt next: pre=%v post=%v", preNext, wantNext)
	}

	failTx = true
	enqueued, woke := 0, false
	next, err := b.Notify("lead", at, func() bool { return true }, func(string) error { enqueued++; return nil }, func() { woke = true })
	if !errors.Is(err, txErr) {
		t.Fatalf("Notify err = %v, want tx failure", err)
	}
	if !next.Equal(wantNext) {
		t.Fatalf("Notify next after sent+tx failure = %v, want failed-work plan %v (pre-receipt %v)", next, wantNext, preNext)
	}
	if enqueued != 1 || !woke {
		t.Fatalf("delivery before tx failure: enqueued=%d woke=%v", enqueued, woke)
	}
	if gotRev := b.Revision(); gotRev != beforeDBRev || !reflect.DeepEqual(b.State(), before) {
		t.Fatalf("failed Notify published work: dbRev %d want %d", gotRev, beforeDBRev)
	}
	assertMemoHitForTest(t, b, gen, rev)

	// The retry commits the same receipt: generation and memo survive the real
	// receipt-only Notify commit, and success returns the same post-receipt next.
	failTx = false
	next, err = b.Notify("lead", at, func() bool { return true }, func(string) error { enqueued++; return nil }, func() { woke = true })
	if err != nil || !next.Equal(wantNext) {
		t.Fatalf("retry Notify = (%v,%v), want (%v,nil)", next, err, wantNext)
	}
	assertMemoHitForTest(t, b, gen, rev)
	if snap := b.State(); noticeReceiptCount(snap) != 1 || legacyFrozenBoardRevision(snap) != rev {
		t.Fatalf("retry receipt not committed as neutral: receipts=%d frozen=%s want %s", noticeReceiptCount(snap), legacyFrozenBoardRevision(snap), rev)
	}
}
