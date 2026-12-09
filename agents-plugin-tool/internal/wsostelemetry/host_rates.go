package wsostelemetry

import "time"

const hostMinInterval = 500 * time.Millisecond

// rateClock is driven only by the caller's clock, including retry and warm-up.
type rateClock struct {
	at     time.Time
	seeded bool
}

func (c *rateClock) due(now time.Time) bool {
	return !c.seeded || now.Sub(c.at) >= hostMinInterval
}
func (c *rateClock) seed(now time.Time) { c.at, c.seeded = now, true }

type cpuDelta struct {
	rateClock
	total, busy uint64
	pct         float64
}

func (d *cpuDelta) update(now time.Time, total, busy uint64) float64 {
	if !d.seeded || total < d.total || busy < d.busy {
		d.seed(now)
		d.total, d.busy = total, busy
		return d.pct
	}
	if !d.due(now) {
		return d.pct
	}
	if total > d.total {
		d.pct = 100 * float64(busy-d.busy) / float64(total-d.total)
		if d.pct > 100 {
			d.pct = 100
		}
	}
	d.seed(now)
	d.total, d.busy = total, busy
	return d.pct
}

type diskDelta struct {
	rateClock
	read, write       uint64
	readBps, writeBps float64
	hasRate           bool
}

func (d *diskDelta) update(now time.Time, read, write uint64) (float64, float64, string) {
	if !d.seeded {
		d.seed(now)
		d.read, d.write = read, write
		return 0, 0, DiskWarmingUp
	}
	if read < d.read || write < d.write {
		d.seed(now)
		d.read, d.write = read, write
		return d.readBps, d.writeBps, ""
	}
	if !d.due(now) {
		reason := ""
		if !d.hasRate {
			reason = DiskWarmingUp
		}
		return d.readBps, d.writeBps, reason
	}
	seconds := now.Sub(d.at).Seconds()
	d.readBps = float64(read-d.read) / seconds
	d.writeBps = float64(write-d.write) / seconds
	d.seed(now)
	d.read, d.write = read, write
	d.hasRate = true
	return d.readBps, d.writeBps, ""
}
