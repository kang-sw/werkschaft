package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOutsideAdmission(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"allow", "deny", "cancel", "read-only", "revoked", "full", "moved", "denied", "inside"} {
		for _, cached := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "/refusal", true: "/approved"}[cached], func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				level := wsfs.AuthorityWorkdirWrite
				held, pauses, resumes, prompts, ordinary := 0, 0, 0, 0, 0
				refusal := errors.New("prior refusal")
				state := &doCallState{approved: cached}
				if !cached {
					state.refusal = refusal
				}
				b := &FileWriteSession{PerCallAuthority: func(bool) (wsfs.Authority, func()) { held++; return level, func() { held-- } }}
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
				b.ApproveOutside = func(_ context.Context, c FileWriteCall, target string) error {
					prompts++
					if held != 0 || pauses != 1 || resumes != 0 || target != "/approved" || c.Tool != "fs.write" {
						t.Fatalf("callback hold=%d timer=%d/%d target=%q call=%+v", held, pauses, resumes, target, c)
					}
					switch mode {
					case "deny":
						return errors.New("denied")
					case "cancel":
						cancel()
					case "read-only":
						level = wsfs.AuthorityReadOnly
					case "revoked":
						level = ""
					case "full":
						level = wsfs.AuthorityFull
					}
					return nil
				}
				classify := func(wsfs.Authority) (string, wsfs.WriteTargetClass, error) {
					if mode == "denied" {
						return "", wsfs.WriteTargetDenied, errors.New("protected")
					}
					if mode == "inside" {
						return "/inside", wsfs.WriteTargetInBoundary, nil
					}
					target := "/approved"
					if prompts > 0 && mode == "moved" {
						target = "/other"
					}
					return target, wsfs.WriteTargetOutside, errors.New("outside")
				}
				release, target, err := admitFileWrite(ctx, b, &FileWriteCall{Tool: "fs.write"}, dispatchOptions{doCall: state, inner: &wsdo.CallRequest{PauseTimer: func() { pauses++ }, ResumeTimer: func() { resumes++ }}}, classify)
				wantOK := mode == "allow" || mode == "full" || (mode == "inside" && cached)
				if (err == nil) != wantOK {
					t.Fatalf("target=%q err=%v", target, err)
				}
				if release != nil {
					if held != 1 {
						t.Fatal("missing mutation hold")
					}
					release()
				}
				wantPrompts := 1
				if mode == "inside" || mode == "denied" {
					wantPrompts = 0
				}
				if prompts != wantPrompts || pauses != wantPrompts || resumes != wantPrompts || ordinary != 0 || held != 0 {
					t.Fatalf("prompts=%d timer=%d/%d ordinary=%d held=%d", prompts, pauses, resumes, ordinary, held)
				}
				if state.approved != cached || (!cached && state.refusal != refusal) || (cached && state.refusal != nil) {
					t.Fatal("changed script cache")
				}
				if mode == "allow" && target != "/approved" {
					t.Fatal(target)
				}
				if mode == "full" && target != "" {
					t.Fatal(target)
				}
			})
		}
	}
}

func TestOutsideToolsOneShot(t *testing.T) {
	t.Parallel()

	for _, durable := range []bool{false, true} {
		t.Run(map[bool]string{false: "external", true: "durable"}[durable], func(t *testing.T) {
			root, out := t.TempDir(), t.TempDir()
			canonical, err := filepath.EvalSymlinks(out)
			if err != nil {
				t.Fatal(err)
			}
			held, prompts, ordinary, records := 0, 0, 0, 0
			b := &FileWriteSession{Root: root, Cwd: root}
			hold := func() func() { held++; return func() { held-- } }
			if durable {
				b.HoldAuthority = hold
				b.CurrentAuthority = func() wsfs.Authority { return wsfs.AuthorityWorkdirWrite }
				b.LiveAuthority = true
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
				b.Record = func(context.Context, FileWriteCall) error {
					records++
					if held != 1 {
						t.Fatal("record outside hold")
					}
					return nil
				}
			} else {
				b.PerCallAuthority = func(bool) (wsfs.Authority, func()) { return wsfs.AuthorityWorkdirWrite, hold() }
			}
			expectedTool, expectedTarget := "", ""
			b.ApproveOutside = func(_ context.Context, c FileWriteCall, target string) error {
				prompts++
				if held != 0 || c.Tool != expectedTool || target != expectedTarget {
					t.Fatalf("prompt: held=%d tool=%s target=%s", held, c.Tool, target)
				}
				return nil
			}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: b})
			for i, name := range []string{"one", "one", "sibling", "one"} {
				expectedTarget = filepath.Join(canonical, name)
				expectedTool = "fs.write"
				args := map[string]any{"path": filepath.Join(out, name), "content": "old"}
				if i == 3 {
					expectedTool = "fs.edit"
					args = map[string]any{"path": filepath.Join(out, name), "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
				}
				if text, failed := rawCorrelatedToolCall(t, s, expectedTool, "call", args); failed {
					t.Fatal(text)
				}
				if prompts != i+1 || ordinary != 0 || held != 0 || len(b.CurrentGrants().WriteRoots) != 0 {
					t.Fatalf("prompts=%d ordinary=%d held=%d", prompts, ordinary, held)
				}
			}
			data, err := os.ReadFile(filepath.Join(out, "one"))
			if err != nil || string(data) != "new" {
				t.Fatalf("%q %v", data, err)
			}
			if durable && records != 4 {
				t.Fatal(records)
			}
			for _, path := range []string{filepath.Join(root, "inside"), filepath.Join(out, ".git", "config")} {
				before := prompts
				text, failed := rawCorrelatedToolCall(t, s, "fs.write", "call", map[string]any{"path": path, "content": "x"})
				if prompts != before {
					t.Fatal("unexpected outside prompt")
				}
				if path == filepath.Join(root, "inside") {
					if failed {
						t.Fatal(text)
					}
				} else if !failed {
					t.Fatal("git allowed")
				}
			}
		})
	}
}

func TestOutsideToolsRefusalsAndBoundaries(t *testing.T) {
	for _, mode := range []string{"deny", "cancel", "lowered", "revoked", "no-broker", "git-link", "inside-link", "state", "grant", "scratch"} {
		t.Run(mode, func(t *testing.T) {
			root, out, cache := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			t.Setenv(wsstate.EnvCacheHome, cache)
			target := filepath.Join(out, "target")
			level := wsfs.AuthorityWorkdirWrite
			prompts, ordinary, held := 0, 0, 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b := &FileWriteSession{Root: root, Cwd: root, PerCallAuthority: func(bool) (wsfs.Authority, func()) { held++; return level, func() { held-- } }}
			b.ApproveOutside = func(context.Context, FileWriteCall, string) error {
				prompts++
				if held != 0 {
					t.Fatal("prompt under hold")
				}
				switch mode {
				case "deny":
					return errors.New("denied")
				case "cancel":
					cancel()
				case "lowered":
					level = wsfs.AuthorityReadOnly
				case "revoked":
					level = ""
				}
				return nil
			}
			switch mode {
			case "no-broker":
				b.ApproveOutside = nil
			case "git-link":
				git := filepath.Join(out, ".git")
				if err := os.Mkdir(git, 0700); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(out, "link")
				if err := os.Symlink(git, link); err != nil {
					t.Skip(err)
				}
				target = filepath.Join(link, "config")
			case "inside-link":
				// A worktree path that leaves only through a link is refused at
				// mutation, never offered for approval.
				link := filepath.Join(root, "escape")
				if err := os.Symlink(out, link); err != nil {
					t.Skip(err)
				}
				target = filepath.Join(link, "target")
			case "state":
				target = filepath.Join(cache, "dashboard", "state")
			case "grant":
				b.Grants = func() wsfs.CapabilityGrants { return wsfs.CapabilityGrants{WriteRoots: []string{out}} }
			case "scratch":
				b.Scratch = wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "root", ReplyID: "own"}
				target = filepath.Join(b.Scratch.SessionDir(), "target")
			}
			if mode == "git-link" || mode == "state" {
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
			}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: b})
			r := s.callFSWrite(ctx, []byte("1"), "fs.write", map[string]any{"path": target, "content": "new"}, nil, dispatchOptions{})
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			failed := toolIsError(t, string(raw))
			wantOK := mode == "grant" || mode == "scratch"
			if failed == wantOK {
				t.Fatal(string(raw))
			}
			data, err := os.ReadFile(target)
			if wantOK {
				if err != nil || string(data) != "new" {
					t.Fatalf("%q %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("refused write exists: %q %v", data, err)
			}
			wantPrompts := 0
			if mode == "deny" || mode == "cancel" || mode == "lowered" || mode == "revoked" {
				wantPrompts = 1
			}
			if prompts != wantPrompts || ordinary != 0 || held != 0 {
				t.Fatalf("prompts=%d ordinary=%d held=%d", prompts, ordinary, held)
			}
		})
	}
}
