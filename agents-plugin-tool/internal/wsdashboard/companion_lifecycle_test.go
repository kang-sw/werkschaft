package wsdashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestClearCompanionBrainReplyIDIf(t *testing.T) {
	var absent *Daemon
	if absent.ClearCompanionBrainReplyIDIf("old") {
		t.Fatal("nil daemon cleared")
	}
	d := &Daemon{}
	d.SetCompanionBrainReplyID("old")
	d.director.mu.Lock()
	d.director.brainPending = &companionBrainPending{sessionID: "old"}
	d.director.mu.Unlock()
	d.companionBrainUnread.mu.Lock()
	d.companionBrainUnread.unread = 3
	d.companionBrainUnread.mu.Unlock()
	if d.ClearCompanionBrainReplyIDIf("") || d.ClearCompanionBrainReplyIDIf("other") {
		t.Fatal("nonmatching clear succeeded")
	}
	if !d.ClearCompanionBrainReplyIDIf("old") || d.CompanionBrainReplyID() != "" {
		t.Fatal("matching clear failed")
	}
	d.director.mu.Lock()
	watchID, pending := d.director.brainWatch.sessionID, d.director.brainPending != nil
	d.director.mu.Unlock()
	_, unread := unreadPayload(t, &d.companionBrainUnread)
	if watchID != "" || pending || unread.ReplyID != "" || unread.Unread != 0 {
		t.Fatalf("clear left director=%q pending=%v unread=%+v", watchID, pending, unread)
	}
	d.SetCompanionBrainReplyID("new")
	if d.ClearCompanionBrainReplyIDIf("old") || d.CompanionBrainReplyID() != "new" {
		t.Fatal("late close cleared replacement")
	}
	d.director.mu.Lock()
	watchID = d.director.brainWatch.sessionID
	d.director.mu.Unlock()
	_, unread = unreadPayload(t, &d.companionBrainUnread)
	if watchID != "new" || unread.ReplyID != "new" {
		t.Fatalf("late close reset replacement state: %q %+v", watchID, unread)
	}
}

func TestClearCompanionBrainReplyIDIfSerializesReplacement(t *testing.T) {
	t.Run("clear_then_concurrent_set", func(t *testing.T) {
		d := &Daemon{}
		d.SetCompanionBrainReplyID("old")
		d.director.mu.Lock()
		d.director.brainPending = &companionBrainPending{sessionID: "old"}
		d.director.mu.Unlock()
		d.companionBrainUnread.mu.Lock()
		d.companionBrainUnread.unread = 2
		d.companionBrainUnread.mu.Unlock()

		clearPaused := make(chan struct{})
		releaseClear := make(chan struct{})
		lockHeld := make(chan bool, 1)
		d.companionBrainReplyAfterStore = func(next string) {
			if next != "" {
				return
			}
			held := !d.companionBrainReplyMu.TryLock()
			if !held {
				d.companionBrainReplyMu.Unlock()
			}
			lockHeld <- held
			close(clearPaused)
			<-releaseClear
		}

		cleared := make(chan bool, 1)
		go func() { cleared <- d.ClearCompanionBrainReplyIDIf("old") }()
		<-clearPaused
		if !<-lockHeld {
			t.Fatal("ClearCompanionBrainReplyIDIf ran reset side effects without companionBrainReplyMu")
		}
		if got := d.CompanionBrainReplyID(); got != "" {
			t.Fatalf("lock-free CompanionBrainReplyID during clear = %q, want empty", got)
		}

		setDone := make(chan struct{})
		go func() {
			d.SetCompanionBrainReplyID("new")
			close(setDone)
		}()
		select {
		case <-setDone:
			t.Fatal("SetCompanionBrainReplyID bypassed active ClearCompanionBrainReplyIDIf")
		default:
		}

		close(releaseClear)
		if !<-cleared {
			t.Fatal("matching clear returned false")
		}
		<-setDone

		if got := d.CompanionBrainReplyID(); got != "new" {
			t.Fatalf("CompanionBrainReplyID = %q, want new", got)
		}
		d.director.mu.Lock()
		watchID, pending := d.director.brainWatch.sessionID, d.director.brainPending != nil
		d.director.mu.Unlock()
		_, unread := unreadPayload(t, &d.companionBrainUnread)
		if watchID != "new" || pending || unread.ReplyID != "new" || unread.Unread != 0 {
			t.Fatalf("interleaved clear clobbered replacement: director=%q pending=%v unread=%+v", watchID, pending, unread)
		}
	})

	t.Run("set_then_concurrent_clear", func(t *testing.T) {
		d := &Daemon{}
		d.SetCompanionBrainReplyID("old")

		setPaused := make(chan struct{})
		releaseSet := make(chan struct{})
		lockHeld := make(chan bool, 1)
		d.companionBrainReplyAfterStore = func(next string) {
			if next != "new" {
				return
			}
			held := !d.companionBrainReplyMu.TryLock()
			if !held {
				d.companionBrainReplyMu.Unlock()
			}
			lockHeld <- held
			close(setPaused)
			<-releaseSet
		}

		setDone := make(chan struct{})
		go func() {
			d.SetCompanionBrainReplyID("new")
			close(setDone)
		}()
		<-setPaused
		if !<-lockHeld {
			t.Fatal("SetCompanionBrainReplyID ran reset side effects without companionBrainReplyMu")
		}
		if got := d.CompanionBrainReplyID(); got != "new" {
			t.Fatalf("lock-free CompanionBrainReplyID during set = %q, want new", got)
		}

		cleared := make(chan bool, 1)
		go func() { cleared <- d.ClearCompanionBrainReplyIDIf("old") }()
		select {
		case got := <-cleared:
			t.Fatalf("ClearCompanionBrainReplyIDIf bypassed active SetCompanionBrainReplyID with %v", got)
		default:
		}

		close(releaseSet)
		<-setDone
		if <-cleared {
			t.Fatal("stale clear succeeded after replacement set")
		}
		if got := d.CompanionBrainReplyID(); got != "new" {
			t.Fatalf("CompanionBrainReplyID = %q, want new", got)
		}
		d.director.mu.Lock()
		watchID := d.director.brainWatch.sessionID
		d.director.mu.Unlock()
		_, unread := unreadPayload(t, &d.companionBrainUnread)
		if watchID != "new" || unread.ReplyID != "new" {
			t.Fatalf("replacement state diverged: director=%q unread=%+v", watchID, unread)
		}
	})

	t.Run("concurrent_race_consistency", func(t *testing.T) {
		d := &Daemon{}
		var wg sync.WaitGroup
		const iterations = 40
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := range iterations {
				d.SetCompanionBrainReplyID(fmt.Sprintf("brain-%d", i))
			}
		}()
		go func() {
			defer wg.Done()
			for i := range iterations {
				d.ClearCompanionBrainReplyIDIf(fmt.Sprintf("brain-%d", i))
			}
		}()
		go func() {
			defer wg.Done()
			for range iterations * 2 {
				_ = d.CompanionBrainReplyID()
			}
		}()
		wg.Wait()

		want := d.CompanionBrainReplyID()
		d.director.mu.Lock()
		watchID := d.director.brainWatch.sessionID
		d.director.mu.Unlock()
		_, unread := unreadPayload(t, &d.companionBrainUnread)
		if watchID != want || unread.ReplyID != want {
			t.Fatalf("final state diverged: replyID=%q director=%q unread=%q", want, watchID, unread.ReplyID)
		}
	})
}

func TestRefreshCompanionLevelOff(t *testing.T) {
	for _, active := range []string{CompanionLevelMessenger, CompanionLevelAvatar} {
		t.Run(active, func(t *testing.T) {
			cfg := CompanionConfig{Level: CompanionLevelOff}
			d := &Daemon{config: &ConfigBackend{LoadCompanion: func() (CompanionConfig, error) { return cfg, nil }}}
			off, persona := 0, 0
			d.SetCompanionLevelOff(func() {
				// Hooks can inspect the newly published config with reloadMu free.
				if !d.companion.reloadMu.TryLock() {
					t.Fatal("level-off hook ran under reloadMu")
				}
				d.companion.reloadMu.Unlock()
				if d.CompanionConfig().MessengerActive() {
					t.Fatal("level-off hook saw active config")
				}
				off++
			})
			d.SetCompanionPersonaChanged(func() { persona++ })
			refresh := func() {
				t.Helper()
				if err := d.refreshCompanion(); err != nil {
					t.Fatal(err)
				}
			}
			refresh()
			if off != 0 {
				t.Fatal("initial off load fired hook")
			}
			cfg.Level = active
			refresh()
			cfg.Level, cfg.Lang = CompanionLevelOff, "ko"
			refresh()
			cfg.Lang = "en"
			refresh()
			refresh()
			if off != 1 || persona != 0 {
				t.Fatalf("off=%d persona=%d; want 1,0", off, persona)
			}
			cfg.Level, cfg.Lang = active, "ja"
			refresh()
			if off != 1 || persona != 1 {
				t.Fatalf("active persona update: off=%d persona=%d", off, persona)
			}
			d.SetCompanionLevelOff(nil)
			cfg.Level = CompanionLevelOff
			refresh()
			if off != 1 {
				t.Fatal("removed hook fired")
			}
		})
	}
}

func TestCompanionStudioAgentRouteCapability(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		shell, err := renderShellPage(shellPageData{Lang: "en", Agents: enabled}, nil)
		if err != nil {
			t.Fatal(err)
		}
		attr := `data-agents="0"`
		json := `"agents":false`
		if enabled {
			attr = `data-agents="1"`
			json = `"agents":true`
		}
		if !strings.Contains(shell, attr) {
			t.Fatalf("shell missing %s", attr)
		}
		studio, _, err := renderCompanionRigStudioPage(companionRigStudioBoot{Lang: "en", Agents: enabled})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(studio, json) {
			t.Fatalf("studio missing %s", json)
		}
	}
}

// Only presence is consulted by these rendering paths.
type lifecycleAgentRoutes struct{ AgentHost }

func TestCompanionStudioDaemonAgentRouteCapability(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		d := authFixture(t)
		if enabled {
			d.agents = lifecycleAgentRoutes{}
		}
		attr, json := `data-agents="0"`, `"agents":false`
		if enabled {
			attr, json = `data-agents="1"`, `"agents":true`
		}
		req := authRequest(http.MethodGet, "/", "")
		shell := httptest.NewRecorder()
		d.serveShellStatus(shell, req, nil, "/?frame=1", http.StatusOK)
		if shell.Code != http.StatusOK || !strings.Contains(shell.Body.String(), attr) {
			t.Fatalf("shell enabled=%v status=%d missing %s", enabled, shell.Code, attr)
		}
		studio := httptest.NewRecorder()
		d.handleCompanionRigStudio(studio, req)
		if studio.Code != http.StatusOK || !strings.Contains(studio.Body.String(), json) {
			t.Fatalf("studio enabled=%v status=%d missing %s", enabled, studio.Code, json)
		}
	}
}
