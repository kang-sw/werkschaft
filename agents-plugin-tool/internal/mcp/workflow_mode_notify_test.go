package mcp

import (
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// fakeWorkflowModeRefresher stands in for the daemon runner on the
// backend-source wiring path (the refreshAgentAmbient precedence).
type fakeWorkflowModeRefresher struct{ calls atomic.Int64 }

func (f *fakeWorkflowModeRefresher) BackendRegistrations() map[string]wsagent.BackendRegistration {
	return nil
}

func (f *fakeWorkflowModeRefresher) RefreshWorkflowModes() { f.calls.Add(1) }

// TestWorkflowModeNotifyScalarTuneRefresh pins the config.tune/reset
// notification path: a workflow.mode write re-settles resident leads
// through the runner (refreshAgentAmbient precedent), other keys do
// not.
func TestWorkflowModeNotifyScalarTuneRefresh(t *testing.T) {
	t.Parallel()
	fake := &fakeWorkflowModeRefresher{}
	s := &Server{agentBackendSource: fake}
	s.notifyScalarTune(wsconfig.ItemWorkflowMode, wsconfig.Options{})
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("workflow.mode notify refreshes = %d, want 1", got)
	}
	s.notifyScalarTune("workflow.lang", wsconfig.Options{})
	s.notifyScalarTune("compaction.lead_mode", wsconfig.Options{})
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("unrelated notify refreshes = %d, want still 1", got)
	}
}

// TestWorkflowModeDashboardChangedRefresh pins the dashboard settings
// path: the config backend's Changed callback (invoked by the HTTP
// set/reset/transfer routes) refreshes only for workflow.mode, through
// the WorkflowModeChanged hook cmd wires to the runner.
func TestWorkflowModeDashboardChangedRefresh(t *testing.T) {
	// Not parallel: transferCatalogFixture sets an env override.
	_, opts := transferCatalogFixture(t)
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	backend.WorkflowModeChanged = func() { calls.Add(1) }

	backend.Changed(wsconfig.ItemWorkflowMode)
	if got := calls.Load(); got != 1 {
		t.Fatalf("dashboard workflow.mode Changed refreshes = %d, want 1", got)
	}
	backend.Changed("workflow.lang")
	backend.Changed("compaction.lead_mode")
	if got := calls.Load(); got != 1 {
		t.Fatalf("dashboard unrelated Changed refreshes = %d, want still 1", got)
	}
}
