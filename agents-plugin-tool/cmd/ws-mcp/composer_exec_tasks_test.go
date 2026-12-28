package main

import (
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestTaskComposerExecRunningRows(t *testing.T) {
	rows := []execjob.HostedJobRow{
		{ID: "exec_b", Owner: "worker", State: execjob.HostedRunning, HolderID: "holder-b", LockDomain: "domain-b"},
		{ID: "exec_done", Owner: "lead", State: execjob.HostedExited, StartedAt: 1, EndedAt: 2},
		{ID: "exec_a", Owner: "lead", State: execjob.HostedRunning, HolderID: "holder-a"},
	}
	h, err := execjob.NewHosted(execjob.HostedOptions{Store: &composerChangesRows{rows: rows}, Holders: composerChangesHolders{}, Sessions: composerChangesSessions{}, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	// The dashboard finds the method on the value it is given.
	var service any = composerExec{hosted: h}
	source, ok := service.(interface {
		RunningRows() []execjob.HostedJobRow
	})
	if !ok {
		t.Fatal("composerExec does not expose running rows")
	}
	got := source.RunningRows()
	if len(got) != 2 || got[0].ID != "exec_a" || got[1].ID != "exec_b" || got[1].Owner != "worker" || got[1].LockDomain != "domain-b" {
		t.Fatalf("running rows = %+v", got)
	}
	if got := (composerExec{}).RunningRows(); len(got) != 0 {
		t.Fatalf("no hosted jobs: %+v", got)
	}
}
