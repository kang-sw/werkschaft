package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"testing"
	"time"
)

func TestWebResearchAdmissionMemo(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "standalone", true: "daemon"}[enabled], func(t *testing.T) {
			setupWorkflowManualNoteEnv(t)
			root := t.TempDir()
			initGit(t, root)
			s := NewServerWithOptions(ServerOptions{Root: root, Conversation: "memo-owner", CallerBinding: stubCallerBinding{backend: "werk"}, AgentBackends: stubBackendRegistry{regs: wsagent.BuiltinBackendRegistrations()}, WebResearchMemo: enabled})
			t.Cleanup(s.Close)
			now := time.Unix(100, 0)
			count := 0
			s.webResearchMemo.now = func() time.Time { return now }
			s.webResearchMemo.resolved = func() { count++ }
			r := s.webResearchResolver(sessionEntry{}, wsconfig.WerkWebResearchDefaults())
			if err := r.Set(wsconfig.ItemWerkWebResearch, "always", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				invokeToolRaw(t, s, "web.research", map[string]any{"prompt": ""})
			}
			want := 3
			if enabled {
				want = 1
			}
			if count != want {
				t.Fatalf("dispatch resolutions=%d want %d", count, want)
			}
			now = now.Add(time.Second)
			if !s.webResearchTools() {
				t.Fatal("always denied")
			}
			want++
			if count != want {
				t.Fatalf("expiry resolutions=%d want %d", count, want)
			}
			// A write through a different server invalidates the process-wide window.
			writer := NewServerWithOptions(ServerOptions{Root: root})
			t.Cleanup(writer.Close)
			resp := writer.handleConfigTune(nil, map[string]any{"key": wsconfig.ItemWerkWebResearch, "value": "off", "scope": "global"})
			if responseIsError(resp) {
				t.Fatalf("tune failed: %+v", resp)
			}
			if s.webResearchTools() {
				t.Fatal("off allowed after tune")
			}
			want++
			if count != want {
				t.Fatalf("write resolutions=%d want %d", count, want)
			}
			for _, entry := range []sessionEntry{{root: t.TempDir()}, {companionRole: CompanionRoleRigStudio}} {
				s.webResearchToolsForRole(entry)
				want++
				if count != want {
					t.Fatalf("identity resolutions=%d want %d", count, want)
				}
			}
		})
	}
}

func TestWebResearchAdmissionMemoRecordIdentity(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	rec := wsagent.Record{ReplyID: "memo", Provider: "local/test"}
	reader := newTestRecordReader(rec)
	s := NewServerWithOptions(ServerOptions{Root: root, Conversation: "memo", CallerBinding: stubCallerBinding{backend: "werk"}, AgentBackends: stubBackendRegistry{regs: wsagent.BuiltinBackendRegistrations()}, RecordReader: reader, WebResearchMemo: true})
	t.Cleanup(s.Close)
	count := 0
	s.webResearchMemo.resolved = func() { count++ }
	s.webResearchMemo.now = func() time.Time { return time.Unix(100, 0) }
	s.webResearchToolsForRole(sessionEntry{})
	for _, change := range []func(){
		func() { rec.WSKey = "other" },
		func() { rec.Provider = "openai" },
		func() { rec.WebResearchOnly = true },
		func() { rec.WebResearchOnly = false; rec.CompanionRole = CompanionRoleBody },
	} {
		before := count
		change()
		reader.Set(rec)
		s.webResearchToolsForRole(sessionEntry{})
		if count != before+1 {
			t.Fatalf("record change reused memo: %+v", rec)
		}
	}
	if s.webResearchToolsForRole(sessionEntry{}) {
		t.Fatal("companion body admitted")
	}
}
