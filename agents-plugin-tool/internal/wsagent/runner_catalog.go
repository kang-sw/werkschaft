package wsagent

import (
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// InstalledCatalogHash returns the catalog installed in a resident conversation's
// permanent launch prompt. Attach recovers it from instructions.md when present;
// missing, unreadable, or untagged instructions leave it unknown.
// This is memory-only: do not unpark a child or wait for its loop, which may
// itself be waiting on the MCP handler requesting this snapshot.
func (r *Runner) InstalledCatalogHash(replyID string) (string, bool) {
	if r == nil || replyID == "" {
		return "", false
	}
	c := r.resident(replyID)
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.installedCatalogHash, c.installedCatalogHash != ""
}

// readInstalledCatalogHash reads the permanent prompt only on cold attach.
func readInstalledCatalogHash(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "instructions.md"))
	if err != nil {
		return ""
	}
	return wscompact.ExtractToolCatalogHash(string(data))
}
