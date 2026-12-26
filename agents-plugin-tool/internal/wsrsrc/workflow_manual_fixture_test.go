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
// (261226-chore-user-command-persistent-only-guidance-and-schema).
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 50460, "bfb5a5e9cba74d00312d1ed1abbb5f0f5e91d3d5ac2a629c4b7d7c90bdfe8e5a"},
		{"codex", 50787, "2f4b63a0a620f160dba23be06160af9edd053ac2c60ee7f3f4a9e3047f84961f"},
		{"claude", 50653, "e222ace51b19345c6a35b34d8548096f86ac5777650505ff064239371da6e813"},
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
