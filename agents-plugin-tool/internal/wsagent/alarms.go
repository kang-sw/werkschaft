package wsagent

import "github.com/kang-sw/devenv/internal/wslive"

// TopLevelLeadTarget inspects only resident state. In particular it must not
// call conv, which rehydrates parked children before their lead check.
func (r *Runner) TopLevelLeadTarget(id string) (root, ringDir string, ok bool) {
	c := r.resident(id)
	if c == nil {
		return "", "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.rec.Lead || c.rec.Parent != nil || c.rec.handedOff() {
		return "", "", false
	}
	return c.rec.Root, wslive.RingDir(c.dir), true
}
