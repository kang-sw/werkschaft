package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdo"
)

func decodeFSReadDiagnostic(t *testing.T, text string) ([]fsReadDiagnosticIssue, bool, string, string) {
	t.Helper()
	var envelope struct {
		Diagnostic struct {
			Worktree string                  `json:"worktree"`
			Guidance string                  `json:"guidance"`
			Issues   []fsReadDiagnosticIssue `json:"issues"`
			Overflow bool                    `json:"overflow"`
		} `json:"fs_read_confinement"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		t.Fatalf("invalid diagnostic JSON: %v; %q", err, text)
	}
	d := envelope.Diagnostic
	return d.Issues, d.Overflow, d.Worktree, d.Guidance
}

func TestFSReadDiagnosticBlocks(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			var d fsReadDiagnostics
			resp := toolTextResponse(json.RawMessage("1"), `{"content":"handler"}`, nil)
			if failed {
				resp = toolErrorTextResponse(json.RawMessage("1"), "handler error")
			}
			resp = toolImageResponse(resp, contentBlock{Type: "image", Data: "aGVsbG8=", MIMEType: "image/png"})
			resp = appendPrepareWarning(resp, "prepare warning")
			before := doContentBlocks(resp.Result.(map[string]any)["content"])
			d.add("warn", "/work", "/external/quote\"\n<>&한글", "outside_reach")
			d.add("warn", "/work", "/external/quote\"\n<>&한글", "outside_reach")
			after := doContentBlocks(d.appendTo(resp, fsResultBudget).Result.(map[string]any)["content"])
			if len(after) != len(before)+1 || responseIsError(resp) != failed {
				t.Fatalf("blocks=%d, want %d; error=%v", len(after), len(before)+1, responseIsError(resp))
			}
			for i := range before {
				if before[i] != after[i] {
					t.Fatalf("handler block %d changed", i)
				}
			}
			issues, overflow, root, guidance := decodeFSReadDiagnostic(t, after[len(before)].Text)
			if len(issues) != 1 || issues[0].Path != "/external/quote\"\n<>&한글" || overflow || root != "/work" {
				t.Fatalf("diagnostic: issues=%+v overflow=%v root=%q", issues, overflow, root)
			}
			for _, term := range []string{"worktree", "parent-granted", "artifacts", "spawning parent", "agent.grant extra_paths"} {
				if !strings.Contains(guidance, term) {
					t.Fatalf("missing reach guidance %q", term)
				}
			}
		})
	}
}

func TestFSReadDiagnosticBounded(t *testing.T) {
	var d fsReadDiagnostics
	for i := 0; i < 2000; i++ {
		d.addWalk("enforce", "/work", fmt.Sprintf("/walk/%d", i), "outside_reach")
	}
	d.add("warn", "/work", "/requested", "outside_reach")
	d.add("warn", "/work", "/requested", "outside_reach")
	for i := 0; i < 2000; i++ {
		d.add("enforce", "/work", fmt.Sprintf("/long/%d/", i)+strings.Repeat("\"\n한", 1000), "unverified_handle")
	}
	for _, b := range []*fsReadDiagnosticBucket{&d.requested, &d.walked} {
		if len(b.entries) > fsReadDiagnosticEntries || len(b.seen) != len(b.entries) || b.bytes > fsReadDiagnosticBytes {
			t.Fatalf("unbounded bucket: entries=%d seen=%d bytes=%d", len(b.entries), len(b.seen), b.bytes)
		}
		bytes := 0
		for _, entry := range b.entries {
			bytes += len(entry.json) + 1
		}
		if b.bytes != bytes {
			t.Fatalf("incremental bytes=%d actual=%d", b.bytes, bytes)
		}
	}
	text := d.text(fsResultBudget)
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, text)
	if len(text) > fsResultBudget || !overflow || len(issues) == 0 || issues[0].Path != "/requested" {
		t.Fatalf("budget/priority: bytes=%d overflow=%v issues=%+v", len(text), overflow, issues)
	}
}

func TestFSReadDiagnosticDistinctLongInputs(t *testing.T) {
	var d fsReadDiagnostics
	path := strings.Repeat("한", 100000)
	d.add("unknown-mode\n", strings.Repeat("\"", 100000), path+"a", "config_error")
	d.add("unknown-mode\n", strings.Repeat("\"", 100000), path+"b", "config_error")
	d.add("unknown-mode\n", strings.Repeat("\"", 100000), path+"a", "config_error")
	if len(d.requested.entries) != 2 || len(d.worktree) > fsReadDiagnosticPath {
		t.Fatalf("distinct long paths: entries=%d root=%d", len(d.requested.entries), len(d.worktree))
	}
	for _, limit := range []int{0, 1, 40, 80, 256, 512, fsResultBudget} {
		text := d.text(limit)
		if len(text) > limit || !utf8.ValidString(text) {
			t.Fatalf("invalid bounded text: limit=%d bytes=%d", limit, len(text))
		}
		if text != "" {
			issues, overflow, _, _ := decodeFSReadDiagnostic(t, text)
			if !overflow {
				t.Fatalf("missing overflow at limit %d", limit)
			}
			for _, issue := range issues {
				if issue.Mode != "unknown" || issue.Reason != "config_error" {
					t.Fatalf("untrusted mode: %+v", issue)
				}
			}
		}
	}
}

func TestFSReadDiagnosticPriorityDedup(t *testing.T) {
	var d fsReadDiagnostics
	d.addWalk("warn", "/work", "/a", "outside_reach")
	d.add("warn", "/work", "/a", "outside_reach")
	d.addWalk("warn", "/work", "/a", "outside_reach")
	d.add("enforce", "/work", "/a", "outside_reach")
	d.add("warn", "/work", "/a", "unverified_handle")
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, d.text(fsResultBudget))
	if len(issues) != 3 || overflow {
		t.Fatalf("distinct mode/reason and promoted walk: %+v overflow=%v", issues, overflow)
	}
}

func TestFSReadDiagnosticDoBudget(t *testing.T) {
	for _, code := range []string{
		`ws.doc({}); return "ordinary body";`,
		`try { ws.doc({}); } catch (_) {} return "caught body";`,
		`ws.doc({}); throw new Error("runtime failure");`,
	} {
		for _, total := range []int{80, 256, 1400, 65536} {
			t.Run(fmt.Sprintf("%d/%s", total, code), func(t *testing.T) {
				state := &doCallState{prepareWarning: "prepare warning"}
				limits := wsdo.Limits{MaxTotalBytes: total, MaxReturnBytes: total}
				result := wsdo.Run(context.Background(), wsdo.RunOptions{
					Code: code, ToolPaths: []string{"doc"}, Limits: limits,
					Invoke: func(context.Context, wsdo.CallRequest) wsdo.CallResult {
						for i := 0; i < 100; i++ {
							state.fsReadDiagnostics.add("warn", "/work", fmt.Sprintf("/requested/%d", i), "outside_reach")
						}
						if strings.Contains(code, "catch") {
							return wsdo.CallResult{Err: errors.New("caught read error")}
						}
						return wsdo.CallResult{Value: "inner payload", Summary: strings.Repeat("trace", 1000)}
					},
				})
				diagnostic := formatDoFSReadResult(&result, true, limits, state, nil)
				warning := ""
				if result.Err == nil {
					warning = state.prepareWarning
				}
				if len(result.Formatted)+len(warning)+len(diagnostic) > total {
					t.Fatalf("total=%d body=%d warning=%d diagnostic=%d", total, len(result.Formatted), len(warning), len(diagnostic))
				}
				if diagnostic == "" {
					t.Fatal("diagnostic lost on ordinary/caught/failed runtime")
				}
				_, overflow, _, _ := decodeFSReadDiagnostic(t, diagnostic)
				if overflow != (total < 65536) {
					t.Fatalf("overflow=%v at total %d", overflow, total)
				}
				if total >= 1400 && !strings.Contains(result.Formatted, "body") && !strings.Contains(result.Formatted, "runtime failure") {
					t.Fatalf("ordinary body displaced: %q", result.Formatted)
				}
			})
		}
	}
}

func TestFSReadDiagnosticSpillOnceAndOffParity(t *testing.T) {
	state := &doCallState{}
	result := wsdo.Run(context.Background(), wsdo.RunOptions{Code: `return "x".repeat(50000);`})
	state.fsReadDiagnostics.add("warn", "/work", "/outside", "outside_reach")
	calls := 0
	spill := func(body []byte, ext string) (string, error) {
		calls++
		if len(body) != 50000 || ext != "txt" {
			t.Fatalf("spill body=%d ext=%s", len(body), ext)
		}
		return "/scratch/body.txt", nil
	}
	if text := formatDoFSReadResult(&result, false, wsdo.Limits{MaxTotalBytes: 200}, state, spill); text == "" || calls != 1 || len(text)+len(result.Formatted) > 200 {
		t.Fatalf("diagnostic=%q spill calls=%d", text, calls)
	}
	var empty fsReadDiagnostics
	resp := toolTextResponse(json.RawMessage("1"), "unchanged", nil)
	before, _ := json.Marshal(resp)
	after, _ := json.Marshal(empty.appendTo(resp, fsResultBudget))
	if string(before) != string(after) {
		t.Fatal("off response changed")
	}
	split := splitBaseRefusalResponse(json.RawMessage("1"), "verbatim\nrefusal")
	if got := state.fsReadDiagnostics.appendTo(split, fsResultBudget); doResponseText(got) != "verbatim\nrefusal" {
		t.Fatalf("split refusal decorated: %q", doResponseText(got))
	}
}

func TestFSReadDiagnosticRequestedPathsUseDoBudget(t *testing.T) {
	state := &doCallState{prepareWarning: "prepare warning"}
	var paths []string
	for i := 0; i < 32; i++ {
		path := fmt.Sprintf("/outside/%03d/", i) + strings.Repeat("x", 147)
		paths = append(paths, path)
		state.fsReadDiagnostics.add("warn", "/work", path, "outside_reach")
	}
	longPath := "/outside/" + strings.Repeat("long", 1000)
	paths = append(paths, longPath)
	state.fsReadDiagnostics.add("warn", "/work", longPath, "outside_reach")
	result := wsdo.Run(context.Background(), wsdo.RunOptions{Code: `return "short body";`})
	body := result.Formatted
	text := formatDoFSReadResult(&result, false, wsdo.Limits{}, state, nil)
	issues, overflow, root, guidance := decodeFSReadDiagnostic(t, text)
	if len(text) <= fsResultBudget || len(issues) != len(paths) || overflow || root != "/work" || guidance == "" {
		t.Fatalf("requested paths: bytes=%d issues=%d overflow=%v", len(text), len(issues), overflow)
	}
	for i, path := range paths {
		if issues[i].Path != path {
			t.Fatalf("requested path %d clipped", i)
		}
	}
	if result.Formatted != body || state.prepareWarning != "prepare warning" || len(text)+len(body)+len(state.prepareWarning) > wsdo.DefaultLimits().MaxTotalBytes {
		t.Fatal("ordinary body or preparation warning changed")
	}
}
