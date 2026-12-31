package wsagent

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"
)

// TestPrepareWorkerLegacyByteParity logs a digest of each launch's instruction
// bytes so two revisions can be compared. It uses only the launch composer that
// predates worker prepare, so this file also compiles when overlaid on an older
// revision.
func TestPrepareWorkerLegacyByteParity(t *testing.T) {
	mailboxSteer := strings.TrimSuffix(hostedMailboxSteer, " "+hostedMailboxCodeModeHint)
	for _, parent := range []struct {
		name, address string
		missing       bool
	}{
		{name: "missing-parent", missing: true},
		{name: "absent-id"},
		{name: "whitespace-id", address: "  "},
		{name: "invalid-id", address: "bad/address"},
		{name: "valid-id", address: "parent"},
	} {
		for _, marker := range []bool{false, true} {
			for _, eligible := range []bool{false, true} {
				name := parent.name
				system := "Worker body."
				if marker {
					name += "/opt-out"
					system = PlaybookNoMailboxMarker + "\n" + system
				}
				p := Profile{WSTools: []string{"do", AgentSpawnPlaybookTool}}
				if eligible {
					name += "/eligible"
					p.WSTools = append(p.WSTools, "mailbox.send")
				} else {
					name += "/ineligible"
				}
				rec := Record{Root: t.TempDir(), WSKey: "worker"}
				if !parent.missing {
					rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: parent.address}
				}
				path, _, err := composeInstructionsWithBytes(t.TempDir(), rec, p, PermissionWorkdirWrite, false, system, "", hostedSpawnSteer, "", "")
				if err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				body := strings.ReplaceAll(string(raw), rec.Root, "<root>")
				t.Logf("PARITY %s %x", name, sha256.Sum256([]byte(body)))

				address := eligible && !parent.missing
				if strings.Contains(body, "`id:"+parent.address+"`") != address || strings.Contains(body, "`id:") != address {
					t.Errorf("%s: direct parent address delivered != %v", name, address)
				}
				hints := 0
				if eligible {
					hints = 1
				}
				if strings.Contains(body, mailboxSteer) != eligible || strings.Count(body, hostedMailboxCodeModeHint) != hints {
					t.Errorf("%s: mailbox steering delivered != %v", name, eligible)
				}
			}
		}
	}
}

func TestPrepareWorkerTriggerHybridReads(t *testing.T) {
	for _, namespace := range []string{"ws", "custom"} {
		for _, reporting := range []bool{false, true} {
			body := RenderWorkerPrepare(WorkerPrepareContext{Authority: PermissionReadOnly, McpNamespace: namespace, Reporting: reporting})
			for _, token := range []string{namespace + "/prepare", namespace + "/fs.read", namespace + "/do", "ws.fs_read", "payload_path", `format:"json"`, "max_bytes:4096", "next_offset", "next_byte_offset", "byte_offset"} {
				if !strings.Contains(body, token) {
					t.Errorf("%s reporting=%t read contract missing %q", namespace, reporting, token)
				}
			}
		}
	}
}
