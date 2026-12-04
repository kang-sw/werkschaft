package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	WebResearchPlaybookStem = "web-research"
	WebResearchTierRole     = "playbook-web-research"
	// Retained in the system prompt when an older writer drops the additive record field.
	PlaybookWebResearchOnlyMarker = "<!-- ws:playbook web-research-only=true -->"
)

func isWebResearchPlaybook(ref AgentPlaybookRef) bool {
	return ref.Stem == WebResearchPlaybookStem
}

func webResearchPrompt(system string) bool {
	return slices.Contains(strings.Split(system, "\n"), PlaybookWebResearchOnlyMarker)
}

// PrepareWebResearchScratchDir creates a fresh, empty process cwd outside session
// metadata. The directory is a daemon-owned runtime artifact, never a checkout.
func PrepareWebResearchScratchDir(baseDir, id string) (string, error) {
	if id == "" || filepath.Base(id) != id || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", fmt.Errorf("invalid web research scratch ID %q", id)
	}
	base := filepath.Join(baseDir, "web-research-scratch")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, id+"-")
}
