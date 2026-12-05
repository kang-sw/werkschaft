package wsdashboard

import "testing"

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
