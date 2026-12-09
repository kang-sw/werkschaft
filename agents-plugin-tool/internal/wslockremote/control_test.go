package wslockremote

import (
	"encoding/json"
	"testing"
)

func TestControlWholeMessageSetRoundTrip(t *testing.T) {
	cases := []Control{
		{Type: ControlHello, Version: ProtocolVersion, Release: "1.2.3", OS: "linux", Arch: "amd64", Features: []string{"deadline", "fetch_always", "wave2a_options"}, HasRsync: true},
		{Type: ControlHello, Version: ProtocolVersion, Release: "1.2.3", OS: "windows", Arch: "amd64", Features: []string{"deadline", "fetch_always", "wave2a_options", FeatureRemoteLinks, FeatureMaxCPU, FeatureGuard, FeatureFetchFilter}, HasRsync: false},
		{Type: ControlStart, Lane: "heavy", Domain: "domain-id", ETA: "15m", Priority: "user", Exclusive: true, JobBreakaway: true, Project: "sample", WorktreeKey: "worktree-123", RemoteRoot: "/srv/work", KeepaliveSec: 60, Env: map[string]string{"KEY": "value"}, Cwd: "src", Argv: []string{"go", "test", "./..."}, StdinOpen: true, Sync: []string{"src"}, Fetch: []string{"out"}, Excludes: []string{".git"}, Transport: "rsync"},
		{Type: ControlStart, Lane: "heavy", Domain: "domain-id", ETA: "15m", Priority: "user", Exclusive: true, JobBreakaway: true, Project: "sample", WorktreeKey: "worktree-123", RemoteRoot: "/srv/work", KeepaliveSec: 60, Env: map[string]string{"KEY": "value"}, Cwd: "src", Argv: []string{"go", "test", "./..."}, StdinOpen: true, Sync: []string{"src"}, Fetch: []string{"out"}, Excludes: []string{".git"}, Transport: "rsync", RemoteLinks: map[string]string{"deps/sdk": `C:\SDK`}, MaxCPUCount: 28, GuardProcesses: []string{"render.exe"}, GuardOverrideFile: ".ws-override"},
		{Type: ControlState, State: "queued", Position: 2, Capacity: 3, Slot: 1, Slots: []int{1}, Priority: "user", Holder: json.RawMessage(`{"pid":123}`), Lanes: json.RawMessage(`[{"lane":"heavy"}]`)},
		{Type: ControlNotice, Text: "profile clamped"},
		{Type: ControlNotice, Text: "guard triggered", GuardReason: "guard_blocked", GuardProcess: "render.exe"},
		{Type: ControlError, Text: "permission denied", Code: "access_denied"},
		{Type: ControlOpen, Channel: 16, Kind: "rsync", Argv: []string{"rsync", "--server", "-r", ".", "src"}, Path: "src"},
		{Type: ControlOpen, Channel: 17, Kind: "tar_pull", Path: "out", Excludes: []string{"*.pdb"}, Includes: []string{"*.exe"}},
		{Type: ControlOpened, Channel: 16},
		{Type: ControlExit, Code: 2, Signal: "TERM", Error: "command failed", Capacity: 3, Slot: 0, Slots: []int{0, 1, 2}, Exclusive: true, Priority: "user"},
		{Type: ControlExit, Code: 76, Signal: "TERM", Error: "guard terminated", Capacity: 3, Slot: 0, Slots: []int{0, 1, 2}, Exclusive: true, Priority: "user", GuardReason: "guard_terminated", GuardProcess: "render.exe"},
		{Type: ControlExit, Code: 0},
		{Type: ControlCancel},
		{Type: ControlFence, Lane: "heavy", Attempt: "attempt-id"},
		{Type: ControlFenced},
	}
	a, b := pair(t, ConnOptions{})
	for _, v := range cases {
		if err := a.SendControl(v); err != nil {
			t.Fatal(err)
		}
		got := result(t, v.Type, b.Controls())
		wantJSON, _ := json.Marshal(v)
		gotJSON, _ := json.Marshal(got)
		if string(wantJSON) != string(gotJSON) {
			t.Fatalf("%s: want %s got %s", v.Type, wantJSON, gotJSON)
		}
	}
	for _, state := range []string{"queued", "syncing", "running", "fetching", "done"} {
		if err := b.SendControl(Control{Type: ControlState, State: state}); err != nil {
			t.Fatal(err)
		}
		if got := result(t, state, a.Controls()); got.State != state {
			t.Fatalf("%+v", got)
		}
	}
	for _, kind := range []string{"rsync", "tar_push", "tar_pull", "manifest"} {
		if err := a.SendControl(Control{Type: ControlOpen, Channel: 17, Kind: kind}); err != nil {
			t.Fatal(err)
		}
		if got := result(t, kind, b.Controls()); got.Kind != kind {
			t.Fatalf("%+v", got)
		}
	}
	if err := a.send(frame{FrameControl, 0, []byte(`{"type":"future_control","future":{"nested":42}}`)}); err != nil {
		t.Fatal(err)
	}
	got := result(t, "future type", b.Controls())
	if got.Type != "future_control" || b.Err() != nil {
		t.Fatalf("%+v %v", got, b.Err())
	}
	if err := a.send(frame{FrameControl, 0, []byte(`{"type":"notice","text":"known","future":true}`)}); err != nil {
		t.Fatal(err)
	}
	if got := result(t, "future field", b.Controls()); got.Text != "known" || b.Err() != nil {
		t.Fatalf("%+v %v", got, b.Err())
	}
}
