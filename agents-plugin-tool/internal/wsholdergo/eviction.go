package wsholdergo

import "container/heap"

// childHeap keeps exactly one entry per eligible child. Indexed Fix/Remove
// avoids stale entries retaining children or growing with output volume.
// All access, including changes to ordering keys, holds Service.mu.
type childHeap struct {
	items     []*child
	positions map[*child]int
	terminal  bool
	visit     func() // test-only comparison counter; nil in production
}

func (h *childHeap) Len() int { return len(h.items) }
func (h *childHeap) Less(i, j int) bool {
	if h.visit != nil {
		h.visit()
	}
	a, b := h.items[i], h.items[j]
	if h.terminal {
		if a.acked != b.acked {
			return a.acked
		}
		if a.terminalAt != b.terminalAt {
			return a.terminalAt < b.terminalAt
		}
		return a.id < b.id
	}
	return outputBefore(a, b)
}
func (h *childHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.positions[h.items[i]], h.positions[h.items[j]] = i, j
}
func (h *childHeap) Push(v any) {
	c := v.(*child)
	h.positions[c] = len(h.items)
	h.items = append(h.items, c)
}
func (h *childHeap) Pop() any {
	i := len(h.items) - 1
	c := h.items[i]
	h.items[i] = nil
	h.items = h.items[:i]
	delete(h.positions, c)
	return c
}
func (h *childHeap) first() *child {
	if len(h.items) == 0 {
		return nil
	}
	return h.items[0]
}
func (h *childHeap) update(c *child, eligible bool) {
	i, present := h.positions[c]
	if present {
		if eligible {
			heap.Fix(h, i)
		} else {
			heap.Remove(h, i)
		}
	} else if eligible {
		if h.positions == nil {
			h.positions = make(map[*child]int)
		}
		heap.Push(h, c)
	}
}

func (s *Service) updateEvictionLocked(c *child) {
	exited := c.state == "exited"
	if exited != c.evictionExited {
		if exited {
			s.exited++
		} else {
			s.exited--
		}
		c.evictionExited = exited
	}
	s.outputVictims.update(c, len(c.ring.records) != 0)
	s.terminalVictims.update(c, exited && (!holderKind(s.endpoint.Kind).isPTY() || c.acked))
}

// removeChildLocked also handles reservation expiry (which has no candidates).
// Callers retain ownership of metadata/output/unconsumed accounting.
func (s *Service) removeChildLocked(c *child) {
	s.outputVictims.update(c, false)
	s.terminalVictims.update(c, false)
	if c.evictionExited {
		s.exited--
		c.evictionExited = false
	}
	delete(s.children, c.id)
}
