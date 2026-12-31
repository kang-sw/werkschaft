package mcp

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestPreparePaletteBundleCoverage(t *testing.T) {
	t.Parallel()
	selectorOnly := map[string]bool{}
	for _, name := range prepareSelectorOnlyTools() {
		if _, known := readOnlyTool(name); !known || selectorOnly[name] {
			t.Fatalf("unknown or duplicate Selector-only tool %s", name)
		}
		selectorOnly[name] = true
	}
	for _, role := range []string{"Lead", "Sublead", "WriteWorker", "ReadOnlyWorker"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			for _, workflow := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
				s, key := prepareSession{mode: workflow, worker: role == "WriteWorker" || role == "ReadOnlyWorker", extras: true}.open(t)
				if role == "Sublead" {
					var err error
					key, err = s.sessions.mint(s.root, roleLead, key)
					if err != nil {
						t.Fatal(err)
					}
				}
				authority := wsfs.AuthorityWorkdirWrite
				if role == "ReadOnlyWorker" {
					authority = wsfs.AuthorityReadOnly
				}
				s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: authority}
				bindPrepareTestCapabilities(t, s, key)
				s.conversation = "palette-coverage"
				s.execCutover = wsagent.BackendClaude
				s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
				enableCatalogMode(t, s, key)
				for _, mode := range []string{PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
					setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
					for _, native := range []bool{false, true} {
						s.approvalStrategy = func() string {
							if native {
								return string(wsagent.ApprovalStrategyNativeAuto)
							}
							return ""
						}
						p := mustPreparePalette(t, s, key)
						entry, found := s.lookupSession(key)
						snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
						want, covered := map[string]bool{}, map[string]bool{}
						for _, bundle := range p.Bundles {
							for _, name := range bundle.UnlockTools {
								covered[name] = true
							}
						}
						for _, tool := range readOnlyTools() {
							name := tool["name"].(string)
							eligibility := s.sessionToolEligibility(snapshot, name)
							if eligibility.Eligible && name != "do" && name != "call" && !prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly) {
								want[name] = true
								if !covered[name] && !selectorOnly[name] {
									t.Errorf("%s/%s/native=%t: %s has no bundle or Selector-only declaration", workflow, mode, native, name)
								}
								if eligibility.DirectOnly && !strings.Contains(p.Tools[name].DTS, "[direct]") {
									t.Errorf("direct tool %s has no route marker", name)
								}
							}
						}
						got := map[string]bool{}
						for name := range p.Tools {
							got[name] = true
						}
						if !maps.Equal(got, want) || len(p.ToolOrder) != len(got) {
							t.Fatalf("%s/%s/native=%t: palette=%v want E minus B=%v", workflow, mode, native, got, want)
						}
						checkPrepareBundles(t, p)
						if role == "WriteWorker" && workflow == wsflowmode.ModeWSFlow {
							for _, id := range []string{"ticket-execution", "delegation", "code-lookup"} {
								if _, ok := p.Bundles[id]; !ok {
									t.Errorf("worker lost tool-bearing %s bundle", id)
								}
							}
						}
					}
				}
			}
		})
	}
}

func TestPreparePaletteLiveEligibilityAndCanonicalManual(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	key := f.hosted
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowWhiteboardEnabled, "on")
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	var canonical string
	for _, sidecar := range []bool{false, true, false} {
		rec, ok := f.records.RecordByReplyID(s.conversation)
		if !ok {
			t.Fatal("missing hosted lead record")
		}
		rec.BoardSidecarEnabled = sidecar
		f.records.Set(rec)
		p := mustPreparePalette(t, s, key)
		entry, found := s.lookupSession(key)
		snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
		for _, name := range []string{"whiteboard.execute", "whiteboard.update", "whiteboard.query", "whiteboard.explore"} {
			_, got := p.Tools[name]
			if got != s.sessionToolEligibility(snapshot, name).Eligible {
				t.Fatalf("sidecar=%t: %s disagrees with live E", sidecar, name)
			}
		}
		if _, execute := p.Tools["whiteboard.execute"]; execute != sidecar {
			t.Fatalf("sidecar=%t: execute visibility=%t", sidecar, execute)
		}
		if !hasPartPrefix(p, "lead-workflow-manual") || !p.hasRule("run-section") || !p.hasRule("review-section") {
			t.Fatal("active palette lost canonical manual parts")
		}
		if !sidecar {
			var body strings.Builder
			for _, id := range p.PartOrder {
				body.WriteString(p.Parts[id].Text)
			}
			if canonical != "" && body.String() != canonical {
				t.Fatal("returning to the same live capabilities changed canonical rule bytes")
			}
			canonical = body.String()
		}
	}
	// B never creates eligibility, and aliases do not become canonical palette IDs.
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
	p := mustPreparePalette(t, s, key)
	if !slices.Equal(p.ToolOrder, []string{"git.status"}) || len(p.Parts) != 0 {
		t.Fatalf("restricted E leaked tools or manual rules: %v, %v", p.ToolOrder, p.PartOrder)
	}
}

func TestPreparePaletteReadOnlyUnreachableExecLocked(t *testing.T) {
	w := werkHelloEnvWorker(t)
	setPrepareMode(t, w.worker, w.key, PrepareModeEnforce, wsconfig.ScopeSession)
	p := mustPreparePalette(t, w.worker, w.key)
	if _, ok := p.Tools["exec.locked"]; ok {
		t.Fatal("read-only palette offers unreachable exec.locked")
	}
	selection := deterministicPrepareSelection("exec.locked", "", p, prepareKeywordMatch{})
	ledger := newPrepareLedger(0, "")
	resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selection, FallbackMode: PrepareFallbackNoPool})
	if len(resp.UnlockedTools)+len(ledger.UnlockedTools) != 0 {
		t.Fatalf("unreachable exec.locked unlocked tools: %v", resp.UnlockedTools)
	}
}
