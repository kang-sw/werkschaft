package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type fakeStudioHost struct {
	mu                      sync.Mutex
	replyIDs                []string
	notified                []string
	notifyErr               error
	notifyFn                func(string) error
	inspectFn               func(string) (wsdashboard.CompanionStudioInspect, error)
	previewFn               func(context.Context, string, wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error)
	materializeFn           func(string, string, bool) (wsdashboard.CompanionStudioMaterializeResult, error)
	materializeReplyID      string
	materializeClipKey      string
	materializeStateMachine bool
	unpack                  [4]string
	overw                   bool
	captureResult           wsdashboard.CompanionStudioCaptureResult
	captureErr              error
	captureOptions          wsdashboard.CompanionStudioCaptureOptions
	hideProps               bool
	preview                 wsdashboard.CompanionStudioPreviewCommand
}

func (f *fakeStudioHost) CompanionStudioStdList() []wsdashboard.CompanionStudioStdClip {
	return []wsdashboard.CompanionStudioStdClip{{Ref: "std:motion/nod", Key: "nod", Steps: 2}}
}

func (f *fakeStudioHost) CompanionStudioStdRead(ref string) ([]byte, error) {
	if ref != "std:motion/nod" {
		return nil, errors.New("unknown std ref")
	}
	return []byte(`{"key":"nod"}`), nil
}

func (f *fakeStudioHost) CompanionStudioUnpack(replyID, ref, targetKey, sentinel string, overwrite bool) (wsdashboard.CompanionStudioUnpackResult, error) {
	f.replyIDs = append(f.replyIDs, replyID)
	f.unpack, f.overw = [4]string{replyID, ref, targetKey, sentinel}, overwrite
	if targetKey == "taken" && !overwrite {
		return wsdashboard.CompanionStudioUnpackResult{}, errors.New("already exists")
	}
	key := targetKey
	if key == "" {
		key = sentinel
	}
	return wsdashboard.CompanionStudioUnpackResult{Ref: ref, Key: key, Path: "clips-v2/" + key + ".clip2.json"}, nil
}

func (f *fakeStudioHost) CompanionStudioMaterialize(replyID, clipKey string, stateMachine bool) (wsdashboard.CompanionStudioMaterializeResult, error) {
	f.mu.Lock()
	f.replyIDs = append(f.replyIDs, replyID)
	f.materializeReplyID = replyID
	f.materializeClipKey = clipKey
	f.materializeStateMachine = stateMachine
	fn := f.materializeFn
	f.mu.Unlock()
	if fn != nil {
		return fn(replyID, clipKey, stateMachine)
	}
	if (clipKey == "" && !stateMachine) || (clipKey != "" && stateMachine) {
		return wsdashboard.CompanionStudioMaterializeResult{}, errors.New("specify either clip_key or state_machine")
	}
	if stateMachine {
		return wsdashboard.CompanionStudioMaterializeResult{Kind: "state_machine", Path: "state-machine.js", PackRev: "rev-1"}, nil
	}
	return wsdashboard.CompanionStudioMaterializeResult{Kind: "clip_v2", Key: clipKey, Slot: "action", Path: "clips-v2/" + clipKey + ".clip2.json", PackRev: "rev-1"}, nil
}

func (f *fakeStudioHost) CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error) {
	f.mu.Lock()
	f.replyIDs = append(f.replyIDs, replyID)
	fn := f.inspectFn
	f.mu.Unlock()
	if fn != nil {
		return fn(replyID)
	}
	return wsdashboard.CompanionStudioInspect{PackID: "pack-1", LocalClips: []string{"wave"}}, nil
}

func (f *fakeStudioHost) CompanionStudioPreview(ctx context.Context, replyID string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error) {
	f.mu.Lock()
	f.replyIDs = append(f.replyIDs, replyID)
	f.preview = cmd
	fn := f.previewFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, replyID, cmd)
	}
	return wsdashboard.CompanionStudioPreviewResult{Connected: false}, nil
}

func (f *fakeStudioHost) NotifyCompanionStudioFiles(replyID string) error {
	f.mu.Lock()
	f.replyIDs = append(f.replyIDs, replyID)
	f.notified = append(f.notified, replyID)
	fn := f.notifyFn
	err := f.notifyErr
	f.mu.Unlock()
	if fn != nil {
		return fn(replyID)
	}
	return err
}

func (f *fakeStudioHost) CompanionStudioCapture(_ context.Context, replyID string, opts wsdashboard.CompanionStudioCaptureOptions) (wsdashboard.CompanionStudioCaptureResult, error) {
	f.replyIDs = append(f.replyIDs, replyID)
	f.captureOptions = opts
	f.hideProps = opts.HideProps
	result := f.captureResult
	result.HideProps = opts.HideProps
	return result, f.captureErr
}

func hostedStudioServer(t *testing.T, root, key, harness string, host StudioHost) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Harness: harness, Conversation: wsmailbox.ReplyID(key), Studio: host,
		Env: []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key},
	})
	t.Cleanup(s.Close)
	return s
}

func TestStudioToolsOnRigStudioConnection(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	for _, harness := range []string{wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk, wsagent.BackendClaude} {
		host := &fakeStudioHost{}
		s := hostedStudioServer(t, root, key, harness, host)
		if text, failed := rigStudioCallTool(t, s, "studio.std_list", map[string]any{"format": "json"}); failed || !strings.Contains(text, `"ref":"std:motion/nod"`) {
			t.Fatalf("%s std_list json = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.std_list", map[string]any{}); failed || strings.HasPrefix(text, "[") || !strings.Contains(text, "std:motion/nod key=nod") {
			t.Fatalf("%s std_list text = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.std_read", map[string]any{"ref": "std:motion/nod"}); failed || text != `{"key":"nod"}` {
			t.Fatalf("%s std_read = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.std_read", map[string]any{"ref": "std:../x"}); !failed || !strings.Contains(text, "unknown std ref") {
			t.Fatalf("%s std_read bad ref = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.unpack", map[string]any{"ref": "std:motion/nod", "target_key": "mine"}); failed || strings.HasPrefix(text, "{") || !strings.Contains(text, "key mine") {
			t.Fatalf("%s unpack text = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.unpack", map[string]any{"ref": "std:motion/nod", "target_key": "mine", "overwrite": true, "format": "json"}); failed || !strings.Contains(text, `"key":"mine"`) {
			t.Fatalf("%s unpack json = %v %s", harness, failed, text)
		}
		if host.unpack != [4]string{wsmailbox.ReplyID(key), "std:motion/nod", "mine", ""} || !host.overw {
			t.Fatalf("%s unpack args = %v %v", harness, host.unpack, host.overw)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.unpack", map[string]any{"ref": "std:motion/laptop_work", "sentinel": "laptop_work", "format": "json"}); failed || !strings.Contains(text, `"key":"laptop_work"`) || !strings.Contains(text, `"path":"clips-v2/laptop_work.clip2.json"`) {
			t.Fatalf("%s sentinel unpack = %v %s", harness, failed, text)
		}
		if host.unpack != [4]string{wsmailbox.ReplyID(key), "std:motion/laptop_work", "", "laptop_work"} {
			t.Fatalf("%s sentinel unpack args = %v", harness, host.unpack)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.unpack", map[string]any{"ref": "std:motion/nod", "target_key": "taken"}); !failed || !strings.Contains(text, "already exists") {
			t.Fatalf("%s unpack collision = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.materialize", map[string]any{"clip_key": "nod"}); failed || strings.HasPrefix(text, "{") || !strings.Contains(text, "materialized clip_v2 nod slot=action -> clips-v2/nod.clip2.json (pack_rev rev-1)") {
			t.Fatalf("%s materialize clip text = %v %s", harness, failed, text)
		}
		if host.materializeReplyID != wsmailbox.ReplyID(key) || host.materializeClipKey != "nod" || host.materializeStateMachine {
			t.Fatalf("%s materialize clip args = %q %q %v", harness, host.materializeReplyID, host.materializeClipKey, host.materializeStateMachine)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.materialize", map[string]any{"state_machine": true, "format": "json"}); failed || !strings.Contains(text, `"kind":"state_machine"`) || !strings.Contains(text, `"path":"state-machine.js"`) || strings.Contains(text, `"key":`) {
			t.Fatalf("%s materialize sm json = %v %s", harness, failed, text)
		}
		if !host.materializeStateMachine || host.materializeClipKey != "" {
			t.Fatalf("%s materialize sm args = %q %v", harness, host.materializeClipKey, host.materializeStateMachine)
		}
		host.materializeFn = func(string, string, bool) (wsdashboard.CompanionStudioMaterializeResult, error) {
			return wsdashboard.CompanionStudioMaterializeResult{Kind: "clip_v2", Key: "nod", Slot: "sentinel", Path: "clips-v2/nod.clip2.json", PackRev: "rev-2", AlreadyLocal: true}, nil
		}
		if text, failed := rigStudioCallTool(t, s, "studio.materialize", map[string]any{"clip_key": "nod"}); failed || !strings.Contains(text, "already local clip_v2 nod slot=sentinel -> clips-v2/nod.clip2.json (pack_rev rev-2)") {
			t.Fatalf("%s materialize already_local text = %v %s", harness, failed, text)
		}
		host.materializeFn = nil
		for _, bad := range []map[string]any{{}, {"clip_key": "   "}, {"state_machine": false}, {"clip_key": "nod", "state_machine": true}, {"state_machine": "true"}, {"clip_key": 123}} {
			before := len(host.replyIDs)
			if text, failed := rigStudioCallTool(t, s, "studio.materialize", bad); !failed || len(host.replyIDs) != before {
				t.Fatalf("%s materialize invalid args %v accepted: %s", harness, bad, text)
			}
		}
		host.materializeFn = func(string, string, bool) (wsdashboard.CompanionStudioMaterializeResult, error) {
			return wsdashboard.CompanionStudioMaterializeResult{}, errors.New("clip not inherited")
		}
		if text, failed := rigStudioCallTool(t, s, "studio.materialize", map[string]any{"clip_key": "missing"}); !failed || !strings.Contains(text, "clip not inherited") {
			t.Fatalf("%s materialize backend err = %v %s", harness, failed, text)
		}
		host.materializeFn = nil
		host.inspectFn = func(string) (wsdashboard.CompanionStudioInspect, error) {
			return wsdashboard.CompanionStudioInspect{
				PackID:             "pack-1",
				PackRev:            "rev-3",
				InheritedClips:     []string{"nod", "sit_idle"},
				StateMachineSource: "base",
				LocalClips:         []string{"wave"},
				CatalogActions:     []string{"wave"},
			}, nil
		}
		if text, failed := rigStudioCallTool(t, s, "studio.inspect", map[string]any{"format": "json"}); failed || !strings.Contains(text, `"local_clips_v2":["wave"]`) || !strings.Contains(text, `"inherited_clips_v2":["nod","sit_idle"]`) || !strings.Contains(text, `"state_machine_source":"base"`) {
			t.Fatalf("%s inspect json = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.inspect", map[string]any{}); failed || strings.HasPrefix(text, "{") || !strings.Contains(text, "local_clips_v2: wave") || !strings.Contains(text, "inherited_clips_v2: nod, sit_idle") || !strings.Contains(text, "state_machine_source: base") {
			t.Fatalf("%s inspect text = %v %s", harness, failed, text)
		}
		host.inspectFn = nil
		if text, failed := rigStudioCallTool(t, s, "studio.preview", map[string]any{"action": "seek", "time_sec": 1.5, "format": "json"}); failed || !strings.Contains(text, `"connected":false`) {
			t.Fatalf("%s preview json = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.preview", map[string]any{"action": "seek", "time_sec": 1.5}); failed || strings.HasPrefix(text, "{") || !strings.Contains(text, "connected=false") {
			t.Fatalf("%s preview text = %v %s", harness, failed, text)
		}
		if host.preview.Action != "seek" || host.preview.TimeSec == nil || *host.preview.TimeSec != 1.5 {
			t.Fatalf("%s preview cmd = %+v", harness, host.preview)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.preview", map[string]any{"action": "seek", "time_sec": "soon"}); !failed {
			t.Fatalf("%s preview string time_sec accepted: %s", harness, text)
		}
		for _, args := range []map[string]any{{}, {"hide_props": false}, {"hide_props": true, "format": "json"}} {
			text, failed := rigStudioCallTool(t, s, "studio.capture", args)
			want, _ := args["hide_props"].(bool)
			if failed || !strings.Contains(text, `"connected":false`) || host.hideProps != want {
				t.Fatalf("%s capture(%v) = %v %s, hideProps=%v", harness, args, failed, text, host.hideProps)
			}
		}
		for _, bad := range []any{"true", 1, nil} {
			before := len(host.replyIDs)
			if text, failed := rigStudioCallTool(t, s, "studio.capture", map[string]any{"hide_props": bad}); !failed || len(host.replyIDs) != before {
				t.Fatalf("%s capture accepted invalid hide_props %v: %s", harness, bad, text)
			}
		}
		host.captureResult = wsdashboard.CompanionStudioCaptureResult{Connected: true, Captured: true, CaptureID: "capture-1", AttachmentPath: "/attachments/capture.png", Width: 1024, Height: 1024}
		if text, failed := rigStudioCallTool(t, s, "studio.capture", map[string]any{"format": "json"}); failed || !strings.Contains(text, `"attachment_path":"/attachments/capture.png"`) || !strings.Contains(text, `"captured":true`) {
			t.Fatalf("%s capture result = %v %s", harness, failed, text)
		}
		host.captureErr = errors.New("capture failed")
		if text, failed := rigStudioCallTool(t, s, "studio.capture", map[string]any{}); !failed || !strings.Contains(text, "capture failed") {
			t.Fatalf("%s capture error = %v %s", harness, failed, text)
		}
		for _, id := range host.replyIDs {
			if id != wsmailbox.ReplyID(key) {
				t.Fatalf("%s studio call bound to %q, want connection reply id", harness, id)
			}
		}
		// M2: a supplied key naming any other session cannot switch the binding.
		other := mintCompanionTestKey(t, NewServer(root, "test"), t.TempDir(), CompanionRoleRigStudio)
		if text, failed := rigStudioCallTool(t, s, "studio.capture", map[string]any{"session_key": other}); !failed {
			t.Fatalf("%s foreign session_key accepted: %s", harness, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.materialize", map[string]any{"clip_key": "nod", "session_key": other}); !failed {
			t.Fatalf("%s materialize foreign session_key accepted: %s", harness, text)
		}
	}
}

func TestStudioToolsHiddenAndRefusedOffRigStudio(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	base := NewServer(root, "test")
	for _, role := range []string{"", CompanionRoleBody, CompanionRoleWork} {
		key := mintCompanionTestKey(t, base, root, role)
		host := &fakeStudioHost{}
		s := hostedStudioServer(t, root, key, wsagent.BackendClaude, host)
		aliases := s.connectionDescriptor().aliases
		for _, tool := range s.filteredTools() {
			if name := aliases.canonical(tool["name"].(string)); isStudioTool(name) {
				t.Fatalf("role %q lists %s", role, name)
			}
		}
		entry, _ := s.lookupSession(key)
		for name := range discoveryToolNames(s.callDiscoveryTools(key, entry, true)) {
			if isStudioTool(name) {
				t.Fatalf("role %q discovers %s", role, name)
			}
		}
		for _, name := range []string{"studio.std_list", "studio.std_read", "studio.inspect", "studio.unpack", "studio.materialize", "studio.preview", "studio.capture"} {
			if text, failed := rigStudioCallTool(t, s, name, map[string]any{"ref": "std:motion/nod", "action": "play"}); !failed {
				t.Fatalf("role %q called %s: %s", role, name, text)
			}
		}
		if len(host.replyIDs) != 0 {
			t.Fatalf("role %q reached the studio host: %v", role, host.replyIDs)
		}
	}
	// A keyless unhosted connection cannot reach the studio host either.
	host := &fakeStudioHost{}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Studio: host})
	if text, failed := rigStudioCallTool(t, s, "studio.inspect", map[string]any{}); !failed || len(host.replyIDs) != 0 {
		t.Fatalf("keyless studio.inspect = %v %s", failed, text)
	}
}

// M1/M2/M6: the hosted Studio connection's own binding confines every fs call,
// whatever key, padding, or symlink the caller supplies.
func TestRigStudioConnectionBindingAndSymlinkEscapes(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	parent := t.TempDir()
	pack := filepath.Join(parent, "pack")
	otherRoot := filepath.Join(parent, "other")
	for _, dir := range []string{filepath.Join(pack, "clips-v2"), otherRoot, filepath.Join(parent, "outdir")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(parent, "x")
	if err := os.WriteFile(secret, []byte("top-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherRoot, "o.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "outdir"), filepath.Join(pack, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "missing-target"), filepath.Join(pack, "dangling")); err != nil {
		t.Fatal(err)
	}
	base := NewServer(pack, "test")
	key := mintCompanionTestKey(t, base, pack, CompanionRoleRigStudio)
	otherLead := mintCompanionTestKey(t, base, otherRoot, "")
	s := hostedStudioServer(t, pack, key, wsagent.BackendClaude, &fakeStudioHost{})

	if text, failed := rigStudioCallTool(t, s, "fs.write", map[string]any{"path": "clips-v2/ok.clip2.json", "content": "{}"}); failed {
		t.Fatalf("hosted keyless write = %s", text)
	}
	if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": "clips-v2/ok.clip2.json", "session_key": key}); failed {
		t.Fatalf("hosted own-key read = %s", text)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		// M2: another valid session's key cannot switch root.
		{"fs.read", map[string]any{"session_key": otherLead, "path": "o.txt"}},
		{"fs.list", map[string]any{"session_key": otherLead, "path": "."}},
		{"fs.write", map[string]any{"session_key": otherLead, "path": "o.txt", "content": "x"}},
		// M1: padded paths are refused before wsfs trims them.
		{"fs.read", map[string]any{"path": " ../x"}},
		{"fs.write", map[string]any{"path": " ../x", "content": "x"}},
		{"fs.write", map[string]any{"path": "../x ", "content": "x"}},
		{"fs.edit", map[string]any{"path": "\t../x", "edits": []map[string]string{{"oldText": "top", "newText": "bot"}}}},
		// M6: symlinked directories and dangling links that leave the pack.
		{"fs.write", map[string]any{"path": "dirlink/new.txt", "content": "x"}},
		{"fs.list", map[string]any{"path": "dirlink"}},
		{"fs.write", map[string]any{"path": "dangling", "content": "x"}},
		{"fs.grep", map[string]any{"path": "dirlink", "pattern": "."}},
	} {
		if text, failed := rigStudioCallTool(t, s, tc.tool, tc.args); !failed {
			t.Fatalf("%s(%v) unexpectedly succeeded: %s", tc.tool, tc.args, text)
		}
	}
	for _, path := range []string{filepath.Join(parent, "outdir", "new.txt"), filepath.Join(parent, "missing-target")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("escape wrote %s: %v", path, err)
		}
	}
	if data, _ := os.ReadFile(secret); string(data) != "top-secret\n" {
		t.Fatalf("secret mutated: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(otherRoot, "o.txt")); string(data) != "other\n" {
		t.Fatalf("other root mutated: %q", data)
	}
	// Authority: everything outside the Studio set stays refused on the
	// hosted connection, with or without a key.
	for _, tool := range []string{"exec.shell", "exec.run", "git.status", "git.commit", "tickets.query", "agent.spawn", "agent.spawn_playbook", "whiteboard.update", "worktree.acquire", "note.query", "call"} {
		for _, args := range []map[string]any{{}, {"session_key": key}} {
			if text, failed := rigStudioCallTool(t, s, tool, args); !failed {
				t.Fatalf("%s(%v) unexpectedly succeeded on Rig Studio: %s", tool, args, text)
			}
		}
	}
}

func TestStudioInspectTextIncludesCompleteAwareness(t *testing.T) {
	t.Parallel()

	raw := `{"selection":{"selected_at_s":1.25,"selected_bone":"leftHand","selected_prop":"laptop","selected_key_id":"key-7","camera":{"preset":"face","position":[1,2,3],"target":[0,1,0]},"locked_keyframes":[],"draft_pose":{"dirty":true,"auto_key":false,"draft_at_s":1.25,"deltas":[]}},"last_capture":{"capture_id":"capture-1","filename":"0123456789abcdef-1.png","attachment_path":"/attachments/0123456789abcdef-1.png","attachment_url":"/s/studio/attachment/0123456789abcdef-1.png","captured_at":"2026-12-05T10:00:00Z","clip_key":"wave","playhead_s":1.25,"context_rev":42,"hide_props":true,"focus_source":"selected_bone"}}`
	var fixture map[string]any
	if err := json.Unmarshal([]byte(raw), &fixture); err != nil {
		t.Fatal(err)
	}
	selection := fixture["selection"].(map[string]any)
	draft := selection["draft_pose"].(map[string]any)
	// More than the ambient excerpt limit: inspect must retain the full packet.
	for i := 0; i < 32; i++ {
		selection["locked_keyframes"] = append(selection["locked_keyframes"].([]any), map[string]any{"key_id": fmt.Sprintf("key-%d", i), "t_s": float64(i), "bones": []any{"leftHand"}})
		draft["deltas"] = append(draft["deltas"].([]any), map[string]any{"path": fmt.Sprintf("bones.leftHand.%d", i), "before": float64(0), "after": float64(i)})
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot wsdashboard.CompanionStudioInspect
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	text := studioInspectText(snapshot)
	_, payload, ok := strings.Cut(text, "awareness: ")
	if !ok {
		t.Fatalf("missing awareness: %s", text)
	}
	payload, _, _ = strings.Cut(payload, "\n")
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range selection {
		if !reflect.DeepEqual(got[key], want) {
			t.Errorf("awareness %s = %v, want %v", key, got[key], want)
		}
	}
	if !reflect.DeepEqual(got["last_capture"], fixture["last_capture"]) {
		t.Errorf("capture = %v, want %v", got["last_capture"], fixture["last_capture"])
	}
}

func TestStudioCaptureOptionParsing(t *testing.T) {
	t.Parallel()

	for _, hide := range []bool{false, true} {
		opts, err := parseStudioCaptureOptions(map[string]any{"hide_props": hide})
		if err != nil || opts.HideProps != hide {
			t.Fatalf("hide_props=%v options=%+v err=%v", hide, opts, err)
		}
	}

	for _, raw := range []string{`{"hide_props":"true"}`, `{"hide_props":null}`, `{"frames":2.5}`, `{"frames":"2"}`, `{"frames":true}`, `{"frames":null}`, `{"frames":1}`, `{"frames":13}`, `{"frames":7}`, `{"frames":5,"view":"quad"}`, `{"frames":2,"times_sec":[]}`, `{"start_sec":0}`, `{"end_sec":1}`, `{"frames":2,"start_sec":-1}`, `{"frames":2,"start_sec":601}`, `{"frames":2,"end_sec":0}`, `{"frames":2,"end_sec":601}`, `{"frames":2,"start_sec":2,"end_sec":1}`, `{"start_sec":"0"}`, `{"end_sec":false}`, `{"times_sec":[]}`, `{"times_sec":[0]}`, `{"times_sec":[0,601]}`, `{"times_sec":[0,-1]}`, `{"times_sec":[0,null]}`, `{"times_sec":[0,"1"]}`, `{"times_sec":false}`, `{"view":"unknown"}`, `{"view":1}`} {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		if _, err := parseStudioCaptureOptions(args); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"frames":6}`, `{"frames":4,"view":"quad"}`, `{"frames":12,"view":"current"}`, `{"times_sec":[1,0],"view":"side"}`, `{"frames":2,"start_sec":0,"end_sec":600}`} {
		var args map[string]any
		_ = json.Unmarshal([]byte(raw), &args)
		if _, err := parseStudioCaptureOptions(args); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestStudioCaptureTraceOptions(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	host := &fakeStudioHost{}
	server := hostedStudioServer(t, root, key, wsagent.BackendCodex, host)
	args := map[string]any{"overlay": "skeletal_trace", "trace_steps": float64(16), "trace_bones": "full"}
	if text, failed := rigStudioCallTool(t, server, "studio.capture", args); failed {
		t.Fatal(text)
	}
	got := host.captureOptions
	if got.Overlay != "skeletal_trace" || got.TraceSteps == nil || *got.TraceSteps != 16 || got.TraceBones != "full" {
		t.Fatalf("host options: %+v", got)
	}
	for _, raw := range []string{
		`{"overlay":"bad"}`, `{"trace_steps":12}`, `{"trace_bones":"key"}`,
		`{"overlay":"skeletal_trace","trace_steps":3}`, `{"overlay":"skeletal_trace","trace_steps":25}`,
		`{"overlay":"skeletal_trace","trace_steps":4.5}`, `{"overlay":"skeletal_trace","trace_bones":"bad"}`,
		`{"overlay":true}`, `{"trace_steps":"12"}`, `{"trace_steps":null}`, `{"trace_bones":[]}`,
	} {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		if _, err := parseStudioCaptureOptions(args); err == nil || !strings.HasPrefix(err.Error(), "studio.capture: ") {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
}

func TestStudioCaptureLayeredOptions(t *testing.T) {
	decode := func(raw string) map[string]any {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		return args
	}
	// Accepted shapes: omitted/false layered fields keep the solo behavior
	// byte-for-byte at the options layer, while layered:true carries the
	// exact snake_case input (nested payloads preserved verbatim).
	for _, raw := range []string{
		`{}`,
		`{"layered":false,"times_sec":[2,1]}`, // solo sequences may decrease; only layered is forward-only
		`{"layered_preset":"","times_sec":[0,1]}`,
		`{"layered":true,"times_sec":[0,1,1,30]}`,
		`{"layered":true,"times_sec":[0,2],"layered_preset":"smoke","layered_duration_sec":2}`,
		`{"layered":true,"times_sec":[0,2],"layered_preset":" smoke ","layered_duration_sec":5}`,
		`{"layered":true,"times_sec":[0,1],"layered_duration_sec":30}`,
		`{"layered":true,"view":"quad","times_sec":[0,1,2,3]}`,
		`{"layered":true,"view":"front_side","times_sec":[0,1,2,3,4,5]}`,
		`{"layered":true,"view":"current","times_sec":[0,1,2,3,4,5,6,7,8,9,10,11]}`,
		`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"start"},{"at_sec":1,"kind":"detonate","payload":{"radius":2,"nested":{"ids":[1,2]}}}] }`,
		`{"layered":true,"times_sec":[0,1],"layered_duration_sec":5,"layered_events":[{"at_sec":5,"kind":"late"}]}`,
	} {
		if _, err := parseStudioCaptureOptions(decode(raw)); err != nil {
			t.Errorf("rejected %s: %v", raw, err)
		}
	}
	opts, err := parseStudioCaptureOptions(decode(`{"layered":true,"times_sec":[0,1,1,2],"layered_events":[{"at_sec":0,"kind":"start"},{"at_sec":2,"kind":"detonate","payload":{"radius":2,"nested":{"ids":[1,2]}}}]}`))
	if err != nil || !opts.Layered || opts.LayeredPreset != "" || opts.LayeredDurationSec != nil || len(opts.LayeredEvents) != 2 {
		t.Fatalf("layered options %+v err=%v", opts, err)
	}
	if opts.LayeredEvents[0].AtSec != 0 || opts.LayeredEvents[0].Kind != "start" || opts.LayeredEvents[0].Payload != nil ||
		opts.LayeredEvents[1].AtSec != 2 || opts.LayeredEvents[1].Kind != "detonate" ||
		opts.LayeredEvents[1].Payload["radius"] != float64(2) ||
		!reflect.DeepEqual(opts.LayeredEvents[1].Payload["nested"], map[string]any{"ids": []any{float64(1), float64(2)}}) {
		t.Fatalf("layered events %+v", opts.LayeredEvents)
	}
	// Preset is trimmed by the parser; an explicit duration at/above
	// max(times_sec) widens the horizon events may land on.
	opts, err = parseStudioCaptureOptions(decode(`{"layered":true,"times_sec":[0,2],"layered_preset":" smoke ","layered_duration_sec":5}`))
	if err != nil || opts.LayeredPreset != "smoke" || opts.LayeredDurationSec == nil || *opts.LayeredDurationSec != 5 {
		t.Fatalf("preset options %+v err=%v", opts, err)
	}
	// Empty layered_events is a supplied (non-nil) list: accepted alone with
	// layered:true, and rejected without it (see below).
	opts, err = parseStudioCaptureOptions(decode(`{"layered":true,"times_sec":[0,1],"layered_events":[]}`))
	if err != nil || opts.LayeredEvents == nil || len(opts.LayeredEvents) != 0 {
		t.Fatalf("empty events %+v err=%v", opts, err)
	}
	// Direct-map edges JSON cannot express: non-finite numbers, rune-based
	// kind bounds (64 multi-byte runes pass, 65 fail), serialized size cap.
	kind64 := strings.Repeat("\u00e9", 64)
	valid64 := make([]any, 64)
	for i := range valid64 {
		valid64[i] = map[string]any{"at_sec": float64(0), "kind": "k"}
	}
	for name, args := range map[string]map[string]any{
		"kind_64_runes": {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": []any{map[string]any{"at_sec": 0.0, "kind": kind64}}},
		"events_64":     {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": valid64},
	} {
		if _, err := parseStudioCaptureOptions(args); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for name, args := range map[string]map[string]any{
		"duration_nan":    {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_duration_sec": math.NaN()},
		"duration_inf":    {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_duration_sec": math.Inf(1)},
		"time_nan":        {"layered": true, "times_sec": []any{0.0, math.NaN()}},
		"at_sec_inf":      {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": []any{map[string]any{"at_sec": math.Inf(-1), "kind": "k"}}},
		"kind_65_runes":   {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": []any{map[string]any{"at_sec": 0.0, "kind": strings.Repeat("\u00e9", 65)}}},
		"events_65":       {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": append(valid64, map[string]any{"at_sec": 0.0, "kind": "k"})},
		"serialized_size": {"layered": true, "times_sec": []any{0.0, 1.0}, "layered_events": []any{map[string]any{"at_sec": 0.0, "kind": "k", "payload": map[string]any{"blob": strings.Repeat("x", 66000)}}}},
	} {
		if _, err := parseStudioCaptureOptions(args); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Rejected raw shapes: every error keeps the studio.capture prefix and
	// names the offending snake_case field.
	for _, tc := range []struct{ raw, want string }{
		{`{"layered":"true","times_sec":[0,1]}`, "layered"},
		{`{"layered":1,"times_sec":[0,1]}`, "layered"},
		{`{"layered":null,"times_sec":[0,1]}`, "layered"},
		{`{"layered_preset":"smoke","times_sec":[0,1]}`, "layered_preset"},
		{`{"layered_events":[],"times_sec":[0,1]}`, "layered_events"},
		{`{"layered_duration_sec":5,"times_sec":[0,1]}`, "layered_duration_sec"},
		{`{"layered":true}`, "times_sec"},
		{`{"layered":true,"times_sec":[1]}`, "times_sec"},
		{`{"layered":true,"view":"quad","times_sec":[0,1,2,3,4]}`, "times_sec"},
		{`{"layered":true,"view":"front_side","times_sec":[0,1,2,3,4,5,6]}`, "times_sec"},
		{`{"layered":true,"view":"current","times_sec":[0,1,2,3,4,5,6,7,8,9,10,11,12]}`, "times_sec"},
		{`{"layered":true,"times_sec":[0,30.5]}`, "layered"},
		{`{"layered":true,"times_sec":[0,-1]}`, "times_sec"},
		{`{"layered":true,"times_sec":[2,1]}`, "non-decreasing"},
		{`{"layered":true,"times_sec":[0,2],"layered_duration_sec":1.5}`, "layered_duration_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_duration_sec":30.5}`, "layered_duration_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_duration_sec":"5"}`, "layered_duration_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_duration_sec":null}`, "layered_duration_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_preset":"Smoke"}`, "layered_preset"},
		{`{"layered":true,"times_sec":[0,1],"layered_preset":"bogus"}`, "layered_preset"},
		{`{"layered":true,"times_sec":[0,1],"layered_preset":1}`, "layered_preset"},
		{`{"layered":true,"times_sec":[0,1],"layered_preset":"smoke","layered_events":[{"at_sec":0,"kind":"x"}]}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_preset":"smoke","layered_events":[]}`, "layered_events"},
		{`{"layered":true,"frames":2}`, "layered"},
		{`{"layered":true,"times_sec":[0,1],"start_sec":0}`, "start_sec"},
		{`{"layered":true,"times_sec":[0,1],"end_sec":1}`, "end_sec"},
		{`{"layered":true,"times_sec":[0,1],"overlay":"skeletal_trace"}`, "layered"},
		{`{"layered":true,"times_sec":[0,1],"overlay":"skeletal_trace","trace_steps":12}`, "layered"},
		{`{"layered":true,"times_sec":[0,1],"overlay":"skeletal_trace","trace_bones":"full"}`, "layered"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":{}}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":true}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":null}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[1]}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[null]}`, "layered_events"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"x","zap":1}]}`, "unknown field"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"kind":"x"}]}`, "at_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":"0","kind":"x"}]}`, "at_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0}]}`, "kind"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":1}]}`, "kind"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":""}]}`, "kind"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"   "}]}`, "kind"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"` + strings.Repeat("a", 65) + `"}]}`, "kind"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"x","payload":[1]}]}`, "payload"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"x","payload":"y"}]}`, "payload"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":0,"kind":"x","payload":null}]}`, "payload"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":-0.5,"kind":"x"}]}`, "at_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_events":[{"at_sec":1.5,"kind":"x"}]}`, "at_sec"},
		{`{"layered":true,"times_sec":[0,1],"layered_duration_sec":5,"layered_events":[{"at_sec":5.5,"kind":"x"}]}`, "at_sec"},
	} {
		_, err := parseStudioCaptureOptions(decode(tc.raw))
		if err == nil || !strings.HasPrefix(err.Error(), "studio.capture: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("accepted %s: %v (want %q)", tc.raw, err, tc.want)
		}
	}

	// End to end through the tool: snake_case input reaches the host
	// verbatim, and the layered result serializes zero-valued event fields
	// while omitting layered_events_truncated when false (6355).
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	host := &fakeStudioHost{}
	server := hostedStudioServer(t, root, key, wsagent.BackendCodex, host)
	layeredArgs := map[string]any{
		"layered":              true,
		"times_sec":            []any{0.0, 1.0, 2.0},
		"layered_events":       []any{map[string]any{"at_sec": 0.5, "kind": "detonate", "payload": map[string]any{"radius": 2.0}}},
		"layered_duration_sec": 5.0,
	}
	if text, failed := rigStudioCallTool(t, server, "studio.capture", layeredArgs); failed {
		t.Fatal(text)
	}
	got := host.captureOptions
	if !got.Layered || len(got.TimesSec) != 3 || len(got.LayeredEvents) != 1 || got.LayeredEvents[0].Kind != "detonate" ||
		got.LayeredEvents[0].Payload["radius"] != 2.0 || got.LayeredDurationSec == nil || *got.LayeredDurationSec != 5 {
		t.Fatalf("host layered options: %+v", got)
	}
	calls := len(host.replyIDs)
	bad := decode(`{"layered":true,"times_sec":[0,1],"layered_preset":"bogus"}`)
	if text, failed := rigStudioCallTool(t, server, "studio.capture", bad); !failed || !strings.Contains(text, "layered_preset") || len(host.replyIDs) != calls {
		t.Fatalf("bad layered_preset reached host: failed=%v calls=%d text=%s", failed, len(host.replyIDs), text)
	}
	seq, weight, ttl := int64(0), 0.0, int64(0)
	host.captureResult = wsdashboard.CompanionStudioCaptureResult{
		Connected: true, Captured: true, Layered: true,
		LayeredEvents: []wsdashboard.CompanionStudioLayeredEvent{
			{TSec: 0, Type: "layer", Lane: "base", Clip: "wave", Action: "enter", Seq: &seq},
			{TSec: 0.5, Type: "fade", Lane: "base", Clip: "wave", Phase: "in", Weight: &weight},
			{TSec: 1, Type: "mark", Clip: "wave", Mark: "hit", Payload: map[string]any{"raw": 0.0}},
			{TSec: 1.5, Type: "spawn", ID: "s1", Action: "spawn", Seq: &seq, TTLMs: &ttl},
		},
	}
	text, failed := rigStudioCallTool(t, server, "studio.capture", layeredArgs)
	if failed {
		t.Fatal(text)
	}
	for _, want := range []string{`"layered":true`, `"t_sec":0`, `"seq":0`, `"weight":0`, `"ttl_ms":0`} {
		if !strings.Contains(text, want) {
			t.Errorf("layered result missing %s: %s", want, text)
		}
	}
	if strings.Contains(text, "layered_events_truncated") {
		t.Errorf("truncated flag emitted when false: %s", text)
	}
	host.captureResult.LayeredEventsTruncated = true
	if text, failed = rigStudioCallTool(t, server, "studio.capture", layeredArgs); failed || !strings.Contains(text, `"layered_events_truncated":true`) {
		t.Fatalf("truncated flag: failed=%v text=%s", failed, text)
	}
	// Solo results carry no layered keys at all.
	host.captureResult = wsdashboard.CompanionStudioCaptureResult{Connected: true, Captured: true}
	if text, failed = rigStudioCallTool(t, server, "studio.capture", map[string]any{}); failed || strings.Contains(text, `"layered"`) {
		t.Fatalf("solo result leaked layered keys: failed=%v text=%s", failed, text)
	}
}

func TestCompanionStudioFileRenameSameTurnInspectAndReload(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	newSyncedHost := func(t *testing.T, root string) *fakeStudioHost {
		t.Helper()
		var mu sync.Mutex
		snapshotClips := []string{}
		snapshotErrors := []string{}
		rev := 0
		syncFromDisk := func() error {
			entries, err := os.ReadDir(filepath.Join(root, "clips-v2"))
			clips := []string{}
			errs := []string{}
			var retErr error
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			for _, entry := range entries {
				key, ok := strings.CutSuffix(entry.Name(), ".clip2.json")
				if !ok {
					continue
				}
				raw, readErr := os.ReadFile(filepath.Join(root, "clips-v2", entry.Name()))
				if readErr != nil {
					errs = append(errs, "clips-v2/"+entry.Name()+": "+readErr.Error())
					continue
				}
				var doc struct {
					Key string `json:"key"`
				}
				if jsonErr := json.Unmarshal(raw, &doc); jsonErr != nil || doc.Key != key {
					msg := fmt.Sprintf("clips-v2/%s: key %q does not match file name %q", entry.Name(), doc.Key, key)
					errs = append(errs, msg)
					retErr = errors.Join(retErr, errors.New(msg))
				}
				clips = append(clips, key)
			}
			slices.Sort(clips)
			slices.Sort(errs)
			mu.Lock()
			snapshotClips = clips
			snapshotErrors = errs
			rev++
			mu.Unlock()
			return retErr
		}
		host := &fakeStudioHost{}
		host.notifyFn = func(string) error {
			return syncFromDisk()
		}
		host.inspectFn = func(string) (wsdashboard.CompanionStudioInspect, error) {
			mu.Lock()
			defer mu.Unlock()
			return wsdashboard.CompanionStudioInspect{
				PackID:     "studio",
				PackDir:    root,
				PackRev:    fmt.Sprintf("rev-%d", rev),
				LocalClips: slices.Clone(snapshotClips),
				FileErrors: slices.Clone(snapshotErrors),
			}, nil
		}
		host.previewFn = func(_ context.Context, _ string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error) {
			mu.Lock()
			defer mu.Unlock()
			switch cmd.Action {
			case "select":
				if !slices.Contains(snapshotClips, cmd.ClipKey) {
					return wsdashboard.CompanionStudioPreviewResult{}, fmt.Errorf("clip_key %s is not a clips-v2 file in this pack; see studio.inspect", cmd.ClipKey)
				}
				return wsdashboard.CompanionStudioPreviewResult{Connected: true, Acked: true, Selection: &wsdashboard.CompanionStudioSelection{SelectionState: "pack", ClipKey: cmd.ClipKey}}, nil
			case "reload":
				return wsdashboard.CompanionStudioPreviewResult{Connected: true, Acked: true, Note: fmt.Sprintf("rev-%d:%v", rev, snapshotClips)}, nil
			default:
				return wsdashboard.CompanionStudioPreviewResult{Connected: true, Acked: true}, nil
			}
		}
		return host
	}

	t.Run("direct_same_turn", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "clips-v2"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "clips-v2", "bad_draft.clip2.json"), []byte(`{"key":"wave"}`), 0600); err != nil {
			t.Fatal(err)
		}
		host := newSyncedHost(t, root)
		server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: wsagent.BackendCodex, Studio: host})
		key := mintCompanionTestKey(t, server, root, CompanionRoleRigStudio)
		server = hostedStudioServer(t, root, key, wsagent.BackendCodex, host)
		replyID := wsmailbox.ReplyID(key)
		if err := host.NotifyCompanionStudioFiles(replyID); err == nil {
			t.Fatal("expected initial key mismatch error")
		}
		if text, failed := rigStudioCallTool(t, server, studioFileRenameTool, map[string]any{
			"from": "clips-v2/bad_draft.clip2.json",
			"to":   "clips-v2/wave.clip2.json",
		}); failed {
			t.Fatalf("rename failed: %s", text)
		}
		host.mu.Lock()
		notifiedCount := len(host.notified)
		host.mu.Unlock()
		if notifiedCount != 2 {
			t.Fatalf("expected synchronous NotifyCompanionStudioFiles after rename, got %d notifications", notifiedCount)
		}
		inspectText, failed := rigStudioCallTool(t, server, studioInspectTool, map[string]any{"format": "json"})
		if failed {
			t.Fatalf("inspect failed: %s", inspectText)
		}
		var inspected wsdashboard.CompanionStudioInspect
		if err := json.Unmarshal([]byte(inspectText), &inspected); err != nil {
			t.Fatalf("inspect json %q: %v", inspectText, err)
		}
		if !slices.Equal(inspected.LocalClips, []string{"wave"}) || len(inspected.FileErrors) != 0 {
			t.Fatalf("unexpected inspect after rename: %+v", inspected)
		}
		if text, failed := rigStudioCallTool(t, server, studioPreviewTool, map[string]any{"action": "select", "clip_key": "bad_draft"}); !failed || !strings.Contains(text, "not a clips-v2 file") {
			t.Fatalf("stale key select should fail: %v %s", failed, text)
		}
		if text, failed := rigStudioCallTool(t, server, studioPreviewTool, map[string]any{"action": "select", "clip_key": "wave"}); failed {
			t.Fatalf("renamed key select failed: %s", text)
		}
		if text, failed := rigStudioCallTool(t, server, studioPreviewTool, map[string]any{"action": "reload"}); failed || !strings.Contains(text, "[wave]") {
			t.Fatalf("reload did not observe refreshed clips: failed=%v text=%s", failed, text)
		}
		// Deleting the renamed clip also refreshes and evicts synchronously.
		if text, failed := rigStudioCallTool(t, server, studioFileDeleteTool, map[string]any{"path": "clips-v2/wave.clip2.json"}); failed {
			t.Fatalf("delete failed: %s", text)
		}
		inspectText, failed = rigStudioCallTool(t, server, studioInspectTool, map[string]any{"format": "json"})
		if failed {
			t.Fatalf("inspect after delete failed: %s", inspectText)
		}
		if err := json.Unmarshal([]byte(inspectText), &inspected); err != nil {
			t.Fatalf("inspect after delete json %q: %v", inspectText, err)
		}
		if len(inspected.LocalClips) != 0 || len(inspected.FileErrors) != 0 {
			t.Fatalf("expected evicted snapshot after delete, got %+v", inspected)
		}
	})

	t.Run("ws_do_same_turn_with_refresh_note", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "clips-v2"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "clips-v2", "nod.clip2.json"), []byte(`{"key":"nod"}`), 0600); err != nil {
			t.Fatal(err)
		}
		host := newSyncedHost(t, root)
		boot := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: wsagent.BackendCodex, Studio: host})
		key := mintCompanionTestKey(t, boot, root, CompanionRoleRigStudio)
		server := hostedStudioServer(t, root, key, wsagent.BackendCodex, host)
		replyID := wsmailbox.ReplyID(key)
		if err := host.NotifyCompanionStudioFiles(replyID); err != nil {
			t.Fatal(err)
		}
		// Rename before updating internal key triggers a validation note without aborting ws/do.
		result := runDo(t, server, key, `const renameOut = ws.studio.file_rename({from:"clips-v2/nod.clip2.json",to:"clips-v2/bow.clip2.json"});
const afterMismatch = ws.studio.inspect({format:"json"});
const reloadMismatch = ws.studio.preview({action:"reload"});
ws.fs.write({path:"clips-v2/bow.clip2.json",content:JSON.stringify({key:"curtsy"})});
ws.studio.file_rename({from:"clips-v2/bow.clip2.json",to:"clips-v2/curtsy.clip2.json"});
const afterClean = ws.studio.inspect({format:"json"});
const selected = ws.studio.preview({action:"select",clip_key:"curtsy"});
const reloaded = ws.studio.preview({action:"reload"});
return {renameOut,afterMismatch,reloadMismatch,afterClean,selected,reloaded};`)
		if responseIsError(result) {
			t.Fatalf("ws/do failed: %s", doResponseText(result))
		}
		value := doValue(t, result).(map[string]any)
		if !strings.Contains(fmt.Sprint(value["renameOut"]), "studio refresh note:") {
			t.Fatalf("expected non-fatal refresh note in renameOut: %v", value["renameOut"])
		}
		if got := value["afterMismatch"].(map[string]any); !reflect.DeepEqual(got["local_clips_v2"], []any{"bow"}) || len(got["file_validation_errors"].([]any)) != 1 {
			t.Fatalf("expected evicted nod and bow mismatch before cleanup: %v", got)
		}
		if got := value["afterClean"].(map[string]any); !reflect.DeepEqual(got["local_clips_v2"], []any{"curtsy"}) || len(got["file_validation_errors"].([]any)) != 0 {
			t.Fatalf("expected clean curtsy snapshot without stale errors: %v", got)
		}
		if !strings.Contains(fmt.Sprint(value["reloaded"]), "[curtsy]") {
			t.Fatalf("expected reload after second rename to see curtsy: %v", value["reloaded"])
		}
	})
}
