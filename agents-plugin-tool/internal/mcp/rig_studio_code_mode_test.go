package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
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
				{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0.5,"kind":"detonate","payload":{"radius":2,"nested":{"ids":[1,2]}}}]}`, ""},
				{`{"layered":true,"times_sec":[0,1,2],"layered_preset":"smoke","layered_duration_sec":2}`, ""},
				{`{"layered":true,"times_sec":[0,30]}`, ""},
				{`{"layered_preset":"smoke","times_sec":[0,1]}`, "layered_preset"},
				{`{"layered_events":[{"at_sec":0,"kind":"x"}],"times_sec":[0,1]}`, "layered_events"},
				{`{"layered_duration_sec":5,"times_sec":[0,1]}`, "layered_duration_sec"},
				{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0.5,"kind":"x","payload":[1]}]}`, "layered_events"},
				{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0.5,"kind":"x","payload":"y"}]}`, "layered_events"},
				{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0.5,"kind":"x","bogus":1}]}`, "layered_events"},
				{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":1.5,"kind":"x"}]}`, "at_sec"},
				{`{"layered":true,"times_sec":[0,1],"layered_preset":"smoke","layered_events":[{"at_sec":0,"kind":"x"}]}`, "layered_events"},
				{`{"layered":true,"times_sec":[0,1],"layered_preset":"bogus"}`, "layered_preset"},
				{`{"layered":true,"times_sec":[2,1]}`, "layered"},
				{`{"layered":true,"times_sec":[0,31]}`, "layered"},
				{`{"layered":"true","times_sec":[0,1]}`, "layered"},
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

// installDiskAwareStudioHost wires host so Inspect serves only the cached
// in-memory pack_rev (never disk); only NotifyCompanionStudioFiles rescans
// the pack on disk and refreshes that cached rev (a content hash). Preview
// records the cached rev it observed.
func installDiskAwareStudioHost(host *fakeStudioHost, pack string) (cachedRev func() string, notifyCount func() int, previewRev func() string) {
	var mu sync.Mutex
	// The cached baseline rev is the hash of the pack's initial disk
	// contents, so a notify-before-mutation bug leaves it unchanged and
	// the freshness assertions below fail as they should.
	hashPack := func() string {
		hash := sha256.New()
		_ = filepath.WalkDir(pack, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			if data, readErr := os.ReadFile(path); readErr == nil {
				_, _ = hash.Write([]byte(path))
				_, _ = hash.Write(data)
			}
			return nil
		})
		return fmt.Sprintf("rev-%x", hash.Sum(nil)[:8])
	}
	rev := hashPack()
	notifies := 0
	seenByPreview := ""
	host.inspectFn = func(string) (wsdashboard.CompanionStudioInspect, error) {
		mu.Lock()
		defer mu.Unlock()
		return wsdashboard.CompanionStudioInspect{PackID: "pack-1", PackRev: rev}, nil
	}
	host.notifyFn = func(string) error {
		next := hashPack()
		mu.Lock()
		rev = next
		notifies++
		mu.Unlock()
		return nil
	}
	host.previewFn = func(_ context.Context, _ string, _ wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error) {
		mu.Lock()
		seenByPreview = rev
		mu.Unlock()
		return wsdashboard.CompanionStudioPreviewResult{Connected: false}, nil
	}
	return func() string {
			mu.Lock()
			defer mu.Unlock()
			return rev
		}, func() int {
			mu.Lock()
			defer mu.Unlock()
			return notifies
		}, func() string {
			mu.Lock()
			defer mu.Unlock()
			return seenByPreview
		}
}

func studioNotifiedCount(host *fakeStudioHost) int {
	host.mu.Lock()
	defer host.mu.Unlock()
	return len(host.notified)
}

func TestRigStudioDoFSWriteNotifySameScript(t *testing.T) {
	s, key, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	cachedRev, notifyCount, previewRev := installDiskAwareStudioHost(host, s.root)
	before := cachedRev()
	resp := runDo(t, s, key, `ws.fs.write({path:"clips-v2/new.clip2.json",content:"{\"key\":\"new\"}"}); const insp = ws.studio.inspect({format:"json"}); ws.studio.preview({action:"seek",time_sec:0.5}); return insp;`)
	value := doValue(t, resp).(map[string]any)
	if got := value["pack_rev"]; got == nil || got == before || got != cachedRev() {
		t.Fatalf("same-script inspect pack_rev=%v, before=%q cached=%q", got, before, cachedRev())
	}
	if notifyCount() != 1 || studioNotifiedCount(host) != 1 {
		t.Fatalf("notify count=%d notified=%d, want 1", notifyCount(), studioNotifiedCount(host))
	}
	if previewRev() != value["pack_rev"] {
		t.Fatalf("preview observed rev=%q, inspect=%v", previewRev(), value["pack_rev"])
	}
}

func TestRigStudioDoFSEditNotifySameScript(t *testing.T) {
	s, key, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	seed := filepath.Join(s.root, "clips-v2/seed.clip2.json")
	if err := os.WriteFile(seed, []byte("old-content"), 0600); err != nil {
		t.Fatal(err)
	}
	// Install after seeding so the cached baseline hash covers the seed
	// bytes: a notify erroneously fired before the edit would rescan the
	// unchanged seed and leave pack_rev at the baseline.
	cachedRev, notifyCount, _ := installDiskAwareStudioHost(host, s.root)
	before := cachedRev()
	resp := runDo(t, s, key, `ws.fs.edit({path:"clips-v2/seed.clip2.json",edits:[{oldText:"old-content",newText:"new-content"}]}); const insp = ws.studio.inspect({format:"json"}); return insp;`)
	value := doValue(t, resp).(map[string]any)
	if got := value["pack_rev"]; got == nil || got == before || got != cachedRev() {
		t.Fatalf("same-script inspect pack_rev=%v, before=%q cached=%q", got, before, cachedRev())
	}
	if notifyCount() != 1 || studioNotifiedCount(host) != 1 {
		t.Fatalf("notify count=%d notified=%d, want 1", notifyCount(), studioNotifiedCount(host))
	}
	if data, err := os.ReadFile(seed); err != nil || string(data) != "new-content" {
		t.Fatalf("edited file = %q, %v", data, err)
	}
}

func TestRigStudioDirectFSWriteNotifyAndErrorNote(t *testing.T) {
	s, _, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	text, failed := rigStudioCallTool(t, s, "fs.write", map[string]any{"path": "clips-v2/direct.clip2.json", "content": "one"})
	if failed || strings.Contains(text, "studio refresh note") {
		t.Fatalf("direct write = %q failed=%v", text, failed)
	}
	if n := studioNotifiedCount(host); n != 1 {
		t.Fatalf("direct write notify count=%d, want 1", n)
	}
	host.mu.Lock()
	host.notifyErr = errors.New("rescan boom")
	host.mu.Unlock()
	text, failed = rigStudioCallTool(t, s, "fs.edit", map[string]any{"path": "clips-v2/direct.clip2.json", "edits": []any{map[string]any{"oldText": "one", "newText": "two"}}})
	if failed {
		t.Fatalf("direct edit failed despite completed write: %s", text)
	}
	if !strings.Contains(text, "studio refresh note: rescan boom") {
		t.Fatalf("direct edit text=%q, want studio refresh note", text)
	}
	if n := studioNotifiedCount(host); n != 2 {
		t.Fatalf("direct edit notify count=%d, want 2", n)
	}
	if data, err := os.ReadFile(filepath.Join(s.root, "clips-v2/direct.clip2.json")); err != nil || string(data) != "two" {
		t.Fatalf("edited file = %q, %v", data, err)
	}
}

func TestFSWriteNotifySkippedNonRigStudio(t *testing.T) {
	s, key, _ := doFileServer(t)
	host := &fakeStudioHost{}
	s.studio = host
	resp := runDo(t, s, key, `return ws.fs.write({path:"plain.txt",content:"hi"});`)
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	if strings.Contains(doResponseText(resp), "studio refresh note") {
		t.Fatalf("non-Rig-Studio write got spurious note: %s", doResponseText(resp))
	}
	if n := studioNotifiedCount(host); n != 0 {
		t.Fatalf("non-Rig-Studio write notify count=%d, want 0", n)
	}
	if data, err := os.ReadFile(filepath.Join(s.root, "plain.txt")); err != nil || string(data) != "hi" {
		t.Fatalf("plain.txt = %q, %v", data, err)
	}
}

func TestRigStudioFSWriteNilStudioSkipsNotify(t *testing.T) {
	s, _, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	s.studio = nil
	text, failed := rigStudioCallTool(t, s, "fs.write", map[string]any{"path": "clips-v2/nil-host.clip2.json", "content": "x"})
	if failed || strings.Contains(text, "studio refresh note") {
		t.Fatalf("nil-studio write = %q failed=%v", text, failed)
	}
	if n := studioNotifiedCount(host); n != 0 {
		t.Fatalf("nil-studio write notify count=%d, want 0", n)
	}
	if data, err := os.ReadFile(filepath.Join(s.root, "clips-v2/nil-host.clip2.json")); err != nil || string(data) != "x" {
		t.Fatalf("nil-host file = %q, %v", data, err)
	}
}

func TestRigStudioDoFSWriteJSONNotifyErrorKeepsValidJSON(t *testing.T) {
	s, key, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	host.mu.Lock()
	host.notifyErr = errors.New("rescan boom")
	host.mu.Unlock()
	resp := runDo(t, s, key, `const w = ws.fs.write({path:"clips-v2/jwrite.clip2.json",content:"x",format:"json"}); const insp = ws.studio.inspect({format:"json"}); return {w, rev: insp.pack_rev, after: true};`)
	value := doValue(t, resp).(map[string]any)
	if value["after"] != true {
		t.Fatalf("subsequent ws/do step did not execute: %v", value)
	}
	w, ok := value["w"].(map[string]any)
	if !ok {
		t.Fatalf("format=json write result is not a JSON object: %v", value["w"])
	}
	if w["path"] != "clips-v2/jwrite.clip2.json" {
		t.Fatalf("write result lost its path field: %v", w)
	}
	if warning, _ := w["warning"].(string); !strings.Contains(warning, "rescan boom") {
		t.Fatalf("write result warning=%q, want rescan boom advisory", warning)
	}
	if data, err := os.ReadFile(filepath.Join(s.root, "clips-v2/jwrite.clip2.json")); err != nil || string(data) != "x" {
		t.Fatalf("written file = %q, %v", data, err)
	}
}

func TestRigStudioDoFSEditJSONNotifyErrorKeepsValidJSON(t *testing.T) {
	s, key, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	seed := filepath.Join(s.root, "clips-v2/jedit.clip2.json")
	if err := os.WriteFile(seed, []byte("old-content"), 0600); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.notifyErr = errors.New("rescan boom")
	host.mu.Unlock()
	resp := runDo(t, s, key, `const e = ws.fs.edit({path:"clips-v2/jedit.clip2.json",edits:[{oldText:"old-content",newText:"new-content"}],format:"json"}); const insp = ws.studio.inspect({format:"json"}); return {e, rev: insp.pack_rev, after: true};`)
	value := doValue(t, resp).(map[string]any)
	if value["after"] != true {
		t.Fatalf("subsequent ws/do step did not execute: %v", value)
	}
	e, ok := value["e"].(map[string]any)
	if !ok {
		t.Fatalf("format=json edit result is not a JSON object: %v", value["e"])
	}
	if e["changed"] != true || e["path"] != "clips-v2/jedit.clip2.json" {
		t.Fatalf("edit result lost its fields: %v", e)
	}
	if warning, _ := e["warning"].(string); !strings.Contains(warning, "rescan boom") {
		t.Fatalf("edit result warning=%q, want rescan boom advisory", warning)
	}
	if data, err := os.ReadFile(seed); err != nil || string(data) != "new-content" {
		t.Fatalf("edited file = %q, %v", data, err)
	}
}

// TestRigStudioFSWriteReleasesAuthorityBeforeNotify proves the synchronous
// Studio notify runs only after write authority has been released, and that
// release runs exactly once on both success and mutation-error paths. The
// notify callback itself is the causal barrier: it records the held state
// at invocation time, so no sleeps or polling are needed. It calls
// callFSWrite directly (the server_fs_write_test pattern) because the
// dispatch gate would reject this synthetic binding before admission.
func TestRigStudioFSWriteReleasesAuthorityBeforeNotify(t *testing.T) {
	s, _, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	var mu sync.Mutex
	held := false
	holds, releases, notifyCalls := 0, 0, 0
	notifyHeld := true
	s.fileWrites = &FileWriteSession{
		Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite,
		HoldAuthority: func() func() {
			mu.Lock()
			held = true
			holds++
			mu.Unlock()
			return func() {
				mu.Lock()
				releases++
				held = false
				mu.Unlock()
			}
		},
	}
	host.notifyFn = func(string) error {
		mu.Lock()
		defer mu.Unlock()
		notifyCalls++
		notifyHeld = held
		return nil
	}
	write := func(args map[string]any) string {
		resp := s.callFSWrite(context.Background(), json.RawMessage("1"), "fs.write", args, map[string]any{mcpframe.ToolCallIDMeta: "p1"}, dispatchOptions{})
		raw, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if out := write(map[string]any{"path": "clips-v2/p1.clip2.json", "content": "x"}); !strings.Contains(out, "created") {
		t.Fatalf("callFSWrite write = %s", out)
	}
	mu.Lock()
	gotHolds, gotReleases, gotNotifyCalls, gotNotifyHeld := holds, releases, notifyCalls, notifyHeld
	mu.Unlock()
	if gotNotifyCalls != 1 || gotNotifyHeld {
		t.Fatalf("notify calls=%d heldAtNotify=%v, want 1/false (authority released before notify)", gotNotifyCalls, gotNotifyHeld)
	}
	if gotHolds != 1 || gotReleases != 1 {
		t.Fatalf("holds=%d releases=%d, want exactly 1/1", gotHolds, gotReleases)
	}
	// Mutation-error path: the deferred cleanup must still release exactly
	// once, and no notify may fire for a write that did not land.
	if out := write(map[string]any{"path": "clips-v2/p1.clip2.json", "content": "y", "expected_sha256": strings.Repeat("0", 64)}); !strings.Contains(out, "conflict") {
		t.Fatalf("expected hash conflict, got %s", out)
	}
	mu.Lock()
	gotHolds, gotReleases, gotNotifyCalls = holds, releases, notifyCalls
	mu.Unlock()
	if gotHolds != 2 || gotReleases != 2 || gotNotifyCalls != 1 {
		t.Fatalf("after failed write holds=%d releases=%d notify=%d, want 2/2/1 (deferred exactly-once, no notify)", gotHolds, gotReleases, gotNotifyCalls)
	}
}
