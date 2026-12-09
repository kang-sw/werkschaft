package wslock

import "time"

// Usage unavailability reasons reported in UsageReading.Unavailable.
const (
	UsageAccessDenied = "access_denied"
	UsageNoHandle     = "no_handle"
	UsageJobBreakaway = "job_breakaway"
	UsageUnsupported  = "unsupported_os"
)

// UsageReading is one attempt's live resource counters, read only from the
// domain handle its Lock already holds. CPU, ReadBytes, and WriteBytes are
// cumulative (callers take deltas and re-baseline when a counter decreases);
// MemBytes is the instantaneous summed working set (Windows) or resident set
// (Linux) over the attempt's live processes. Breakaway marks partial metrics
// because helpers may escape job accounting. Unavailable explains a reading
// with no usable counters.
type UsageReading struct {
	Attempt     string
	CPU         time.Duration
	ReadBytes   uint64
	WriteBytes  uint64
	MemBytes    uint64
	Procs       int
	Breakaway   bool
	Unavailable string
}
