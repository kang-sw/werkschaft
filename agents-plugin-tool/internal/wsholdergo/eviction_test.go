package wsholdergo

import (
	"fmt"
	"math/rand"
	"testing"
)

// Independent copies of the original scan rules, with deterministic terminal ties.
func referenceOutput(s *Service) *child {
	var best *child
	for _, c := range s.children {
		if len(c.ring.records) == 0 {
			continue
		}
		before := best == nil
		if best != nil {
			a, b := c.state == "exited", best.state == "exited"
			switch {
			case a != b:
				before = a
			case a && c.acked != best.acked:
				before = c.acked
			case a && c.attachedAt != best.attachedAt:
				before = c.attachedAt < best.attachedAt
			default:
				before = c.ring.records[0].ordinal < best.ring.records[0].ordinal
			}
		}
		if before {
			best = c
		}
	}
	return best
}
func referenceTerminal(s *Service) *child {
	var best *child
	for _, c := range s.children {
		if c.state != "exited" || holderKind(s.endpoint.Kind).isPTY() && !c.acked {
			continue
		}
		if best == nil || c.acked && !best.acked || c.acked == best.acked && (c.terminalAt < best.terminalAt || c.terminalAt == best.terminalAt && c.id < best.id) {
			best = c
		}
	}
	return best
}
func checkEvictionIndexes(t *testing.T, s *Service) {
	t.Helper()
	if got, want := s.outputVictims.first(), referenceOutput(s); got != want {
		t.Fatalf("output victim got=%v want=%v", got, want)
	}
	if got, want := s.terminalVictims.first(), referenceTerminal(s); got != want {
		t.Fatalf("terminal victim got=%v want=%v", got, want)
	}
	count, outputs, terminals := 0, 0, 0
	var bytes int64
	metadata, unconsumed := 0, 0
	for _, c := range s.children {
		bytes += c.ring.bytes
		metadata += c.metadata
		if len(c.ring.records) > 0 {
			outputs++
		}
		if c.state == "exited" {
			count++
			if !c.acked {
				unconsumed++
			}
			if !holderKind(s.endpoint.Kind).isPTY() || c.acked {
				terminals++
			}
		}
	}
	if count != s.exited || bytes != s.outputBytes || metadata != s.metadata || unconsumed != s.unconsumed {
		t.Fatalf("accounting exited=%d/%d bytes=%d/%d metadata=%d/%d unconsumed=%d/%d", count, s.exited, bytes, s.outputBytes, metadata, s.metadata, unconsumed, s.unconsumed)
	}
	for _, v := range []struct {
		h *childHeap
		n int
	}{{&s.outputVictims, outputs}, {&s.terminalVictims, terminals}} {
		if len(v.h.items) != v.n || len(v.h.positions) != v.n {
			t.Fatalf("unbounded/stale heap: items=%d positions=%d want=%d", len(v.h.items), len(v.h.positions), v.n)
		}
		for i, c := range v.h.items {
			if v.h.positions[c] != i {
				t.Fatal("incorrect heap position")
			}
		}
	}
}

func TestIncrementalEvictionEquivalence(t *testing.T) {
	for _, pty := range []bool{false, true} {
		t.Run(fmt.Sprint(pty), func(t *testing.T) {
			e := endpoint()
			if pty {
				e = ptyEndpoint()
			}
			s, err := NewService(Options{Endpoint: e})
			if err != nil {
				t.Fatal(err)
			}
			s.opts.Limits.OutputBytes = 1 << 30
			s.opts.Limits.TerminalEntries = 1000
			rng := rand.New(rand.NewSource(2431))
			slots := make([]*child, 200)
			conn := newServerConn(s, nil)
			serial := 0
			add := func(i int) {
				serial++
				c := &child{id: fmt.Sprint(serial), state: "running", metadata: 7, done: make(chan struct{}), ring: outputRing{next: 1, limit: 1800}}
				slots[i] = c
				s.children[c.id] = c
				s.metadata += c.metadata
				s.appendOutputLocked(c, "stdout", []byte("seed"), false)
			}
			for i := range slots {
				add(i)
			}
			for step := 0; step < 6000; step++ {
				i := rng.Intn(len(slots))
				c := slots[i]
				if c == nil || s.children[c.id] == nil {
					add(i)
					c = slots[i]
				}
				switch rng.Intn(8) {
				case 0, 1:
					if c.state != "exited" {
						c.coalesce = rng.Intn(2) == 0
						s.appendOutputLocked(c, "stdout", []byte("output"), false)
					}
				case 2:
					if c.state != "exited" {
						s.finishLocked(c, ExitStatus{})
					}
				case 3:
					if c.state == "exited" {
						if err := s.ack(c.id); err != nil {
							t.Fatal(err)
						}
					}
				case 4:
					s.attachLocked(conn, c, 0)
					// Drain the simulated transport's control queue without OS I/O.
					conn.control = nil
					conn.controlBytes = 0
				case 5:
					s.detachLocked(c, "result_expired")
					s.removeChildLocked(c)
					s.outputBytes -= c.ring.bytes
					s.metadata -= c.metadata
					if c.state == "exited" && !c.acked {
						s.unconsumed--
					}
				case 6:
					// Force exactly one aggregate eviction, after per-child trimming.
					want := referenceOutput(s)
					if want != nil {
						before := len(want.ring.records)
						s.opts.Limits.OutputBytes = s.outputBytes - 1
						s.trimOutputLocked(c)
						s.opts.Limits.OutputBytes = 1 << 30
						if len(want.ring.records) != before-1 {
							t.Fatal("aggregate eviction differs from scan")
						}
					}
				case 7:
					want := referenceTerminal(s)
					if s.exited > 0 {
						s.opts.Limits.TerminalEntries = s.exited - 1
						s.evictTerminalLocked()
						s.opts.Limits.TerminalEntries = 1000
						if want != nil && s.children[want.id] != nil {
							t.Fatal("terminal eviction differs from scan")
						}
					}
				}
				checkEvictionIndexes(t, s)
			}
		})
	}
}

func TestIncrementalEvictionCandidateBound(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	s.opts.Limits.OutputBytes = 1 << 30
	s.opts.Limits.TerminalEntries = 1000
	var c *child
	for i := 0; i < 200; i++ {
		c = &child{id: fmt.Sprintf("child-%03d", i), state: "exited", acked: true, ring: outputRing{next: 1, limit: 1024}, metadata: 1}
		s.children[c.id] = c
		s.metadata++
		// Identical terminalAt exercises the deterministic child-ID tie breaker.
		s.appendOutputLocked(c, "stdout", []byte("x"), false)
	}
	visits := 0
	s.outputVictims.visit = func() { visits++ }
	s.terminalVictims.visit = func() { visits++ }
	s.opts.Limits.OutputBytes = s.outputBytes - 1
	s.trimOutputLocked(c)
	if visits >= 200 {
		t.Fatalf("single record eviction visited %d candidates", visits)
	}
	t.Logf("single record eviction: %d comparisons for 200 children", visits)
	visits = 0
	s.opts.Limits.TerminalEntries = 199
	s.evictTerminalLocked()
	if visits >= 200 {
		t.Fatalf("single terminal eviction visited %d candidates", visits)
	}
	t.Logf("single terminal eviction: %d comparisons for 200 children", visits)
	if s.children["child-000"] != nil {
		t.Fatal("terminal tie did not use child ID")
	}
	checkEvictionIndexes(t, s)
}
