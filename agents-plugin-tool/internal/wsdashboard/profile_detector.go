package wsdashboard

import "time"

const (
	profileStepBytes      = 200 << 20
	profileWindowSamples  = 3
	profileWindowMaxAge   = 30 * time.Second
	profileStepCooldown   = 5 * time.Minute
	profileBaselineDelay  = 5 * time.Minute
	profileBaselinePeriod = 60 * time.Minute
	// A background GC publishes the heap profile as of the GC before it, so
	// memory allocated by the trigger shows only from the second GC on. The
	// count and the profile advance in one stop-the-world, and a profile read
	// flushes a pending cycle itself, so no extra wait is needed.
	profileFollowUpGCCycles = 2
)

// profileReason is why a heap capture was taken; it is part of its file name.
type profileReason string

const (
	profileStep     profileReason = "step"
	profileFollowUp profileReason = "followup"
	profileBaseline profileReason = "baseline"
)

type profileRSSPoint struct {
	TS       int64  `json:"ts_ms"`
	RSSBytes uint64 `json:"rss_bytes"`
}

// profileTick is one stored self-metrics sample as the detector reads it. TS is
// wall-clock Unix ms: the monotonic clock stops while the host sleeps.
type profileTick struct {
	TS       int64
	RSSBytes uint64
	// RSSValid is false for a failed or unsupported RSS read. Such a tick can
	// still serve a follow-up or a baseline.
	RSSValid      bool
	GCCyclesTotal uint64
}

// profileRequest is one capture the detector wants on a tick.
type profileRequest struct {
	Reason profileReason
	// TriggerTS and TriggerGCCycles are the step's; a baseline has none.
	TriggerTS       int64
	TriggerGCCycles uint64
	DroppedTriggers uint64
	// RSSWindow holds the previous valid samples, then the current one when it
	// is valid. RSSDeltaBytes is current minus the previous minimum, and 0 when
	// either is unknown.
	RSSWindow     []profileRSSPoint
	RSSDeltaBytes int64
}

// profileDetector decides which heap captures are due. It is pure: it does no
// I/O, reads no clock and is not synchronized.
type profileDetector struct {
	window     []profileRSSPoint
	stepped    bool
	lastStepTS int64
	dropped    uint64
	followUp   struct {
		armed           bool
		triggerTS       int64
		triggerGCCycles uint64
	}
	baselineDueTS int64
}

func newProfileDetector(startedAt time.Time) *profileDetector {
	return &profileDetector{
		window:        make([]profileRSSPoint, 0, profileWindowSamples),
		baselineDueTS: startedAt.Add(profileBaselineDelay).UnixMilli(),
	}
}

// tick judges one sample and offers the due captures in the order step,
// follow-up, baseline. offer reports whether the writer accepted the capture;
// a refused one is judged or offered again on the next tick.
func (d *profileDetector) tick(t profileTick, offer func(profileRequest) bool) {
	d.pruneWindow(t.TS)

	if d.stepDue(t) {
		if offer(d.request(profileStep, t, t.TS, t.GCCyclesTotal)) {
			d.dropped = 0
			d.stepped, d.lastStepTS = true, t.TS
			d.followUp.armed = true
			d.followUp.triggerTS, d.followUp.triggerGCCycles = t.TS, t.GCCyclesTotal
		} else {
			d.dropped++
		}
	}

	if f := &d.followUp; f.armed && t.GCCyclesTotal >= f.triggerGCCycles+profileFollowUpGCCycles &&
		offer(d.request(profileFollowUp, t, f.triggerTS, f.triggerGCCycles)) {
		d.dropped = 0
		f.armed = false
	}

	if t.TS >= d.baselineDueTS && offer(d.request(profileBaseline, t, 0, 0)) {
		d.dropped = 0
		// The next grid point after now: hours missed in a host sleep must not
		// each write a baseline and flush the kept ones.
		period := profileBaselinePeriod.Milliseconds()
		d.baselineDueTS += ((t.TS-d.baselineDueTS)/period + 1) * period
	}

	if t.RSSValid {
		if len(d.window) == profileWindowSamples {
			d.window = append(d.window[:0], d.window[1:]...)
		}
		d.window = append(d.window, profileRSSPoint{TS: t.TS, RSSBytes: t.RSSBytes})
	}
}

// pruneWindow drops samples a sleep or a clock change made incomparable.
func (d *profileDetector) pruneWindow(now int64) {
	kept := d.window[:0]
	for _, p := range d.window {
		if p.TS <= now && now-p.TS <= profileWindowMaxAge.Milliseconds() {
			kept = append(kept, p)
		}
	}
	d.window = kept
}

func (d *profileDetector) stepDue(t profileTick) bool {
	if !t.RSSValid || len(d.window) == 0 || t.RSSBytes <= d.windowMin()+profileStepBytes {
		return false
	}
	// A clock that moved backwards gives a negative age and ends the cooldown.
	age := t.TS - d.lastStepTS
	return !d.stepped || age < 0 || age >= profileStepCooldown.Milliseconds()
}

// windowMin requires a non-empty window.
func (d *profileDetector) windowMin() uint64 {
	low := d.window[0].RSSBytes
	for _, p := range d.window[1:] {
		low = min(low, p.RSSBytes)
	}
	return low
}

func (d *profileDetector) request(reason profileReason, t profileTick, triggerTS int64, triggerGC uint64) profileRequest {
	req := profileRequest{Reason: reason, TriggerTS: triggerTS, TriggerGCCycles: triggerGC, DroppedTriggers: d.dropped}
	req.RSSWindow = append(make([]profileRSSPoint, 0, len(d.window)+1), d.window...)
	if t.RSSValid {
		if len(d.window) > 0 {
			req.RSSDeltaBytes = int64(t.RSSBytes) - int64(d.windowMin())
		}
		req.RSSWindow = append(req.RSSWindow, profileRSSPoint{TS: t.TS, RSSBytes: t.RSSBytes})
	}
	return req
}
