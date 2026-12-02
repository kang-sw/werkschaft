package wsindex

import (
	"strings"
	"testing"
)

func TestMoveCloseRemoteOverride(t *testing.T) {
	for _, op := range []string{OpRegister, OpClose} {
		for _, actor := range []Owner{ownerA2, ownerB} {
			for _, replay := range []bool{false, true} {
				for _, reason := range []string{"", " ", "user requested"} {
					idx := leased(ownerA, PhaseActive)
					e := PendingEntry{Op: op, Stem: stemX, Owner: actor}
					if reason != "" {
						e.Override = &Override{Holder: ownerA, Reason: reason}
					}
					out := (&Applier{Now: t0}).apply(idx, e, replay)
					allowed := strings.TrimSpace(reason) != ""
					if allowed {
						if out.Refusal != nil || len(out.Audit) != 1 || !strings.Contains(out.Audit[0], reason) || !strings.Contains(out.Audit[0], actor.String()) {
							t.Fatalf("%s replay=%v: %+v", op, replay, out)
						}
					} else if out.Refusal == nil {
						t.Fatalf("%s replay=%v accepted missing reason: %+v", op, replay, out)
					}
					if holderOf(t, idx) != ownerA {
						t.Fatal("holder changed")
					}
					if !allowed && idx.Registrations[stemX].Lease.Phase != PhaseActive {
						t.Fatal("refused close changed lease")
					}
				}
			}
		}
	}
}

// Unknown clone identities must never grant self/local ownership.
func TestMoveCloseEmptyCloneID(t *testing.T) {
	for _, clones := range [][2]string{{"", ""}, {"", "ca"}, {"ca", ""}} {
		for _, track := range []string{"develop", "track/other"} {
			holder, caller := ownerA, ownerA
			holder.CloneID, caller.CloneID = clones[0], clones[1]
			caller.Track = track
			if SameOwner(holder, caller) || SameOwner(caller, holder) {
				t.Fatalf("empty clone matched: holder=%+v caller=%+v", holder, caller)
			}
			if got := Relate(holder, caller); got != RelSameEmailDifferentClone {
				t.Fatalf("relation=%v for holder=%+v caller=%+v", got, holder, caller)
			}
			for _, op := range []string{OpRegister, OpClose, OpAcquire} {
				if !NeedsOverride(op, holder, caller) {
					t.Fatalf("%s bypassed remote guard", op)
				}
				for _, replay := range []bool{false, true} {
					idx := leased(holder, PhaseActive)
					out := (&Applier{Now: t0}).apply(idx, PendingEntry{Op: op, Stem: stemX, Owner: caller}, replay)
					if out.Refusal == nil {
						t.Fatalf("%s replay=%v accepted unknown clone", op, replay)
					}
					if holderOf(t, idx) != holder || idx.Registrations[stemX].Lease.Phase != PhaseActive {
						t.Fatal("refusal changed lease")
					}
				}
			}
		}
	}
}
