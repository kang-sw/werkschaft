package wsrsrc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// TestLegacyWorkflowManualAssembledBytesPinned pins the raw assembled
// lead-workflow-manual body (nil vars, profile "") for each harness. The
// digests were computed from the pre-extraction manual at the recorded
// fixture base. Splitting the manual into local include parts must not change
// assembled bytes, but the ticket-handler unification intentionally revised
// the included run/ticket sections: populate-facts is now owned by
// ticket-handler, confirmation is conditional/auto-confirmable, and source
// provenance guidance changed. Those edits reduce every harness assembly by
// 37 bytes; the pins below cover that approved change, Child 3's shared
// spawning-helpers clause naming `file-editor` (261218-feat-playbook-modes-
// metadata-shared-playbooks-and-edit-worker), and the +157-byte repair
// restoring the required close-gate and sidecar-rewritable whiteboard ask
// clauses in ticket-section.md, and the +2593-byte conditional delegation
// prose (261224-feat-lead-direct-mode-delegation-toggle-and-sidecar-default):
// raw assembly keeps both `ws:delegation=on|off` blocks of
// spawning-helpers, delegate-section, and run-section unselected, plus the
// posture-neutral wsflow-on-invoke sentence, and the +560-byte ticket-section.md
// ready/-first promotion ask, post-promotion disposition signal, and
// reverse-dependent close-notice clause
// (261225-feat-ready-promotion-signal-and-wb-state-rules), and the +69-byte
// alerts-and-peers.md User commands boundary moved out of ws:full-only
// (261226-chore-user-command-persistent-only-guidance-and-schema), and the
// +2401-byte per-topic rubber-stamp rules and the matching exceptions to the
// explicit-confirmation rules in the whiteboard, asking, and ticket sections
// (261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions), and its
// -57-byte repair that replaces the `board_index` marker condition in the
// shared asking and ticket exceptions with a deferral to the lead rubber-stamp
// rule, since a direct lead has no board index, and the +245-byte
// guide-lookups.md part, which takes the guide self-help bullet out of
// wsflow-lookups-and-artifacts.md and adds live doc/config discovery
// (261228-feat-companion-werkschaft-self-knowledge-and-product-guide), and the
// +231-byte review-section.md awareness line pointing leads to
// review-router:small and layered review.rules.<slot> config via lead-tune
// (270102-feat-review-router-small-and-layered-review-rules).
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 53280, "43f2b9001812ad5e61383cf99a99d4a283fdcab146d888f8391367a1c06203c9"},
		{"codex", 53607, "a347c3d200d11d6a27d32ba3bc8cb577733aaea18b6690f9fd03fcebc03372bf"},
		{"claude", 53473, "05285c760f464352c780b1fceeaa45ecd47956c3dd5af795a9650bccb22b365c"},
	}
	for _, tc := range cases {
		t.Run(tc.harness, func(t *testing.T) {
			pb, err := LoadFS(root, "lead-workflow-manual", tc.harness, "", nil)
			if err != nil {
				t.Fatalf("LoadFS(%q): %v", tc.harness, err)
			}
			sum := sha256.Sum256([]byte(pb.Body))
			if len(pb.Body) != tc.length || hex.EncodeToString(sum[:]) != tc.digest {
				t.Fatalf("harness %q assembled manual = %d bytes, sha256 %s; want %d bytes, sha256 %s",
					tc.harness, len(pb.Body), hex.EncodeToString(sum[:]), tc.length, tc.digest)
			}
		})
	}
}
