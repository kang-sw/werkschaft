package wsagent

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestRigStudioCompactWithoutNativeCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mode, role string
		allowed          bool
	}{
		{"default ws mode", "", companionRoleRigStudio, true},
		{"native mode", wsconfig.CompactionModeNative, companionRoleRigStudio, false},
		{"companion body", "", companionRoleBody, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, tc.mode, nil)
			c := r.conv(id)
			init := fixtureInit(t, "claude-lead-turn-2.1.326.jsonl")
			init["slash_commands"] = []string{}
			spec := leadSpec()
			spec.Lead.RigStudio = true
			caps := resolveFixture(t, spec, init)
			if caps.Allows(ItemCompaction) {
				t.Fatal("missing native command must demote catalog")
			}
			c.do(func() {
				c.rec.CompanionRole = tc.role
				c.caps = &caps
			})
			if _, err := r.Send(id, "studio work"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "running studio turn", func() bool {
				p := b.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			var why string
			c.do(func() { why = c.compactUnsupported() })
			if (why == "") != tc.allowed {
				t.Fatalf("support = %q, allowed = %v", why, tc.allowed)
			}
			resume := false
			result := r.CompactWithSummary(c.record().WSKey, "", &resume, testLeadSummary())
			if !tc.allowed {
				if result.Status != "unsupported" {
					t.Fatalf("refusal = %+v", result)
				}
				return
			}
			if result.Status != "queued" {
				t.Fatalf("queue = %+v", result)
			}
			old := b.latest()
			old.events <- Event{TurnEnd: true}
			waitWSCompact(t, "studio external rotation", func() bool {
				st, err := r.Get(id)
				return err == nil && st.Compactions == 1 && b.latest() != old
			})
			_, commands := old.sent()
			if len(commands) != 0 {
				t.Fatalf("rotation sent native commands: %+v", commands)
			}
		})
	}
}
