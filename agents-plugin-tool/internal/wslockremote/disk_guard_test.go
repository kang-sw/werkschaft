package wslockremote

import (
	"encoding/json"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestDiskGuardStrictWriteLenientRead(t *testing.T) {
	for _, tc := range []struct {
		name, raw   string
		read, write bool
	}{
		{"empty_map", "{}", true, true},
		{"empty_policy", `{"build":{}}`, true, true},
		{"root_only", `{"build":{"min_free_bytes":1}}`, true, true},
		{"mount_only", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":2}]}}`, true, true},
		{"independent_floors", `{"build":{"min_free_bytes":1,"backing_mounts":[{"path":"D:/cache","min_free_bytes":9223372036854775807}],"require_guard":true}}`, true, true},
		{"unknown_policy", `{"build":{"min_free_bytes":1,"future":{"enabled":true}}}`, true, false},
		{"unknown_mount", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":2,"future":null}]}}`, true, false},
		{"malformed", "{", false, false},
		{"trailing_document", "{} {}", false, false},
		{"null_map", "null", false, false},
		{"array_map", "[]", false, false},
		{"null_policy", `{"build":null}`, false, false},
		{"array_policy", `{"build":[]}`, false, false},
		{"invalid_name", `{"bad/name":{}}`, false, false},
		{"null_root", `{"build":{"min_free_bytes":null}}`, false, false},
		{"zero_root", `{"build":{"min_free_bytes":0}}`, false, false},
		{"negative_root", `{"build":{"min_free_bytes":-1}}`, false, false},
		{"fractional_root", `{"build":{"min_free_bytes":1.5}}`, false, false},
		{"overflow_root", `{"build":{"min_free_bytes":9223372036854775808}}`, false, false},
		{"string_root", `{"build":{"min_free_bytes":"1"}}`, false, false},
		{"null_required", `{"build":{"require_guard":null}}`, false, false},
		{"string_required", `{"build":{"require_guard":"true"}}`, false, false},
		{"null_mounts", `{"build":{"backing_mounts":null}}`, false, false},
		{"object_mounts", `{"build":{"backing_mounts":{}}}`, false, false},
		{"null_mount", `{"build":{"backing_mounts":[null]}}`, false, false},
		{"missing_mount_floor", `{"build":{"min_free_bytes":3,"backing_mounts":[{"path":"/volume"}]}}`, false, false},
		{"null_mount_floor", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":null}]}}`, false, false},
		{"zero_mount_floor", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":0}]}}`, false, false},
		{"negative_mount_floor", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":-1}]}}`, false, false},
		{"fractional_mount_floor", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":1.5}]}}`, false, false},
		{"overflow_mount_floor", `{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":9223372036854775808}]}}`, false, false},
		{"missing_path", `{"build":{"backing_mounts":[{"min_free_bytes":1}]}}`, false, false},
		{"null_path", `{"build":{"backing_mounts":[{"path":null,"min_free_bytes":1}]}}`, false, false},
		{"invalid_utf8", "{\"build\":{\"future\":\"\xff\"}}", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guards, err := ParseDiskGuards(tc.raw)
			if (err == nil) != tc.read {
				t.Fatalf("read: guards=%+v err=%v, want success=%v", guards, err, tc.read)
			}
			if err := ValidateDiskGuardsJSON(tc.raw); (err == nil) != tc.write {
				t.Fatalf("write: %v, want success=%v", err, tc.write)
			}
			if tc.name == "empty_policy" {
				g := guards["build"]
				if g.MinFreeBytes != nil || len(g.BackingMounts) != 0 || g.RequireGuard {
					t.Fatalf("omitted policy enables checks: %+v", g)
				}
			}
			if tc.name == "mount_only" && guards["build"].MinFreeBytes != nil {
				t.Fatal("mount floor implicitly enabled root floor")
			}
			if tc.name == "unknown_policy" {
				g := guards["build"]
				if g.MinFreeBytes == nil || *g.MinFreeBytes != 1 || g.RequireGuard {
					t.Fatalf("unknown field changed known policy: %+v", g)
				}
			}
		})
	}
}

func TestDiskGuardTargetPaths(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		valid      bool
	}{
		{"posix", "/volume", true},
		{"posix_root", "/", true},
		{"windows", "D:/cache", true},
		{"windows_backslash", `D:\cache`, true},
		{"windows_root", "D:/", true},
		{"empty", "", false},
		{"relative", "cache", false},
		{"drive_relative", "D:cache", false},
		{"traversal", "/volume/../other", false},
		{"dot", "/volume/./cache", false},
		{"repeated_separator", "/volume//cache", false},
		{"trailing_separator", "/volume/cache/", false},
		{"unc", `\\server\share`, false},
		{"posix_unc", "//server/share", false},
		{"mixed_posix", `/volume\cache`, false},
		{"nul", "/volume\x00cache", false},
		{"newline", "/volume\ncache", false},
		{"too_long", "/" + strings.Repeat("a", 4096), false},
		{"invalid_utf8", "/volume/\xff", false},
		{"windows_device", "D:/CON.txt", false},
		{"windows_trailing_dot", "D:/cache.", false},
		{"windows_trailing_space", "D:/cache ", false},
		{"windows_wildcard", "D:/ca*che", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDiskGuardPath(tc.path, ""); (err == nil) != tc.valid {
				t.Fatalf("config path %q: %v, want valid=%v", tc.path, err, tc.valid)
			}
			// JSON encoding replaces invalid UTF-8, so exercise that case directly above.
			if !strings.Contains(tc.path, "\xff") {
				raw, err := json.Marshal(map[string]DiskGuard{"build": {BackingMounts: []BackingMount{{Path: tc.path, MinFreeBytes: 1}}}})
				if err != nil {
					t.Fatal(err)
				}
				if err := ValidateDiskGuardsJSON(string(raw)); (err == nil) != tc.valid {
					t.Fatalf("policy path %q: %v, want valid=%v", tc.path, err, tc.valid)
				}
			}
		})
	}
	for _, tc := range []struct {
		path, goos string
		valid      bool
	}{
		{"/volume", "linux", true}, {"/volume", "darwin", true},
		{"D:/cache", "windows", true}, {`D:\cache`, "windows", true},
		{"/volume", "windows", false}, {"D:/cache", "linux", false},
	} {
		t.Run(tc.goos+tc.path, func(t *testing.T) {
			g := DiskGuard{BackingMounts: []BackingMount{{Path: tc.path, MinFreeBytes: 1}}}
			if err := validateDiskGuard(g, tc.goos); (err == nil) != tc.valid {
				t.Fatalf("target validation: %v, want valid=%v", err, tc.valid)
			}
		})
	}
}

func TestDiskGuardWireValidation(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		valid        bool
	}{
		{"empty", `{}`, true},
		{"unknown", `{"min_free_bytes":1,"future":true,"backing_mounts":[{"path":"/volume","min_free_bytes":2,"future":3}]}`, true},
		{"null", `null`, false}, {"array", `[]`, false},
		{"zero", `{"min_free_bytes":0}`, false},
		{"negative", `{"min_free_bytes":-1}`, false},
		{"overflow", `{"min_free_bytes":9223372036854775808}`, false},
		{"null_floor", `{"min_free_bytes":null}`, false},
		{"null_required", `{"require_guard":null}`, false},
		{"null_mounts", `{"backing_mounts":null}`, false},
		{"null_mount", `{"backing_mounts":[null]}`, false},
		{"null_mount_path", `{"backing_mounts":[{"path":null,"min_free_bytes":1}]}`, false},
		{"relative_mount", `{"backing_mounts":[{"path":"relative","min_free_bytes":1}]}`, false},
		{"missing_mount_floor", `{"min_free_bytes":1,"backing_mounts":[{"path":"/volume"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c Control
			err := json.Unmarshal([]byte(`{"type":"start","future":true,"disk_guard":`+tc.policy+`}`), &c)
			if (err == nil) != tc.valid {
				t.Fatalf("decode: %v, want valid=%v", err, tc.valid)
			}
			if tc.valid && c.DiskGuard == nil {
				t.Fatal("lost policy on start")
			}
		})
	}
	// ValidateStart must also reject invalid values assembled without JSON.
	root := t.TempDir()
	floor := int64(1)
	for _, tc := range []struct {
		name  string
		guard *DiskGuard
		valid bool
	}{
		{"omitted", nil, true},
		{"empty", &DiskGuard{}, true},
		{"root", &DiskGuard{MinFreeBytes: &floor}, true},
		{"mount", &DiskGuard{BackingMounts: []BackingMount{{Path: root, MinFreeBytes: 1}}}, true},
		{"zero_mount", &DiskGuard{BackingMounts: []BackingMount{{Path: root}}}, false},
		{"relative_mount", &DiskGuard{BackingMounts: []BackingMount{{Path: "relative", MinFreeBytes: 1}}}, false},
	} {
		t.Run("start/"+tc.name, func(t *testing.T) {
			c := Control{Type: ControlStart, Mode: ModeRun, Lane: "build", Domain: "00000000-0000-4000-8000-000000000001", Project: "sample", WorktreeKey: "wt-1", RemoteRoot: root, Argv: []string{"echo", "ok"}, DiskGuard: tc.guard}
			if err := ValidateStart(&c); (err == nil) != tc.valid {
				t.Fatalf("ValidateStart: %v, want valid=%v", err, tc.valid)
			}
		})
	}
	wrongOSPath := "D:/cache"
	if runtime.GOOS == "windows" {
		wrongOSPath = "/volume"
	}
	c := Control{Type: ControlStart, Mode: ModeRun, Lane: "build", Domain: "00000000-0000-4000-8000-000000000001", Project: "sample", WorktreeKey: "wt-1", RemoteRoot: root, Argv: []string{"echo", "ok"}, DiskGuard: &DiskGuard{BackingMounts: []BackingMount{{Path: wrongOSPath, MinFreeBytes: 1}}}}
	if err := ValidateStart(&c); err == nil {
		t.Fatal("start accepted another target OS's path")
	}
}

func TestDiskGuardAdditiveJSON(t *testing.T) {
	if FeatureDiskGuard != "disk_guard" {
		t.Fatalf("disk guard feature token=%q", FeatureDiskGuard)
	}
	for _, tc := range []struct {
		name    string
		guard   DiskGuard
		omitted []string
	}{
		{"empty", DiskGuard{}, []string{"min_free_bytes", "backing_mounts", "require_guard"}},
		{"mount_only", DiskGuard{BackingMounts: []BackingMount{{Path: "/volume", MinFreeBytes: 1}}}, []string{"min_free_bytes", "require_guard"}},
	} {
		t.Run("policy_omission/"+tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.guard)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			for _, key := range tc.omitted {
				if _, ok := fields[key]; ok {
					t.Errorf("disabled policy gained %s: %s", key, raw)
				}
			}
		})
	}
	if ProtocolVersion != 1 {
		t.Fatalf("protocol=%d, want 1", ProtocolVersion)
	}
	for _, c := range []Control{{Type: ControlHello}, {Type: ControlStart}, {Type: ControlError}} {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"disk_guard", "disk_stage", "free_bytes", "min_free_bytes"} {
			if _, ok := fields[key]; ok {
				t.Errorf("legacy %s gained %s: %s", c.Type, key, raw)
			}
		}
	}
	floor, free := int64(10), int64(0)
	for _, c := range []Control{
		{Type: ControlHello, Version: 1, Features: []string{FeatureDiskGuard}},
		{Type: ControlStart, DiskGuard: &DiskGuard{MinFreeBytes: &floor, RequireGuard: true, BackingMounts: []BackingMount{{Path: "/volume", MinFreeBytes: 20}}}},
		{Type: ControlError, DiskStage: "entry", FreeBytes: &free, MinFreeBytes: floor, Path: "/volume", Text: "/volume: free bytes 0 below threshold 10"},
	} {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		var got Control
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c) {
			t.Fatalf("roundtrip=%+v, want %+v", got, c)
		}
		var old struct {
			Type    string `json:"type"`
			Version int    `json:"version,omitempty"`
			Text    string `json:"text,omitempty"`
			Path    string `json:"path,omitempty"`
		}
		if err := json.Unmarshal(raw, &old); err != nil || old.Type != c.Type || old.Text != c.Text || old.Path != c.Path {
			t.Fatalf("legacy envelope=%+v err=%v", old, err)
		}
	}
}
