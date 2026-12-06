package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type fakeStudioHost struct {
	replyIDs       []string
	unpack         [4]string
	overw          bool
	captureResult  wsdashboard.CompanionStudioCaptureResult
	captureErr     error
	captureOptions wsdashboard.CompanionStudioCaptureOptions
	hideProps      bool
	preview        wsdashboard.CompanionStudioPreviewCommand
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

func (f *fakeStudioHost) CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error) {
	f.replyIDs = append(f.replyIDs, replyID)
	return wsdashboard.CompanionStudioInspect{PackID: "pack-1", LocalClips: []string{"wave"}}, nil
}

func (f *fakeStudioHost) CompanionStudioPreview(_ context.Context, replyID string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error) {
	f.replyIDs = append(f.replyIDs, replyID)
	f.preview = cmd
	return wsdashboard.CompanionStudioPreviewResult{Connected: false}, nil
}

func (f *fakeStudioHost) CompanionStudioCapture(_ context.Context, replyID string, opts wsdashboard.CompanionStudioCaptureOptions) (wsdashboard.CompanionStudioCaptureResult, error) {
	f.replyIDs = append(f.replyIDs, replyID)
	f.captureOptions = opts
	f.hideProps = opts.HideProps
	result := f.captureResult
	result.HideProps = opts.HideProps
	return result, f.captureErr
}

func hostedStudioServer(root, key, harness string, host StudioHost) *Server {
	return NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Harness: harness, Conversation: wsmailbox.ReplyID(key), Studio: host,
		Env: []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key},
	})
}

func TestStudioToolsOnRigStudioConnection(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	for _, harness := range []string{wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk, wsagent.BackendClaude} {
		host := &fakeStudioHost{}
		s := hostedStudioServer(root, key, harness, host)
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
		if text, failed := rigStudioCallTool(t, s, "studio.inspect", map[string]any{"format": "json"}); failed || !strings.Contains(text, `"local_clips_v2":["wave"]`) {
			t.Fatalf("%s inspect json = %v %s", harness, failed, text)
		}
		if text, failed := rigStudioCallTool(t, s, "studio.inspect", map[string]any{}); failed || strings.HasPrefix(text, "{") || !strings.Contains(text, "local_clips_v2: wave") {
			t.Fatalf("%s inspect text = %v %s", harness, failed, text)
		}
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
	}
}

func TestStudioToolsHiddenAndRefusedOffRigStudio(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	base := NewServer(root, "test")
	for _, role := range []string{"", CompanionRoleBody, CompanionRoleWork} {
		key := mintCompanionTestKey(t, base, root, role)
		host := &fakeStudioHost{}
		s := hostedStudioServer(root, key, wsagent.BackendClaude, host)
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
		for _, name := range []string{"studio.std_list", "studio.std_read", "studio.inspect", "studio.unpack", "studio.preview", "studio.capture"} {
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
	s := hostedStudioServer(pack, key, wsagent.BackendClaude, &fakeStudioHost{})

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
	server := hostedStudioServer(root, key, wsagent.BackendCodex, host)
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
