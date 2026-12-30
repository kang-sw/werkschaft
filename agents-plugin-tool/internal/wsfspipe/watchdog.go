package wsfspipe

import (
	"runtime"
	"runtime/metrics"
	"time"
)

type heapWatchOptions struct {
	readHeap func() uint64
	collect  func()
	now      func() time.Time
	ticks    <-chan time.Time
}

type heapWatchdog struct {
	readHeap           func() uint64
	collect            func()
	baseline           uint64
	lastSample, lastGC time.Time
}

const heapSamplePeriod = 50 * time.Millisecond
const heapGCCooldown = 5 * heapSamplePeriod

func newHeapWatchdog(opts heapWatchOptions, now time.Time) *heapWatchdog {
	read := opts.readHeap
	if read == nil {
		read = pipeHeapObjects
	}
	collect := opts.collect
	if collect == nil {
		collect = runtime.GC
	}
	return &heapWatchdog{readHeap: read, collect: collect, baseline: read(), lastSample: now}
}

func pipeHeapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// sample follows ws/do's bounded GC confirmation and lowered live baseline.
// This is a process-wide growth guard, not an interpreter allocation quota:
// unrelated daemon allocations can cancel an otherwise legitimate pipeline.
// Its sampling interval and GC cooldown also permit transient growth above the
// threshold. No hard per-VM memory or arbitrary Go-callback preemption is implied.
func (w *heapWatchdog) sample(now time.Time, postGC bool) (over, confirm bool) {
	if !postGC && now.Sub(w.lastSample) < heapSamplePeriod {
		return false, false
	}
	w.lastSample = now
	heap := w.readHeap()
	if heap < w.baseline {
		w.baseline = heap
	} else if heap-w.baseline > MaxHeapGrowth {
		if postGC {
			return true, false
		}
		if w.lastGC.IsZero() || now.Sub(w.lastGC) >= heapGCCooldown {
			return false, true
		}
	}
	return false, false
}

func (i *invocation) watch(opts heapWatchOptions, w *heapWatchdog) {
	defer close(i.joined)
	now := opts.now
	if now == nil {
		now = time.Now
	}
	ticks := opts.ticks
	if ticks == nil {
		ticker := time.NewTicker(heapSamplePeriod)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-i.stop:
			return
		case <-i.ctx.Done():
			i.observeCancellation()
			i.closeHandles()
			return
		case stamp, ok := <-ticks:
			if !ok {
				ticks = nil
				continue
			}
			_, confirm := w.sample(stamp, false)
			if confirm {
				// Collection runs outside invocation and callback locks. It
				// cannot be interrupted, just as in ws/do.
				w.collect()
				select {
				case <-i.stop:
					return
				case <-i.ctx.Done():
					i.observeCancellation()
					i.closeHandles()
					return
				default:
				}
				w.lastGC = now()
				if over, _ := w.sample(w.lastGC, true); over {
					i.Fail(reasonHeapLimit)
					i.closeHandles()
					return
				}
			}
		}
	}
}
