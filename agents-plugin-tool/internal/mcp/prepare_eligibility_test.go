package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestPrepareEffectiveModeCapabilities(t *testing.T) {
	for _, configured := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, capability := range []string{"enabled", "code-off", "missing-do", "missing-prepare", "companion"} {
			t.Run(configured+"/"+capability, func(t *testing.T) {
				s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
				if capability == "code-off" {
					setPrepareConfig(t, s, f.hosted, wsconfig.ItemMCPCodeMode+".all", "off")
				} else {
					enableCatalogMode(t, s, f.hosted)
				}
				if capability == "missing-do" {
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=prepare,git.status"))
				}
				if capability == "missing-prepare" {
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,git.status"))
				}
				setPrepareMode(t, s, f.hosted, configured, wsconfig.ScopeSession)
				entry, found := s.lookupSession(f.hosted)
				snapshot := s.livePrepareEligibilitySnapshot(f.hosted, entry, found)
				if capability == "companion" {
					snapshot.entry.companionRole = CompanionRoleBody
				}
				got, diagnostic := s.effectivePrepareModeFor(snapshot, configured)
				want := configured
				degraded := capability != "enabled" && (configured == PrepareModeWarn || configured == PrepareModeEnforce)
				if degraded {
					want = PrepareModeShadow
				}
				if got != want || (diagnostic != "") != degraded {
					t.Fatalf("effective=%s diagnostic=%q, want=%s degraded=%v", got, diagnostic, want, degraded)
				}
				if capability != "companion" && s.effectivePrepareMode(f.hosted) != want {
					t.Fatal("key evaluator disagrees with snapshot evaluator")
				}
				if s.prepareMode(f.hosted) != configured {
					t.Fatal("effective mode rewrote stored configuration")
				}
			})
		}
	}
}

func TestPrepareEffectiveModeLiveConfigAndKeyless(t *testing.T) {
	s, key := doTestServer(t)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	if got := s.effectivePrepareMode(""); got != PrepareModeEnforce {
		t.Fatalf("keyless bootstrap mode=%s", got)
	}
	setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
	if got := s.effectivePrepareMode(key); got != PrepareModeShadow {
		t.Fatalf("live code-mode revocation=%s", got)
	}
	setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "on")
	setPrepareMode(t, s, key, PrepareModeWarn, wsconfig.ScopeSession)
	if got := s.effectivePrepareMode(key); got != PrepareModeWarn {
		t.Fatalf("live session override=%s", got)
	}
	setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeSession)
	if got := s.effectivePrepareMode(key); got != PrepareModeOff {
		t.Fatalf("off override=%s", got)
	}
}

func TestPrepareEffectiveModeDiagnostic(t *testing.T) {
	r := newPrepareRig(t)
	setPrepareMode(t, r.s, r.key, PrepareModeWarn, wsconfig.ScopeGlobal)
	setPrepareConfig(t, r.s, r.key, wsconfig.ItemMCPCodeMode+".all", "off")
	r.selector(prepareReplies(prepareTestReply))
	got := r.call(t, map[string]any{"intent": "inspect git status"})
	if got.IntentStatus != PrepareIntentAllow || !strings.Contains(got.SituationalNote, "code_mode_off") {
		t.Fatalf("degraded response=%+v", got)
	}
}

func TestPrepareEligibilityNativeAutoAndEnvelopes(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	s.execCutover = wsagent.BackendClaude
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.fileWrites = &wsfs.FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
	s.approvalStrategy = func() string { return string(wsagent.ApprovalStrategyNativeAuto) }
	entry, found := s.lookupSession(f.hosted)
	snapshot := s.livePrepareEligibilitySnapshot(f.hosted, entry, found)
	for _, name := range []string{"exec.run", "exec.shell", "exec.locked", "exec.write"} {
		got := s.sessionToolEligibility(snapshot, name)
		if !got.Eligible || !got.DirectOnly || got.InnerAllowed || got.Reason == "" {
			t.Errorf("%s=%+v", name, got)
		}
	}
	for _, name := range []string{"do", "call"} {
		got := s.sessionToolEligibility(snapshot, name)
		if got.DirectOnly || got.InnerAllowed {
			t.Errorf("envelope %s=%+v", name, got)
		}
	}
	for _, name := range []string{"git.status", "exec.list", "exec.tail", "exec.stop"} {
		got := s.sessionToolEligibility(snapshot, name)
		if !got.Eligible || got.DirectOnly || !got.InnerAllowed {
			t.Errorf("%s=%+v", name, got)
		}
	}
	code := discoveryToolNames(s.codeModeVisibleTools(f.hosted, entry, found, snapshot.ck, snapshot.sk))
	call := discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, found))
	for name := range call {
		if got := s.sessionToolEligibility(snapshot, name); !got.Eligible || code[name] != got.InnerAllowed {
			t.Fatalf("direct/inner projection disagrees with eligibility for %s: %+v", name, got)
		}
	}
	if !call["do"] || !call["exec.locked"] {
		t.Fatal("direct discovery lost envelopes or native-auto exec")
	}
	if code["exec.locked"] || code["do"] || code["call"] || !code["git.status"] {
		t.Fatalf("inner projection=%v", code)
	}
}

func TestPrepareEligibilityReadOnlyDoesNotBecomeDirect(t *testing.T) {
	w := werkHelloEnvWorker(t)
	s := w.worker
	setPrepareMode(t, s, w.key, PrepareModeEnforce, wsconfig.ScopeSession)
	entry, found := s.lookupSession(w.key)
	snapshot := s.livePrepareEligibilitySnapshot(w.key, entry, found)
	for _, name := range []string{"exec.locked", "exec.write", "git.commit"} {
		got := s.sessionToolEligibility(snapshot, name)
		if got.Eligible || got.DirectOnly || got.InnerAllowed || got.Reason == "" {
			t.Errorf("unreachable %s=%+v", name, got)
		}
	}
	for _, name := range []string{"exec.run", "fs.read", "code.symbols", prepareTool} {
		if got := s.sessionToolEligibility(snapshot, name); !got.Eligible || !got.InnerAllowed {
			t.Errorf("read-only %s=%+v", name, got)
		}
	}
}

func TestPrepareEligibilityAuthorityAndAliases(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeShadow, wsconfig.ScopeSession)
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
	entry, found := s.lookupSession(f.hosted)
	snapshot := s.livePrepareEligibilitySnapshot(f.hosted, entry, found)
	for _, name := range []string{"git.status", "git_status", "ws/git_status", "mcp__ws__git_status"} {
		if got := s.sessionToolEligibility(snapshot, name); !got.Eligible {
			t.Errorf("alias %s=%+v", name, got)
		}
	}
	for _, name := range []string{"git.diff", "unknown.tool"} {
		if got := s.sessionToolEligibility(snapshot, name); got.Eligible || got.Reason == "" {
			t.Errorf("%s=%+v", name, got)
		}
	}
	child, err := s.sessions.mint(s.root, roleLead, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"="))
	entry, found = s.lookupSession(child)
	snapshot = s.livePrepareEligibilitySnapshot(child, entry, found)
	for _, name := range []string{"note.write", "session.call_user", trackerShowTool} {
		if got := s.sessionToolEligibility(snapshot, name); got.Eligible {
			t.Errorf("parented lead %s=%+v", name, got)
		}
	}
}

func TestPrepareEligibilityCronLive(t *testing.T) {
	f := newCronFixture(t)
	setPrepareMode(t, f.s, f.key, PrepareModeShadow, wsconfig.ScopeSession)
	entry, found := f.s.lookupSession(f.key)
	check := func(want bool) {
		t.Helper()
		snapshot := f.s.livePrepareEligibilitySnapshot(f.key, entry, found)
		if got := f.s.sessionToolEligibility(snapshot, "cron"); got.Eligible != want {
			t.Fatalf("cron=%+v want eligible=%v", got, want)
		}
	}
	check(true)
	f.sess.leads["lead"] = false
	check(false)
	f.s.conversation = ""
	check(false)
}

func TestPrepareEligibilitySnapshotDoesNotPrepare(t *testing.T) {
	r := newPrepareRig(t)
	entry, found := r.s.lookupSession(r.key)
	before, _, err := r.s.sessions.loadPrepareLedger(r.key)
	if err != nil {
		t.Fatal(err)
	}
	r.s.codeCatalog.mu.RLock()
	preparedBefore := len(r.s.codeCatalog.whiteboardPrepared) + len(r.s.codeCatalog.prepareModes)
	r.s.codeCatalog.mu.RUnlock()
	hashesBefore := len(r.s.lastSurfaceHash)
	snapshot := r.s.livePrepareEligibilitySnapshot(r.key, entry, found)
	for _, tool := range readOnlyTools() {
		r.s.sessionToolEligibility(snapshot, tool["name"].(string))
	}
	after, _, err := r.s.sessions.loadPrepareLedger(r.key)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("snapshot or eligibility changed ledger")
	}
	r.s.codeCatalog.mu.RLock()
	prepared := len(r.s.codeCatalog.whiteboardPrepared) + len(r.s.codeCatalog.prepareModes)
	r.s.codeCatalog.mu.RUnlock()
	if prepared != preparedBefore || len(r.s.lastSurfaceHash) != hashesBefore {
		t.Fatal("snapshot stored projection state")
	}
	// Verify ALLOW remains a normal JSON response under degradation.
	r.selector(prepareReplies(prepareTestReply))
	resp := r.s.handlePrepare(context.Background(), json.RawMessage("1"), map[string]any{"session_key": r.key, "intent": "inspect git status"})
	if responseIsError(resp) {
		t.Fatalf("prepare response=%+v", resp)
	}
}

func TestPrepareEligibilityConversationLive(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeShadow, wsconfig.ScopeSession)
	host := &fakeConvHost{}
	s.conv = host
	entry, found := s.lookupSession(f.hosted)
	for _, grant := range []bool{true, false} {
		host.setAccess(s.conversation, grant)
		snapshot := s.livePrepareEligibilitySnapshot(f.hosted, entry, found)
		if got := s.sessionToolEligibility(snapshot, convSessionsTool); got.Eligible != grant {
			t.Fatalf("live conversation grant=%v eligibility=%+v", grant, got)
		}
	}
	rec, ok := f.records.RecordByReplyID(s.conversation)
	if !ok {
		t.Fatal("missing hosted record")
	}
	rec.CompanionRole = CompanionRoleWork
	f.records.Set(rec)
	s.conv = nil
	snapshot := s.livePrepareEligibilitySnapshot(f.hosted, entry, found)
	if !snapshot.sk.CompanionWorkConv {
		t.Fatal("fixture did not select guest conversation authority")
	}
	if got := s.sessionToolEligibility(snapshot, convSessionsTool); got.Eligible {
		t.Fatalf("missing conversation host=%+v", got)
	}
}

func TestPrepareEffectiveModeUntrustedRouterKey(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeGlobal)
	key := "router_unknown"
	entry, found := s.lookupSession(key)
	if found {
		t.Fatal("untrusted fixture key unexpectedly exists")
	}
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
	if s.prepareExemptConnection(snapshot) {
		t.Fatal("supplied router prefix granted a helper exemption")
	}
	s.routerExplore = true
	if !s.prepareExemptConnection(snapshot) {
		t.Fatal("trusted router connection lost its helper exemption")
	}
}
