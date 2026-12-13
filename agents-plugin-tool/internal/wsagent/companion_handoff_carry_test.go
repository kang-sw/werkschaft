package wsagent

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func carryRing(r *Runner, id string) string {
	return wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, id))
}

func carryRunner(t *testing.T, ids ...string) *Runner {
	t.Helper()
	r := NewRunner(Options{Dir: t.TempDir()})
	r.mu.Lock()
	for _, id := range ids {
		r.closed[id] = Record{ReplyID: id, Lead: true, Backend: BackendClaude, CompanionRole: companionRoleWork}
	}
	r.mu.Unlock()
	return r
}

// chat writes n alternating user/reply rows, each followed by a tools row
// and a mail row the carry must leave behind.
func chat(t *testing.T, dir, tag string, n int) {
	t.Helper()
	var entries []wslive.RingEntry
	for i := 0; i < n; i++ {
		kind := wslive.RingUser
		if i%2 == 1 {
			kind = wslive.RingReply
		}
		entries = append(entries,
			wslive.RingEntry{Kind: kind, Text: fmt.Sprintf("%s-%03d", tag, i), Source: "codex/item_" + fmt.Sprint(i)},
			wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{}},
			wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "p", Title: "t", Text: tag + "-mail"},
		)
	}
	if err := wslive.AppendRing(dir, entries); err != nil {
		t.Fatal(err)
	}
}

func chatRecords(t *testing.T, dir string) []wslive.RingRecord {
	t.Helper()
	recs, err := wslive.ReadRingRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

// TestCompanionCarryHistoryBounds pins the carry filter: only non-empty user
// and reply rows, the newest contiguous run under both caps, oldest first,
// original names kept, and only display fields (no reply Source).
func TestCompanionCarryHistoryBounds(t *testing.T) {
	t.Parallel()
	r := carryRunner(t)
	dir := carryRing(r, "a")
	chat(t, dir, "a", 10)
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "   "}}); err != nil {
		t.Fatal(err)
	}
	recs := chatRecords(t, dir)

	got := companionCarryHistory(recs, 4, 1<<20)
	if len(got) != 4 {
		t.Fatalf("carried %d rows, want 4", len(got))
	}
	for i, rec := range got {
		want := fmt.Sprintf("a-%03d", 6+i)
		if rec.Text != want || rec.Source != "" || (rec.Kind != wslive.RingUser && rec.Kind != wslive.RingReply) {
			t.Fatalf("row %d = %+v, want text %q with no Source", i, rec, want)
		}
		if i > 0 && got[i-1].Name >= rec.Name {
			t.Fatalf("rows out of order: %q then %q", got[i-1].Name, rec.Name)
		}
	}
	// The names are the source ring's own.
	byText := map[string]string{}
	for _, rec := range recs {
		byText[rec.Text] = rec.Name
	}
	for _, rec := range got {
		if byText[rec.Text] != rec.Name {
			t.Fatalf("row %q renamed: %q, source %q", rec.Text, rec.Name, byText[rec.Text])
		}
	}
	// Byte cap: each text is 5 bytes; 12 bytes hold the newest two.
	if got := companionCarryHistory(recs, 64, 12); len(got) != 2 || got[0].Text != "a-008" {
		t.Fatalf("byte-capped carry = %+v", got)
	}
	if got := companionCarryHistory(nil, 64, 1<<10); len(got) != 0 {
		t.Fatalf("empty carry = %+v", got)
	}
}

// TestCompanionHandoffCarryChainIsBoundedAndDuplicateFree drives A -> B -> C:
// each hop carries at most CompanionCarryEntries rows, a row already carried
// keeps its name so it is never written twice, and a repeated seed is a
// no-op. C's checkpoint (built from B's ring) stays bounded.
func TestCompanionHandoffCarryChainIsBoundedAndDuplicateFree(t *testing.T) {
	t.Parallel()
	r := carryRunner(t, "a", "b", "c")
	chat(t, carryRing(r, "a"), "a", 100)

	cpB, carryB, err := r.CompanionHandoffCarry("a", "")
	if err != nil || !strings.Contains(cpB, "a-099") {
		t.Fatalf("A checkpoint err=%v, has newest row %v", err, strings.Contains(cpB, "a-099"))
	}
	if len(carryB) != CompanionCarryEntries || carryB[len(carryB)-1].Text != "a-099" {
		t.Fatalf("A carry = %d rows (newest %q)", len(carryB), carryB[len(carryB)-1].Text)
	}
	// B is hosted: its ring is pinned, so the seed is one segment append.
	unpinB := wslive.PinRing(carryRing(r, "b"))
	if n, err := r.SeedCompanionRing("b", carryB); err != nil || n != CompanionCarryEntries {
		t.Fatalf("seed B = %d, %v", n, err)
	}
	if n, err := r.SeedCompanionRing("b", carryB); err != nil || n != 0 {
		t.Fatalf("repeated seed B = %d, %v", n, err)
	}
	segs, _ := os.ReadDir(carryRing(r, "b"))
	if len(segs) != 1 || segs[0].Name() != "seg-0000000000000001.jsonl" {
		t.Fatalf("B ring files = %v, want one segment", segs)
	}
	page, err := wslive.ReadRingPage(carryRing(r, "b"), "", wslive.RingCap)
	if err != nil || len(page.Records) != wslive.RingCap || page.Records[len(page.Records)-1].Text != "a-099" {
		t.Fatalf("B first page = %d rows, %v", len(page.Records), err)
	}
	// B talks on, then hands off to C (unpinned: a closed or external ring).
	chat(t, carryRing(r, "b"), "b", 2)
	_ = unpinB()

	cpC, carryC, err := r.CompanionHandoffCarry("b", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cpC) > 4*len(cpB)+4096 {
		t.Fatalf("C checkpoint grew to %d bytes (B's was %d)", len(cpC), len(cpB))
	}
	if len(carryC) != CompanionCarryEntries || carryC[len(carryC)-1].Text != "b-001" || carryC[0].Text != "a-038" {
		t.Fatalf("B carry = %d rows, %q..%q", len(carryC), carryC[0].Text, carryC[len(carryC)-1].Text)
	}
	if n, err := r.SeedCompanionRing("c", carryC); err != nil || n != CompanionCarryEntries {
		t.Fatalf("seed C = %d, %v", n, err)
	}
	if n, err := r.SeedCompanionRing("c", carryC); err != nil || n != 0 {
		t.Fatalf("repeated seed C = %d, %v", n, err)
	}
	seen := map[string]bool{}
	texts := map[string]bool{}
	recsC := chatRecords(t, carryRing(r, "c"))
	for _, rec := range recsC {
		if seen[rec.Name] || texts[rec.Text] {
			t.Fatalf("C holds %q (%s) twice", rec.Text, rec.Name)
		}
		seen[rec.Name], texts[rec.Text] = true, true
	}
	if len(recsC) != CompanionCarryEntries {
		t.Fatalf("C holds %d rows, want %d", len(recsC), CompanionCarryEntries)
	}
	// The A rows in C carry the same names they had in A.
	namesA := map[string]string{}
	for _, rec := range chatRecords(t, carryRing(r, "a")) {
		namesA[rec.Text] = rec.Name
	}
	for _, rec := range recsC {
		if want, ok := namesA[rec.Text]; ok && want != rec.Name {
			t.Fatalf("A row %q renamed in C: %q, want %q", rec.Text, rec.Name, want)
		}
	}
}

// TestCompanionHandoffResidualCarriedWhole: the Messenger digest is authored
// continuity prose and survives the handoff checkpoint whole (no 2 KiB cut).
func TestCompanionHandoffResidualCarriedWhole(t *testing.T) {
	t.Parallel()
	r := carryRunner(t, "a", "b")
	residual := strings.Repeat("digest anchor src/app.go:7 대화 요약 ", 600) + "END-residual"
	if len(residual) <= 16<<10 {
		t.Fatalf("fixture too small: %d", len(residual))
	}
	cp, _, err := r.CompanionHandoffCarry("a", residual)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cp, residual+"\n") {
		t.Fatalf("residual cut in handoff checkpoint (%d bytes)", len(cp))
	}
	if parsed := wscompact.ParseCheckpointSummary(cp); parsed == nil || parsed.Prose[6] != residual {
		t.Fatal("handoff checkpoint residual_details does not round-trip whole")
	}
}

// TestCompanionHandoffCarryMissingRing: a predecessor that never wrote a ring
// still yields a checkpoint, an empty carry, and a seed that touches nothing.
func TestCompanionHandoffCarryMissingRing(t *testing.T) {
	t.Parallel()
	r := carryRunner(t, "a", "b")
	cp, carry, err := r.CompanionHandoffCarry("a", "")
	if err != nil || cp == "" || len(carry) != 0 || strings.Contains(cp, "<transcript") || strings.Contains(cp, "<failed-tools>") {
		t.Fatalf("carry from empty ring = (%d bytes, %d rows, %v)", len(cp), len(carry), err)
	}
	if n, err := r.SeedCompanionRing("b", carry); err != nil || n != 0 {
		t.Fatalf("seed nothing = %d, %v", n, err)
	}
	if _, err := os.Stat(carryRing(r, "b")); !os.IsNotExist(err) {
		t.Fatalf("empty seed created B's ring: %v", err)
	}
	if _, _, err := r.CompanionHandoffCarry("missing", ""); err == nil {
		t.Fatal("carry from an unknown conversation succeeded")
	}
	if _, err := r.SeedCompanionRing("missing", []wslive.RingRecord{{Name: "x"}}); err == nil {
		t.Fatal("seed into an unknown conversation succeeded")
	}
}
