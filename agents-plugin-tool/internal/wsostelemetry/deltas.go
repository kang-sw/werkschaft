package wsostelemetry

import "time"

type slotObservation struct {
	at                        time.Time
	cpu                       time.Duration
	read, write               uint64
	cpuPct, readBps, writeBps float64
}

// SlotDeltas keeps per-key baselines. It is not internally synchronized;
// callers must hold their own lock across Rates, Retain, and Reset.
type SlotDeltas struct{ slots map[string]slotObservation }

func NewSlotDeltas() *SlotDeltas { return &SlotDeltas{slots: make(map[string]slotObservation)} }

// Rates reports CPU as percent of one logical core; it can exceed 100.
func (d *SlotDeltas) Rates(key string, now time.Time, cpu time.Duration, readBytes, writeBytes uint64) (cpuPct, readBps, writeBps float64) {
	if d.slots == nil {
		d.slots = make(map[string]slotObservation)
	}
	prev, ok := d.slots[key]
	next := slotObservation{at: now, cpu: cpu, read: readBytes, write: writeBytes}
	if !ok || cpu < prev.cpu || readBytes < prev.read || writeBytes < prev.write {
		d.slots[key] = next
		return 0, 0, 0
	}
	wall := now.Sub(prev.at)
	if wall <= 0 {
		return prev.cpuPct, prev.readBps, prev.writeBps
	}
	next.cpuPct = float64(cpu-prev.cpu) / float64(wall) * 100
	next.readBps = float64(readBytes-prev.read) / wall.Seconds()
	next.writeBps = float64(writeBytes-prev.write) / wall.Seconds()
	d.slots[key] = next
	return next.cpuPct, next.readBps, next.writeBps
}

func (d *SlotDeltas) Retain(keys map[string]struct{}) {
	for key := range d.slots {
		if _, ok := keys[key]; !ok {
			delete(d.slots, key)
		}
	}
}
func (d *SlotDeltas) Reset() { clear(d.slots) }
