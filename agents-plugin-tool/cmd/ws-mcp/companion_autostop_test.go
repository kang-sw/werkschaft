package main

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (f *companionFixture) setCompanionLevel(t *testing.T, level string) {
	t.Helper()
	cfg := *f.configSource.Load()
	cfg.Level = level
	f.configSource.Store(&cfg)
	// Hosted config notifications refresh the in-memory snapshot synchronously.
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !f.daemon.NotifyCompanionConfigChange(f.dir, path) {
		t.Fatal("companion config notification not handled")
	}
}

func companionStartProcess(t *testing.T, f *companionFixture, id string) {
	t.Helper()
	if _, err := f.agents.Send(id, "wake"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "companion process starts", func() (bool, string) {
		st, err := f.agents.Get(id)
		return err == nil && st.Process, fmt.Sprintf("state=%+v err=%v", st, err)
	})
}

// Stop may append a final turn row; every existing chat row must keep its
// identity and contents regardless of those legitimate lifecycle appends.
func assertCompanionHistoryRetained(t *testing.T, before, after []wslive.RingRecord) {
	t.Helper()
	rows := map[string]wslive.RingRecord{}
	for _, row := range after {
		rows[row.Name] = row
	}
	for _, row := range before {
		got, ok := rows[row.Name]
		if !ok || got.Kind != row.Kind || got.Text != row.Text {
			t.Fatalf("history row %q lost or changed: before=%+v after=%+v", row.Name, row, got)
		}
	}
}

func TestCompanionDisabledStopsBrainAndPreservesHistory(t *testing.T) {
	for _, level := range []string{wsdashboard.CompanionLevelMessenger, wsdashboard.CompanionLevelAvatar} {
		t.Run(level, func(t *testing.T) {
			f := newCompanionFixtureWithConfig(t, wsdashboard.CompanionConfig{Level: level})
			f.daemon.SetCompanionLevelOff(f.rt.OnCompanionDisabled)
			a, err := f.rt.EnsureBrainSession(f.daemon)
			if err != nil {
				t.Fatal(err)
			}
			companionStartProcess(t, f, a.ReplyID)
			brainChat(t, f, a.ReplyID, "retained", 2)
			before := brainRecords(t, f, a.ReplyID)
			f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
			f.rt.wg.Wait()
			st, err := f.agents.Get(a.ReplyID)
			if err != nil || st.Process || !f.agents.IsConversationOpen(a.ReplyID) {
				t.Fatalf("disabled Brain: %+v %v", st, err)
			}
			assertCompanionHistoryRetained(t, before, brainRecords(t, f, a.ReplyID))
			f.setCompanionLevel(t, level)
			b, err := f.rt.EnsureBrainSession(f.daemon)
			if err != nil || b.ReplyID != a.ReplyID {
				t.Fatalf("re-enable: %+v %v", b, err)
			}
			companionStartProcess(t, f, b.ReplyID)
		})
	}
}

func TestCompanionDisabledRapidReenableKeepsBrain(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	f.daemon.SetCompanionLevelOff(f.rt.OnCompanionDisabled)
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	companionStartProcess(t, f, a.ReplyID)
	// Hold the handler's serialization boundary until the newer config is
	// published; join the dispatched task before the negative assertion.
	f.rt.workLaunchMu.Lock()
	func() {
		defer f.rt.workLaunchMu.Unlock()
		f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
		f.setCompanionLevel(t, wsdashboard.CompanionLevelMessenger)
	}()
	f.rt.wg.Wait()
	st, err := f.agents.Get(a.ReplyID)
	if err != nil || !st.Process {
		t.Fatalf("rapid toggle stopped Brain: %+v %v", st, err)
	}
}

func TestCompanionStartDisabledStopsSurvivingBrains(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	companionStartProcess(t, f, a.ReplyID)
	brainChat(t, f, a.ReplyID, "survivor", 2)
	before := brainRecords(t, f, a.ReplyID)
	f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
	// A fresh runtime has no current ID and must discover survivors itself.
	rt := newCompanionRuntime(f.dir, f.root, f.agents, func() *wsdashboard.Daemon { return f.daemon }, nil)
	t.Cleanup(rt.Close)
	rt.Start()
	rt.wg.Wait()
	st, err := f.agents.Get(a.ReplyID)
	if err != nil || st.Process || !f.agents.IsConversationOpen(a.ReplyID) {
		t.Fatalf("disabled startup: %+v %v", st, err)
	}
	if _, launches := rt.launchCounts(); launches != 0 {
		t.Fatalf("disabled startup launched %d brains", launches)
	}
	assertCompanionHistoryRetained(t, before, brainRecords(t, f, a.ReplyID))
	if sessions := f.agents.CompanionSessions(mcp.CompanionRoleWork); len(sessions) != 1 || sessions[0].ReplyID != a.ReplyID {
		t.Fatalf("startup replaced survivor: %+v", sessions)
	}
}

func TestCompanionStopStudioSessionPreservesHistory(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	root := t.TempDir()
	s, err := f.rt.StudioSession("pack", root)
	if err != nil {
		t.Fatal(err)
	}
	companionStartProcess(t, f, s.ReplyID)
	brainChat(t, f, s.ReplyID, "studio", 2)
	before := brainRecords(t, f, s.ReplyID)
	f.rt.StopStudioSession(s.ReplyID)
	f.rt.wg.Wait()
	st, err := f.agents.Get(s.ReplyID)
	if err != nil || st.Process || !f.agents.IsConversationOpen(s.ReplyID) {
		t.Fatalf("Studio stop: %+v %v", st, err)
	}
	assertCompanionHistoryRetained(t, before, brainRecords(t, f, s.ReplyID))
	again, err := f.rt.StudioSession("pack", root)
	if err != nil || again.ReplyID != s.ReplyID {
		t.Fatalf("Studio reopen: %+v %v", again, err)
	}
	companionStartProcess(t, f, again.ReplyID)
	f.rt.Close()
	f.rt.StopStudioSession(s.ReplyID)
	st, err = f.agents.Get(s.ReplyID)
	if err != nil || !st.Process {
		t.Fatalf("closed runtime dispatched stop: %+v %v", st, err)
	}
}
