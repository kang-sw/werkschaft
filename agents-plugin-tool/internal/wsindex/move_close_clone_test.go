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
