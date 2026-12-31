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
				bindPrepareTestCapabilities(t, s, f.hosted)
				if capability == "code-off" {
					setPrepareConfig(t, s, f.hosted, wsconfig.ItemMCPCodeMode+".all", "off")
				} else {
					enableCatalogMode(t, s, f.hosted)
				}
				if capability == "missing-do" {
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=prepare,fs.read,git.status"))
				}
				if capability == "missing-prepare" {
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,fs.read,git.status"))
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
				unavailable := capability == "companion" && configured != PrepareModeOff
				if unavailable {
					want = PrepareModeOff
				}
				if got != want || (diagnostic != "") != (degraded || unavailable) {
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
	bindPrepareTestCapabilities(t, s, key)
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
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	s.execCutover = wsagent.BackendClaude
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.fileWrites = &wsfs.FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
	bindPrepareTestScratch(t, s, f.hosted)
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
	bindPrepareTestScratch(t, s, w.key)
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
	bindPrepareTestCapabilities(t, s, f.hosted)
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
	bindPrepareTestCapabilities(t, s, f.hosted)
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

func TestPrepareEligibilityDiscoveryUnresolvedIdentity(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		t.Run(mode, func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
			s := f.server
			enableCatalogMode(t, s, f.key)
			setPrepareMode(t, s, f.key, mode, wsconfig.ScopeGlobal)
			entry, found := s.lookupSession(f.key)
			if !found || !discoveryToolNames(s.callDiscoveryTools(f.key, entry, found))["workflow_state"] {
				t.Fatal("authoritative lead lost discovery authority")
			}
			// Unresolved discovery must ignore even a lead-shaped entry. The
			// dedicated bootstrap evaluator still has its keyless lead view.
			if snapshot := s.livePrepareEligibilitySnapshot("", sessionEntry{}, false); !snapshot.ck.TopLevelLead {
				t.Fatal("keyless bootstrap lost its lead view")
			}
			for _, key := range []string{"", "unknown-session-key"} {
				visible := discoveryToolNames(s.callDiscoveryTools(key, entry, false))
				if !visible["git.status"] || visible["workflow_state"] || visible["git.commit"] {
					t.Fatalf("key %q: unresolved discovery leaked role authority: %v", key, visible)
				}
				snapshot := s.discoveryPrepareEligibilitySnapshot(key, entry, false, true)
				if snapshot.found || snapshot.ck.Role != roleLeaf || snapshot.ck.TopLevelLead {
					t.Fatalf("unresolved snapshot=%+v", snapshot)
				}
				for _, name := range []string{"workflow_state", "git_commit"} {
					resp := prepareGateCall(s, key, "call", map[string]any{"tool": name})
					if resp.Error == nil && !responseIsError(resp) || strings.Contains(doResponseText(resp), "inputSchema") {
						t.Fatalf("key %q schema %s leaked: %+v", key, name, resp)
					}
				}
				resp := s.handleDoc(json.RawMessage("1"), map[string]any{"tool": "workflow_state"}, key, entry, false)
				if !responseIsError(resp) {
					t.Fatalf("key %q docs leaked lead tool: %s", key, doResponseText(resp))
				}
			}
			// The doc handler may use a proven connection identity, but an
			// explicit unknown key must not inherit that identity.
			s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+f.key))
			resp := s.handleDoc(json.RawMessage("1"), map[string]any{"tool": "workflow_state"}, "", sessionEntry{}, false)
			if responseIsError(resp) {
				t.Fatalf("connection-bound lead docs unavailable: %s", doResponseText(resp))
			}
			resp = s.handleDoc(json.RawMessage("1"), map[string]any{"tool": "workflow_state"}, "unknown-session-key", entry, false)
			if !responseIsError(resp) {
				t.Fatal("unknown key inherited connection-bound lead docs")
			}
		})
	}
}

func TestPrepareEligibilityDiscoveryDirectReads(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		t.Run(mode, func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
			enableCatalogMode(t, s, f.hosted)
			setPrepareMode(t, s, f.hosted, mode, wsconfig.ScopeSession)
			s.execCutover, s.fileWrites, s.nativeReadsRemoved = "", nil, false
			bindPrepareTestScratch(t, s, f.hosted)
			entry, found := s.lookupSession(f.hosted)
			if s.fsReadDirectForRole(entry) || !s.fsReadInnerForRole(entry) {
				t.Fatal("fixture must admit inner reads only")
			}
			direct := discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, found))
			inner := discoveryToolNames(s.codeModeDiscoveryTools(f.hosted, entry, found))
			palette, err := s.buildPreparePalette(f.hosted)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range fsReadToolNames {
				if direct[name] || !inner[name] {
					t.Errorf("%s direct=%v inner=%v", name, direct[name], inner[name])
				}
				if _, ok := palette.Tools[name]; !ok {
					t.Errorf("palette lost inner read %s", name)
				}
				resp := s.handleDoc(json.RawMessage("1"), map[string]any{"tool": name, "format": "json"}, f.hosted, entry, found)
				var detail map[string]any
				if responseIsError(resp) || json.Unmarshal([]byte(doResponseText(resp)), &detail) != nil {
					t.Fatalf("%s docs unavailable: %s", name, doResponseText(resp))
				}
				if mode == PrepareModeEnforce {
					if detail["locked"] != true || detail["input_schema"] != nil {
						t.Errorf("%s exposed locked schema: %v", name, detail)
					}
				} else if detail["input_schema"] == nil {
					t.Errorf("%s lost inner schema: %v", name, detail)
				}
			}
			// Native-read removal is a genuine direct-surface capability.
			s.nativeReadsRemoved = true
			direct = discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, found))
			for _, name := range fsReadToolNames {
				if !direct[name] {
					t.Errorf("direct read capability lost %s", name)
				}
			}
		})
	}
}
