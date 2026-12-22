package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A non-string at an effective-omission key (fs.glob path, local exec
// cwd/working_dir) reads as \"\" in the handler and defaults to the root, so
// on a direct call it must not bypass the split-base guard. The raw helper
// still returns no candidate for malformed values (pinned by
// TestSplitBaseRefusalTextMatrix); only the direct/ws.call dispatch view
// normalizes the omission, without touching the caller's arguments.
func TestSplitBaseDirectMalformedEffectiveOmissions(t *testing.T) {
	s, key, root, _ := doSplitBaseFixture(t)
	marker := filepath.Join(root, "should-not-run.txt")

	cases := []struct {
		name    string
		tool    string
		args    map[string]any
		retry   string // split-base retry key; "" means no split refusal
		handler string // substring the non-refused response must carry
	}{
		{"glob numeric path", "fs.glob", map[string]any{"path": 42}, "path", ""},
		{"glob object path", "fs.glob", map[string]any{"path": map[string]any{}}, "path", ""},
		{"glob absolute path passes", "fs.glob", map[string]any{"path": root}, "", ""},
		{"read malformed required path keeps handler error", "fs.read", map[string]any{"path": 42}, "", "path is required"},
		{"exec.shell numeric cwd", "exec.shell", map[string]any{"cmd": "touch " + marker, "cwd": 42}, "cwd", ""},
		{"exec.run numeric cwd", "exec.run", map[string]any{"exe": "true", "cwd": 42}, "cwd", ""},
		{"exec.locked numeric cwd", "exec.locked", map[string]any{"cmd": "true", "cwd": 42}, "cwd", ""},
		{"exec.locked hold numeric cwd", "exec.locked", map[string]any{"cmd": "true", "cwd": 42, "profile": "lab", "mode": "hold"}, "cwd", ""},
		{"exec.spawn numeric working_dir", "exec.spawn", map[string]any{"cmd": "true", "working_dir": 42}, "working_dir", ""},
		{"exec.shell legacy numeric working_dir", "exec.shell", map[string]any{"command": "true", "working_dir": 42}, "working_dir", ""},
		{"exec.shell numeric cwd and malformed profile", "exec.shell", map[string]any{"cmd": "true", "cwd": 42, "profile": 42}, "cwd", ""},
		{"exec.shell absolute cwd passes", "exec.shell", map[string]any{"cmd": "true", "cwd": root}, "", ""},
		{"exec.shell remote profile excludes numeric cwd", "exec.shell", map[string]any{"cmd": "true", "cwd": 42, "profile": "lab"}, "", "this exec tool runs only in a session the dashboard hosts"},
		{"exec.locked remote run excludes numeric cwd", "exec.locked", map[string]any{"cmd": "true", "cwd": 42, "profile": "lab", "mode": "run"}, "", ""},
		{"exec.locked remote default excludes numeric cwd", "exec.locked", map[string]any{"cmd": "true", "cwd": 42, "profile": "lab"}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := make(map[string]any, len(tc.args)+1)
			for name, value := range tc.args {
				args[name] = value
			}
			args["session_key"] = key
			resp := splitBaseCallTool(t, s, tc.tool, args)
			text := splitBaseResponseText(t, resp)
			if tc.retry != "" {
				want := doSplitBaseExpected(t, s, key, tc.tool, tc.retry)
				if resp.splitBaseRefusal != want || text != want {
					t.Fatalf("refusal marker/text = %q / %q, want exact %q", resp.splitBaseRefusal, text, want)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("guarded exec.shell launched despite refusal (marker stat err = %v)", err)
				}
				return
			}
			if resp.splitBaseRefusal != "" || strings.Contains(text, "refused in a split session") {
				t.Fatalf("split refusal = %q in %q, want none", resp.splitBaseRefusal, text)
			}
			if tc.handler != "" && !strings.Contains(text, tc.handler) {
				t.Fatalf("response = %q, want it to carry %q", text, tc.handler)
			}
		})
	}
}

// The ws/call envelope re-enters dispatch as a callInner call; malformed
// effective omissions there are guarded exactly like direct calls.
func TestSplitBaseCallMalformedEffectiveOmissions(t *testing.T) {
	s, key, _, _ := doSplitBaseFixture(t)
	cases := []struct {
		name  string
		tool  string
		args  map[string]any
		retry string
	}{
		{"glob numeric path", "fs.glob", map[string]any{"path": 42}, "path"},
		{"exec.shell numeric cwd", "exec.shell", map[string]any{"cmd": "true", "cwd": 42}, "cwd"},
		{"exec.shell legacy numeric working_dir", "exec.shell", map[string]any{"command": "true", "working_dir": 42}, "working_dir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inner := make(map[string]any, len(tc.args)+1)
			for name, value := range tc.args {
				inner[name] = value
			}
			inner["session_key"] = key
			resp := splitBaseCallTool(t, s, "call", map[string]any{"tool": tc.tool, "arguments": inner})
			want := doSplitBaseExpected(t, s, key, tc.tool, tc.retry)
			if resp.splitBaseRefusal != want {
				t.Fatalf("refusal marker = %q, want exact %q; text = %q", resp.splitBaseRefusal, want, splitBaseResponseText(t, resp))
			}
		})
	}
}

// Same-root sessions stay inert for malformed effective omissions, and a
// Rig Studio pack read stays excluded.
func TestSplitBaseDirectMalformedExclusionsSameRootAndRig(t *testing.T) {
	s, _, root, sub := doSplitBaseFixture(t)

	sameRootKey, err := s.sessions.mintCwd(root, roleLead, "", root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
	}{
		{"glob numeric path same root", "fs.glob", map[string]any{"path": 42}},
		{"exec.shell numeric cwd same root", "exec.shell", map[string]any{"cmd": "true", "cwd": 42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := make(map[string]any, len(tc.args)+1)
			for name, value := range tc.args {
				args[name] = value
			}
			args["session_key"] = sameRootKey
			resp := splitBaseCallTool(t, s, tc.tool, args)
			if resp.splitBaseRefusal != "" {
				t.Fatalf("same-root refusal = %q, want none", resp.splitBaseRefusal)
			}
		})
	}

	rigKey, err := s.sessions.mintWithCompanionRoleCwd(root, roleLead, "", "", CompanionRoleRigStudio, sub)
	if err != nil {
		t.Fatal(err)
	}
	rigEntry, found := s.lookupSession(rigKey)
	if !found {
		t.Fatal("rig fixture key not found")
	}
	// Guard-level proof through the same direct view dispatch uses.
	view := splitBaseDirectGuardArguments("fs.glob", map[string]any{"path": 42})
	if got := s.splitBaseRefusalText("fs.glob", view, rigKey, rigEntry, true); got != "" {
		t.Fatalf("rig exclusion refusal = %q, want none", got)
	}
	// And end-to-end over direct dispatch: no split refusal is stamped,
	// whatever handler answer the pack read then produces.
	resp := splitBaseCallTool(t, s, "fs.glob", map[string]any{"session_key": rigKey, "path": 42})
	if resp.splitBaseRefusal != "" || strings.Contains(splitBaseResponseText(t, resp), "refused in a split session") {
		t.Fatalf("rig direct refusal marker = %q, want none", resp.splitBaseRefusal)
	}
}
