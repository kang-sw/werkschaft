package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// End-to-end regressions for the typed ws/do static-preflight guard view:
// doUnknown sentinels must reach the split-base guard as Go values through
// dispatchOptions, never as JSON (where they decoded to empty objects and
// read as malformed). A dynamic profile/mode therefore defers a proven
// relative cwd to the runtime guard instead of refusing the whole script
// at preflight, while proven literals still refuse statically. try/catch
// distinguishes the two: a static refusal is the outer response marker and
// cannot be caught; a runtime refusal (or a runtime remote-profile error)
// is caught and returned as the script value.

// doSplitPreflightCaught asserts the script caught the inner call's error
// itself (the outer response is the script's returned string, with no
// split-base marker) and returns the caught message.
func doSplitPreflightCaught(t *testing.T, resp response) string {
	t.Helper()
	if resp.splitBaseRefusal != "" {
		t.Fatalf("static split refusal leaked past try/catch: %q", resp.splitBaseRefusal)
	}
	if responseIsError(resp) {
		t.Fatalf("script was refused instead of catching at runtime: %q", doResponseText(resp))
	}
	got, ok := doValue(t, resp).(string)
	if !ok || got == "" || got == "not-caught" {
		t.Fatalf("caught value = %#v, want the inner error message", doValue(t, resp))
	}
	return got
}

func TestDoSplitPreflightDynamicProfileDefersToRuntime(t *testing.T) {
	cases := []struct {
		name string
		code string
		tool string
		// wantCaught: exact split refusal (""), or a substring the caught
		// runtime message must contain. A remote profile/mode is excluded
		// by the runtime guard, so dispatch proceeds past it and fails at
		// the hosted-exec gate in this fixture instead of split-refusing.
		wantCaught string
	}{
		{
			name:       "exec.run named remote profile passes guard at runtime",
			code:       `const p = "missing"; try { ws.exec.run({exe: "true", cwd: "rel", profile: p}); return "not-caught"; } catch (e) { return e.message; }`,
			tool:       "exec.run",
			wantCaught: "dashboard hosts",
		},
		{
			name:       "exec.run named empty profile refused at runtime not preflight",
			code:       `const p = ""; try { ws.exec.run({exe: "true", cwd: "rel", profile: p}); return "not-caught"; } catch (e) { return e.message; }`,
			tool:       "exec.run",
			wantCaught: "",
		},
		{
			name:       "exec.shell spread profile with final relative cwd defers",
			code:       `const o = {profile: "missing"}; try { ws.exec.shell({cmd: "true", ...o, cwd: "rel"}); return "not-caught"; } catch (e) { return e.message; }`,
			tool:       "exec.shell",
			wantCaught: "dashboard hosts",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, key, _, _ := doSplitBaseFixture(t)
			got := doSplitPreflightCaught(t, runDoSplitBase(t, s, key, tc.code, false))
			wantSplit := doSplitBaseExpected(t, s, key, tc.tool, "cwd")
			if tc.wantCaught == "" {
				if got != wantSplit {
					t.Fatalf("caught message = %q, want exact runtime split refusal %q", got, wantSplit)
				}
			} else {
				if got == wantSplit || !strings.Contains(got, tc.wantCaught) {
					t.Fatalf("caught message = %q, want runtime %q error (not the split refusal)", got, tc.wantCaught)
				}
			}
		})
	}
}

func TestDoSplitPreflightDynamicModeDefersToRuntime(t *testing.T) {
	cases := []struct {
		name       string
		code       string
		wantCaught string // "" = exact runtime split refusal
	}{
		{
			name:       "exec.locked named run mode passes guard at runtime",
			code:       `const m = "run"; try { ws.exec.locked({exe: "true", cwd: "rel", profile: "missing", mode: m}); return "not-caught"; } catch (e) { return e.message; }`,
			wantCaught: "dashboard hosts",
		},
		{
			name:       "exec.locked named hold mode refused at runtime not preflight",
			code:       `const m = "hold"; try { ws.exec.locked({exe: "true", cwd: "rel", profile: "missing", mode: m}); return "not-caught"; } catch (e) { return e.message; }`,
			wantCaught: "",
		},
		{
			name:       "exec.locked spread run mode with final relative cwd defers",
			code:       `const o = {mode: "run"}; try { ws.exec.locked({exe: "true", ...o, profile: "missing", cwd: "rel"}); return "not-caught"; } catch (e) { return e.message; }`,
			wantCaught: "dashboard hosts",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, key, _, _ := doSplitBaseFixture(t)
			got := doSplitPreflightCaught(t, runDoSplitBase(t, s, key, tc.code, false))
			wantSplit := doSplitBaseExpected(t, s, key, "exec.locked", "cwd")
			if tc.wantCaught == "" {
				if got != wantSplit {
					t.Fatalf("caught message = %q, want exact runtime split refusal %q", got, wantSplit)
				}
			} else if got == wantSplit || !strings.Contains(got, tc.wantCaught) {
				t.Fatalf("caught message = %q, want runtime %q error (not the split refusal)", got, tc.wantCaught)
			}
		})
	}
}

// A proven hold mode stays guarded even when the profile is dynamic: the
// refusal is static, so no earlier sibling executes and try/catch could
// not recover it (there is no catch here; the marker proves preflight).
func TestDoSplitPreflightProvenHoldRefusesStatically(t *testing.T) {
	s, key, root, _ := doSplitBaseFixture(t)
	marker := filepath.Join(root, "marker.txt")
	code := fmt.Sprintf("const p = \"missing\"; ws.fs.write({path:%q, content:%q}); return ws.exec.locked({exe: \"true\", cwd: \"rel\", profile: p, mode: \"hold\"});", marker, "hi")
	resp := runDoSplitBase(t, s, key, code, false)
	assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, "exec.locked", "cwd"))
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("earlier sibling executed despite proven-hold static refusal (err = %v)", err)
	}
	if doSplitBaseRegistered(s) {
		t.Fatal("outer registration landed despite static split refusal")
	}
}

func TestDoSplitPreflightLegacyWorkingDir(t *testing.T) {
	t.Run("spread absolute working_dir executes", func(t *testing.T) {
		s, key, _, sub := doSplitBaseFixture(t)
		code := fmt.Sprintf("const o = {working_dir: %q}; return ws.exec.shell({command: \"true\", ...o});", sub)
		resp := runDoSplitBase(t, s, key, code, false)
		if responseIsError(resp) {
			t.Fatalf("legacy spread absolute working_dir was refused: %q", doResponseText(resp))
		}
	})
	t.Run("computed absolute working_dir executes", func(t *testing.T) {
		s, key, _, sub := doSplitBaseFixture(t)
		code := fmt.Sprintf("const k = \"working_dir\"; const c = %q; return ws.exec.shell({command: \"true\", [k]: c});", sub)
		resp := runDoSplitBase(t, s, key, code, false)
		if responseIsError(resp) {
			t.Fatalf("legacy computed absolute working_dir was refused: %q", doResponseText(resp))
		}
	})
	t.Run("final relative working_dir after spread refuses statically", func(t *testing.T) {
		s, key, root, sub := doSplitBaseFixture(t)
		marker := filepath.Join(root, "marker.txt")
		code := fmt.Sprintf("ws.fs.write({path:%q, content:%q}); const o = {working_dir: %q}; return ws.exec.shell({command: \"true\", ...o, working_dir: \"rel\"});", marker, "hi", sub)
		resp := runDoSplitBase(t, s, key, code, false)
		assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, "exec.shell", "working_dir"))
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("earlier sibling executed despite final-literal static refusal (err = %v)", err)
		}
		if doSplitBaseRegistered(s) {
			t.Fatal("outer registration landed despite static split refusal")
		}
	})
}

// Deferred outer registration lands after successful preflight even when
// the script then fails with an ordinary runtime error; it stays off for
// a static refusal and for a typed runtime split refusal.
func TestDoSplitPreflightRegistrationAfterOrdinaryRuntimeError(t *testing.T) {
	t.Run("ordinary runtime error registers", func(t *testing.T) {
		s, key, _, _ := doSplitBaseFixture(t)
		resp := runDoSplitBase(t, s, key, `throw new Error("boom");`, false)
		if !responseIsError(resp) || resp.splitBaseRefusal != "" {
			t.Fatalf("ordinary throw changed shape: error=%v marker=%q text=%q", responseIsError(resp), resp.splitBaseRefusal, doResponseText(resp))
		}
		if !strings.Contains(doResponseText(resp), "boom") {
			t.Fatalf("ordinary error text = %q, want boom", doResponseText(resp))
		}
		if !doSplitBaseRegistered(s) {
			t.Fatal("outer registration missing after ordinary runtime error")
		}
	})
	t.Run("static refusal does not register", func(t *testing.T) {
		s, key, _, _ := doSplitBaseFixture(t)
		resp := runDoSplitBase(t, s, key, `return ws.nope({});`, false)
		if !responseIsError(resp) || resp.splitBaseRefusal != "" {
			t.Fatalf("static refusal changed shape: error=%v marker=%q", responseIsError(resp), resp.splitBaseRefusal)
		}
		if doSplitBaseRegistered(s) {
			t.Fatal("outer registration landed despite static refusal")
		}
	})
	t.Run("typed runtime split refusal does not register", func(t *testing.T) {
		s, key, _, _ := doSplitBaseFixture(t)
		resp := runDoSplitBase(t, s, key, `const c = "rel"; return ws.exec.shell({command: "true", working_dir: c});`, false)
		assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, "exec.shell", "working_dir"))
		if doSplitBaseRegistered(s) {
			t.Fatal("outer registration landed despite runtime split refusal")
		}
	})
}
