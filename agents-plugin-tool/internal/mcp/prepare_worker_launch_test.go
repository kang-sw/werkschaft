package mcp

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestPrepareWorkerLaunchProjectionCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, role          string
		native, directReads bool
	}{
		{"inner-reads", "WriteWorker", false, false},
		{"native-auto", "WriteWorker", true, true},
		{"sublead-native-auto", "WriteSublead", true, true},
		{"readonly-sublead", "ReadOnlySublead", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key, records := matrixRole(t, tc.role, wsflowmode.ModeWSFlow, PrepareModeEnforce, tc.native)
			// The descriptor-only matrix registry omits filesystem lifecycle policy.
			// Match the real builtin launch policy used by the render server.
			registrations := wsagent.BuiltinBackendRegistrations()
			runner := wsagent.NewRunner(wsagent.Options{Backends: registrations})
			t.Cleanup(runner.Close)
			s.agents, s.curlAccessReader = runner, runner
			s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{s.conversation: wsagent.BackendClaude}}
			s.nativeReadsRemoved = tc.directReads
			s.env = newProcEnv(append(s.environ(), envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ",")))
			s.renderWorkerForwards = true
			entry, found := s.lookupSession(key)
			rec, _ := records.RecordByReplyID(s.conversation)
			rec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(entry.parent)}
			rec.ResolvedDefinition = &wsagent.Profile{WSTools: slices.Clone(wsagent.AgentWSTools)}
			records.Set(rec)
			if strings.Contains(tc.role, "Sublead") && (entry.scope != roleLead || entry.isTopLevelLead()) {
				t.Fatal("fixture requires a parented lead-scope worker")
			}
			reg := registrations[wsagent.BackendClaude]
			strategy := wsagent.ApprovalStrategyManual
			if tc.native {
				strategy = wsagent.ApprovalStrategyNativeAuto
			}
			render := HostedRender{
				Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands,
				ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools,
				Conversation: s.conversation, WorkflowMode: wsflowmode.ModeWSFlow,
				ExecCutover: s.execCutover, ApprovalStrategy: strategy,
				FileWrites: s.fileWrites, NativeReadsRemoved: tc.directReads,
				Records: records, WorkerForwards: true,
			}
			got, err := RenderWorkerToolProjection(s.environ(), s.root, render, key, wsagent.AgentWSTools)
			if err != nil || !got.Narrowed || got.PrepareMode != PrepareModeEnforce || got.ToolCatalog == nil {
				t.Fatalf("launch projection=%+v err=%v", got, err)
			}
			names := map[string]bool{}
			for _, name := range got.DirectTools {
				names[name] = true
			}
			if want := prepareWireNames(t, s); !reflect.DeepEqual(names, want) {
				t.Fatalf("launch direct=%v live=%v", names, want)
			}
			catalog, _, _ := s.codeModeCatalog(key, entry, found)
			if *got.ToolCatalog != catalog {
				t.Fatalf("launch catalog differs from live connection\nlaunch:\n%s\nlive:\n%s", *got.ToolCatalog, catalog)
			}
			for _, fn := range []string{"write", "edit"} {
				if strings.Contains(catalog, "function "+fn+"(") != !strings.HasPrefix(tc.role, "ReadOnly") {
					t.Errorf("%s declaration disagrees with write authority", fn)
				}
			}
			if !strings.Contains(catalog, "function read(") || names["fs.read"] != tc.directReads {
				t.Fatal("inner and direct read routes diverged")
			}
			if !strings.Contains(catalog, "function send(") || names["mailbox.send"] {
				t.Fatal("eligible parent reporting must be catalog-only before unlock")
			}
			for _, name := range []string{"exec.shell", "exec.run", "exec.locked"} {
				if names[name] != tc.native || strings.Contains(catalog, name+" [direct]") != tc.native {
					t.Errorf("%s direct route disagrees with native-auto strategy", name)
				}
				if tc.native && strings.Contains(catalog, "function "+strings.TrimPrefix(name, "exec.")+"(") {
					t.Errorf("%s leaked into inner declarations", name)
				}
			}
			if strings.Contains(catalog, "git.status") {
				t.Fatal("locked non-baseline tool leaked into launch catalog")
			}
		})
	}
}

func TestPrepareWorkerLaunchLegacyModes(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn} {
		t.Run(mode, func(t *testing.T) {
			s, key, records := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, mode, false)
			render := HostedRender{
				Harness: wsagent.BackendClaude, Conversation: s.conversation,
				ExecCutover: s.execCutover, FileWrites: s.fileWrites, Records: records,
				NativeReadsRemoved: true,
			}
			before, err := RenderWorkerToolProjection(s.environ(), s.root, render, key, wsagent.AgentWSTools)
			if err != nil {
				t.Fatal(err)
			}
			catalog, err := RenderWorkerToolCatalog(s.environ(), s.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			render.ApprovalStrategy = wsagent.ApprovalStrategyNativeAuto
			after, err := RenderWorkerToolProjection(s.environ(), s.root, render, key, wsagent.AgentWSTools)
			if err != nil || !reflect.DeepEqual(before, after) || after.ToolCatalog != nil {
				t.Fatalf("legacy projection changed: before=%+v after=%+v err=%v", before, after, err)
			}
			got, err := RenderWorkerToolCatalog(s.environ(), s.root, render, key)
			if err != nil || got != catalog {
				t.Fatalf("legacy catalog bytes changed: err=%v", err)
			}
		})
	}
}
