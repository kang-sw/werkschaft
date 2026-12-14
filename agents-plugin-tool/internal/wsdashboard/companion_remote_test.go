package wsdashboard

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
)

func companionRemoteFixture(t *testing.T) (*remoteRouteFixture, *remoteDirectoryAgentHost, *CompanionConfig) {
	t.Helper()
	return companionRemoteFixtureWithClosed(t, nil)
}

func companionRemoteFixtureWithClosed(t *testing.T, closed map[string]string) (*remoteRouteFixture, *remoteDirectoryAgentHost, *CompanionConfig) {
	t.Helper()
	d := authFixture(t)
	d.stop = make(chan struct{})
	d.index = NewIndex(IndexOptions{Dir: d.dir, Source: newFakeSource()})
	d.snapshots = &SnapshotCache{}
	t.Cleanup(func() { close(d.stop) })
	host := &remoteDirectoryAgentHost{stubWhiteboardAgentHost: &stubWhiteboardAgentHost{}, records: map[string]AgentRecordSnapshot{}}
	for _, tc := range []struct{ id, role string }{{"brain", "companion-work"}, {"prior", "companion-work"}, {"next", "companion-work"}, {"body", "companion-body"}, {"studio", "rig-studio"}, {"unlisted", ""}} {
		host.records[tc.id] = AgentRecordSnapshot{ReplyID: tc.id, Lead: true, CompanionRole: tc.role, ClosedAt: closed[tc.id]}
	}
	d.agents = host
	cfg := &CompanionConfig{Level: CompanionLevelMessenger}
	d.config = &ConfigBackend{LoadCompanion: func() (CompanionConfig, error) { return *cfg, nil }}
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	f := remoteFixture(t, d, nil)
	f.d.SetCompanionRemoteBindings(f.mail)
	return f, host, cfg
}

func putRemoteBrain(f *remoteRouteFixture, host *remoteDirectoryAgentHost, id, role string) {
	s := remoteTestSession(id, f.d.dir)
	s.Hosted = true
	s.Unlisted = true
	remotePutSession(f.d, s)

}

func TestCompanionRemoteDirectoryOnlyActiveBrain(t *testing.T) {
	f, h, cfg := companionRemoteFixture(t)
	for _, tc := range []struct{ id, role string }{
		{"brain", "companion-work"}, {"prior", "companion-work"}, {"body", "companion-body"}, {"studio", "rig-studio"}, {"unlisted", ""},
	} {
		putRemoteBrain(f, h, tc.id, tc.role)
	}
	// Deny Studio/body even if another writer makes their registration listed.
	for _, id := range []string{"body", "studio"} {
		s, _ := f.d.index.Session(id)
		s.Unlisted = false
		remotePutSession(f.d, s)
	}
	f.d.SetCompanionBrainReplyID("brain")
	for _, level := range []string{CompanionLevelMessenger, CompanionLevelOff, CompanionLevelAvatar} {
		cfg.Level = level
		if err := f.d.refreshCompanion(); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"brain", "prior", "body", "studio", "unlisted"} {
			_, ok := f.d.RemoteSessionDirectory(nil).GetSession(id)
			want := id == "brain" && level != CompanionLevelOff
			if ok != want {
				t.Fatalf("%s level=%s eligible=%v", id, level, ok)
			}
		}
	}
	for _, mutate := range []func(*Session){
		func(s *Session) { s.Hidden = true },
		func(s *Session) { s.Lifecycle = SessionArchived },
		func(s *Session) { s.Lifecycle = SessionPendingDeletion },
		func(s *Session) { s.ParentReplyID = "parent" },
	} {
		s := remoteTestSession("brain", f.d.dir)
		s.Hosted = true
		s.Unlisted = true
		mutate(&s)
		remotePutSession(f.d, s)
		if (remoteSessionDirectory{d: f.d}).eligible(s) {
			t.Fatalf("unsafe Brain listed: %+v", s)
		}
	}
	// Ended/pending-deletion listed sessions stay out of the directory while
	// remaining admissible so remote mail classifies them as SessionStopped.
	endedListed := remoteTestSession("listed-ended", f.d.dir)
	endedListed.EndedAt = "2026-12-05T09:00:00Z"
	endedListed.Live = false
	endedListed.Lifecycle = SessionPendingDeletion
	if (remoteSessionDirectory{d: f.d}).eligible(endedListed) {
		t.Fatal("ended listed session remained in directory")
	}
	if !f.d.RemoteSessionAdmissionAllowed(endedListed) {
		t.Fatal("ended listed session blocked before Stopped classification")
	}
	// Identity/visibility denials still beat pending-deletion.
	for _, denied := range []Session{
		{Registration: Registration{ReplyID: "studio", EndedAt: "2026-12-05T09:00:00Z"}, Lifecycle: SessionPendingDeletion},
		{Registration: Registration{ReplyID: "body", EndedAt: "2026-12-05T09:00:00Z"}, Lifecycle: SessionPendingDeletion},
		{Registration: Registration{ReplyID: "prior", Unlisted: true, EndedAt: "2026-12-05T09:00:00Z"}, Lifecycle: SessionPendingDeletion},
		{Registration: Registration{ReplyID: "unlisted", Unlisted: true, EndedAt: "2026-12-05T09:00:00Z"}, Lifecycle: SessionPendingDeletion},
		{Registration: Registration{ReplyID: "child", ParentReplyID: "parent", EndedAt: "2026-12-05T09:00:00Z"}, Lifecycle: SessionPendingDeletion},
		{Registration: Registration{ReplyID: "archived"}, Hidden: true, Lifecycle: SessionArchived},
	} {
		if f.d.RemoteSessionAdmissionAllowed(denied) {
			t.Fatalf("ineligible session allowed: %+v", denied)
		}
	}
}

func TestCompanionRemoteBindingAndDirectoryTransitions(t *testing.T) {
	f, h, cfg := companionRemoteFixture(t)
	putRemoteBrain(f, h, "brain", "companion-work")
	f.d.SetCompanionBrainReplyID("brain")
	remoteObject(t, remoteRequest(t, f.d, "PUT", "sessions/brain/binding", `{"binding_mode":"remote_bound"}`), 200, "entry")
	server := httptest.NewServer(f.d.Handler())
	defer server.Close()
	drawer := remoteOpenDrawer(t, f.d, server.URL, server.URL)
	drawer.receive(t, "directory_snapshot")
	expectDelta := func(id string, present bool) {
		t.Helper()
		for {
			delta := drawer.receive(t, "directory_delta")
			field := "remove"
			if present {
				field = "upsert"
			}
			rows, _ := delta[field].([]any)
			for _, raw := range rows {
				if present {
					if row, ok := raw.(map[string]any); ok && row["session_reply_id"] == id {
						return
					}
				} else if raw == id {
					return
				}
			}
		}
	}
	cfg.Level = CompanionLevelOff
	if err := f.d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	expectDelta("brain", false)
	remoteError(t, remoteRequest(t, f.d, "PUT", "sessions/brain/binding", `{"binding_mode":"remote_bound"}`), 404, "unknown_session")
	if mode, _ := f.mail.GetBinding("brain"); mode != wsremote.RemoteBound {
		t.Fatal(mode)
	}
	cfg.Level = CompanionLevelMessenger
	if err := f.d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	expectDelta("brain", true)
	f.d.ClearCompanionBrainReplyIDIf("brain")
	expectDelta("brain", false)
	// Reattach publishes even when the ID is the same session as before clear.
	f.d.SetCompanionBrainReplyID("brain")
	expectDelta("brain", true)
	remoteObject(t, remoteRequest(t, f.d, "PUT", "sessions/brain/binding", `{"binding_mode":"unbound"}`), 200, "entry")
	if mode, _ := f.mail.GetBinding("brain"); mode != wsremote.Unbound {
		t.Fatal(mode)
	}
}

func TestCompanionRemoteHandoffLateOffAndResetSource(t *testing.T) {
	for _, offFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "late-off", true: "early-off"}[offFirst], func(t *testing.T) {
			f, h, _ := companionRemoteFixture(t)
			putRemoteBrain(f, h, "prior", "companion-work")
			putRemoteBrain(f, h, "next", "companion-work")
			f.d.SetCompanionBrainReplyID("prior")
			if err := f.mail.SetBinding("prior", wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			if offFirst {
				remoteObject(t, remoteRequest(t, f.d, "PUT", "sessions/prior/binding", `{"binding_mode":"unbound"}`), 200, "entry")
			}
			// Seed the registration read by the synchronous publication fence.
			next, _ := f.d.index.Session("next")
			if err := WriteRegistration(f.d.dir, next.Registration); err != nil {
				t.Fatal(err)
			}
			release, err := f.d.BeginCompanionBrainRemoteHandoff("prior", "next")
			if err != nil {
				t.Fatal(err)
			}
			f.d.SetCompanionBrainReplyID("next")
			release()
			if !offFirst {
				remoteObject(t, remoteRequest(t, f.d, "PUT", "sessions/prior/binding", `{"binding_mode":"unbound"}`), 200, "entry")
			}
			if mode, _ := f.mail.GetBinding("next"); mode != wsremote.Unbound {
				t.Fatal(mode)
			}
			rows, _ := f.mail.ListBindings()
			for _, row := range rows {
				if row.SessionReplyID == "prior" {
					t.Fatal("prior binding retained")
				}
			}
			remoteError(t, remoteRequest(t, f.d, "PUT", "sessions/prior/binding", `{"binding_mode":"remote_bound"}`), 404, "unknown_session")
		})
	}
}

func TestCompanionBrainPromptRemoteOwner(t *testing.T) {
	prompt := BuildCompanionBrainSystemPrompt(CharacteristicSheet{}, "", "")
	for _, part := range []string{"[relation: remote-owner]", "mailbox.send to its supplied handle", "standard Markdown", "compact (~300px) <ws:view> cards", "Mermaid, charts, and KaTeX show as code/text fallbacks", "omit <ws:act> markup", "separate chat bubbles, in Messenger as it streams and in Remote Chat"} {
		if !strings.Contains(prompt, part) {
			t.Fatalf("missing remote guidance %q", part)
		}
	}
	// Remote Chat renders <ws:view> since 261214; the old prohibition must not return.
	if strings.Contains(prompt, "omit <ws:view>") {
		t.Fatal("remote guidance still forbids <ws:view>")
	}
}

func TestCompanionRemoteIdentityPublicationOrder(t *testing.T) {
	d := &Daemon{}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); d.SetCompanionBrainReplyID("brain") }()
		go func() { defer wg.Done(); d.ClearCompanionBrainReplyIDIf("brain") }()
	}
	wg.Wait()
	_, events, _ := d.companionBrainStates.since(0)
	if len(events) == 0 {
		t.Fatal("no handoff publications")
	}
	var last CompanionBrainStateEvent
	if err := json.Unmarshal(events[len(events)-1], &last); err != nil {
		t.Fatal(err)
	}
	if last.ReplyID != d.CompanionBrainReplyID() {
		t.Fatalf("published=%q active=%q", last.ReplyID, d.CompanionBrainReplyID())
	}
	d.SetCompanionBrainReplyID("brain")
	seq, _ := d.companionBrainStates.current()
	d.ClearCompanionBrainReplyIDIf("brain")
	_, events, _ = d.companionBrainStates.since(seq)
	if len(events) != 1 {
		t.Fatalf("clear events=%d", len(events))
	}
	if err := json.Unmarshal(events[0], &last); err != nil {
		t.Fatal(err)
	}
	if last.Kind != "handoff" || last.ReplyID != "" {
		t.Fatalf("clear event=%+v", last)
	}
}

func TestCompanionRemoteResetUsesNewestClosedInstant(t *testing.T) {
	f, _, _ := companionRemoteFixtureWithClosed(t, map[string]string{"prior": "2026-12-05T09:00:00Z", "brain": "2026-12-05T09:00:00.1Z"})
	// Fractional seconds must compare by instant rather than lexical order.
	for _, id := range []string{"prior", "brain"} {
		if err := f.mail.SetBinding(id, wsremote.RemoteBound); err != nil {
			t.Fatal(err)
		}
	}
	release, err := f.d.BeginCompanionBrainRemoteHandoff("", "next")
	if err != nil {
		t.Fatal(err)
	}
	release()
	rows, err := f.mail.ListBindings()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.SessionReplyID == "brain" {
			t.Fatal("newest closed source was not consumed")
		}
	}
	if mode, _ := f.mail.GetBinding("next"); mode != wsremote.RemoteBound {
		t.Fatal(mode)
	}
}

func TestCompanionRemoteInitAndShellHydration(t *testing.T) {
	f, h, _ := companionRemoteFixtureWithClosed(t, map[string]string{"prior": "2026-12-05T09:00:00Z"})
	putRemoteBrain(f, h, "brain", "companion-work")
	f.d.SetCompanionBrainReplyID("brain")
	if got := f.d.CompanionRemoteInit(); got == nil || got.ReplyID != "brain" || got.Enabled {
		t.Fatalf("unbound init=%+v", got)
	}
	if err := f.mail.SetBinding("brain", wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	init := f.d.CompanionRemoteInit()
	if init == nil || init.ReplyID != "brain" || !init.Enabled {
		t.Fatalf("bound init=%+v", init)
	}
	html, err := renderShellPage(shellPageData{Lang: "en", SysOpen: true, Src: "/?frame=1", CompanionRemoteInit: init}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `window.wsCompanionRemoteInit = {"replyId":"brain","enabled":true};`) {
		t.Fatalf("missing shell init hydration in HTML")
	}
	lanHTML, err := renderShellPage(shellPageData{Lang: "en", SysOpen: false, Src: "/?frame=1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(lanHTML, "window.wsCompanionRemoteInit") {
		t.Fatalf("unexpected remote init on non-local shell")
	}
	// Post-reset pending carry-over reports enabled=true with empty replyId.
	f.d.ClearCompanionBrainReplyIDIf("brain")
	if err := f.mail.SetBinding("brain", wsremote.Unbound); err != nil {
		t.Fatal(err)
	}
	if err := f.mail.SetBinding("prior", wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	if got := f.d.CompanionRemoteInit(); got == nil || got.ReplyID != "" || !got.Enabled {
		t.Fatalf("carry-over init=%+v", got)
	}
}

func TestCompanionRemoteIdleTimeoutDirectory(t *testing.T) {
	f, h, cfg := companionRemoteFixture(t)
	putRemoteBrain(f, h, "brain", "companion-work")
	f.d.SetCompanionBrainReplyID("brain")
	base, _ := f.d.index.Session("brain")
	base.HostStopped = true
	base.HostExitReason = "idle_timeout"
	base.Lifecycle = SessionStopped
	base.Live = false
	for _, tc := range []struct {
		name        string
		mode        wsremote.BindingMode
		change      func(*Session)
		off, closed bool
		want        bool
	}{
		{name: "idle bound", mode: wsremote.RemoteBound, want: true},
		{name: "unbound", mode: wsremote.Unbound},
		{name: "local only", mode: wsremote.LocalOnly},
		{name: "off", mode: wsremote.RemoteBound, off: true},
		{name: "closed", mode: wsremote.RemoteBound, closed: true},
		{name: "process exit", mode: wsremote.RemoteBound, change: func(s *Session) { s.HostExitReason = "child_exited" }},
		{name: "running", mode: wsremote.RemoteBound, change: func(s *Session) { s.HostStopped = false; s.Live = true; s.Lifecycle = SessionActiveOn }},
		{name: "ended", mode: wsremote.RemoteBound, change: func(s *Session) { s.EndedAt = "closed" }},
		{name: "hidden", mode: wsremote.RemoteBound, change: func(s *Session) { s.Hidden = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			if tc.change != nil {
				tc.change(&s)
			}
			remotePutSession(f.d, s)
			cfg.Level = CompanionLevelMessenger
			if tc.off {
				cfg.Level = CompanionLevelOff
			}
			if err := f.d.refreshCompanion(); err != nil {
				t.Fatal(err)
			}
			h.recordsMu.Lock()
			rec := h.records["brain"]
			rec.ClosedAt = ""
			if tc.closed {
				rec.ClosedAt = "closed"
			}
			h.records["brain"] = rec
			h.recordsMu.Unlock()
			if err := f.mail.SetBinding("brain", tc.mode); err != nil {
				t.Fatal(err)
			}
			f.bridge.NotifyDirectoryChanged()
			if got := f.d.RemoteSessionWakeable("brain"); got != tc.want {
				t.Fatalf("wakeable=%v want=%v", got, tc.want)
			}
			raw, err := f.bridge.InitialLocalSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			var snapshot wsremote.DirectorySnapshotEnvelope
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatal(err)
			}
			var httpRows struct {
				Entries []wsremote.SessionDirectoryEntry `json:"entries"`
			}
			response := remoteRequest(t, f.d, "GET", "sessions", "")
			if response.Code != 200 {
				t.Fatalf("sessions status=%d body=%s", response.Code, response.Body.String())
			}
			if err := json.Unmarshal(response.Body.Bytes(), &httpRows); err != nil {
				t.Fatal(err)
			}
			for publication, rows := range map[string][]wsremote.SessionDirectoryEntry{"bridge": snapshot.Entries, "HTTP": httpRows.Entries} {
				found := false
				for _, row := range rows {
					if row.SessionReplyID != "brain" {
						continue
					}
					found = true
					if row.SessionLabel != "Companion Brain" || row.RemoteWakeable != tc.want {
						t.Fatalf("%s directory=%+v", publication, row)
					}
					if tc.want && row.DeliveryMode != wsremote.AutoWake {
						t.Fatalf("%s delivery mode=%s want AutoWake", publication, row.DeliveryMode)
					}
				}
				if tc.want && !found {
					t.Fatalf("%s missing idle-timeout session", publication)
				}
			}
		})
	}
}

func TestRemoteSessionLeadIdleTimeoutDirectory(t *testing.T) {
	f, h, cfg := companionRemoteFixture(t)
	putRemoteBrain(f, h, "brain", "")
	h.recordsMu.Lock()
	rec := h.records["brain"]
	rec.CompanionRole = ""
	h.records["brain"] = rec
	h.recordsMu.Unlock()
	f.d.SetCompanionBrainReplyID("brain")
	base, _ := f.d.index.Session("brain")
	base.Unlisted = false
	base.HostStopped = true
	base.HostExitReason = "idle_timeout"
	base.Lifecycle = SessionStopped
	base.Live = false
	for _, tc := range []struct {
		name        string
		mode        wsremote.BindingMode
		change      func(*Session)
		off, closed bool
		want        bool
	}{
		{name: "idle bound", mode: wsremote.RemoteBound, want: true},
		{name: "unbound", mode: wsremote.Unbound},
		{name: "local only", mode: wsremote.LocalOnly},
		{name: "off", mode: wsremote.RemoteBound, off: true, want: true},
		{name: "closed", mode: wsremote.RemoteBound, closed: true},
		{name: "process exit", mode: wsremote.RemoteBound, change: func(s *Session) { s.HostExitReason = "child_exited" }},
		{name: "running", mode: wsremote.RemoteBound, change: func(s *Session) { s.HostStopped = false; s.Live = true; s.Lifecycle = SessionActiveOn }},
		{name: "ended", mode: wsremote.RemoteBound, change: func(s *Session) { s.EndedAt = "closed" }},
		{name: "hidden", mode: wsremote.RemoteBound, change: func(s *Session) { s.Hidden = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			if tc.change != nil {
				tc.change(&s)
			}
			remotePutSession(f.d, s)
			cfg.Level = CompanionLevelMessenger
			if tc.off {
				cfg.Level = CompanionLevelOff
			}
			if err := f.d.refreshCompanion(); err != nil {
				t.Fatal(err)
			}
			h.recordsMu.Lock()
			rec := h.records["brain"]
			rec.ClosedAt = ""
			if tc.closed {
				rec.ClosedAt = "closed"
			}
			h.records["brain"] = rec
			h.recordsMu.Unlock()
			if err := f.mail.SetBinding("brain", tc.mode); err != nil {
				t.Fatal(err)
			}
			f.bridge.NotifyDirectoryChanged()
			if got := f.d.RemoteSessionWakeable("brain"); got != tc.want {
				t.Fatalf("wakeable=%v want=%v", got, tc.want)
			}
			raw, err := f.bridge.InitialLocalSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			var snapshot wsremote.DirectorySnapshotEnvelope
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatal(err)
			}
			var httpRows struct {
				Entries []wsremote.SessionDirectoryEntry `json:"entries"`
			}
			response := remoteRequest(t, f.d, "GET", "sessions", "")
			if response.Code != 200 {
				t.Fatalf("sessions status=%d body=%s", response.Code, response.Body.String())
			}
			if err := json.Unmarshal(response.Body.Bytes(), &httpRows); err != nil {
				t.Fatal(err)
			}
			for publication, rows := range map[string][]wsremote.SessionDirectoryEntry{"bridge": snapshot.Entries, "HTTP": httpRows.Entries} {
				found := false
				for _, row := range rows {
					if row.SessionReplyID != "brain" {
						continue
					}
					found = true
					if row.SessionLabel != base.Label || row.RemoteWakeable != tc.want {
						t.Fatalf("%s directory=%+v", publication, row)
					}
					if tc.want && row.DeliveryMode != wsremote.AutoWake {
						t.Fatalf("%s delivery mode=%s want AutoWake", publication, row.DeliveryMode)
					}
				}
				if tc.want && !found {
					t.Fatalf("%s missing idle-timeout session", publication)
				}
			}
		})
	}
}
