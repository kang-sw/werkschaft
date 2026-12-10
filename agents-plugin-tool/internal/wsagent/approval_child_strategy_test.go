package wsagent

import "testing"

func childStrategySelection(r *Runner, c *conv, level PermissionLevel) {
	slot := r.permissionSlot(c.id, c.dir)
	slot.mu.Lock()
	slot.loaded = true
	slot.level = level
	slot.explicit = true
	slot.err = nil
	slot.mu.Unlock()
}

func TestClaudeChildNativeAutoCachedTransitions(t *testing.T) {
	t.Parallel()
	h, root, child, _, _ := rootFoldHarness(t)
	def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}}
	child.do(func() { child.mu.Lock(); child.workerApprovalProfile = &def; child.mu.Unlock() })
	childStrategySelection(h.runner, child, PermissionWorkdirWrite)
	check := func(want ApprovalStrategy) {
		t.Helper()
		if got := child.effectiveApprovalStrategy(); got != want {
			t.Fatalf("effective=%s want=%s", got, want)
		}
	}
	check(ApprovalStrategyNativeAuto)
	// The cached selection is shared with grant admission and live MCP checks.
	childStrategySelection(h.runner, child, PermissionReadOnly)
	check(ApprovalStrategyManual)
	childStrategySelection(h.runner, child, PermissionWorkdirWrite)
	check(ApprovalStrategyNativeAuto)
	root.do(func() { root.setStatus(func() { root.rec.PermissionMode = "acceptEdits" }) })
	check(ApprovalStrategyManual)
	root.do(func() { root.setStatus(func() { root.rec.PermissionMode = "auto" }) })
	child.do(func() { child.mu.Lock(); child.launchedNativeAuto = false; child.mu.Unlock() })
	check(ApprovalStrategyManual)
	// Only a launch recorded with the split allowlist can activate the selection.
	child.do(func() { child.mu.Lock(); child.launchedNativeAuto = true; child.mu.Unlock() })
	check(ApprovalStrategyNativeAuto)
	for _, mode := range []string{"acceptEdits", "dontAsk"} {
		child.do(func() { child.mu.Lock(); child.activeMode = mode; child.mu.Unlock() })
		check(ApprovalStrategyManual)
	}
}

func TestClaudeChildNativeAutoGrandchildAndCycles(t *testing.T) {
	t.Parallel()
	h, root, child, _, _ := rootFoldHarness(t)
	def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}}
	child.do(func() { child.mu.Lock(); child.workerApprovalProfile = &def; child.mu.Unlock() })
	childStrategySelection(h.runner, child, PermissionWorkdirWrite)
	rec := child.record()
	rec.ReplyID = "grandchild"
	rec.Parent = &ParentRef{ReplyID: child.id}
	derive := func() ApprovalStrategy {
		return h.runner.derivedChildApprovalStrategyWithProfiles(rec, def, PermissionWorkdirWrite, false, map[string]bool{})
	}
	if got := derive(); got != ApprovalStrategyNativeAuto {
		t.Fatal(got)
	}
	for _, kind := range []string{"readonly", "other-backend", "scoped", "web", "lead", "cycle"} {
		t.Run(kind, func(t *testing.T) {
			original := child.record()
			changedDef := def
			child.do(func() {
				child.setStatus(func() {
					switch kind {
					case "other-backend":
						child.rec.Backend = BackendCodex
					case "scoped":
						changedDef.Tools = []string{"Bash(git status)"}
					case "web":
						child.rec.WebResearchOnly = true
					case "lead":
						child.rec.Lead = true
					case "cycle":
						child.rec.Parent = &ParentRef{ReplyID: rec.ReplyID}
					}
					child.workerApprovalProfile = &changedDef
				})
			})
			if kind == "readonly" {
				childStrategySelection(h.runner, child, PermissionReadOnly)
			}
			if got := derive(); got != ApprovalStrategyManual {
				t.Errorf("%s inherited %s", kind, got)
			}
			child.do(func() { child.setStatus(func() { child.rec = original; child.workerApprovalProfile = &def }) })
			childStrategySelection(h.runner, child, PermissionWorkdirWrite)
		})
	}
	// A two-resident cycle must terminate as manual as well.
	root.do(func() {
		root.setStatus(func() {
			root.rec.Lead = false
			root.rec.Parent = &ParentRef{ReplyID: child.id}
			root.workerApprovalProfile = &def
		})
	})
	childStrategySelection(h.runner, root, PermissionWorkdirWrite)
	if got := derive(); got != ApprovalStrategyManual {
		t.Fatal("cycle inherited", got)
	}
}
