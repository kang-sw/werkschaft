package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newFSPipeAdapterFixture(t *testing.T) *fsReadConfinementFixture {
	t.Helper()
	f := newFSReadConfinementFixture(t)
	setFSPipeEnabled(t, f.s, f.key, "true")
	return f
}

func setFSPipeEnabled(t *testing.T, s *Server, key, value string) {
	t.Helper()
	if err := s.sessions.setOverride(key, wsconfig.ItemFSPipeEnabled, value); err != nil {
		t.Fatal(err)
	}
}

func fsPipeAdapterCall(s *Server, args map[string]any, state *doCallState) response {
	return s.callFSPipe(context.Background(), json.RawMessage("1"), args, nil, state)
}

func fsPipeAdapterValue(t *testing.T, resp response) wsfspipe.Result {
	t.Helper()
	if responseIsError(resp) {
		t.Fatalf("unexpected admission refusal: %s", doResponseText(resp))
	}
	blocks, _ := fsReadConfinementBlocks(t, resp)
	if len(blocks) != 1 || blocks[0].Type != "text" {
		t.Fatalf("fixed result blocks: %+v", blocks)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(blocks[0].Text), &fields); err != nil {
		t.Fatalf("invalid result JSON: %v", err)
	}
	for name := range fields {
		if !slices.Contains([]string{"stdout", "stderr", "exit_code", "truncated", "warnings"}, name) {
			t.Fatalf("unexpected result field %q", name)
		}
	}
	for _, name := range []string{"stdout", "stderr", "exit_code"} {
		if fields[name] == nil {
			t.Fatalf("missing result field %q", name)
		}
	}
	var value wsfspipe.Result
	if err := json.Unmarshal([]byte(blocks[0].Text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestFSPipeAdapterArguments(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	for name, patch := range map[string]map[string]any{
		"missing": {"script": nil}, "empty": {"script": ""}, "number": {"script": 7},
		"nul-script": {"script": "echo \x00"}, "unknown": {"format": "json"},
		"cwd-type": {"cwd": 7}, "cwd-null": {"cwd": nil}, "cwd-nul": {"cwd": "\x00"},
		"key-type": {"session_key": true}, "key-null": {"session_key": nil},
		"timeout-null": {"timeout_ms": nil}, "timeout-string": {"timeout_ms": "1"},
		"timeout-zero": {"timeout_ms": 0}, "timeout-negative": {"timeout_ms": -1},
		"timeout-fraction": {"timeout_ms": 1.5}, "timeout-large": {"timeout_ms": 30001},
		"timeout-nan": {"timeout_ms": math.NaN()}, "timeout-inf": {"timeout_ms": math.Inf(1)},
	} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{"script": "echo safe"}
			maps.Copy(args, patch)
			if resp := fsPipeAdapterCall(f.s, args, nil); !responseIsError(resp) {
				t.Fatalf("invalid args admitted: %+v", resp)
			}
		})
	}
	for _, ms := range []int{1, 30000} {
		_, _, timeout, err := fsPipeArguments(map[string]any{"script": "true", "timeout_ms": ms})
		if err != nil || timeout != time.Duration(ms)*time.Millisecond {
			t.Fatalf("valid timeout %d: %v %v", ms, timeout, err)
		}
	}
	value := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, map[string]any{"script": "cat sample.txt"}, nil))
	if value.Stdout != "child needle\n" || value.Stderr != "" || value.ExitCode != 0 {
		t.Fatalf("fixed result: %+v", value)
	}
}

func TestFSPipeAdapterAdmissionAndRuntime(t *testing.T) {
	for _, kind := range []string{"ast", "fd", "cwd-file", "cwd-missing", "cwd-reach", "handle-preopen", "handle-runtime", "reach-runtime"} {
		t.Run(kind, func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			args := map[string]any{"script": "cat sample.txt"}
			admission := true
			reason := ""
			switch kind {
			case "ast":
				args["script"] = "echo visible; exec cat sample.txt"
			case "fd":
				args["script"] = "echo x >&7 | cat"
			case "cwd-file":
				args["cwd"] = filepath.Join(f.root, "sample.txt")
			case "cwd-missing":
				args["cwd"] = filepath.Join(f.root, "missing")
			case "cwd-reach":
				args["cwd"], reason = f.external, "outside_reach"
			case "handle-preopen", "handle-runtime":
				admission = kind == "handle-preopen"
				reason = "unverified_handle"
				f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
					if admission || file.Name() != f.root {
						return "", false
					}
					return fsHandlePath(file)
				}
			case "reach-runtime":
				admission, reason = false, "outside_reach"
				args["script"] = fmt.Sprintf("cat %q; true", filepath.ToSlash(filepath.Join(f.external, "sample.txt")))
			}
			resp := fsPipeAdapterCall(f.s, args, nil)
			if responseIsError(resp) != admission {
				t.Fatalf("failure transport: %+v", resp)
			}
			if !admission {
				if got := fsPipeAdapterValue(t, resp); got.ExitCode == 0 || got.Stdout != "" {
					t.Fatalf("runtime refusal was cleared by true: %+v", got)
				}
			} else if strings.Contains(doResponseText(resp), "visible") && kind == "ast" {
				// The error may quote rejected syntax, but command output must not exist.
				blocks, _ := fsReadConfinementBlocks(t, resp)
				if len(blocks) != 1 || json.Valid([]byte(blocks[0].Text)) {
					t.Fatal("AST refusal produced a runtime result")
				}
			}
			_, diagnostic := fsReadConfinementBlocks(t, resp)
			if reason != "" {
				issues, _, _, _ := decodeFSReadDiagnostic(t, diagnostic)
				if len(issues) != 1 || issues[0].Reason != reason {
					t.Fatalf("guard diagnostic: %+v", issues)
				}
			}
		})
	}
}

func TestFSPipeAdapterConfigAndLaunchIntersection(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	for _, allowed := range []string{"do,fs.read", "do,fs.read,fs.pipe", ""} {
		f.s.env = newProcEnv(append(f.s.environ(), envAllowedTools+"="+allowed))
		for _, enabled := range []string{"false", "true", "false", "true"} {
			setFSPipeEnabled(t, f.s, f.key, enabled)
			on, err := f.s.fsPipeEnabled()
			if err != nil || on != (enabled == "true") {
				t.Fatalf("live predicate: %v %v", on, err)
			}
			for _, inner := range []bool{false, true} {
				var state *doCallState
				if inner {
					state = &doCallState{}
				}
				resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true", "session_key": f.leadKey}, state)
				want := enabled == "true" && (allowed == "" || strings.Contains(allowed, "fs.pipe"))
				if responseIsError(resp) == want {
					t.Fatalf("launch=%q config=%s inner=%v: %+v", allowed, enabled, inner, resp)
				}
			}
		}
	}
	// A substituted key with an enabled session cannot defeat the bound key.
	setFSPipeEnabled(t, f.s, f.leadKey, "true")
	setFSPipeEnabled(t, f.s, f.key, "false")
	if resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true", "session_key": f.leadKey}, nil); !responseIsError(resp) {
		t.Fatal("supplied key widened config")
	}
	setFSPipeEnabled(t, f.s, f.key, "TRUE")
	resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true"}, nil)
	assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "config_error")
	if !responseIsError(resp) {
		t.Fatal("noncanonical config admitted")
	}
}

func TestFSPipeAdapterStrictConfigReadFailure(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			// A successful project fallback must not swallow the bound session
			// reader's load error, including a non-nil but unusable store.
			opts := f.s.configOptions()
			opts.RepoRoot, opts.ProjectRoot = f.root, f.root
			resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
			if err := resolver.Set(wsconfig.ItemFSPipeEnabled, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
				t.Fatal(err)
			}
			original := f.s.sessions
			defer func() { f.s.sessions = original }()
			f.s.sessions = &sessionStore{cacheHome: filepath.Join(f.root, "sample.txt")}
			if missing {
				f.s.sessions = nil
			}
			resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true"}, nil)
			if !responseIsError(resp) {
				t.Fatal("unavailable session reader admitted project fallback")
			}
			assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "config_error")
		})
	}
}

func TestFSPipeAdapterAgentlessAndProjection(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	s := newCallTestServerWithEnv(f.root, f.leadEnv)
	t.Cleanup(s.Close)
	opts := s.configOptions()
	opts.RepoRoot, opts.ProjectRoot = f.root, f.root
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	for _, enabled := range []string{"false", "true", "false"} {
		if err := resolver.Set(wsconfig.ItemFSPipeEnabled, enabled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
			t.Fatal(err)
		}
		resp := fsPipeAdapterCall(s, map[string]any{"script": "cat sample.txt"}, nil)
		if responseIsError(resp) != (enabled == "false") {
			t.Fatalf("keyless config=%s: %+v", enabled, resp)
		}
	}
	// This evaluator carries a not-yet-published identity and must retain
	// the same inherited policy as prepare's existing synthetic projection.
	key := "pending-pipe-worker"
	view := &sessionStore{pendingPrepare: &prepareMintIdentity{
		source: f.s.sessions, key: key, configParent: f.key, entry: sessionEntry{root: f.root},
	}}
	projected := &Server{root: f.root, sessions: view, env: newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key))}
	if on, err := projected.fsPipeEnabled(); !on || err != nil {
		t.Fatalf("synthetic worker projection: %v %v", on, err)
	}
}

func TestFSPipeAdapterForcedReachAndExemptions(t *testing.T) {
	for _, authority := range []wsfs.Authority{wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite, wsfs.AuthorityFull} {
		for _, mode := range []string{"off", "warn", "enforce"} {
			t.Run(string(authority)+"/"+mode, func(t *testing.T) {
				f := newFSPipeAdapterFixture(t)
				f.setMode(t, f.key, mode)
				f.setAuthority(authority)
				for _, key := range []string{"", f.key, f.leadKey, f.siblingKey} {
					args := map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(filepath.Join(f.external, "sample.txt"))), "session_key": key}
					value := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, args, nil))
					if (value.ExitCode == 0) != (authority == wsfs.AuthorityFull) {
						t.Fatalf("forced child reach: %+v", value)
					}
					local := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, map[string]any{"script": "cat sample.txt", "session_key": key}, nil))
					if local.Stdout != "child needle\n" {
						t.Fatalf("supplied key moved cwd: %+v", local)
					}
				}
			})
		}
	}
	f := newFSPipeAdapterFixture(t)
	rec, _ := f.reader.RecordByReplyID(f.s.conversation)
	rec.Lead, rec.Parent = true, nil
	f.reader.Set(rec)
	value := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(filepath.Join(f.external, "sample.txt")))}, nil))
	if value.ExitCode != 0 || value.Stdout != "external needle\n" {
		t.Fatalf("lead reach exemption: %+v", value)
	}
}

func TestFSPipeAdapterLiveGrants(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	args := map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(filepath.Join(f.external, "sample.txt")))}
	for _, granted := range []bool{false, true, false} {
		f.setGrants()
		if granted {
			f.setGrants(f.external)
		}
		value := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, args, nil))
		if (value.ExitCode == 0) != granted {
			t.Fatalf("live grants=%v: %+v", granted, value)
		}
	}
	f.setAuthority("")
	if resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true"}, nil); !responseIsError(resp) {
		t.Fatal("revoked authority admitted")
	}
}

func TestFSPipeAdapterSplitBase(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	f.binding.Cwd = f.external
	for _, cwd := range []any{nil, "", ".", "relative"} {
		args := map[string]any{"script": "true", "session_key": f.leadKey}
		if cwd != nil {
			args["cwd"] = cwd
		}
		if !splitBaseShapeFor(wsagent.FSPipeTool, args).candidate {
			t.Fatalf("static split shape missed: %+v", args)
		}
		resp := fsPipeAdapterCall(f.s, args, nil)
		if !responseIsError(resp) || resp.splitBaseRefusal == "" || !strings.Contains(resp.splitBaseRefusal, f.root) || !strings.Contains(resp.splitBaseRefusal, f.external) {
			t.Fatalf("trusted split base bypass: %+v", resp)
		}
	}
	if splitBaseShapeFor(wsagent.FSPipeTool, map[string]any{"cwd": doUnknown{}}).candidate {
		t.Fatal("dynamic cwd was treated as omitted")
	}
	value := fsPipeAdapterValue(t, fsPipeAdapterCall(f.s, map[string]any{"script": "true", "cwd": f.root}, nil))
	if value.ExitCode != 0 {
		t.Fatalf("absolute split retry: %+v", value)
	}
}

func TestFSPipeAdapterWindowsCwd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("native Windows adapter path boundary")
	}
	root := wstestutil.CanonicalTempDir(t)
	shell := "/" + strings.ToLower(root[:1]) + filepath.ToSlash(root[2:])
	if got := wsfspipe.NativePath(shell); !strings.EqualFold(got, root) {
		t.Fatalf("shell cwd=%q native=%q root=%q", shell, got, root)
	}
	if splitBaseShapeFor(wsagent.FSPipeTool, map[string]any{"cwd": shell}).candidate {
		t.Fatal("shell drive cwd refused as relative")
	}
	if _, err := fsPipeDirectory(root, "C:relative"); err == nil {
		t.Fatal("drive-relative cwd admitted")
	}
}

func TestFSPipeAdapterDoAggregation(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	state := &doCallState{}
	outside := filepath.ToSlash(filepath.Join(f.external, "sample.txt"))
	code := fmt.Sprintf("const a = ws.fs_pipe({script:%q}); const b = ws.fs_pipe({script:%q}); try { ws.fs_pipe({script:'true',cwd:%q}); } catch (_) {} return [a.exit_code,b.exit_code];",
		"cat \""+outside+"\"", "cat \""+outside+"\"", f.external)
	result := wsdo.Run(context.Background(), wsdo.RunOptions{
		Code: code, ToolPaths: []string{"fs_pipe"},
		Invoke: func(ctx context.Context, req wsdo.CallRequest) wsdo.CallResult {
			resp := f.s.callFSPipe(ctx, json.RawMessage("1"), req.Args, nil, state)
			if responseIsError(resp) {
				return wsdo.CallResult{Err: errors.New(doResponseText(resp))}
			}
			value := fsPipeAdapterValue(t, resp)
			return wsdo.CallResult{Value: map[string]any{"stdout": value.Stdout, "stderr": value.Stderr, "exit_code": value.ExitCode}}
		},
	})
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	text := formatDoFSReadResult(&result, false, wsdo.Limits{}, state, nil)
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, text)
	if overflow || len(issues) != 2 {
		t.Fatalf("independent caught/runtime diagnostics: %+v overflow=%v", issues, overflow)
	}
	if !strings.Contains(result.Formatted, "1") || strings.Contains(result.Formatted, "fs_read_confinement") {
		t.Fatalf("fixed values contaminated: %s", result.Formatted)
	}
}

// Keep the authenticated key's record lookup separate from request arguments.
func TestFSPipeAdapterIdentityRefusal(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	rec, _ := f.reader.RecordByReplyID(f.s.conversation)
	rec.WSKey = f.leadKey
	f.reader.Set(rec)
	resp := fsPipeAdapterCall(f.s, map[string]any{"script": "true", "session_key": f.key}, nil)
	if !responseIsError(resp) {
		t.Fatal("mismatched authenticated record admitted")
	}
	assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "identity_error")
	if wsmailbox.ReplyID(f.key) != f.s.conversation {
		t.Fatal("fixture no longer models an authenticated bound child")
	}
}
