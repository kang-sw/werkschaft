package wsagent

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func treeStopPost(t *testing.T, fx *treeStopFixture, id string, body map[string]any) reply {
	t.Helper()
	return fx.h.route(localBrowser, http.MethodPost, "/agents/"+id+"/stop", body)
}

func treeStopDecode(t *testing.T, r reply) map[string]any {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("stop status = %d, body %s", r.status, r.body)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatalf("stop body not JSON: %v (%s)", err, r.body)
	}
	return out
}

func failedEntries(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["failed"].([]any)
	if !ok {
		t.Fatalf("failed missing/not a list in %v", out)
	}
	var entries []map[string]any
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("failed entry not an object: %v", item)
		}
		entries = append(entries, entry)
	}
	return entries
}

func stringList(t *testing.T, out map[string]any, key string) []string {
	t.Helper()
	raw, ok := out[key].([]any)
	if !ok {
		t.Fatalf("%s missing/not a list in %v", key, out)
	}
	var ids []string
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("%s entry not a string: %v", key, item)
		}
		ids = append(ids, s)
	}
	return ids
}

// TestHTTPStopLegacyMatrixUnchanged pins the T0 legacy surface: {} and
// {safe_only:true} stop only the target process (even with a live
// tree), and the response carries no tree fields.
func TestHTTPStopLegacyMatrixUnchanged(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]map[string]any{
		"legacy empty":     {},
		"legacy safe_only": {"safe_only": true},
		"tree false safe":  {"safe_only": true, "tree": false},
		"tree false":       {"tree": false},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newTreeStopFixture(t)
			res := treeStopPost(t, fx, fx.tree.lead, body)
			out := treeStopDecode(t, res)
			for _, key := range []string{"tree_stopped", "stopped", "skipped", "failed"} {
				if _, present := out[key]; present {
					t.Fatalf("legacy %s response carries %q: %s", body, key, res.body)
				}
			}
			fx.assertProcesses(t, map[string]bool{
				fx.tree.lead: false, fx.tree.child: true, fx.tree.grand: true, fx.tree.peer: true,
			})
		})
	}
}

// TestHTTPStopTreeMatrix pins the tree rows: safe_only+tree conflicts
// on any live tree evidence and stops nothing; clean safe-only stops
// the root with tree_stopped; a hold cascade stops deepest-first with
// tree_stopped and asleep descendants in skipped.
func TestHTTPStopTreeMatrix(t *testing.T) {
	t.Parallel()
	t.Run("safe tree conflicts on live child", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
		if res.status != http.StatusConflict || !strings.Contains(res.body, "session no longer safe to stop") {
			t.Fatalf("safe+tree conflict = %d %s", res.status, res.body)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
	})
	t.Run("safe tree conflicts on pending spawn", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		_, release, err := fx.h.runner.reserveSpawnWidth(ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
		if res.status != http.StatusConflict {
			t.Fatalf("safe+tree pending spawn = %d %s, want 409", res.status, res.body)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped root")
		}
	})
	t.Run("safe tree conflicts on subtree agent exec", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		fx.exec.setAgent(fx.tree.grand, 1)
		fx.h.runner.ExecJobsChanged()
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
		if res.status != http.StatusConflict {
			t.Fatalf("safe+tree agent exec = %d %s, want 409", res.status, res.body)
		}
	})
	t.Run("safe tree clean success", func(t *testing.T) {
		// Lone-lead setup: no descendants can deliver a completion
		// report after settling and wake the root before the check
		// (see newLoneTreeStopFixture in stop_tree_test.go).
		fx := newLoneTreeStopFixture(t)
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
		out := treeStopDecode(t, res)
		if out["tree_stopped"] != true {
			t.Fatalf("safe+tree success missing tree_stopped: %s", res.body)
		}
		if got := stringList(t, out, "stopped"); !slices.Equal(got, []string{fx.tree.lead}) {
			t.Fatalf("stopped = %v, want [%s]", got, fx.tree.lead)
		}
		if fx.h.state(fx.tree.lead).Process {
			t.Fatal("root process still live after safe+tree")
		}
		if !fx.h.state(fx.tree.peer).Process {
			t.Fatal("safe+tree stopped the independent peer")
		}
	})
	t.Run("safe tree self busy conflicts", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		root := fx.h.runner.conv(fx.tree.lead)
		root.do(func() {
			root.mu.Lock()
			root.turn = true
			root.mu.Unlock()
		})
		defer root.do(func() {
			root.mu.Lock()
			root.turn = false
			root.mu.Unlock()
		})
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
		if res.status != http.StatusConflict {
			t.Fatalf("safe+tree self-busy = %d %s, want 409", res.status, res.body)
		}
	})
	t.Run("tree cascade deepest first with skipped", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"tree": true})
		out := treeStopDecode(t, res)
		if out["tree_stopped"] != true {
			t.Fatalf("cascade missing tree_stopped: %s", res.body)
		}
		wantStopped := []string{fx.tree.child, fx.tree.lead}
		if got := stringList(t, out, "stopped"); !slices.Equal(got, wantStopped) {
			t.Fatalf("stopped = %v, want %v", got, wantStopped)
		}
		if got := stringList(t, out, "skipped"); !slices.Equal(got, []string{fx.tree.grand}) {
			t.Fatalf("skipped = %v, want [grandchild]", got)
		}
		if _, present := out["failed"]; present {
			t.Fatalf("clean cascade carries failed: %s", res.body)
		}
		fx.assertProcesses(t, map[string]bool{
			fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false, fx.tree.peer: true,
		})
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("tree cascade child row only", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		res := treeStopPost(t, fx, fx.tree.child, map[string]any{"tree": true})
		out := treeStopDecode(t, res)
		want := []string{fx.tree.grand, fx.tree.child}
		if got := stringList(t, out, "stopped"); !slices.Equal(got, want) {
			t.Fatalf("child-row stopped = %v, want %v", got, want)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.peer: true})
	})
}

// TestHTTPStopTreePartialFailureShape: an exec settlement failure is a
// 200 tree response with tree_stopped:true and a failed entry naming
// id/stage/error; fences still release.
func TestHTTPStopTreePartialFailureShape(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	boom := errors.New("agent exec stop wedged")
	fx.exec.setAgent(fx.tree.child, 1)
	fx.exec.stopAgentErr[fx.tree.child] = boom
	fx.h.runner.ExecJobsChanged()

	res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"tree": true})
	out := treeStopDecode(t, res)
	if out["tree_stopped"] != true {
		t.Fatalf("partial failure missing tree_stopped: %s", res.body)
	}
	entries := failedEntries(t, out)
	if len(entries) != 1 || entries[0]["id"] != fx.tree.child || entries[0]["stage"] != "exec" || !strings.Contains(entries[0]["error"].(string), boom.Error()) {
		t.Fatalf("failed entries = %+v", entries)
	}
	if got := stringList(t, out, "stopped"); slices.Contains(got, fx.tree.child) {
		t.Fatalf("failed node listed stopped: %v", got)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestHTTPStopTreeSafeOnlyPartialProcessFailure: a process retirement
// failure on a safe-only tree stop is still a 200 tree_stopped response
// with the failure in failed, never a claimed stop.
func TestHTTPStopTreeSafeOnlyPartialProcessFailure(t *testing.T) {
	t.Parallel()
	// Lone-lead setup: with no descendants there is no live tree and
	// no completion report can wake the root between settling and
	// the safe-only check, so the 200 partial-failure shape is
	// deterministic (see newLoneTreeStopFixture).
	fx := newLoneTreeStopFixture(t)
	root := fx.h.runner.conv(fx.tree.lead)
	boom := errors.New("root close wedged")
	root.do(func() {
		root.mu.Lock()
		defer root.mu.Unlock()
		root.proc = failingCloseProc{Process: root.proc, holderProcess: root.proc.(holderProcess), err: boom}
	})
	res := treeStopPost(t, fx, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
	out := treeStopDecode(t, res)
	if out["tree_stopped"] != true {
		t.Fatalf("safe-only partial missing tree_stopped: %s", res.body)
	}
	entries := failedEntries(t, out)
	if len(entries) != 1 || entries[0]["id"] != fx.tree.lead || entries[0]["stage"] != "process" {
		t.Fatalf("failed entries = %+v", entries)
	}
	if _, present := out["stopped"]; present {
		t.Fatalf("failed safe-only stop claims stopped: %s", res.body)
	}
}
