package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBoardAuditCachedRevision(t *testing.T) {
	const rid = "cache-test"
	d := &Daemon{}
	h := &d.boardAudits
	type retainedRevision struct {
		raw, oracle []byte
	}
	var retained []retainedRevision
	var priorRaw []byte
	var priorWake <-chan struct{}

	check := func(wantSeq uint64, state BoardAuditState, changed bool) {
		t.Helper()
		oracle, err := json.Marshal(state) // Legacy current() encoded state on every read.
		if err != nil {
			t.Fatal(err)
		}
		seq, raw, wake := h.current(rid)
		if seq != wantSeq || !bytes.Equal(raw, oracle) || wake == nil {
			t.Fatalf("revision %d: got seq=%d payload=%s wake=%v; want %s", wantSeq, seq, raw, wake, oracle)
		}
		if priorWake != nil {
			if changed {
				wstestutil.WaitSignal(t, "prior audit revision invalidated", priorWake)
				if wake == priorWake || &raw[0] == &priorRaw[0] {
					t.Fatal("new revision reused prior wake or JSON storage")
				}
			} else if wake != priorWake || &raw[0] != &priorRaw[0] {
				t.Fatal("unchanged revision replaced wake or JSON storage")
			}
		}
		// Synchronous publication is the causal boundary: the new revision's
		// wake must still be open, with no pending producer.
		select {
		case <-wake:
			t.Fatal("current revision wake is already closed")
		default:
		}
		for i := 0; i < 16; i++ {
			gotSeq, gotRaw, gotWake := h.current(rid)
			if gotSeq != seq || len(gotRaw) != len(raw) || &gotRaw[0] != &raw[0] || gotWake != wake || !bytes.Equal(gotRaw, oracle) {
				t.Fatalf("read %d replaced or corrupted revision %d", i, seq)
			}
		}
		allocs := testing.AllocsPerRun(100, func() {
			gotSeq, gotRaw, gotWake := h.current(rid)
			if gotSeq != seq || len(gotRaw) != len(raw) || &gotRaw[0] != &raw[0] || gotWake != wake {
				t.Fatal("warm current changed revision identity")
			}
		})
		if allocs != 0 {
			t.Fatalf("warm current allocated %g times per read", allocs)
		}
		retained = append(retained, retainedRevision{raw: raw, oracle: oracle})
		for i, old := range retained {
			if !bytes.Equal(old.raw, old.oracle) {
				t.Fatalf("retained payload %d mutated at revision %d", i, seq)
			}
		}
		priorRaw, priorWake = raw, wake
		t.Logf("revision %d: legacy JSON parity, stable backing pointer/seq/wake, warm allocations=%g", seq, allocs)
	}

	idle := BoardAuditState{RID: rid, Status: "idle", Proposals: []BoardAuditProposal{}}
	check(0, idle, false)
	d.InvalidateBoardAudit(rid)
	check(0, idle, false)

	states := []BoardAuditState{
		{RID: rid, Status: "running", Topic: "topic <&>", StartedAt: "2027-01-01T00:00:00Z", Proposals: []BoardAuditProposal{}},
		{
			RID: rid, Status: "proposals", Topic: "topic <&>", StartedAt: "2027-01-01T00:00:00Z",
			CompletedAt: "2027-01-01T00:00:01Z", Summary: "summary \"\n<&>\u2028" + string([]byte{0xff}),
			Proposals: []BoardAuditProposal{{Topic: "topic <&>", Kind: "stale_item", ItemID: 7,
				EvidenceEntries: []string{"e1", "e2"}, Reason: "later log", SuggestedAction: "verify"}},
		},
		{RID: rid, Status: "error", ErrorMessage: "failure <&>", Proposals: nil},
		{RID: rid, Status: "clean", Summary: "complete", Proposals: []BoardAuditProposal{}},
	}
	for i, state := range states {
		h.mu.Lock()
		a := h.recordLocked(rid)
		a.state = state
		a.changedLocked()
		h.mu.Unlock()
		check(uint64(i+1), state, true)
		if state.Status == "running" {
			d.InvalidateBoardAudit(rid)
			h.mu.Lock()
			invalidated := a.invalidated
			h.mu.Unlock()
			if !invalidated {
				t.Fatal("running audit was not marked invalidated")
			}
			check(uint64(i+1), state, false)
		}
	}
	d.InvalidateBoardAudit(rid)
	check(uint64(len(states)+1), idle, true)
	d.InvalidateBoardAudit(rid)
	check(uint64(len(states)+1), idle, false)
}

func TestBoardAuditCachedConcurrentReaders(t *testing.T) {
	const (
		rid           = "concurrent-cache-test"
		revisions     = 32
		readers       = 8
		readsPerRound = 16
	)
	type observation struct {
		seq  uint64
		raw  []byte
		wake <-chan struct{}
	}
	h := &boardAuditHub{}
	current := func() observation {
		seq, raw, wake := h.current(rid)
		return observation{seq, raw, wake}
	}
	states := make([]BoardAuditState, revisions+1)
	oracles := make([][]byte, revisions+1)
	canonical := make([]observation, revisions+1)
	states[0] = BoardAuditState{RID: rid, Status: "idle", Proposals: []BoardAuditProposal{}}
	for revision := 1; revision <= revisions; revision++ {
		states[revision] = BoardAuditState{RID: rid, Status: "proposals", Summary: fmt.Sprintf("revision %d <&>", revision),
			Proposals: []BoardAuditProposal{{Topic: "synthetic", Kind: "stale_item", ItemID: revision,
				EvidenceEntries: []string{fmt.Sprintf("e%d", revision)}, Reason: "evidence", SuggestedAction: "verify"}}}
	}
	for i, state := range states {
		var err error
		oracles[i], err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
	}
	canonical[0] = current()
	ctx, cancel := wstestutil.WaitContext(t)
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); workers.Wait() })
	var retained []observation
	for revision := 1; revision <= revisions; revision++ {
		start, published, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		results := make([][readsPerRound + 1]observation, readers)
		var round sync.WaitGroup
		for reader := range results {
			round.Add(1)
			workers.Add(1)
			go func(reader int) {
				defer workers.Done()
				defer round.Done()
				select {
				case <-start:
				case <-ctx.Done():
					return
				}
				for read := 0; read < readsPerRound; read++ {
					results[reader][read] = current()
				}
				select {
				case <-published:
				case <-ctx.Done():
					return
				}
				results[reader][readsPerRound] = current()
			}(reader)
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			round.Wait()
			close(done)
		}()
		// Release readers and publish through the production mutex. Racing
		// reads may see either adjacent revision, never a mixed seq/payload.
		close(start)
		h.mu.Lock()
		a := h.recordLocked(rid)
		a.state = states[revision]
		a.changedLocked()
		h.mu.Unlock()
		canonical[revision] = current()
		close(published)
		wstestutil.WaitSignal(t, "audit readers completed publication round", done)
		for reader, observations := range results {
			for read, got := range observations {
				if got.seq < uint64(revision-1) || got.seq > uint64(revision) ||
					(read == readsPerRound && got.seq != uint64(revision)) {
					t.Fatalf("round %d reader %d read %d: unexpected seq %d", revision, reader, read, got.seq)
				}
				want := canonical[got.seq]
				if !bytes.Equal(got.raw, oracles[got.seq]) || len(got.raw) == 0 ||
					&got.raw[0] != &want.raw[0] || got.wake != want.wake {
					t.Fatalf("round %d reader %d read %d: incoherent cached revision %d", revision, reader, read, got.seq)
				}
				retained = append(retained, got)
			}
		}
		wstestutil.WaitSignal(t, "published revision closed prior wake", canonical[revision-1].wake)
	}
	for i, got := range retained {
		if !bytes.Equal(got.raw, oracles[got.seq]) {
			t.Fatalf("retained reader payload %d (revision %d) mutated", i, got.seq)
		}
	}
	t.Logf("%d readers, %d publications, %d coherent retained reads", readers, revisions, len(retained))
}
