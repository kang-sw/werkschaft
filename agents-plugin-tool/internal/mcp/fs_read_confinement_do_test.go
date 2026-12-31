package mcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// ws/do includes an error trace even when a caught error leaves a successful
// return and trace:false was requested. Compare the return before that trace.
func fsReadConfinementReturn(text string) string {
	value, _, _ := strings.Cut(text, "\n\n--- trace (")
	return value
}

func fsReadConfinementJS(t *testing.T, action fsReadConfinementAction, args map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return "ws." + action.tool + "(" + string(raw) + ")"
}

func TestFSReadConfinementDoIdentity(t *testing.T) {
	for _, authority := range []wsfs.Authority{wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite} {
		for _, mode := range []string{"warn", "enforce"} {
			t.Run(string(authority)+"/"+mode, func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				f.setAuthority(authority)
				f.setMode(t, f.leadKey, "off")
				f.setMode(t, f.siblingKey, "off")
				f.setMode(t, f.key, mode)
				keys := []struct{ name, key string }{
					{"omitted", ""}, {"own", f.key}, {"sibling", f.siblingKey}, {"lead", f.leadKey},
				}
				for _, outer := range keys {
					for _, inner := range keys {
						for _, action := range fsReadConfinementActions() {
							t.Run(outer.name+"/"+inner.name+"/"+action.name, func(t *testing.T) {
								own := f.do(t, outer.key, "return "+fsReadConfinementJS(t, action, action.args(".", inner.key))+";")
								if outer.key == "" && inner.key == "" {
									// Public ws/do validates its required key before any
									// handler, even on a bound worker connection.
									if !responseIsError(own) || !strings.Contains(doResponseText(own), "missing required: session_key") ||
										!strings.Contains(doResponseText(own), "trace (0 calls,") {
										t.Fatalf("keyless schema boundary: %s", doResponseText(own))
									}
									if _, diagnostic := fsReadConfinementBlocks(t, own); diagnostic != "" {
										t.Fatal("preflight refusal ran filesystem admission")
									}
									return
								}
								if responseIsError(own) {
									t.Fatalf("bound relative root: %s", doResponseText(own))
								}
								payload, diagnostic := fsReadConfinementBlocks(t, own)
								if diagnostic != "" || len(payload) != 1 || !strings.Contains(payload[0].Text, "sample.txt") && action.directory ||
									!action.directory && !strings.Contains(payload[0].Text, "child needle") {
									t.Fatalf("inner identity changed root/value: %+v %s", payload, diagnostic)
								}
								args := action.args(f.siblingRoot, inner.key)
								read := fsReadConfinementJS(t, action, args)
								code := "return " + read + ";"
								if mode == "enforce" {
									// Runtime admission remains a catchable tool error; the
									// independent diagnostic must survive the catch.
									code = "try { " + read + "; return false; } catch (e) { return true; }"
								}
								resp := f.do(t, outer.key, code)
								if responseIsError(resp) {
									t.Fatalf("inner read/catch failed: %s", doResponseText(resp))
								}
								assertFSReadConfinementIssue(t, resp, mode, f.root, args["path"].(string), "outside_reach")
								payload, _ = fsReadConfinementBlocks(t, resp)
								if mode == "enforce" && (len(payload) != 1 || fsReadConfinementReturn(payload[0].Text) != "true") {
									t.Fatalf("caught refusal changed return: %+v", payload)
								}
							})
						}
					}
				}
			})
		}
	}
}

func TestFSReadConfinementDoInnerValues(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	for _, action := range fsReadConfinementActions() {
		t.Run(action.name, func(t *testing.T) {
			code := "return " + fsReadConfinementJS(t, action, action.args(f.external, f.key)) + ";"
			f.setMode(t, f.key, "off")
			baseline := f.do(t, f.siblingKey, code)
			want, diagnostic := fsReadConfinementBlocks(t, baseline)
			if responseIsError(baseline) || diagnostic != "" {
				t.Fatalf("off baseline: %s", doResponseText(baseline))
			}
			f.setMode(t, f.key, "warn")
			resp := f.do(t, f.siblingKey, code)
			got, _ := fsReadConfinementBlocks(t, resp)
			if responseIsError(resp) || !reflect.DeepEqual(want, got) {
				t.Fatalf("inner value changed: got=%+v want=%+v", got, want)
			}
			assertFSReadConfinementIssue(t, resp, "warn", f.root, action.args(f.external, "")["path"].(string), "outside_reach")
		})
	}
}

func TestFSReadConfinementDoMixedDiagnostics(t *testing.T) {
	for _, mode := range []string{"warn", "enforce"} {
		for _, caught := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/caught=%v", mode, caught), func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				f.setMode(t, f.key, mode)
				external := filepath.Join(f.external, "sample.txt")
				lead := filepath.Join(f.leadRoot, "sample.txt")
				calls := []string{
					fmt.Sprintf("ws.fs.read({path:%q,format:'json'})", external),
					fmt.Sprintf("ws.fs.read({path:%q})", lead),
					fmt.Sprintf("ws.fs.grep({path:%q,pattern:'needle',format:'json'})", external),
					fmt.Sprintf("ws.fs.read({path:%q,format:'json'})", external),
				}
				// A successful internal read precedes refusals. Duplicate requested
				// paths across operations and formats must coalesce.
				code := "const own = ws.fs.read({path:'sample.txt',format:'json'}); const results=[];"
				for _, call := range calls {
					if caught {
						code += "try { results.push(" + call + "); } catch(e) { results.push('caught'); }"
					} else {
						code += "results.push(" + call + ");"
					}
				}
				code += "return {own, results};"
				resp := f.do(t, f.key, code)
				if responseIsError(resp) != (mode == "enforce" && !caught) {
					t.Fatalf("catch semantics: %s", doResponseText(resp))
				}
				payload, diagnostic := fsReadConfinementBlocks(t, resp)
				issues, overflow, root, _ := decodeFSReadDiagnostic(t, diagnostic)
				want := []string{external, lead}
				if mode == "enforce" && !caught {
					want = want[:1]
				}
				paths := make([]string, 0, len(issues))
				for _, issue := range issues {
					paths = append(paths, issue.Path)
					if issue.Mode != mode || issue.Reason != "outside_reach" {
						t.Fatalf("issue = %+v", issue)
					}
				}
				if !slices.Equal(paths, want) || overflow || root != f.root {
					t.Fatalf("aggregation = %s; want %v", diagnostic, want)
				}
				if !responseIsError(resp) {
					var value struct {
						Own     map[string]any `json:"own"`
						Results []any          `json:"results"`
					}
					if len(payload) != 1 || json.Unmarshal([]byte(fsReadConfinementReturn(payload[0].Text)), &value) != nil ||
						len(value.Results) != len(calls) || value.Own["content"] != "child needle\n" {
						t.Fatalf("inner values: %+v", payload)
					}
					if mode == "enforce" {
						for _, value := range value.Results {
							if value != "caught" {
								t.Fatalf("refusal not caught: %v", value)
							}
						}
					}
				}
			})
		}
	}
}

func TestFSReadConfinementDoPrepareWarning(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	bindPrepareTestScratch(t, f.s, f.key)
	f.setMode(t, f.key, "warn")
	enableCatalogMode(t, f.s, f.key)
	if err := f.s.sessions.setOverride(f.key, wsconfig.ItemPrepareMode, PrepareModeWarn); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.sessions.resetPrepareLedger(f.key, "", false); err != nil {
		t.Fatal(err)
	}
	resp := f.do(t, f.key, fmt.Sprintf(
		"const mode=ws.config.get({key:'prepare.mode'}); ws.fs.read({path:%q}); ws.fs.read({path:%q}); ws.fs.read({path:%q}); return mode.value;",
		filepath.Join(f.external, "sample.txt"), filepath.Join(f.siblingRoot, "sample.txt"), filepath.Join(f.external, "sample.txt")))
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	payload, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, diagnostic)
	if len(payload) != 2 || payload[0].Text != `"warn"` ||
		strings.Count(payload[1].Text, "prepare_warning:") != 1 || len(issues) != 2 || overflow ||
		issues[0].Path != filepath.Join(f.external, "sample.txt") || issues[1].Path != filepath.Join(f.siblingRoot, "sample.txt") {
		t.Fatalf("independent warnings/return: payload=%+v diagnostic=%s", payload, diagnostic)
	}
}

func TestFSReadConfinementDoOverflowBudget(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	f.setMode(t, f.key, "enforce")
	f.s.doLimits = wsdo.Limits{MaxTotalBytes: 4096, MaxReturnBytes: 512}
	// Distinct missing targets still reach public admission; no outside file
	// setup or filesystem path-length limit is involved.
	prefix := filepath.Join(f.external, strings.Repeat("long-", 30))
	resp := f.do(t, f.key, fmt.Sprintf(
		"for(let i=0;i<24;i++){try{ws.fs.read({path:%q+i});}catch(e){}} return {preserved:42};", prefix))
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	payload, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, diagnostic)
	total := len(diagnostic)
	for _, block := range payload {
		total += len(block.Text)
	}
	if total > f.s.doLimits.MaxTotalBytes || !overflow || len(issues) == 0 ||
		len(payload) != 1 || fsReadConfinementReturn(payload[0].Text) != `{"preserved":42}` {
		t.Fatalf("budget/overflow/value: bytes=%d payload=%+v diagnostic=%s", total, payload, diagnostic)
	}
}

func TestFSReadConfinementDoLiveConfigAndAuthority(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	code := fmt.Sprintf("return ws.fs.read({path:%q,format:'json'});", filepath.Join(f.external, "sample.txt"))
	for _, scope := range []string{"session", "project"} {
		for _, mode := range []string{"off", "warn", "enforce", "off"} {
			if scope == "session" {
				f.setMode(t, f.key, mode)
			} else {
				f.setProjectMode(t, f.root, mode)
			}
			resp := f.do(t, f.leadKey, code)
			if responseIsError(resp) != (mode == "enforce") {
				t.Fatalf("%s/%s: %s", scope, mode, doResponseText(resp))
			}
			if _, diagnostic := fsReadConfinementBlocks(t, resp); (diagnostic == "") != (mode == "off") {
				t.Fatalf("%s/%s diagnostic: %s", scope, mode, diagnostic)
			}
		}
		if err := f.s.sessions.deleteOverride(f.key, wsconfig.ItemFSReadConfinement); err != nil {
			t.Fatal(err)
		}
	}
	f.setMode(t, f.key, "enforce")
	for _, authority := range []wsfs.Authority{wsfs.AuthorityFull, wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite, "", "invalid"} {
		f.setAuthority(authority)
		resp := f.do(t, f.siblingKey, code)
		if responseIsError(resp) != (authority != wsfs.AuthorityFull) {
			t.Fatalf("live authority %q: %s", authority, doResponseText(resp))
		}
	}
}

func TestFSReadConfinementDoDefaultOffAndFailures(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	code := fmt.Sprintf("return ws.fs.read({path:%q,format:'json'});", filepath.Join(f.external, "sample.txt"))
	absent := f.do(t, f.key, code)
	f.setMode(t, f.key, "off")
	off := f.do(t, f.key, code)
	if responseIsError(absent) || responseIsError(off) || !reflect.DeepEqual(absent.Result, off.Result) {
		t.Fatalf("absent/off payload parity: absent=%+v off=%+v", absent, off)
	}
	f.setMode(t, f.key, "invalid-private-mode")
	invalid := f.do(t, f.leadKey, code)
	if !responseIsError(invalid) {
		t.Fatal("invalid mode failed open")
	}
	assertFSReadConfinementIssue(t, invalid, "unknown", f.root, filepath.Join(f.external, "sample.txt"), "config_error")
	if err := f.s.sessions.deleteOverride(f.key, wsconfig.ItemFSReadConfinement); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f.root, ".ws-workflow/config.json", "private-broken-config")
	broken := f.do(t, f.siblingKey, code)
	if !responseIsError(broken) {
		t.Fatal("broken config failed open")
	}
	assertFSReadConfinementIssue(t, broken, "unknown", f.root, filepath.Join(f.external, "sample.txt"), "config_error")
}
