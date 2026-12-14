package werk

import "github.com/kang-sw/devenv/internal/wscompact"

// compactRereads renders the <rereads> path + line-count index for paths; it
// never inlines file contents.
func (a *Agent) compactRereads(paths []string) string {
	if len(paths) == 0 || a.cfg.RereadLineCounts == nil {
		return ""
	}
	counts := a.cfg.RereadLineCounts(paths)
	return wscompact.FormatRereadIndex(paths, counts, a.cfg.SummarySecrets...)
}
