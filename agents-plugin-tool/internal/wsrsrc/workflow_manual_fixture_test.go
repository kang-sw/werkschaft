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
// (261228-feat-companion-werkschaft-self-knowledge-and-product-guide).
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 53049, "b64132dcb8e431965d25ceaf0fbecc2dae66128d9e9eb8855aa42e9289f63b4a"},
		{"codex", 53376, "35894ea5f74c25a51ed8d73b0a0e08263dc6fcb74b19ab3c88a67ce7a7d3d55a"},
		{"claude", 53242, "2cc617ea717a61e908f3a4c78972369bca135402b5f6f41161b06f5596f67528"},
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
