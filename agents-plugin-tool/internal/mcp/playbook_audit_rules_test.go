package mcp

import (
	"os"
	"strings"
	"testing"
)

// The pre-edit caller audit reaches every implementation playbook, and the
// review gates reach every playbook that inherits the shared code-reviewer
// contract, each exactly once and without repository-specific names.
func TestPlaybookRenderPreEditAuditAndReviewGates(t *testing.T) {
	const (
		auditCore = "non-call reader"
		explore   = "explore:small"
		gates     = "Gate 1 — contract and shape-change sweep"
	)
	implementers := []string{"ticket-worker", "ticket-worker-elevated", "delegate-implementer", "implementer"}
	reviewers := []string{"reviewer", "code-review-lite", "code-review-correctness", "code-review-fit", "code-review-test"}
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			s, _, key := setupPlanRenderServer(t, namespace)
			render := func(id int, name string) string {
				args := map[string]any{"name": name, "session_key": key}
				if name == "implementer" {
					args["context"] = map[string]any{
						"RoleModel": "m", "PlanPath": "p", "VerificationHint": "v",
						"ResultExpectations": "r", "CommitRangeHint": "c",
					}
				}
				lines := renderLines(t, callToolOnce(t, s, id, "playbook.render", args))
				b, err := os.ReadFile(lines[0])
				if err != nil {
					t.Fatalf("read rendered %s: %v", name, err)
				}
				return string(b)
			}
			id := 10
			for _, name := range implementers {
				id++
				body := render(id, name)
				if !strings.Contains(body, auditCore) || !strings.Contains(body, "explore:small") {
					t.Errorf("%s lacks the pre-edit audit rule", name)
				}
				if n := strings.Count(body, "non-call reader"); n != 1 {
					t.Errorf("%s carries the audit rule %d times, want 1", name, n)
				}
				if strings.Contains(body, "{{") {
					t.Errorf("%s has unexpanded template text", name)
				}
			}
			for _, name := range reviewers {
				id++
				body := render(id, name)
				for _, want := range []string{explore, gates, "Gate 2 — deleted-invariant accounting", "Gate 3 — non-vacuous verification", "git grep"} {
					if !strings.Contains(body, want) {
						t.Errorf("%s lacks review rule %q", name, want)
					}
				}
				if n := strings.Count(body, gates); n != 1 {
					t.Errorf("%s carries Gate 1 %d times, want 1", name, n)
				}
				if strings.Contains(body, " rg ") || strings.Contains(body, "{{") {
					t.Errorf("%s leaks a hardcoded tool or template text", name)
				}
			}
		})
	}
}
