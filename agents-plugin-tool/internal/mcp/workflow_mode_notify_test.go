package mcp

import (
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// fakeWorkflowModeRefresher stands in for the daemon runner on the
// backend-source wiring path (the refreshAgentAmbient precedence).
type fakeWorkflowModeRefresher struct{ calls, ambient atomic.Int64 }

func (f *fakeWorkflowModeRefresher) BackendRegistrations() map[string]wsagent.BackendRegistration {
	return nil
}

func (f *fakeWorkflowModeRefresher) RefreshWorkflowModes() { f.calls.Add(1) }

func (f *fakeWorkflowModeRefresher) RefreshAmbient() { f.ambient.Add(1) }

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
// set/reset/transfer routes) refreshes for workflow.mode and not for
// unrelated keys, through the WorkflowModeChanged hook cmd wires to the
// runner.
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

// TestWorkflowModeNotifyPosturePropagates: on both write paths a
// workflow.prefer_subagent change refreshes the running leads' ambient and
// their projection, while workflow.lang and workflow.mode keep to one each.
func TestWorkflowModeNotifyPosturePropagates(t *testing.T) {
	// Not parallel: transferCatalogFixture sets an env override.
	_, opts := transferCatalogFixture(t)
	tune := &fakeWorkflowModeRefresher{}
	server := &Server{agentBackendSource: tune}
	dashboard := &fakeWorkflowModeRefresher{}
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), dashboard.RefreshAmbient, nil)
	if err != nil {
		t.Fatal(err)
	}
	backend.WorkflowModeChanged = dashboard.RefreshWorkflowModes
	for _, path := range []struct {
		name   string
		notify func(key string)
		fake   *fakeWorkflowModeRefresher
	}{
		{"config.tune", func(key string) { server.notifyScalarTune(key, opts) }, tune},
		{"dashboard settings", backend.Changed, dashboard},
	} {
		for _, tc := range []struct {
			key            string
			ambient, modes int64
		}{
			{wsconfig.ItemWorkflowPreferSubagent, 1, 1},
			{wsconfig.ItemWorkflowLang, 1, 0},
			{wsconfig.ItemWorkflowMode, 0, 1},
		} {
			path.fake.ambient.Store(0)
			path.fake.calls.Store(0)
			path.notify(tc.key)
			if ambient, modes := path.fake.ambient.Load(), path.fake.calls.Load(); ambient != tc.ambient || modes != tc.modes {
				t.Errorf("%s %s refreshed ambient %d and modes %d times, want %d and %d", path.name, tc.key, ambient, modes, tc.ambient, tc.modes)
			}
		}
	}

	// A daemon without the hooks takes the same change.
	bare, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	bare.Changed(wsconfig.ItemWorkflowPreferSubagent)
}
