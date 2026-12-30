package mcp

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Part 1's admission/identity/launch matrix still applies to the same handler.
// These cases exercise registered interpreters through both real dispatch paths.
func TestFSPipeExtensionsMixed(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"aggregate", `find . -name '*.log' -type f | xargs grep -h hit | awk '{print $2}' | sort | uniq -c`, "      2 blue\n      1 red\n"},
		{"json", `cat *.json | jq -r '.items[].name' | sed -n '2,3p'`, "two\nthree\n"},
		{"argv-env", `awk -v marker=bound 'BEGIN {print marker, ARGV[1], ENVIRON["HOME"], ENVIRON["PWD"], ENVIRON["PIPE_PRIVATE"]}' sample.txt`, "bound sample.txt ROOT ROOT \n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			mustWrite(t, f.root, "a.log", "hit blue\nhit red\nmiss green\n")
			mustWrite(t, f.root, "b.log", "hit blue\n")
			mustWrite(t, f.root, "a.json", `{"items":[{"name":"one"},{"name":"two"}]}`)
			mustWrite(t, f.root, "b.json", `{"items":[{"name":"three"}]}`)
			f.s.env = newProcEnv(append(f.s.environ(), "PIPE_PRIVATE=host-sentinel"))
			want := strings.ReplaceAll(tc.want, "ROOT", filepath.ToSlash(f.root))
			var values []any
			for _, inner := range []bool{false, true} {
				resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": tc.script})
				got := fsPipeIntegrationValue(t, resp, inner)
				if got.ExitCode != 0 || got.Stdout != want || got.Stderr != "" || got.Truncated {
					t.Fatalf("inner=%v: %+v want=%q", inner, got, want)
				}
				if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
					t.Fatalf("successful pipeline diagnosed: %s", diagnostic)
				}
				values = append(values, got)
			}
			if !reflect.DeepEqual(values[0], values[1]) {
				t.Fatalf("transport parity: %v", values)
			}
		})
	}
}

func TestFSPipeExtensionsAdmission(t *testing.T) {
	for _, failure := range []string{"schema", "ast", "fd", "cwd", "preopen-handle", "config", "authority"} {
		t.Run(failure, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			args := map[string]any{"script": `awk 'BEGIN {print "never-started"}' | jq . | sed -n p`}
			reason := ""
			switch failure {
			case "schema":
				args["timeout_ms"] = "invalid"
			case "ast":
				args["script"] = `awk 'BEGIN {print "never-started"}'; exec jq .`
			case "fd":
				args["script"] = `awk 'BEGIN {print "never-started"}' | sed -n p >&7`
			case "cwd":
				args["cwd"], reason = f.external, "outside_reach"
			case "preopen-handle":
				f.s.fsReadHandlePath = fsPipeExtensionsUnverifiedHandle
				reason = "unverified_handle"
			case "config":
				setFSPipeEnabled(t, f.s, f.key, "invalid")
				reason = "config_error"
			case "authority":
				f.setAuthority("")
				reason = "invalid_authority"
			}
			for _, inner := range []bool{false, true} {
				resp := fsPipeIntegrationCall(t, f, inner, args)
				if !responseIsError(resp) {
					t.Fatalf("admission returned a value, inner=%v: %s", inner, doResponseText(resp))
				}
				if reason != "" {
					fsPipeExtensionsReason(t, resp, f.root, reason)
				}
			}
			if failure == "config" {
				// Configuration is checked during ws/do preflight, before any
				// JS line can run, even with dynamically constructed arguments.
				resp := f.do(t, f.key, `throw new Error("line-one-sentinel"); ws.fs_pipe({script:"jq -n ."});`)
				if !responseIsError(resp) || strings.Contains(doResponseText(resp), "line-one-sentinel") {
					t.Fatalf("config preflight did not precede execution: %s", doResponseText(resp))
				}
				fsPipeExtensionsReason(t, resp, f.root, reason)
				return
			}
			// Dynamic arguments reach the actual call; catching it distinguishes
			// an admission throw from a started nonzero runtime value.
			code := "const args=JSON.parse(" + catalogLiteral(catalogLiteral(args)) + "); try {ws.fs_pipe(args); return {caught:false};} catch(e) {return {caught:true};}"
			if got := fsPipeIntegrationReturn(t, f.do(t, f.key, code)); got["caught"] != true {
				t.Fatalf("admission did not throw: %v", got)
			}
		})
	}
}

func TestFSPipeExtensionsInterpreterFailures(t *testing.T) {
	for _, tc := range []struct{ name, script, reason string }{
		{"system", `awk 'BEGIN {system("private-command")}' | cat; true`, "awk_noexec"},
		{"command-getline", `awk 'BEGIN {"private-command" | getline x; print x}' | cat; true`, "awk_noexec"},
		{"write", `awk 'BEGIN {print "changed" > "sample.txt"}' | cat; true`, "awk_no_file_writes"},
		{"json", `printf '{' | jq . | sed -n p; true`, "jq_invalid_json"},
		{"jq-runtime", `printf '0' | jq 'error("private-error")' | sed -n p; true`, "jq_runtime_error"},
		{"sed-subset", `printf x | sed 'w private-target'`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			for _, inner := range []bool{false, true} {
				resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": tc.script})
				got := fsPipeIntegrationValue(t, resp, inner)
				if got.ExitCode == 0 || got.Stdout != "" || len(got.Stdout)+len(got.Stderr) > 64<<10 || strings.Contains(got.Stderr, "private-") {
					t.Fatalf("started interpreter refusal inner=%v: %+v", inner, got)
				}
				if tc.reason != "" {
					fsPipeExtensionsReason(t, resp, f.root, tc.reason)
				}
			}
			// NoFileWrites must preserve the VFS fixture, not merely report error.
			resp := f.call(t, "fs.pipe", map[string]any{"script": "cat sample.txt"})
			if got := fsPipeAdapterValue(t, resp); got.Stdout != "child needle\n" {
				t.Fatalf("interpreter modified input: %+v", got)
			}
		})
	}
}

// Check the separate keyed channel, never stderr/warnings as a substitute.
func fsPipeExtensionsReason(t *testing.T, resp response, root, reason string) {
	t.Helper()
	_, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, worktree, _ := decodeFSReadDiagnostic(t, diagnostic)
	if overflow || worktree != root || len(issues) == 0 {
		t.Fatalf("invalid diagnostic: %s", diagnostic)
	}
	found := false
	for _, issue := range issues {
		if issue.Mode != "enforce" {
			t.Fatalf("runtime mode: %+v", issue)
		}
		found = found || issue.Reason == reason
	}
	if !found {
		t.Fatalf("missing reason %q: %s", reason, diagnostic)
	}
}

func TestFSPipeExtensionsJoinedDiagnostics(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	outside := filepath.Join(f.external, "sample.txt")
	code := "const a=ws.fs_pipe({script:" + catalogLiteral(`printf '' | awk 'BEGIN {system("private-command")}'`) + "});"
	code += "const b=ws.fs_pipe({script:" + catalogLiteral(fmt.Sprintf("printf '' | sed -n p %q; true", filepath.ToSlash(outside))) + "});"
	code += `const c=ws.fs_pipe({script:"printf '{' | jq .; true"}); return {codes:[a.exit_code,b.exit_code,c.exit_code]};`
	resp := f.do(t, f.siblingKey, code)
	value := fsPipeIntegrationReturn(t, resp)
	codes, ok := value["codes"].([]any)
	if !ok || len(codes) != 3 {
		t.Fatalf("independent values: %v", value)
	}
	for _, code := range codes {
		if code == float64(0) {
			t.Fatalf("runtime failure erased: %v", codes)
		}
	}
	_, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, root, _ := decodeFSReadDiagnostic(t, diagnostic)
	if overflow || root != f.root || len(issues) != 3 {
		t.Fatalf("independent diagnostic aggregation: %s", diagnostic)
	}
	for _, reason := range []string{"awk_noexec", "outside_reach", "jq_invalid_json"} {
		fsPipeExtensionsReason(t, resp, f.root, reason)
	}
	if issues[1].Path != outside {
		t.Fatalf("mid-stage target lost: %+v", issues[1])
	}
	next := fsPipeIntegrationCall(t, f, true, map[string]any{"script": `printf '1' | jq . | sed -n p`})
	if got := fsPipeIntegrationValue(t, next, true); got.ExitCode != 0 || got.Stdout != "1\n" {
		t.Fatalf("next invocation: %+v", got)
	}
	if _, diagnostic := fsReadConfinementBlocks(t, next); diagnostic != "" {
		t.Fatalf("collector leaked across calls: %s", diagnostic)
	}
}
