package wsdashboard

import (
	"net/http/httptest"
	"testing"
)

// CompleteAccountUsageProbeForTest lets the external pool integration test join
// a popover probe without importing wsagent into this package (it imports us).
// The WaitGroup joins the actual probe notification, including early returns.
func CompleteAccountUsageProbeForTest(t *testing.T, d *Daemon) (revisionDelta int64, status string, groups int) {
	t.Helper()
	before := d.accountRev.Load()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/rail/usage?refresh=1", nil)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	d.handlePlanUsage(w, r)
	if w.Code != 200 {
		t.Fatalf("usage refresh HTTP %d: %s", w.Code, w.Body.String())
	}
	d.planUsage.probes.Wait()
	d.planUsage.mu.Lock()
	defer d.planUsage.mu.Unlock()
	return d.accountRev.Load() - before, d.planUsage.agyStatus, len(d.planUsage.agyGroups)
}
