package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func prepareSpillReadRig(t *testing.T) (*Server, string, string) {
	t.Helper()
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	setPrepareGateUnlocks(t, s.sessions, f.hosted)
	path := filepath.Join(s.fileWrites.Scratch.SessionDir(), "prepare", "payload.md")
	fsCacheGuardWrite(t, path, "prepared payload needle\n")
	entry, found := s.lookupSession(f.hosted)
	if !found || !entry.isTopLevelLead() || s.effectivePrepareMode(f.hosted) != PrepareModeEnforce {
		t.Fatal("fixture requires a genuine hosted locked lead")
	}
	return s, f.hosted, path
}

func prepareSpillRuntimeRead(s *Server, key string, raw any) response {
	return s.callToolInternal(context.Background(), doRequest(json.RawMessage("2"), "fs.read",
		map[string]any{"session_key": key, "path": raw, "format": "json"}, nil), dispatchOptions{doInner: true})
}

func TestPrepareSpillReadAdmission(t *testing.T) {
	s, key, path := prepareSpillReadRig(t)
	nested := filepath.Join(filepath.Dir(path), "nested", "payload.md")
	fsCacheGuardWrite(t, nested, "prepared payload needle\n")
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "top-level", path: path},
		{name: "nested", path: nested},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, transport := range []struct {
				name string
				run  func() response
			}{
				{name: "direct", run: func() response {
					return prepareGateCall(s, key, "fs.read", map[string]any{"path": tc.path, "format": "json"})
				}},
				{name: "do", run: func() response {
					return runDo(t, s, key, fmt.Sprintf(`return ws.fs_read({path:%q,format:"json"});`, tc.path))
				}},
				{name: "runtime", run: func() response {
					return prepareSpillRuntimeRead(s, key, tc.path)
				}},
			} {
				t.Run(transport.name, func(t *testing.T) {
					resp := transport.run()
					if responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepared payload needle") || strings.Contains(doResponseText(resp), key) {
						t.Fatalf("own prepare file unreadable or key exposed: %s", doResponseText(resp))
					}
				})
			}
		})
	}
	// Closed literals and last-write-proven paths use the existing ws/do proof.
	for _, args := range []string{
		fmt.Sprintf(`{...{path:%q},format:"json"}`, path),
		fmt.Sprintf(`{["path"]:%q,format:"json"}`, path),
		fmt.Sprintf(`{...{},path:%q,format:"json"}`, path),
	} {
		resp := runDo(t, s, key, `return ws.fs_read(`+args+`);`)
		if responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepared payload needle") {
			t.Fatal(doResponseText(resp))
		}
	}
	ledger, _, err := s.sessions.loadPrepareLedger(key)
	if err != nil || len(ledger.UnlockedTools) != 0 {
		t.Fatalf("path exception changed unlocks: %+v %v", ledger, err)
	}
	names := prepareWireNames(t, s)
	if len(names) != 2 || !names["do"] || !names[prepareTool] || names["fs.read"] {
		t.Fatalf("lead listing broadened: %v", names)
	}
	for _, name := range []string{"fs.list", "fs.grep", "fs.glob"} {
		args := map[string]any{"path": filepath.Dir(path), "pattern": "needle"}
		if name != "fs.grep" {
			delete(args, "pattern")
		}
		requirePrepareRefusal(t, prepareGateCall(s, key, name, args), "prepare_locked:")
		body, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		requirePrepareRefusal(t, runDo(t, s, key, "return ws."+name+"("+string(body)+");"), "prepare_locked:")
	}
}

func TestPrepareSpillReadBoundaryDenials(t *testing.T) {
	s, key, path := prepareSpillReadRig(t)
	session := s.fileWrites.Scratch.SessionDir()
	foreign := filepath.Join(filepath.Dir(session), "foreignsession", "prepare", "payload.md")
	prefix := filepath.Join(session+"cousin", "prepare", "payload.md")
	preparePrefix := filepath.Join(session, "prepare-cousin", "payload.md")
	other := filepath.Join(session, "other", "payload.md")
	for _, target := range []string{foreign, prefix, preparePrefix, other} {
		fsCacheGuardWrite(t, target, "must not read\n")
	}
	paths := map[string]any{
		"foreign": foreign, "session-prefix": prefix, "prepare-prefix": preparePrefix,
		"non-prepare": other, "directory": filepath.Dir(path), "missing": path + ".absent",
		"relative": "prepare/payload.md", "object": map[string]any{},
		"traversal-inside":  filepath.Dir(path) + string(filepath.Separator) + ".." + string(filepath.Separator) + "prepare" + string(filepath.Separator) + "payload.md",
		"traversal-outside": filepath.Dir(path) + string(filepath.Separator) + ".." + string(filepath.Separator) + "other" + string(filepath.Separator) + "payload.md",
		"dot-component":     filepath.Dir(path) + string(filepath.Separator) + "." + string(filepath.Separator) + "payload.md",
		"padded":            " " + path,
		"colon-ads":         path + ":stream",
		"nested-colon-ads":  filepath.Join(filepath.Dir(path), "nested", "payload.md:stream"),
	}
	if runtime.GOOS != "windows" {
		unixColon := filepath.Join(filepath.Dir(path), "bad:name.md")
		unixBackslash := filepath.Join(filepath.Dir(path), `bad\name.md`)
		fsCacheGuardWrite(t, unixColon, "must not read\n")
		fsCacheGuardWrite(t, unixBackslash, "must not read\n")
		paths["unix-colon-file"] = unixColon
		paths["unix-backslash-file"] = unixBackslash
	}
	for name, raw := range paths {
		t.Run(name, func(t *testing.T) {
			literal, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			for _, resp := range []response{
				prepareGateCall(s, key, "fs.read", map[string]any{"path": raw, "format": "json"}),
				prepareSpillRuntimeRead(s, key, raw),
				runDo(t, s, key, `throw new Error("executed-before-preflight"); return ws.fs_read({path:`+string(literal)+`,format:"json"});`),
			} {
				requirePrepareRefusal(t, resp, "prepare_locked:")
				if strings.Contains(doResponseText(resp), "must not read") || strings.Contains(doResponseText(resp), key) || strings.Contains(doResponseText(resp), "executed-before-preflight") {
					t.Fatal(doResponseText(resp))
				}
			}
		})
	}
}

func TestPrepareSpillReadDynamicPreflight(t *testing.T) {
	s, key, path := prepareSpillReadRig(t)
	for name, expression := range map[string]string{
		"expression":         `path:p`,
		"spread-override":    fmt.Sprintf(`path:%q,...{path:p}`, path),
		"computed-override":  fmt.Sprintf(`path:%q,[k]:p`, path),
		"dynamic-spread":     `...a`,
		"dynamic-computed":   `[k]:p`,
		"getter":             fmt.Sprintf(`path:%q,get format(){return "json"}`, path),
		"serialization-hook": fmt.Sprintf(`path:%q,toJSON(){return {path:p}}`, path),
	} {
		t.Run(name, func(t *testing.T) {
			code := fmt.Sprintf(`const p=%q,k="path",a={path:p}; throw new Error("executed-before-preflight"); return ws.fs_read({%s});`, path, expression)
			resp := runDo(t, s, key, code)
			requirePrepareRefusal(t, resp, "prepare_locked:")
			text := doResponseText(resp)
			if !strings.Contains(text, "payload_path") || !strings.Contains(text, "fs.read") || strings.Contains(text, "executed-before-preflight") || strings.Contains(text, key) {
				t.Fatal(text)
			}
		})
	}
	// A wholly dynamic object has no StaticKeys; its unknown path must survive
	// the doRequest serialization boundary in the typed guard-only view.
	resp := runDo(t, s, key, fmt.Sprintf(`const a={path:%q}; return ws.fs_read(a);`, path))
	requirePrepareRefusal(t, resp, "payload_path")
	// Later literal writes can prove the path even in an otherwise dynamic shape.
	resp = runDo(t, s, key, fmt.Sprintf(`const a={path:"untrusted"}; return ws.fs_read({...a,path:%q,format:"json"});`, path))
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepared payload needle") {
		t.Fatal(doResponseText(resp))
	}
}

func TestPrepareSpillReadSymlinksAndRuntimeRecheck(t *testing.T) {
	for _, kind := range []string{"leaf-outside", "leaf-inside", "directory", "prepare-root"} {
		t.Run(kind, func(t *testing.T) {
			s, key, path := prepareSpillReadRig(t)
			outside := filepath.Join(s.root, "outside", "payload.md")
			fsCacheGuardWrite(t, outside, "must not read\n")
			link, target, read := path+".link", outside, path+".link"
			switch kind {
			case "leaf-inside":
				target = path
			case "directory":
				link, target = filepath.Join(filepath.Dir(path), "linked"), filepath.Dir(outside)
				read = filepath.Join(link, "payload.md")
			case "prepare-root":
				if err := os.RemoveAll(filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
				link, target, read = filepath.Dir(path), filepath.Dir(outside), path
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			for _, resp := range []response{
				prepareGateCall(s, key, "fs.read", map[string]any{"path": read, "format": "json"}),
				prepareSpillRuntimeRead(s, key, read),
				runDo(t, s, key, fmt.Sprintf(`return ws.fs_read({path:%q,format:"json"});`, read)),
			} {
				requirePrepareRefusal(t, resp, "prepare_locked:")
			}
		})
	}
	t.Run("static-proof-does-not-authorize-runtime", func(t *testing.T) {
		s, key, path := prepareSpillReadRig(t)
		args := map[string]any{"session_key": key, "path": path, "format": "json"}
		check := s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"), "fs.read", args, nil))
		if responseIsError(check) {
			t.Fatal(doResponseText(check))
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		requirePrepareRefusal(t, prepareSpillRuntimeRead(s, key, path), "prepare_locked:")
	})
	t.Run("handler-rechecks-after-dispatch", func(t *testing.T) {
		s, key, path := prepareSpillReadRig(t)
		oldHook := testPanicHook
		t.Cleanup(func() { testPanicHook = oldHook })
		testPanicHook = func(name string) {
			if name == "fs.read" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
		}
		resp := prepareSpillRuntimeRead(s, key, path)
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepare_locked:") {
			t.Fatalf("handler reused dispatch proof: %s", doResponseText(resp))
		}
	})
}

func TestPrepareSpillReadKeepsOrdinaryAdmission(t *testing.T) {
	s, key, path := prepareSpillReadRig(t)
	ordinary := filepath.Join(s.root, "ordinary.txt")
	fsCacheGuardWrite(t, ordinary, "ordinary read needle\n")
	setPrepareGateUnlocks(t, s.sessions, key, "fs.read")
	for _, resp := range []response{
		prepareGateCall(s, key, "fs.read", map[string]any{"path": ordinary}),
		runDo(t, s, key, fmt.Sprintf(`const a={path:%q}; return ws.fs_read(a);`, ordinary)),
	} {
		if responseIsError(resp) || !strings.Contains(doResponseText(resp), "ordinary read needle") {
			t.Fatal(doResponseText(resp))
		}
	}
	// An existing unlock does not opt a read into the exception's recheck.
	entry, found := s.lookupSession(key)
	exempt := false
	refusal, _ := s.prepareGate("fs.read", map[string]any{"path": path}, key, entry, found, dispatchOptions{prepareReadExempt: &exempt})
	if refusal != "" || exempt {
		t.Fatalf("ordinary U read took the path exception: %s, exempt=%v", refusal, exempt)
	}
	worker, workerKey, _ := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
	workerFile := filepath.Join(worker.root, "ordinary.txt")
	fsCacheGuardWrite(t, workerFile, "worker read needle\n")
	resp := runDo(t, worker, workerKey, fmt.Sprintf(`const a={path:%q}; return ws.fs_read(a);`, workerFile))
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), "worker read needle") {
		t.Fatal(doResponseText(resp))
	}
}

func TestPrepareSpillReadEarlierGatesAndTransport(t *testing.T) {
	t.Run("call-envelope-keeps-lock", func(t *testing.T) {
		s, key, path := prepareSpillReadRig(t)
		s.descriptor.callFallback = true
		resp := prepareGateCall(s, key, "call", map[string]any{
			"tool": "fs.read", "arguments": map[string]any{"path": path, "format": "json"},
		})
		requirePrepareRefusal(t, resp, "prepare_locked:")
	})
	t.Run("eligibility-still-required", func(t *testing.T) {
		s, key, path := prepareSpillReadRig(t)
		s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
		for _, resp := range []response{
			prepareGateCall(s, key, "fs.read", map[string]any{"path": path}),
			prepareSpillRuntimeRead(s, key, path),
			runDo(t, s, key, fmt.Sprintf(`return ws.fs_read({path:%q});`, path)),
		} {
			if !responseIsError(resp) || strings.Contains(doResponseText(resp), "prepared payload needle") {
				t.Fatalf("path exception bypassed E: %s", doResponseText(resp))
			}
		}
	})
	t.Run("identity-still-required", func(t *testing.T) {
		s, _, path := prepareSpillReadRig(t)
		resp := prepareGateCall(s, "unregistered-caller-key", "fs.read", map[string]any{"path": path})
		if !responseIsError(resp) || strings.Contains(doResponseText(resp), "prepared payload needle") {
			t.Fatalf("path exception bypassed identity: %s", doResponseText(resp))
		}
	})
	t.Run("exception-precedes-ledger-refusal", func(t *testing.T) {
		s, key, path := prepareSpillReadRig(t)
		sessionTestExec(t, s.sessions, key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte("{bad"), key)
		resp := prepareSpillRuntimeRead(s, key, path)
		if responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepared payload needle") {
			t.Fatalf("ledger refusal hid prepared context: %s", doResponseText(resp))
		}
		requirePrepareRefusal(t, prepareSpillRuntimeRead(s, key, filepath.Join(s.root, "other")), "prepare_ledger_unavailable:")
	})
}
