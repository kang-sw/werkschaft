package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func newRigStudioCodeModeFixture(t *testing.T, harness string) (*Server, string, *fakeStudioHost) {
	t.Helper()
	setupMailboxTestEnv(t)
	pack := filepath.Join(t.TempDir(), "pack")
	if err := os.MkdirAll(filepath.Join(pack, "clips-v2"), 0700); err != nil {
		t.Fatal(err)
	}
	base := NewServer(pack, "test")
	t.Cleanup(base.Close)
	key := mintCompanionTestKey(t, base, pack, CompanionRoleRigStudio)
	enableCatalogMode(t, base, key)
	host := &fakeStudioHost{}
	s := hostedStudioServer(t, pack, key, harness, host)
	// Hosted harness naming policies come from the authenticated runner binding.
	if harness == wsagent.BackendAgy {
		runner := wsagent.NewRunner(wsagent.Options{Backends: descriptorRegistrations()})
		s.agents = runner
		s.recordReader = newTestRecordReader(wsagent.Record{
			ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: pack, Backend: harness, Lead: true,
		})
		s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{wsmailbox.ReplyID(key): harness}}
		if got := s.connectionDescriptor().aliases.advertised(studioFileDeleteTool); got != "studio_file_delete" {
			t.Fatalf("Agy delete alias = %q", got)
		}
	}
	return s, key, host
}

func TestRigStudioCodeModeBatch(t *testing.T) {
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk} {
		t.Run(harness, func(t *testing.T) {
			s, key, host := newRigStudioCodeModeFixture(t, harness)
			for _, name := range []string{"do", "doc", "studio.view_attachment", studioFileDeleteTool, studioFileRenameTool} {
				aliases := s.connectionDescriptor().aliases
				names := discoveryToolNames(s.filteredTools())
				if !names[aliases.advertised(name)] {
					t.Fatalf("missing direct tool %s: %v", name, names)
				}
			}
			result := runDo(t, s, key, `const clips = ws.studio.std_list();
const template = JSON.parse(ws.studio.std_read({ref:clips[0].ref}));
template.duration = 2 * 1.5;
ws.fs.write({path:"clips-v2/batch.clip2.json",content:JSON.stringify(template)});
const read = ws.fs.read({path:"clips-v2/batch.clip2.json"});
ws.studio.file_rename({from:"clips-v2/batch.clip2.json",to:"clips-v2/renamed.clip2.json"});
			const unpacked = ws.studio.unpack({ref:clips[0].ref,target_key:"copy"});
const materialized = ws.studio.materialize({clip_key:"nod"});
const inspect = ws.studio.inspect();
const preview = ws.studio.preview({action:"seek",time_sec:0.5});
const capture = ws.studio.capture({frames:2,hide_props:true});
return {read,unpacked,materialized,inspect,preview,capture};`)
			value := doValue(t, result).(map[string]any)
			data, err := os.ReadFile(filepath.Join(s.root, "clips-v2/renamed.clip2.json"))
			if err != nil || string(data) != `{"key":"nod","duration":3}` {
				t.Fatalf("batch file: %s %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(s.root, "clips-v2/batch.clip2.json")); !os.IsNotExist(err) {
				t.Fatal("rename source survived", err)
			}
			if !strings.Contains(fmt.Sprint(value["read"]), "duration") || host.unpack[2] != "copy" || host.materializeClipKey != "nod" || !host.hideProps || host.preview.TimeSec == nil || *host.preview.TimeSec != 0.5 {
				t.Fatalf("batch did not reach host: %v %+v", value, host)
			}
			for _, id := range host.replyIDs {
				if id != wsmailbox.ReplyID(key) {
					t.Fatal("foreign host binding", id)
				}
			}
		})
	}
}

func TestRigStudioCodeModeDeleteRequiresDirectCall(t *testing.T) {
	s, key, _ := newRigStudioCodeModeFixture(t, wsagent.BackendAgy)
	path := filepath.Join(s.root, "keep")
	if err := os.WriteFile(path, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	// Static refusal must prevent even the allowed write preceding the delete.
	for _, code := range []string{
		`ws.fs.write({path:"before-delete",content:"x"}); ws.studio.file_delete({path:"keep"});`,
		`ws.studio_file_delete({path:"keep"});`,
	} {
		resp := runDo(t, s, key, code)
		text := doResponseText(resp)
		if !responseIsError(resp) || !strings.Contains(text, "direct") || !strings.Contains(text, "studio.file_delete") {
			t.Fatalf("static delete policy: %s", text)
		}
		if _, err := os.Stat(filepath.Join(s.root, "before-delete")); !os.IsNotExist(err) {
			t.Fatal("preflight allowed side effects", err)
		}
	}
	// Exercise the runtime gate independently of the static validator.
	for _, name := range []string{studioFileDeleteTool, "studio_file_delete"} {
		resp := s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), name, map[string]any{"path": "keep"}, nil), dispatchOptions{doInner: true})
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "direct") {
			t.Fatal("runtime delete gate", name, doResponseText(resp))
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "safe" {
		t.Fatalf("inner delete mutated target %q %v", data, err)
	}
	if text, failed := rigStudioCallTool(t, s, studioFileDeleteTool, map[string]any{"path": "keep"}); failed {
		t.Fatal(text)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("direct delete failed", err)
	}
}

func TestRigStudioCodeModeConfinement(t *testing.T) {
	s, key, _ := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	outside := filepath.Join(filepath.Dir(s.root), "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{"../outside", outside, " ../outside"}
	if err := os.Symlink(outside, filepath.Join(s.root, "link")); err == nil {
		paths = append(paths, "link")
	} else {
		t.Log("symlink unavailable:", err)
	}
	for _, path := range paths {
		raw, _ := json.Marshal(path)
		for _, method := range []string{"read", "write"} {
			// Dynamic argument values ensure runtime confinement is exercised.
			code := fmt.Sprintf(`const p=%s; return ws.fs.%s({path:p,content:"changed"});`, raw, method)
			if method == "read" {
				code = fmt.Sprintf(`const p=%s; return ws.fs.read({path:p});`, raw)
			}
			resp := runDo(t, s, key, code)
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "trace (1 calls,") {
				t.Fatalf("runtime %s(%q): %s", method, path, doResponseText(resp))
			}
		}
	}
	other := mintCompanionTestKey(t, s, t.TempDir(), "")
	otherJSON, _ := json.Marshal(other)
	for _, code := range []string{
		fmt.Sprintf(`const k=%s; ws.fs.write({session_key:k,path:"escape",content:"x"});`, otherJSON),
		fmt.Sprintf(`const k=%s; ws.studio.inspect({session_key:k});`, otherJSON),
		`ws.git.commit({title:"escape",paths:["x"],expected_branch:"x",ai_context:["x"]});`,
		`ws.exec.shell({cmd:"echo escape"});`,
	} {
		resp := runDo(t, s, key, code)
		if !responseIsError(resp) {
			t.Fatal("accepted forbidden call", code, doResponseText(resp))
		}
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
		t.Fatalf("escaped pack %q %v", data, err)
	}
}

func TestRigStudioCodeModeCatalogRenders(t *testing.T) {
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk} {
		t.Run(harness, func(t *testing.T) {
			s, key, _ := newRigStudioCodeModeFixture(t, harness)
			entry, found := s.lookupSession(key)
			block, _, _ := s.codeModeCatalog(key, entry, found)
			render := HostedRender{Harness: harness, ToolNameScheme: wsagent.ToolNameSchemeSanitize}
			t.Cleanup(func() { drainMCPBackground(t) })
			initial, err := RenderWorkerToolCatalog(s.environ(), s.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { drainMCPBackground(t) })
			restore, err := RenderHostedRestoreBundle(s.environ(), s.root, render, key, "restart", nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{block, initial, restore} {
				for _, want := range []string{"<tool-catalog", "declare namespace ws {", "namespace studio {", "function std_list(", "function materialize(", "function capture(", "function view_attachment(", "frames?: number", "namespace fs {", "function read(", "function write(", "studio.file_delete", "direct"} {
					if !strings.Contains(text, want) {
						t.Fatalf("catalog missing %s: %s", want, text)
					}
				}
				for _, forbidden := range []string{"namespace git {", "namespace agent {", "namespace exec {", "function studio_std_list(", "ws.agent.spawn_batch"} {
					if strings.Contains(text, forbidden) {
						t.Fatalf("catalog contains %s: %s", forbidden, text)
					}
				}
			}
			ck, sk := s.codeModeCapabilityKeys(key, entry, found)
			visible := discoveryToolNames(s.codeModeVisibleTools(key, entry, found, ck, sk))
			expected := discoveryToolNames(s.callDiscoveryTools(key, entry, found))
			if len(visible) != len(expected) {
				t.Fatalf("catalog/discovery mismatch %v vs %v", visible, expected)
			}
			for name := range expected {
				if !visible[name] {
					t.Fatal("catalog missing visible tool", name)
				}
			}
			if !s.isCodeModeTier0Tool("studio.view_attachment") || !s.isDirectTool(s.connectionDescriptor(), "studio.view_attachment") {
				t.Fatal("attachment viewing must be direct and tier 0 for Rig Studio")
			}
			leadKey := mintCompanionTestKey(t, s, s.root, "")
			leadEntry, _ := s.lookupSession(leadKey)
			leadBlock, _, _ := s.codeModeCatalog(leadKey, leadEntry, true)
			if strings.Contains(leadBlock, "namespace studio {") || strings.Contains(leadBlock, "function std_list(") {
				t.Fatal("studio leaked to ordinary lead", leadBlock)
			}
		})
	}
}

func TestRigStudioCaptureSchemaParity(t *testing.T) {
	for _, mode := range []string{"direct", "do"} {
		t.Run(mode, func(t *testing.T) {
			setupMailboxTestEnv(t)
			root := t.TempDir()
			base := NewServer(root, "test")
			t.Cleanup(base.Close)
			key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
			if mode == "do" {
				enableCatalogMode(t, base, key)
			}
			host := &fakeStudioHost{}
			s := hostedStudioServer(t, root, key, wsagent.BackendClaude, host)
			for _, tc := range []struct {
				input   string
				invalid string
			}{
				{`{"frames":4,"view":"quad","overlay":"skeletal_trace","trace_steps":12,"format":" JsOn "}`, ""},
				{`{"frames":2.5}`, "frames"},
				{`{"overlay":"skeletal_trace","trace_steps":4.5}`, "trace_steps"},
				{`{"view":"diagonal"}`, "view"},
				{`{"frames":5,"view":"quad"}`, "frames"},
				{`{"times_sec":[0,1],"frames":2}`, "times_sec"},
				{`{"format":"other"}`, ""},
			} {
				before := len(host.replyIDs)
				var text string
				var failed bool
				if mode == "do" {
					resp := runDo(t, s, key, "return ws.studio.capture("+tc.input+");")
					text, failed = doResponseText(resp), responseIsError(resp)
				} else {
					var args map[string]any
					if err := json.Unmarshal([]byte(tc.input), &args); err != nil {
						t.Fatal(err)
					}
					text, failed = rigStudioCallTool(t, s, studioCaptureTool, args)
				}
				calls := len(host.replyIDs) - before
				if tc.invalid != "" {
					if !failed || !strings.Contains(text, tc.invalid) || calls != 0 {
						t.Errorf("%s: expected %s refusal before capture, calls=%d result=%s", tc.input, tc.invalid, calls, text)
					}
				} else if failed || calls != 1 {
					t.Errorf("%s: expected one capture, calls=%d result=%s", tc.input, calls, text)
				}
			}
		})
	}
}
