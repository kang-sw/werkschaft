package wsagent

import (
	"crypto/sha256"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// InstalledLeadSection confirms that body is the section in this lead's active
// launch prompt. This reads only resident state; absent/rejoined/old processes
// and workers retain the full playbook. No persisted record shape changes.
func (r *Runner) InstalledLeadSection(key, name, body string) bool {
	if r == nil || key == "" || strings.TrimSpace(body) == "" {
		return false
	}
	r.mu.Lock()
	c := r.convs[wsmailbox.ReplyID(key)]
	r.mu.Unlock()
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	want, ok := c.installedLeadSections[name]
	return ok && c.rec.WSKey == key && c.rec.Lead && c.rec.Parent == nil &&
		!c.closed && c.rec.ClosedAt == "" && c.proc != nil &&
		want == sha256.Sum256([]byte(strings.TrimSpace(body)))
}
