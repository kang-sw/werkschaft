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
// posture-neutral wsflow-on-invoke sentence, and the +525-byte ticket-section.md
// ready/-first promotion ask, post-promotion disposition signal, and
// reverse-dependent close-notice clause
// (261225-feat-ready-promotion-signal-and-wb-state-rules).
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 50356, "81e6a845d3afec36769019c13c960197c6937faf2d6fb5aaf71066ab7d66b08c"},
		{"codex", 50683, "ff880bee5d02a215e31514df6fc18b7569fb2681dac87ec33747c60890cd360a"},
		{"claude", 50549, "355c80ab7d9530c04a0d58b09065c159f83d61d2b9855843c087f9b2ac678fe3"},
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
