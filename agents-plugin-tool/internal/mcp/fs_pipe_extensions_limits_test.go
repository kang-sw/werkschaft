package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfspipe"
)

// Build cap inputs incrementally, keeping fixture construction out of the
// interpreter's heap watchdog and avoiding a retained 16 MiB Go string.
func fsPipeExtensionsInput(t *testing.T, root, name, block string, count int, suffix string) {
	t.Helper()
	file, err := os.Create(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	for i := 0; i < count; i++ {
		if _, err := io.WriteString(writer, block); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := io.WriteString(writer, suffix); err != nil {
		t.Fatal(err)
	}
	if err := writer.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFSPipeExtensionsSedCaps(t *testing.T) {
	const space = 4 << 20 // LF frames the record and is excluded from this cap.
	for _, kind := range []string{"line", "pattern", "visits", "matches", "regex-program"} {
		for _, extra := range []int{0, 1} {
			if kind == "regex-program" && extra == 0 {
				continue // Small regex behavior is already covered in mixed pipelines.
			}
			t.Run(fmt.Sprintf("%s/%d", kind, extra), func(t *testing.T) {
				f := newFSPipeIntegrationFixture(t)
				script, reason := "", ""
				switch kind {
				case "line":
					fsPipeExtensionsInput(t, f.root, "data", strings.Repeat("a", 32<<10), space/(32<<10), strings.Repeat("a", extra)+"\n")
					script, reason = `cat data | sed -n d; true`, "sed_line_limit"
				case "pattern":
					fsPipeExtensionsInput(t, f.root, "data", strings.Repeat("a", 32<<10), space/(32<<10)-1, strings.Repeat("a", (32<<10)-1+extra)+"\n")
					script, reason = `sed -n 's/^/X/;d' data; true`, "sed_pattern_limit"
				case "visits":
					// Two command visits per record, including an unselected p,
					// share one counter across both input operands.
					fsPipeExtensionsInput(t, f.root, "one", "a\n", 25000, "")
					fsPipeExtensionsInput(t, f.root, "two", "b\n", 25000+extra, "")
					script, reason = `sed -n '999999p;d' one two; true`, "sed_instruction_limit"
				case "matches":
					// A visit plus 49,999 matches on each record uses exactly
					// 100,000 instructions; one extra match must fail.
					mustWrite(t, f.root, "one", strings.Repeat("a", 49999)+"\n")
					mustWrite(t, f.root, "two", strings.Repeat("a", 49999+extra)+"\n")
					script, reason = `sed -n 's/a/b/g' one two; true`, "sed_instruction_limit"
				case "regex-program":
					mustWrite(t, f.root, "data", "a\n")
					script = `sed -En '/` + strings.Repeat("ab{1000}", 9) + `/p' data; true`
					reason = "sed_instruction_limit"
				}
				for _, inner := range []bool{false, true} {
					// Resource checks must reach their cap even under race
					// instrumentation, rather than racing the default deadline.
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": script, "timeout_ms": 30000})
					got := fsPipeIntegrationValue(t, resp, inner)
					if (got.ExitCode == 0) != (extra == 0) || got.Stdout != "" || len(got.Stdout)+len(got.Stderr) > wsfspipe.MaxOutput {
						t.Fatalf("cap boundary inner=%v: exit=%d stdout=%d stderr=%q", inner, got.ExitCode, len(got.Stdout), got.Stderr)
					}
					if extra != 0 {
						fsPipeExtensionsReason(t, resp, f.root, reason)
					} else if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" || got.Stderr != "" {
						t.Fatalf("exact boundary diagnosed: stderr=%q diagnostic=%s", got.Stderr, diagnostic)
					}
				}
			})
		}
	}
}

func TestFSPipeExtensionsJQInputCaps(t *testing.T) {
	for _, source := range []string{"vfs", "pipe"} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/%d", source, extra), func(t *testing.T) {
				f := newFSPipeIntegrationFixture(t)
				// Each small value is followed by whitespace. Both production
				// and decoding stay incremental, with only 512 VM evaluations.
				script := `awk 'BEGIN {for(i=0;i<512;i++) printf "0%32767s", ""}' | jq empty | sed -n p; true`
				reason := "jq_input_limit"
				if source == "vfs" {
					fsPipeExtensionsInput(t, f.root, "data.json", "0"+strings.Repeat(" ", (32<<10)-1), 512, strings.Repeat(" ", extra))
					script, reason = `jq empty data.json | sed -n p; true`, "input_limit"
				} else if extra != 0 {
					script = `awk 'BEGIN {for(i=0;i<512;i++) printf "0%32767s", ""; printf " "}' | jq empty | sed -n p; true`
				}
				for _, inner := range []bool{false, true} {
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": script, "timeout_ms": 30000})
					got := fsPipeIntegrationValue(t, resp, inner)
					if (got.ExitCode == 0) != (extra == 0) || got.Stdout != "" || len(got.Stderr) > wsfspipe.MaxOutput {
						t.Fatalf("jq input cap inner=%v: %+v", inner, got)
					}
					if extra != 0 {
						fsPipeExtensionsReason(t, resp, f.root, reason)
					} else if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" || got.Stderr != "" {
						t.Fatalf("exact jq input boundary diagnosed: %s stderr=%q", diagnostic, got.Stderr)
					}
				}
			})
		}
	}
}

func TestFSPipeExtensionsDiagnosticPressure(t *testing.T) {
	for _, largeReturn := range []bool{false, true} {
		t.Run(fmt.Sprint(largeReturn), func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			f.s.doLimits = wsdo.Limits{MaxTotalBytes: 4096, MaxReturnBytes: 2048}
			prefix := filepath.ToSlash(filepath.Join(f.external, strings.Repeat("long-", 100)))
			// 24 independent calls, below the real 32-call limit. Each round
			// mixes an AWK refusal, a started VFS denial and a jq decoder error.
			code := `let failed=0; for(let i=0;i<8;i++){`
			code += `const a=ws.fs_pipe({script:'awk \'BEGIN {system("private-command")}\'; true'});`
			code += "const b=ws.fs_pipe({script:'sed -n p '+JSON.stringify(" + catalogLiteral(prefix) + "+i)+'; true'});"
			code += `const c=ws.fs_pipe({script:"printf '{' | jq .; true"});`
			code += `for(const r of [a,b,c]) {if(r.exit_code!==0) failed++; if(r.stderr.includes('fs_read_confinement') || (r.warnings||[]).join('').includes('fs_read_confinement')) throw Error('diagnostic-in-value');}}`
			if largeReturn {
				// JSON sorts keys: keep the count before the truncated body.
				code += `return {failed,zbody:'x'.repeat(3000)};`
			} else {
				code += `return {failed};`
			}
			resp := f.do(t, f.siblingKey, code)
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
				t.Fatalf("bounded separate diagnostics: bytes=%d issues=%d overflow=%v payload=%d", total, len(issues), overflow, len(payload))
			}
			if !strings.Contains(payload[0].Text, `"failed":24`) || largeReturn && !strings.Contains(payload[0].Text, strings.Repeat("x", 32)) {
				t.Fatalf("response pressure swallowed values: %s", payload[0].Text)
			}
			seen := map[string]bool{}
			for _, issue := range issues {
				key := issue.Reason + ":" + issue.Path
				valid := issue.Reason == "awk_noexec" || issue.Reason == "jq_invalid_json" || issue.Reason == "outside_reach"
				if !valid || issue.Mode != "enforce" || seen[key] {
					t.Fatalf("invalid or duplicated retained issue: %+v", issue)
				}
				seen[key] = true
			}
		})
	}
}

func TestFSPipeExtensionsCancellation(t *testing.T) {
	for _, command := range []string{"awk", "jq", "sed"} {
		t.Run(command, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			mustWrite(t, f.root, "data.json", `{"value":"never-returned"}`)
			target := filepath.Join(f.root, "data.json")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			opened := false
			f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
				path, ok := fsHandlePath(file)
				if file.Name() == target {
					// Causal boundary: admission has completed and the real
					// interpreter is inside its first VFS open. No timer race.
					opened = true
					cancel()
				}
				return path, ok
			}
			args := map[string]any{"script": fsPipeExtensionsReadScript(command, target)}
			resp := f.s.callTool(ctx, doRequest(json.RawMessage("1"), "fs.pipe", args, nil))
			got := fsPipeIntegrationValue(t, resp, false)
			if !opened || got.ExitCode == 0 || got.Stdout != "" {
				t.Fatalf("started cancellation opened=%v: %+v", opened, got)
			}
			fsPipeExtensionsReason(t, resp, f.root, "cancelled")
		})
	}
}

func TestFSPipeExtensionsTimeout(t *testing.T) {
	for _, script := range []string{
		`awk 'BEGIN {while(1) n++}' | sed -n p; true`,
		`jq -n 'def spin: spin; spin' | sed -n p; true`,
	} {
		t.Run(strings.Fields(script)[0], func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			for _, inner := range []bool{false, true} {
				// The production timeout is the behavior under test. Stock
				// tail recursion and scalar AWK loops retain bounded VM state.
				resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": script, "timeout_ms": 100})
				got := fsPipeIntegrationValue(t, resp, inner)
				if got.ExitCode == 0 || got.Stdout != "" {
					t.Fatalf("timeout became success inner=%v: %+v", inner, got)
				}
				fsPipeExtensionsReason(t, resp, f.root, "timeout")
			}
		})
	}
}
