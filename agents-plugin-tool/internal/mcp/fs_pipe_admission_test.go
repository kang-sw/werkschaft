package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestFSPipeAdmissionFailureTransport(t *testing.T) {
	for _, failure := range []string{
		"authority", "binding", "record",
		"cwd-file", "cwd-missing", "cwd-reach", "preopen-handle",
		"runtime-handle", "runtime-opened-escape", "runtime-opened-protection", "runtime-reach",
	} {
		t.Run(failure, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			args := map[string]any{"script": "printf started; cat sample.txt; true"}
			path, reason := "", ""
			started, openedFile := false, false
			switch failure {
			case "authority":
				f.setAuthority(wsfs.Authority("invalid"))
				reason = "invalid_authority"
			case "binding":
				f.s.fileWrites = nil
				reason = "invalid_authority"
			case "record":
				f.reader.Delete(f.s.conversation)
				reason = "identity_error"
			case "cwd-file":
				args["cwd"] = filepath.Join(f.root, "sample.txt")
			case "cwd-missing":
				args["cwd"] = filepath.Join(f.root, "missing")
			case "cwd-reach":
				args["cwd"], path, reason = f.external, f.external, "outside_reach"
			case "preopen-handle", "runtime-handle", "runtime-opened-escape", "runtime-opened-protection":
				started = failure != "preopen-handle"
				path, reason = f.root, "unverified_handle"
				if started {
					path = filepath.Join(f.root, "sample.txt")
				}
				_, state := fsReadConfinementCache(t, f)
				protected := filepath.Join(state, "guarded-private-file")
				fsCacheGuardWrite(t, protected, "never returned")
				if failure == "runtime-opened-escape" {
					reason = "outside_reach"
				} else if failure == "runtime-opened-protection" {
					reason = "protection_denied"
				}
				// Scoped production seam models an unverified or retargeted
				// opened handle without racing pathname changes or global hooks.
				f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
					if file.Name() == f.root && started {
						return fsHandlePath(file)
					}
					openedFile = file.Name() == filepath.Join(f.root, "sample.txt")
					switch failure {
					case "runtime-opened-escape":
						return filepath.Join(f.external, "sample.txt"), true
					case "runtime-opened-protection":
						return protected, true
					default:
						return "", false
					}
				}
			case "runtime-reach":
				started = true
				path, reason = filepath.Join(f.external, "sample.txt"), "outside_reach"
				args["script"] = fmt.Sprintf("printf started; cat %q; true", filepath.ToSlash(path))
			}
			for _, inner := range []bool{false, true} {
				resp := fsPipeIntegrationCall(t, f, inner, args)
				if responseIsError(resp) == started {
					t.Fatalf("failure=%s inner=%v started=%v: %s", failure, inner, started, doResponseText(resp))
				}
				if started {
					got := fsPipeIntegrationValue(t, resp, inner)
					if got.ExitCode == 0 || got.Stdout != "started" {
						t.Fatalf("started failure lost its partial output or status: %+v", got)
					}
					if failure != "runtime-reach" && !openedFile {
						t.Fatal("fixture did not reach the opened file check")
					}
				}
				if reason != "" {
					assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, reason)
				}
			}
			// An inner admission refusal throws at the call, rather than
			// returning a runtime value that JavaScript could mistake for success.
			if !started {
				resp := f.do(t, f.siblingKey, "try { ws.fs_pipe("+catalogLiteral(args)+"); return {caught:false}; } catch(e) { return {caught:true}; }")
				if value := fsPipeIntegrationReturn(t, resp); value["caught"] != true {
					t.Fatalf("admission did not throw: %v", value)
				}
				if reason != "" {
					assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, reason)
				}
			}
		})
	}
}

func TestFSPipeAdmissionDynamicSplitBase(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	f.binding.Cwd = f.external
	for _, cwd := range []string{"", ".", "relative"} {
		args := map[string]any{"script": "cat sample.txt"}
		if cwd != "" {
			args["cwd"] = cwd
		}
		direct := f.call(t, "fs.pipe", args)
		// Build the object at runtime to cover invokeDoTool's check as well
		// as the literal static split-base tests in fs_pipe_surface_test.go.
		inner := f.do(t, f.key, "const args=JSON.parse("+catalogLiteral(catalogLiteral(args))+"); return ws.fs_pipe(args);")
		for _, resp := range []response{direct, inner} {
			if !responseIsError(resp) || resp.splitBaseRefusal == "" {
				t.Fatalf("runtime split-base omission/relative cwd admitted: %s", doResponseText(resp))
			}
		}
	}
	args := map[string]any{"script": "cat sample.txt", "cwd": f.root}
	resp := f.do(t, f.key, "const args=JSON.parse("+catalogLiteral(catalogLiteral(args))+"); return ws.fs_pipe(args);")
	if got := fsPipeIntegrationValue(t, resp, true); got.ExitCode != 0 || got.Stdout != "child needle\n" {
		t.Fatalf("runtime absolute cwd rejected or moved: %+v", got)
	}
}

func TestFSPipeAdmissionBoundConfigCannotBeSubstituted(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	setFSPipeSurfaceEnabled(t, f.s, f.leadKey, "true")
	setFSPipeSurfaceEnabled(t, f.s, f.siblingKey, "true")
	for _, enabled := range []bool{false, true, false} {
		setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
		for _, inner := range []bool{false, true} {
			resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": "cat sample.txt", "session_key": f.leadKey})
			if responseIsError(resp) == enabled {
				t.Fatalf("substituted config inner=%v enabled=%v: %s", inner, enabled, doResponseText(resp))
			}
			if enabled && fsPipeIntegrationValue(t, resp, inner).Stdout != "child needle\n" {
				t.Fatal("supplied key moved the enabled call")
			}
		}
	}
}

func TestFSPipeAdmissionRouterInnerCeiling(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	f.s.routerExplore = true
	for _, enabled := range []bool{false, true, false} {
		setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
		resp := f.do(t, f.key, "return ws.fs_pipe({script:'cat sample.txt'});")
		if !responseIsError(resp) {
			t.Fatalf("router inner admission widened with enabled=%v", enabled)
		}
	}
}

func TestFSPipeAdmissionRecordIdentityRefusal(t *testing.T) {
	for _, failure := range []string{"ws-key", "closed", "handed-off"} {
		t.Run(failure, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			rec, ok := f.reader.RecordByReplyID(f.s.conversation)
			if !ok {
				t.Fatal("fixture record missing")
			}
			switch failure {
			case "ws-key":
				rec.WSKey = f.leadKey
			case "closed":
				rec.ClosedAt = "2026-12-30T00:00:00Z"
			case "handed-off":
				rec.HandedOffAt = "2026-12-30T00:00:00Z"
			}
			f.reader.Set(rec)
			args := map[string]any{"script": "cat sample.txt"}
			for _, inner := range []bool{false, true} {
				resp := fsPipeIntegrationCall(t, f, inner, args)
				if !responseIsError(resp) {
					t.Fatalf("invalid record admitted inner=%v: %s", inner, doResponseText(resp))
				}
				assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "identity_error")
			}
			// Identity refusal occurs in static preflight, before line 1.
			resp := f.do(t, f.siblingKey, `throw new Error("line-one-sentinel"); ws.fs_pipe({script:"cat sample.txt"});`)
			if !responseIsError(resp) || strings.Contains(doResponseText(resp), "line-one-sentinel") {
				t.Fatalf("identity refusal did not precede execution: %s", doResponseText(resp))
			}
			assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "identity_error")
		})
	}
}
