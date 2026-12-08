package wsauditstore

import "github.com/kang-sw/devenv/internal/wsaudit"

// detachSegment releases only the ring's reader ref. Snapshots that already
// borrowed it finish with the old handle even after RAW unlink. Archive removes
// retained-source membership exactly like eviction, but does not claim loss.
func (r *ring) detachSegment(seq uint64, archived bool) {
	start := 0
	for n, seg := range r.segs {
		if seg.seq != seq {
			start += seg.events
			continue
		}
		r.segs = append(r.segs[:n], r.segs[n+1:]...)
		r.bytes -= seg.size
		r.led.mu.Lock()
		for _, id := range r.ids[start : start+seg.events] {
			if id != nil {
				delete(r.led.retained, *id)
			}
		}
		r.led.mu.Unlock()
		r.view.Lock()
		r.invalidateView()
		r.events = append(append([]eventIndex(nil), r.events[:start]...), r.events[start+seg.events:]...)
		r.ids = append(append([]*wsaudit.SourceID(nil), r.ids[:start]...), r.ids[start+seg.events:]...)
		// A crash can leave both copies until reconciliation. A hard RAW
		// cap may remove that duplicate first; its frozen copy is not loss.
		archived = archived || historyCovers(r.history, seq)
		if archived {
			r.archived = true
		} else {
			r.cut = true
		}
		rd := r.readers[seq]
		delete(r.readers, seq)
		r.view.Unlock()
		if rd != nil {
			rd.release()
		}
		return
	}
}
