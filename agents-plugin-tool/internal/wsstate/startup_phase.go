package wsstate

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// StartupPhase measures wall time and process-wide attempted operations.
// Concurrent work can contribute to these non-exclusive spans.
type StartupPhase struct {
	started, finished time.Time
	before, after     map[string]int64
	iterations        *sync.Map // name -> *atomic.Int64; shared by value copies
}

func BeginStartupPhase() StartupPhase {
	return StartupPhase{started: time.Now(), before: FileIOCounters(), iterations: new(sync.Map)}
}

// Count records iterations shared by all copies of this phase.
func (p StartupPhase) Count(name string, n int64) {
	if p.iterations == nil {
		return
	}
	v, ok := p.iterations.Load(name)
	if !ok {
		v, _ = p.iterations.LoadOrStore(name, new(atomic.Int64))
	}
	v.(*atomic.Int64).Add(n)
}

// Iterations snapshots the shared iteration counters.
func (p StartupPhase) Iterations() map[string]int64 {
	if p.iterations == nil {
		return nil
	}
	out := map[string]int64{}
	p.iterations.Range(func(k, v any) bool { out[k.(string)] = v.(*atomic.Int64).Load(); return true })
	return out
}

// SiteDeltas snapshots non-zero source-site file operation deltas.
func (p StartupPhase) SiteDeltas() map[string]int64 {
	if p.after == nil {
		p = p.Finish()
	}
	out := map[string]int64{}
	for k, v := range p.after {
		if strings.HasPrefix(k, "file_io_site:") {
			if delta := v - p.before[k]; delta != 0 {
				out[k] = delta
			}
		}
	}
	return out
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
	iterations := p.Iterations()
	names := make([]string, 0, len(iterations))
	for name := range iterations {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&b, " iter_%s=%d", name, iterations[name])
	}
	sites := p.SiteDeltas()
	names = names[:0]
	for name := range sites {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if sites[names[i]] != sites[names[j]] {
			return sites[names[i]] > sites[names[j]]
		}
		return names[i] < names[j]
	})
	for _, name := range names[:min(32, len(names))] {
		fmt.Fprintf(&b, " site[%s]=%d", strings.TrimPrefix(name, "file_io_site:"), sites[name])
	}
	if len(names) > 32 {
		fmt.Fprintf(&b, " sites_omitted=%d", len(names)-32)
	}
	fmt.Fprintln(w, b.String())
}
