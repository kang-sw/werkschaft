package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfspipe"
)

func TestFSPipeDiagnosticJoinedCalls(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	if err := (sessionConfigAdapter{s: f.s.sessions}).SetOverride(f.key, wsconfig.ItemFSReadConfinement, "enforce"); err != nil {
		t.Fatal(err)
	}
	outside, lead := filepath.Join(f.external, "sample.txt"), filepath.Join(f.leadRoot, "sample.txt")
	script := fmt.Sprintf("printf kept; cat %q; true", filepath.ToSlash(outside))
	code := "const a=ws.fs_pipe({script:" + catalogLiteral(script) + "}); const b=ws.fs_pipe({script:" + catalogLiteral(script) + "}); let caught=0;"
	code += "try { ws.fs_pipe({script:'true',cwd:" + catalogLiteral(f.external) + "}); } catch(e) { caught++; }"
	code += "try { ws.fs.read({path:" + catalogLiteral(outside) + "}); } catch(e) { caught++; }"
	code += "const c=ws.fs_pipe({script:" + catalogLiteral(fmt.Sprintf("cat %q; true", filepath.ToSlash(lead))) + "}); return {values:[a,b,c],caught};"
	resp := f.do(t, f.siblingKey, code)
	value := fsPipeIntegrationReturn(t, resp)
	if value["caught"] != float64(2) {
		t.Fatalf("pre-execution errors did not throw: %v", value)
	}
	values, ok := value["values"].([]any)
	if !ok || len(values) != 3 {
		t.Fatalf("joined fixed values: %v", value)
	}
	for i, raw := range values {
		got := fsPipeAdapterValue(t, toolJSONResponse(json.RawMessage("1"), raw, nil))
		if got.ExitCode == 0 || i < 2 && got.Stdout != "kept" {
			t.Fatalf("runtime result was replaced by a diagnostic: %+v", got)
		}
		if strings.Contains(got.Stderr, "fs_read_confinement") || strings.Contains(strings.Join(got.Warnings, ""), "fs_read_confinement") {
			t.Fatal("structured diagnostic moved into stderr or warnings")
		}
	}
	_, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, root, _ := decodeFSReadDiagnostic(t, diagnostic)
	if overflow || root != f.root || len(issues) != 3 {
		t.Fatalf("distinct direct-read/pipe/caught diagnostics were lost or duplicated: %s", diagnostic)
	}
	for i, path := range []string{outside, f.external, lead} {
		if issues[i].Path != path || issues[i].Mode != "enforce" || issues[i].Reason != "outside_reach" {
			t.Fatalf("joined issue %d: %+v", i, issues[i])
		}
	}
	// Collectors belong to the outer invocation, rather than the connection.
	next := f.do(t, f.key, "return ws.fs_pipe({script:'cat sample.txt'});")
	if got := fsPipeIntegrationValue(t, next, true); got.Stdout != "child needle\n" {
		t.Fatalf("subsequent value: %+v", got)
	}
	if _, diagnostic := fsReadConfinementBlocks(t, next); diagnostic != "" {
		t.Fatalf("diagnostics leaked into the next invocation: %s", diagnostic)
	}
}

func TestFSPipeDiagnosticBudgetPressure(t *testing.T) {
	for _, largeReturn := range []bool{false, true} {
		t.Run(fmt.Sprint(largeReturn), func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			f.s.doLimits = wsdo.Limits{MaxTotalBytes: 4096, MaxReturnBytes: 2048}
			prefix := filepath.ToSlash(filepath.Join(f.external, strings.Repeat("long-", 30)))
			// Twenty-four started calls stay below the real 32-call budget;
			// long denied targets fill the independent diagnostic budget.
			code := "for(let i=0;i<24;i++){ws.fs_pipe({script:'cat '+JSON.stringify(" + catalogLiteral(prefix) + "+i)+'; true'});} "
			if largeReturn {
				code += "return {preserved:42,body:'x'.repeat(3000)};"
			} else {
				code += "return {preserved:42};"
			}
			resp := f.do(t, f.key, code)
			if responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
			payload, diagnostic := fsReadConfinementBlocks(t, resp)
			issues, overflow, root, _ := decodeFSReadDiagnostic(t, diagnostic)
			total := len(diagnostic)
			for _, block := range payload {
				total += len(block.Text)
			}
			if total > f.s.doLimits.MaxTotalBytes || !overflow || len(issues) == 0 || root != f.root || len(payload) != 1 {
				t.Fatalf("diagnostics/value shared budget: bytes=%d issues=%d overflow=%v payload=%d", total, len(issues), overflow, len(payload))
			}
			if !largeReturn && fsReadConfinementReturn(payload[0].Text) != `{"preserved":42}` {
				t.Fatalf("diagnostics replaced a small return: %s", payload[0].Text)
			}
			if largeReturn && (!strings.Contains(payload[0].Text, "body") || !strings.Contains(payload[0].Text, strings.Repeat("x", 32))) {
				t.Fatalf("budget pressure swallowed the value: %s", payload[0].Text)
			}
			seen := map[string]bool{}
			for _, issue := range issues {
				if issue.Reason != "outside_reach" || issue.Mode != "enforce" || seen[issue.Path] {
					t.Fatalf("invalid/duplicate retained diagnostic: %+v", issue)
				}
				seen[issue.Path] = true
			}
		})
	}
}

func TestFSPipeDiagnosticRuntimeLimits(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	// Sparse fixture crosses the input cap without allocating a 16 MiB Go
	// string. wc streams bytes instead of retaining text lines or output.
	large := filepath.Join(f.root, "large-input")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	truncateErr := file.Truncate(wsfspipe.MaxInput + 1)
	closeErr := file.Close()
	if truncateErr != nil || closeErr != nil {
		t.Fatalf("sparse fixture: truncate=%v close=%v", truncateErr, closeErr)
	}
	mustWrite(t, f.root, "output", strings.Repeat("x", wsfspipe.MaxOutput+1))
	cases := []struct {
		name, script, reason string
	}{
		{"input", "wc -c large-input; true", "input_limit"},
		{"output", "cat output; true", "output_limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, inner := range []bool{false, true} {
				args := map[string]any{"script": tc.script}
				// Return the inner result at the tool seam but only summarize
				// large output in JS; ws/do's own return budget is independent.
				var resp response
				if inner && tc.name == "output" {
					resp = f.do(t, f.key, "const r=ws.fs_pipe("+catalogLiteral(args)+"); return {stdout:r.stdout.length,stderr:r.stderr.length,exit_code:r.exit_code,truncated:r.truncated};")
					v := fsPipeIntegrationReturn(t, resp)
					if v["exit_code"] == float64(0) || v["truncated"] != true || v["stdout"].(float64)+v["stderr"].(float64) > wsfspipe.MaxOutput {
						t.Fatalf("inner bounded output summary: %v", v)
					}
				} else {
					resp = fsPipeIntegrationCall(t, f, inner, args)
					got := fsPipeIntegrationValue(t, resp, inner)
					if got.ExitCode == 0 || len(got.Stdout)+len(got.Stderr) > wsfspipe.MaxOutput || tc.name == "output" && !got.Truncated {
						t.Fatalf("runtime %s inner=%v: exit=%d stdout=%d stderr=%d truncated=%v", tc.name, inner, got.ExitCode, len(got.Stdout), len(got.Stderr), got.Truncated)
					}
				}
				assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", tc.reason)
			}
		})
	}
}
