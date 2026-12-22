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
// fixture base; splitting the manual into local include parts must not
// change a single assembled byte for any harness. The sole permitted
// difference is Child 3's shared spawning-helpers clause naming
// `file-editor` (261218-feat-playbook-modes-metadata-shared-playbooks-and-
// edit-worker, on develop): +56 bytes in every harness, re-pinned at the
// conflict-cluster integration merge into this branch.
func TestLegacyWorkflowManualAssembledBytesPinned(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	cases := []struct {
		harness string
		length  int
		digest  string
	}{
		{"", 47118, "ead283c2bfb548c5c153c2025c27749f30db83a59f116d58bae79ba0307481a8"},
		{"codex", 47445, "8efdd3a0f2c56d5ee86cfa24249f5cc6e089d6c722613b3d6dedcdfe11760aad"},
		{"claude", 47311, "fb66be76f72789cb6d694b36fc29c8629e8556e370e9adeab00e4cd4f7f57a71"},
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
