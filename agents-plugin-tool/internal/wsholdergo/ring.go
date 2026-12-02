package wsholdergo

// ringRecord bytes include a fixed allowance for retained event metadata; even
// an empty line consumes capacity. Exit status is stored independently.
type ringRecord struct {
	event   Event
	ordinal uint64
	bytes   int64
}
type outputRing struct {
	records  []ringRecord
	bytes    int64
	limit    int64
	next     uint64
	terminal *Event
}

func (r *outputRing) first() uint64 {
	if len(r.records) > 0 {
		return r.records[0].event.Seq
	}
	if r.terminal != nil {
		return r.terminal.Seq
	}
	return r.next
}
func (r *outputRing) drop() int64 {
	if len(r.records) == 0 {
		return 0
	}
	n := r.records[0].bytes
	r.records[0] = ringRecord{}
	r.records = r.records[1:]
	if len(r.records) == 0 {
		r.records = nil
	}
	r.bytes -= n
	return n
}
func (r *outputRing) at(seq uint64) (Event, bool) {
	if r.terminal != nil && r.terminal.Seq == seq {
		return *r.terminal, true
	}
	// Output sequences are contiguous; eviction only removes a prefix.
	if len(r.records) > 0 {
		i := seq - r.records[0].event.Seq
		if seq >= r.records[0].event.Seq && i < uint64(len(r.records)) {
			return r.records[i].event, true
		}
	}
	return Event{}, false
}

// trimOutputLocked prioritizes terminal rings (acked first, least recently
// attached first), then the oldest live output. It never removes terminal
// status or stops children. Both caps are measured in retained memory bytes.
func (s *Service) trimOutputLocked(c *child) {
	for c.ring.bytes > c.ring.limit {
		s.outputBytes -= c.ring.drop()
	}
	for s.outputBytes > s.opts.Limits.OutputBytes {
		var victim *child
		for _, v := range s.children {
			if len(v.ring.records) == 0 {
				continue
			}
			if victim == nil || outputBefore(v, victim) {
				victim = v
			}
		}
		if victim == nil {
			break
		}
		s.outputBytes -= victim.ring.drop()
	}
}
func outputBefore(a, b *child) bool {
	at, bt := a.state == "exited", b.state == "exited"
	if at != bt {
		return at
	}
	if at {
		if a.acked != b.acked {
			return a.acked
		}
		if a.attachedAt != b.attachedAt {
			return a.attachedAt < b.attachedAt
		}
	}
	return a.ring.records[0].ordinal < b.ring.records[0].ordinal
}
