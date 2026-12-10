package wsagent

import "testing"

// This recorded default-mode read raised approval. It proves the mapping and
// denial for these calls, not that all Agy read/search tools always prompt.
func TestRigStudioAgyRecordedOutsideReadApproval(t *testing.T) {
	t.Parallel()
	r := feedAgyFixture(t, "agy-1.5.10-hosted-lead.jsonl")
	rec := Record{Root: t.TempDir(), CompanionRole: companionRoleRigStudio}
	reads := 0
	for _, ev := range r.events {
		if ev.Approval == nil || ev.Approval.Tool != "read_file" {
			continue
		}
		reads++
		if companionApprovalAllows(rec, *ev.Approval) {
			t.Fatalf("outside-pack recorded read allowed: %s", ev.Approval.Input)
		}
	}
	if reads != 3 {
		t.Fatalf("mapped %d recorded read approvals, want 3", reads)
	}
}
