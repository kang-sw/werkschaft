package wsrsrc

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

func leadSectionTitle(name string) string {
	switch name {
	case "lead-ticket":
		return "Ticket"
	case "lead-delegate":
		return "Delegate"
	case "lead-run":
		return "Run"
	case "lead-review":
		return "Review"
	}
	return ""
}

// LeadSectionPointer names a core flow in the caller's command/skill namespace.
// Other playbooks have no embedded-section shortcut.
func LeadSectionPointer(name, reference string) string {
	if title := leadSectionTitle(name); title != "" {
		return fmt.Sprintf("Apply `## %s (%s)` in your workflow manual to this request.", title, reference)
	}
	return ""
}

// LeadSectionHashes snapshots the complete rendered core sections, including
// Run's risk rubric. A wrapper must match those exact bytes before a pointer
// can replace it, so changed overrides/profiles retain full-body delivery.
func LeadSectionHashes(manual string) map[string][sha256.Size]byte {
	sections := make(map[string][sha256.Size]byte)
	for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
		prefix := "## " + leadSectionTitle(name) + " ("
		start := strings.Index("\n"+manual, "\n"+prefix)
		if start < 0 {
			continue
		}
		section := manual[start:]
		heading, _, _ := strings.Cut(section, "\n")
		if !strings.HasSuffix(heading, ":"+name+")") && !strings.HasSuffix(heading, "/"+name+")") {
			continue
		}
		if end := strings.Index(section, "\n## "); end >= 0 {
			section = section[:end]
		}
		sections[name] = sha256.Sum256([]byte(strings.TrimSpace(section)))
	}
	return sections
}
