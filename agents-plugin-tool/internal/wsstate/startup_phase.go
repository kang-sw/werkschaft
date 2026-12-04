package wsstate

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// StartupPhase measures wall time and process-wide attempted operations.
// Concurrent work can contribute to these non-exclusive spans.
type StartupPhase struct {
	started, finished time.Time
	before, after     map[string]int64
}

func BeginStartupPhase() StartupPhase {
	return StartupPhase{started: time.Now(), before: FileIOCounters()}
}

// Finish retains a measurement for logging later under the singleton lock.
func (p StartupPhase) Finish() StartupPhase {
	p.finished = time.Now()
	p.after = FileIOCounters()
	return p
}

// Log snapshots counters before formatting without holding store locks.
func (p StartupPhase) Log(w io.Writer, component, phase string) {
	if p.after == nil {
		p = p.Finish()
	}
	keys := []string{"file_io_total", "file_io_stat", "file_io_lstat", "file_io_read_dir", "file_io_open", "file_io_open_file", "file_io_create_temp", "file_io_read_file", "file_io_atomic_replace"}
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	var extra []string
	for k := range p.after {
		if strings.HasPrefix(k, "file_io_") && !strings.HasPrefix(k, "file_io_site:") && !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)
	var b strings.Builder
	fmt.Fprintf(&b, "%s: startup phase=%s ms=%d", component, phase, p.finished.Sub(p.started).Milliseconds())
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%d", k, max(int64(0), p.after[k]-p.before[k]))
	}
	fmt.Fprintln(w, b.String())
}
