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
// clauses in ticket-section.md.
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 47238, "ba98255f3fbb11f6b7d235ab3a8fb185b5888b650d690440e8a89e5d25b2e699"},
		{"codex", 47565, "b54d4141dc7927f4bc1958c3e34646f090f0c49215b5fccb29c49124f1497b29"},
		{"claude", 47431, "ecf2a2effb573687499a621b084ab99b0cdbaa1fb183b3a534a07ca77f512c2b"},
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
