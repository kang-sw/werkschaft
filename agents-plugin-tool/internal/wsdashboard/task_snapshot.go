package wsdashboard

import (
	"net/http"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// TaskSnapshotPath is the task manager's read-only view of this machine. It
// lists every local process, so it needs a login on this machine: non-local
// viewers receive 403, and a screenshot render cookie is not enough.
const TaskSnapshotPath = "/api/tasks/snapshot"

// handleTaskSnapshot answers with a wstasks.Snapshot. processes=0 leaves out
// the process fields and history=1 adds the last minute of host samples. The
// two are independent.
func (d *Daemon) handleTaskSnapshot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !localViewer(r) {
		lockError(w, http.StatusForbidden, "forbidden", "")
		return
	}
	// The same status codes as handleLockMetrics.
	if r.Method != http.MethodGet || crossSiteFetch(r) || r.Header.Get("Origin") != "" && !sameOrigin(r) {
		w.Header().Set("Allow", http.MethodGet)
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	// The access guard also admits screenshot renders.
	if !d.localhostAuthenticated(r) {
		loginRequired(w)
		return
	}
	processes, ok := taskFlag(r, "processes", true)
	if !ok {
		lockError(w, http.StatusBadRequest, "bad_processes", "")
		return
	}
	history, ok := taskFlag(r, "history", false)
	if !ok {
		lockError(w, http.StatusBadRequest, "bad_history", "")
		return
	}
	var ring *wsostelemetry.Ring
	if history {
		ring = d.localHostRing()
	}
	snapshot, err := d.tasks.Snapshot(processes, history, ring, d.taskAttribution)
	if err != nil {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

// taskFlag reads a query flag that is 0 or 1. An absent or empty one is def.
func taskFlag(r *http.Request, name string, def bool) (value, ok bool) {
	switch r.URL.Query().Get(name) {
	case "":
		return def, true
	case "0":
		return false, true
	case "1":
		return true, true
	}
	return false, false
}

// localHostRing returns the ring that the lock metrics loop fills. It does not
// go through a metrics request, which would wake the modal and remote work.
func (d *Daemon) localHostRing() *wsostelemetry.Ring {
	m := d.lockMetrics
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[lockMetricsLocalHost].ring
}
