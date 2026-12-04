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

func webResearchScratchRoot(baseDir string) string {
	return filepath.Join(baseDir, "web-research-scratch")
}

// PrepareWebResearchScratchDir creates a fresh, empty process cwd outside session
// metadata. The directory is a daemon-owned runtime artifact, never a checkout.
func PrepareWebResearchScratchDir(baseDir, id string) (string, error) {
	if id == "" || filepath.Base(id) != id || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", fmt.Errorf("invalid web research scratch ID %q", id)
	}
	base := webResearchScratchRoot(baseDir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, id+"-")
}

// removeOwnedWebResearchScratchDir removes dir only when it sits strictly below
// <baseDir>/web-research-scratch, never baseDir, the scratch root, or a repo path.
func removeOwnedWebResearchScratchDir(baseDir, dir string) error {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(dir) == "" {
		return nil
	}
	root := filepath.Clean(webResearchScratchRoot(baseDir))
	cleanDir := filepath.Clean(dir)
	if absRoot, err := filepath.Abs(root); err == nil {
		root = absRoot
	}
	if absDir, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = absDir
	}
	rel, err := filepath.Rel(root, cleanDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil
	}
	return os.RemoveAll(cleanDir)
}
