package execjob

import "path/filepath"

// LiveInSnapshot counts active and admitted jobs using retained path spellings.
// The caller supplies a canonical worktree root from its existing inventory;
// unlike mutation admission, this diagnostic snapshot performs no file I/O.
func (h *Hosted) LiveInSnapshot(root string) int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.liveInLocked([]string{filepath.Clean(root)})
}
