package wsagent

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

var exitAckPendingStops = []struct {
	name  string
	err   error
	ended bool
}{
	{"pending", wsholder.ErrExitAckPending, true},
	{"joined failure", ackPendingJoined(), false},
}

// The holder of a closed dead binding is forgotten once its child exited,
// although the shard still owes the acknowledgement.
func TestDeadBindingExitAckPendingAttached(t *testing.T) {
	t.Parallel()
	for _, tc := range exitAckPendingStops {
		t.Run(tc.name, func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			rec.HolderID, rec.HostPID, rec.HolderSeq = "holder", 123, 7
			stampClosed(&rec, r.opts.Now())
			c := &conv{r: r, rec: rec, dir: wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), closed: true}
			p := &lifecycleHeldProcess{err: tc.err}
			got, persisted := c.stopDeadHolder(p, p, rec)
			if !persisted {
				t.Fatal("closure not persisted")
			}
			saved := lifecyclePersisted(t, r, rec.ReplyID, tc.ended)
			if (got.HolderID == "") != tc.ended || saved.HolderID != got.HolderID || c.rec.HolderID != got.HolderID {
				t.Fatalf("holder returned=%q saved=%q memory=%q, want forgotten=%v", got.HolderID, saved.HolderID, c.rec.HolderID, tc.ended)
			}
			if tc.ended {
				assertDiscardMissing(t, path)
			} else if assertDiscardPresent(t, path); b.count() != 0 {
				t.Fatal("a failed stop discarded the native session")
			}
		})
	}
}

// The unattached path runs before the first holder scan here, so only the
// stop's own answer can prove that the child ended.
func TestDeadBindingExitAckPendingUnattached(t *testing.T) {
	t.Parallel()
	for _, tc := range exitAckPendingStops {
		t.Run(tc.name, func(t *testing.T) {
			r, _, rec, _ := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			rec.HolderID = hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			setHolderStopErr(hosts, tc.err)
			c := &conv{r: r, rec: rec, closed: true}
			got := c.stopUnattachedDeadHolder(rec)
			if (got.HolderID == "") != tc.ended || c.rec.HolderID != got.HolderID {
				t.Fatalf("holder returned=%q memory=%q, want forgotten=%v", got.HolderID, c.rec.HolderID, tc.ended)
			}
		})
	}
}

func TestDeadBindingExitAckPendingAtStartup(t *testing.T) {
	t.Parallel()
	for _, tc := range exitAckPendingStops {
		t.Run(tc.name, func(t *testing.T) {
			r, _, rec, path := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			rec.HolderID = hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			setHolderStopErr(hosts, tc.err)
			closeDeadRecord(&rec, r.opts.Now(), deadCheckoutRefusal(rec.Root))
			if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
				t.Fatal(err)
			}
			r.loadClosed(rec)
			r.rememberDeadBinding(rec, rec.Root, rec.Root, deadCheckoutRefusal(rec.Root), true)
			r.finalizeDeadHolders([]Record{rec}, []wsholder.Info{{ID: rec.HolderID}})
			saved := lifecyclePersisted(t, r, rec.ReplyID, tc.ended)
			if retained := len(r.deadHolderRecords()) != 0; (saved.HolderID == "") != tc.ended || retained == tc.ended {
				t.Fatalf("saved holder=%q retained binding=%v, want ended=%v", saved.HolderID, retained, tc.ended)
			}
			if tc.ended {
				assertDiscardMissing(t, path)
			} else {
				assertDiscardPresent(t, path)
			}
		})
	}
}
