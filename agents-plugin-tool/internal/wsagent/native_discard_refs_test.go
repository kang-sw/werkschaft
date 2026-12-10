package wsagent

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestNativeDiscardProtectedSlotReferences(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	for _, cold := range []bool{false, true} {
		for _, tc := range []struct {
			name                   string
			edit                   func(*Record)
			parked, draining, want bool
		}{
			{name: "within grace", want: true},
			{name: "expired", edit: func(rec *Record) { rec.ClosedAt = now.Add(-nativeDiscardLeadGrace).Format(time.RFC3339) }},
			{name: "unknown retirement", edit: func(rec *Record) { rec.ClosedAt = "unparseable" }, want: true},
			{name: "discarded", edit: func(rec *Record) { rec.NativeDiscardedAt = now.Format(time.RFC3339) }},
			{name: "closed child", edit: func(rec *Record) { rec.Lead = false }},
			{name: "failed-stop child", edit: func(rec *Record) { rec.Lead = false; rec.HolderID = "holder-alive" }, want: true},
			{name: "draining child", edit: func(rec *Record) { rec.Lead = false }, draining: true, want: true},
			{name: "parked child", edit: func(rec *Record) { rec.Lead = false; rec.ClosedAt = "" }, parked: true, want: true},
			{name: "handed off", edit: func(rec *Record) {
				rec.Lead = false
				rec.ClosedAt = ""
				rec.HandedOffAt = now.Add(-48 * time.Hour).Format(time.RFC3339)
			}, want: true},
			{name: "other backend", edit: func(rec *Record) { rec.Backend = BackendCodex }},
			{name: "other slot", edit: func(rec *Record) { rec.AccountSlotID = "slot-b" }},
			{name: "other session", edit: func(rec *Record) { rec.SessionID = "other" }},
		} {
			lane := "resident/"
			if cold {
				lane = "cold/"
			}
			t.Run(lane+tc.name, func(t *testing.T) {
				r := NewRunner(Options{Dir: t.TempDir(), Now: func() time.Time { return now }})
				rec := Record{ReplyID: "protected", Root: t.TempDir(), WSKey: "protected-key", Backend: BackendClaude, AccountSlotID: "slot-a", SessionID: "shared", Lead: true, ClosedAt: now.Add(-time.Hour).Format(time.RFC3339)}
				if tc.edit != nil {
					tc.edit(&rec)
				}
				if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
					t.Fatal(err)
				}
				r.mu.Lock()
				r.storeClosedLocked(rec, closedState(rec))
				if tc.parked {
					r.parked = map[string]bool{rec.ReplyID: true}
				}
				if tc.draining {
					r.rememberDeadOccupancyLocked(deadBindingOccupancy{rec: rec})
				}
				if cold {
					delete(r.closed, rec.ReplyID)
				}
				r.mu.Unlock()
				if got := r.hasOtherSlotSessionRef("switching", BackendClaude, "slot-a", "shared", now); got != tc.want {
					t.Fatalf("protected=%v want=%v", got, tc.want)
				}
				if r.hasOtherSlotSessionRef(rec.ReplyID, BackendClaude, "slot-a", "shared", now) {
					t.Fatal("excluded own record counted")
				}
			})
		}
	}
}

func TestNativeDiscardOpenSlotReferenceNormalization(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Dir: t.TempDir()})
	r.convs["other"] = &conv{rec: Record{ReplyID: "other", Backend: BackendClaude, SessionID: "shared"}}
	if !r.hasOtherSlotSessionRef("switching", BackendClaude, "default", "shared", r.opts.Now()) {
		t.Fatal("implicit and explicit default must share one slot identity")
	}
	if r.hasOtherSlotSessionRef("other", BackendClaude, "default", "shared", r.opts.Now()) {
		t.Fatal("own open record counted")
	}
}

func TestNativeDiscardColdReferencesFilterBeforeLoad(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Dir: t.TempDir()})
	r.closedIndex = map[string]closedSummary{
		"wrong-backend": {state: State{ID: "wrong-backend", Backend: BackendCodex, AccountSlotID: "slot-a", Lead: true}},
		"wrong-slot":    {state: State{ID: "wrong-slot", Backend: BackendClaude, AccountSlotID: "slot-b", Lead: true}},
	}
	// Neither row exists on disk. Loading either would conservatively protect
	// the copy, so false also proves the RAM backend/slot filter ran first.
	if r.hasOtherSlotSessionRef("switching", BackendClaude, "slot-a", "shared", r.opts.Now()) {
		t.Fatal("unrelated cold references caused a reload")
	}
	r.closedIndex["unreadable"] = closedSummary{state: State{ID: "unreadable", Backend: BackendClaude, AccountSlotID: "slot-a", Lead: true}}
	if !r.hasOtherSlotSessionRef("switching", BackendClaude, "slot-a", "shared", r.opts.Now()) {
		t.Fatal("unreadable protected record allowed deletion")
	}
	delete(r.closedIndex, "unreadable")
	r.closedIndex["unreadable-holder"] = closedSummary{
		holderID: "holder-alive",
		state:    State{ID: "unreadable-holder", Backend: BackendClaude, AccountSlotID: "slot-a", Lead: false, ClosedAt: r.opts.Now().Format(time.RFC3339)},
	}
	if !r.hasOtherSlotSessionRef("switching", BackendClaude, "slot-a", "shared", r.opts.Now()) {
		t.Fatal("unreadable failed-stop holder child allowed deletion")
	}
	delete(r.closedIndex, "unreadable-holder")
	r.closedIndex["unreadable-draining"] = closedSummary{
		state: State{ID: "unreadable-draining", Backend: BackendClaude, AccountSlotID: "slot-a", Lead: false, ClosedAt: r.opts.Now().Format(time.RFC3339)},
	}
	r.rememberDeadOccupancyLocked(deadBindingOccupancy{rec: Record{ReplyID: "unreadable-draining", Backend: BackendClaude, AccountSlotID: "slot-a"}})
	if !r.hasOtherSlotSessionRef("switching", BackendClaude, "slot-a", "shared", r.opts.Now()) {
		t.Fatal("unreadable draining child allowed deletion")
	}
}
