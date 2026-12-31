package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// These are independent B expectations, rather than prepareBaseline's answer.
func matrixBaseline(lead, readOnly bool) map[string]bool {
	out := map[string]bool{"do": true, "prepare": true}
	if !lead {
		for _, name := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"} {
			out[name] = true
		}
		if !readOnly {
			out["fs.write"], out["fs.edit"] = true, true
		}
	}
	return out
}

func matrixRole(t *testing.T, role string, workflow wsflowmode.ModeID, mode string, native bool) (*Server, string, *testRecordReader) {
	t.Helper()
	setup, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	s, key := setup, f.hosted
	parent := key
	if role != "Lead" {
		scope := roleDelegate
		if strings.Contains(role, "Sublead") {
			scope = roleLead
		}
		var err error
		key, err = s.sessions.mint(s.root, scope, parent)
		if err != nil {
			t.Fatal(err)
		}
		playbook := "ops-runner"
		if strings.Contains(role, "Sublead") {
			playbook = "ship-handler"
		}
		if strings.HasPrefix(role, "ReadOnly") {
			playbook = "explore"
		}
		if strings.Contains(role, "Sublead") {
			if err := s.sessions.writeSubleadMarker(key, playbook); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.sessions.writePlaybookMarker(key, playbook); err != nil {
			t.Fatal(err)
		}
	}
	// Model a new connection after configuration: the listing bit is latched.
	enableCatalogMode(t, setup, key)
	setPrepareMode(t, setup, key, mode, wsconfig.ScopeGlobal)
	f.hosted = key
	s = f.connect(t)
	runner := wsagent.NewRunner(wsagent.Options{Backends: descriptorRegistrations()})
	s.agents, s.curlAccessReader = runner, runner
	s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{key: wsagent.BackendClaude}}
	s.workflowModeSpec, _ = wsflowmode.Get(workflow)
	s.workflowModePending = false
	readOnly := strings.HasPrefix(role, "ReadOnly")
	authority := wsfs.AuthorityWorkdirWrite
	permission := "workdir-write"
	if readOnly {
		authority = wsfs.AuthorityReadOnly
		permission = "read-only"
	}
	s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key, wsagent.EnvPermissionLevel+"="+permission))
	s.conversation, s.execCutover, s.nativeReadsRemoved = wsmailbox.ReplyID(key), wsagent.BackendClaude, true
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: authority}
	bindPrepareTestScratch(t, s, key)
	s.approvalStrategy = func() string {
		if native {
			return string(wsagent.ApprovalStrategyNativeAuto)
		}
		return ""
	}
	rec := wsagent.Record{ReplyID: s.conversation, WSKey: key, Root: s.root, Backend: wsagent.BackendClaude, Lead: role == "Lead"}
	records := newTestRecordReader(rec)
	s.recordReader = records
	// Confirmed ledger makes hard-enforce assertions independent of legacy grace.
	if _, err := s.sessions.updatePrepareLedger(key, func(l *PrepareLedger) error {
		l.EnforceConfirmed = true
		l.UnlockedTools = []string{"doc"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, key, records
}

func TestPrepareToggleSurfaceMatrix(t *testing.T) {
	for _, role := range []string{"Lead", "WriteWorker", "WriteSublead", "ReadOnlyWorker", "ReadOnlySublead"} {
		for _, workflow := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
			for _, mode := range []string{PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
				for _, native := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/%s/native=%v", role, workflow, mode, native), func(t *testing.T) {
						s, key, records := matrixRole(t, role, workflow, mode, native)
						baseline := matrixBaseline(role == "Lead", strings.HasPrefix(role, "ReadOnly"))
						entry, found := s.lookupSession(key)
						initialList := callToolsList(t, s)
						initialCatalog, _, _ := s.codeModeCatalog(key, entry, found)
						// Independently vary feature gates and prompt-only knobs after latching.
						for _, toggle := range []struct {
							name                                 string
							board, computer, tracker, whiteboard bool
						}{
							{name: "off"}, {name: "board", board: true}, {name: "computer", computer: true},
							{name: "tracker-wiki", tracker: true}, {name: "whiteboard-rules", whiteboard: true},
							{name: "all", board: true, computer: true, tracker: true, whiteboard: true}, {name: "revoked"},
						} {
							t.Run(toggle.name, func(t *testing.T) {
								rec, ok := records.RecordByReplyID(s.conversation)
								if !ok {
									t.Fatal("missing fixture record")
								}
								rec.BoardSidecarEnabled, rec.ComputerUseAccess = toggle.board, toggle.computer
								records.Set(rec)
								s.computerUse = &computerUseTestHost{}
								s.computerUseListed = toggle.computer
								knob := func(v bool) string {
									if v {
										return "on"
									}
									return "off"
								}
								setPrepareConfig(t, s, key, wsconfig.ItemWorkflowTrackerEnabled, knob(toggle.tracker))
								setPrepareConfig(t, s, key, wsconfig.ItemWorkflowWhiteboardEnabled, knob(toggle.whiteboard))
								snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
								eligible, innerWant, paletteWant, directWant := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
								for _, tool := range readOnlyTools() {
									name := tool["name"].(string)
									e := s.sessionToolEligibility(snapshot, name)
									if !e.Eligible {
										continue
									}
									eligible[name] = true
									if e.InnerAllowed {
										innerWant[name] = true
									}
									if name != "do" && name != "call" && !baseline[name] {
										paletteWant[name] = true
									}
									if baseline[name] || e.DirectOnly {
										directWant[name] = true
									}
								}
								p := mustPreparePalette(t, s, key)
								if toggle.name == "off" {
									for _, status := range []string{PrepareIntentBlock, PrepareIntentRedirect} {
										ledger := newPrepareLedger(0, "")
										result := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: PrepareSelectorOutput{IntentStatus: status, UnlockTools: []string{"git.status", "exec.run"}}})
										if len(result.UnlockedTools)+len(ledger.UnlockedTools) != 0 {
											t.Fatalf("%s unlocked tools", status)
										}
									}
								}
								palette := map[string]bool{}
								for name := range p.Tools {
									palette[name] = true
								}
								if !maps.Equal(palette, paletteWant) {
									t.Fatalf("P=%v want E minus explicit B=%v", palette, paletteWant)
								}
								inner := discoveryToolNames(s.codeModeVisibleTools(key, entry, found, snapshot.ck, snapshot.sk))
								if !maps.Equal(inner, innerWant) {
									t.Fatalf("inner=%v want=%v", inner, innerWant)
								}
								discovery := discoveryToolNames(s.callDiscoveryTools(key, entry, found))
								if !maps.Equal(discovery, eligible) {
									t.Fatalf("call discovery=%v want E=%v", discovery, eligible)
								}
								if inner["do"] || inner["call"] {
									t.Fatal("envelope leaked into inner projection")
								}
								for name := range baseline {
									if prepareBaseline(name, role == "Lead", strings.HasPrefix(role, "ReadOnly")) != true {
										t.Errorf("B missing %s", name)
									}
									if palette[name] {
										t.Errorf("B leaked into P: %s", name)
									}
								}
								for name := range eligible {
									if prepareBaseline(name, role == "Lead", strings.HasPrefix(role, "ReadOnly")) != baseline[name] {
										t.Errorf("unexpected B member: %s", name)
									}
								}
								if mode == PrepareModeEnforce {
									if callToolsList(t, s) != initialList {
										t.Fatal("live toggle mutated latched tools/list")
									}
									block, _, _ := s.codeModeCatalog(key, entry, found)
									if block != initialCatalog {
										t.Fatal("live toggle mutated latched catalog")
									}
									// Only optional features changed: B and D retain their original E.
									if listed := prepareWireNames(t, s); !maps.Equal(listed, directWant) {
										t.Fatalf("listed=%v want=%v", listed, directWant)
									}
								}
								if palette["call"] || palette["do"] {
									t.Fatal("unexpected call envelope or palette envelope")
								}
								if role == "Lead" {
									if eligible[computerUseTool] != toggle.computer {
										t.Errorf("computer use E=%v want=%v", eligible[computerUseTool], toggle.computer)
									}
									if palette["whiteboard.execute"] != toggle.board {
										t.Errorf("board execute P=%v want=%v", palette["whiteboard.execute"], toggle.board)
									}
									for _, name := range []string{"tracker.query", "wiki.query"} {
										if !eligible[name] {
											t.Errorf("prompt knob hid %s: %v", name, eligible[name])
										}
									}
								}
								for _, name := range []string{"exec.run", "exec.shell", "exec.locked", "exec.write"} {
									e := s.sessionToolEligibility(snapshot, name)
									if strings.HasPrefix(role, "ReadOnly") && name == "exec.locked" {
										if e.Eligible || palette[name] || inner[name] {
											t.Fatal("#205 unreachable exec.locked offered")
										}
										ledger := newPrepareLedger(0, "")
										selection := deterministicPrepareSelection(name, "", p, prepareKeywordMatch{})
										result := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selection, FallbackMode: PrepareFallbackNoPool})
										if len(result.UnlockedTools)+len(ledger.UnlockedTools) != 0 {
											t.Fatal("#205 unreachable tool unlocked")
										}
									}
									if e.Eligible {
										if e.DirectOnly != native || inner[name] == native {
											t.Errorf("%s native=%v E=%+v inner=%v", name, native, e, inner[name])
										}
										if !palette[name] {
											t.Errorf("eligible exec omitted from P: %s", name)
										}
										ledger := newPrepareLedger(0, "")
										result := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, UnlockTools: []string{name}}})
										if !slices.Contains(result.UnlockedTools, name) {
											t.Errorf("eligible native=%v %s cannot unlock", native, name)
										}
									}
								}
								// Inspect docs through the actual handler, after pre-unlocking doc.
								for _, name := range []string{"git.status", computerUseTool, "exec.locked"} {
									var detail map[string]any
									docResponse := s.handleDoc(nil, map[string]any{"tool": name, "format": "json"}, key, entry, found)
									text := doResponseText(docResponse)
									if !eligible[name] {
										if !responseIsError(docResponse) {
											t.Errorf("ineligible doc %s disclosed: %s", name, text)
										}
										continue
									}
									if err := json.Unmarshal([]byte(text), &detail); err != nil {
										t.Fatalf("doc %s: %v", name, err)
									}
									locked := mode == PrepareModeEnforce && !baseline[name]
									if (detail["locked"] == true) != locked || (detail["input_schema"] == nil) != locked {
										t.Errorf("%s doc locked/schema=%v/%v expected=%v", name, detail["locked"], detail["input_schema"] != nil, locked)
									}
								}
								// A stale unlock cannot grant E. The gate must revoke it immediately;
								// the injector can deliver it again only after the live feature returns.
								if role == "Lead" {
									if _, err := s.sessions.updatePrepareLedger(key, func(l *PrepareLedger) error { l.UnlockedTools = []string{"doc", computerUseTool}; return nil }); err != nil {
										t.Fatal(err)
									}
									refusal, _ := s.prepareGate(computerUseTool, nil, key, entry, found, dispatchOptions{})
									if mode != PrepareModeShadow && (refusal != "") != (!toggle.computer) {
										t.Errorf("stale U gate=%q computer=%v", refusal, toggle.computer)
									}
									ledger := newPrepareLedger(0, "")
									result := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, UnlockTools: []string{computerUseTool}}})
									if slices.Contains(result.UnlockedTools, computerUseTool) != toggle.computer {
										t.Errorf("live re-unlock=%v computer=%v", result.UnlockedTools, toggle.computer)
									}
									if _, err := s.sessions.updatePrepareLedger(key, func(l *PrepareLedger) error { l.UnlockedTools = []string{"doc"}; return nil }); err != nil {
										t.Fatal(err)
									}
								}
							})
						}
					})
				}
			}
		}
	}
	t.Run("capability-degradation", matrixCapabilityDegradation)
	t.Run("exempt-profiles", matrixExemptProfiles)
	t.Run("companion-posture", matrixCompanionPosture)
	t.Run("trusted-silent-helpers", matrixSilentHelpers)
}

func matrixCapabilityDegradation(t *testing.T) {
	for _, capability := range []string{"missing-do", "missing-prepare", "code-off", "bypass"} {
		t.Run(capability, func(t *testing.T) {
			s, key, _ := matrixRole(t, "Lead", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
			switch capability {
			case "missing-do", "bypass":
				s.env = newProcEnv(append(s.environ(), envAllowedTools+"=prepare,fs.read,git.status"))
			case "missing-prepare":
				s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,fs.read,git.status"))
			case "code-off":
				setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
			}
			// Resolve connection bypass only after the fixture's capability is fixed.
			if capability == "bypass" {
				s.codeModeConnectionBypass = true
			}
			entry, found := s.lookupSession(key)
			snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
			mode, diagnostic := s.effectivePrepareModeFor(snapshot, PrepareModeEnforce)
			if mode != PrepareModeShadow || diagnostic == "" || s.effectivePrepareMode(key) != PrepareModeShadow {
				t.Fatalf("#199 effective=%s diagnostic=%q", mode, diagnostic)
			}
			if _, narrowed := s.prepareListingFor(key, entry, found); narrowed {
				t.Fatal("#199 degraded capability narrowed legacy listing")
			}
			if !discoveryToolNames(s.callDiscoveryTools(key, entry, found))["git.status"] {
				t.Fatal("#199 legacy git.status lost")
			}
			refusal, warning := s.prepareGate("git.status", nil, key, entry, found, dispatchOptions{})
			if refusal != "" || warning != "" {
				t.Fatalf("#199 legacy call gated: %q %q", refusal, warning)
			}
		})
	}
}

func matrixExemptProfiles(t *testing.T) {
	for _, profile := range []string{"prepare-selector", "whiteboard-executor", "whiteboard-explore", "rig-studio", "companion-body", "companion-work", "mini-assistant", wsagent.SupportProfileClaude, wsagent.SupportProfilePi, wsagent.SearchAnswerProfileClaude, wsagent.SearchAnswerProfilePi} {
		t.Run(profile, func(t *testing.T) {
			s, key, records := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
			rec, _ := records.RecordByReplyID(s.conversation)
			rec.Profile = profile
			records.Set(rec)
			entry, found := s.lookupSession(key)
			snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
			mode, diagnostic := s.effectivePrepareModeFor(snapshot, PrepareModeEnforce)
			if !s.prepareExemptConnection(snapshot) || mode != PrepareModeShadow || diagnostic == "" {
				t.Fatalf("profile exemption=%v mode=%s diagnostic=%q", s.prepareExemptConnection(snapshot), mode, diagnostic)
			}
			if _, narrowed := s.prepareListingFor(key, entry, found); narrowed {
				t.Fatal("exempt helper narrowed")
			}
		})
	}
}

// Companion posture changes E live while the proven companion identity keeps
// its existing single-purpose workflow exempt from narrowing.
func matrixCompanionPosture(t *testing.T) {
	for _, configured := range []string{PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		t.Run(configured, func(t *testing.T) {
			s, parent, _ := matrixRole(t, "Lead", wsflowmode.ModeWSFlow, configured, false)
			key := mintCompanionTestKey(t, s, s.root, CompanionRoleBody)
			setPrepareMode(t, s, parent, configured, wsconfig.ScopeGlobal)
			entry, found := s.lookupSession(key)
			for _, phone := range []bool{false, true, false} {
				posture := ""
				if phone {
					posture = wsdashboard.CompanionPosturePhone
				}
				s.companion = &fakePostureCompanionHost{posture: posture}
				snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
				e := s.sessionToolEligibility(snapshot, "runtime.read")
				if e.Eligible == phone {
					t.Fatalf("phone=%v runtime E=%+v", phone, e)
				}
				p := mustPreparePalette(t, s, key)
				_, offered := p.Tools["runtime.read"]
				if offered == phone {
					t.Fatalf("phone=%v runtime P=%v", phone, offered)
				}
				inner := discoveryToolNames(s.codeModeVisibleTools(key, entry, found, snapshot.ck, snapshot.sk))
				if inner["runtime.read"] == phone {
					t.Fatalf("phone=%v runtime inner=%v", phone, inner["runtime.read"])
				}
				if mode, _ := s.effectivePrepareModeFor(snapshot, configured); mode != PrepareModeOff {
					t.Fatalf("companion mode=%s", mode)
				}
			}
		})
	}
}

func matrixSilentHelpers(t *testing.T) {
	for _, board := range []bool{false, true} {
		t.Run(fmt.Sprintf("board=%v", board), func(t *testing.T) {
			s, key, _ := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
			s.routerExplore = true
			if board {
				s.routerBoard = &boardExecution{route: &boardRouteExecution{}}
			}
			entry, found := s.lookupSession(key)
			snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
			if mode, diagnostic := s.effectivePrepareModeFor(snapshot, PrepareModeEnforce); mode != PrepareModeOff || !strings.Contains(diagnostic, "fs.read") {
				t.Fatalf("trusted helper mode=%s diagnostic=%q", mode, diagnostic)
			}
			if _, narrowed := s.prepareListingFor(key, entry, found); narrowed {
				t.Fatal("trusted helper listing narrowed")
			}
		})
	}
}
