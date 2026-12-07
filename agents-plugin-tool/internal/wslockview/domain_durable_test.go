package wslockview

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestRemoteDomainDurableProofSurvivesWakeCacheEviction(t *testing.T) {
	p, _ := fixture(t)
	for _, state := range []string{execjob.RemoteCleanupAcked, execjob.RemoteCleanupNeverStarted} {
		row := execjob.HostedJobRow{State: execjob.HostedExited, LockDomain: state, LockProfile: "builder", LockLane: "build", RemoteCleanupState: state}
		p.SetRemoteCleanupProofs([]execjob.HostedJobRow{row})
		// Populate and overflow the independent, transient 4096-entry proof cache.
		for i := 0; i <= 4096; i++ {
			if err := p.Wake(WakeMeta{Domain: fmt.Sprint(i), Lane: "build", Profile: "other", Event: "released", Remote: []byte(`{"cleanup_acknowledged":true}`)}); err != nil {
				t.Fatal(err)
			}
		}
		if empty, err := p.DomainEmptyProfile("builder", "build", state); !empty || err != nil {
			t.Fatalf("durable proof lost: %v %v", empty, err)
		}
		for _, wrong := range [][2]string{{"other", "build"}, {"builder", "other"}} {
			if empty, err := p.DomainEmptyProfile(wrong[0], wrong[1], state); empty || err == nil {
				t.Fatal("proof matched wrong identity")
			}
		}
		p.SetRemoteCleanupProofs(nil)
		if empty, err := p.DomainEmptyProfile("builder", "build", state); empty || err == nil {
			t.Fatal("proof outlived retained rows")
		}
	}
}

func TestRemoteDomainRejectsUnprovenDurableRows(t *testing.T) {
	p, _ := fixture(t)
	// A controller can acknowledge cleanup while its hosted row is still
	// running. That transient wake must not outrun the terminal store commit.
	if err := p.Wake(WakeMeta{Domain: "remote", Lane: "build", Profile: "builder", Event: "released", Remote: []byte(`{"cleanup_acknowledged":true}`)}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []execjob.HostedJobRow{
		{State: execjob.HostedRunning, RemoteCleanupState: execjob.RemoteCleanupAcked},
		{State: execjob.HostedLost},
		{State: execjob.HostedExited, RemoteCleanupState: "unknown"},
	} {
		row.LockDomain, row.LockProfile, row.LockLane = "remote", "builder", "build"
		p.SetRemoteCleanupProofs([]execjob.HostedJobRow{row})
		if empty, err := p.DomainEmptyProfile("builder", "build", row.LockDomain); empty || err == nil {
			t.Fatalf("unproven row certified despite pending commit: %+v", row)
		}
		row.State, row.RemoteCleanupState = execjob.HostedExited, execjob.RemoteCleanupAcked
		p.SetRemoteCleanupProofs([]execjob.HostedJobRow{row})
		if empty, err := p.DomainEmptyProfile("builder", "build", row.LockDomain); !empty || err != nil {
			t.Fatalf("committed proof not published: %v %v", empty, err)
		}
	}
}
