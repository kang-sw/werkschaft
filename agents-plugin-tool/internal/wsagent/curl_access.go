package wsagent

import (
	"fmt"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CurlAccessRefusal checks live opt-in and permission intent without disk reads.
func (r *Runner) CurlAccessRefusal(id string) string {
	r.mu.Lock()
	closing := r.closing
	r.mu.Unlock()
	if closing {
		return "curl is unavailable while the daemon is closing"
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.topLevelInteractiveLead() || rec.ClosedAt != "" || rec.handedOff() {
		return "curl requires an open top-level hosted lead session"
	}
	if !rec.CurlAccess {
		return "curl requires Curl access to be turned on"
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	selected, explicit, readErr := r.cachedPermissionSelection(rec.ReplyID, dir)
	level, _, err := r.resolveLeadPermission(rec, selected, explicit, readErr)
	if err != nil {
		return fmt.Sprintf("curl cannot resolve the current permission level: %v", err)
	}
	if level == PermissionReadOnly {
		return "curl is unavailable under the read-only permission level"
	}
	return ""
}

// SetCurlAccess changes live state without restarting a process.
func (r *Runner) SetCurlAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error { return c.setCurlAccess(enabled) })
}

func (c *conv) setCurlAccess(enabled bool) error {
	rec := c.record()
	if !rec.topLevelInteractiveLead() {
		return &requestError{status: http.StatusForbidden, msg: "curl_access applies to top-level lead sessions only"}
	}
	if rec.CurlAccess == enabled {
		c.r.markMCPCurlAccess(rec.ReplyID, enabled)
		return nil
	}
	err := c.update(func(rec *Record) { rec.CurlAccess = enabled })
	// update publishes memory before persistence; keep discovery consistent even
	// when persisting fails, especially when revoking an existing capability.
	c.r.markMCPCurlAccess(rec.ReplyID, enabled)
	if err != nil {
		return err
	}
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// markMCPCurlAccess binds live discovery to the authenticated conversation token.
func (r *Runner) markMCPCurlAccess(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpTokens[r.mcpTokenOf[id]]; t != nil {
		t.curlAccess = enabled
	}
}

// curlAccessAmbient is computed for each turn, outside cached ambient/steering.
func (c *conv) curlAccessAmbient() string {
	rec := c.record()
	if !rec.topLevelInteractiveLead() || !rec.CurlAccess {
		return ""
	}
	return "HTTP access is enabled via ws/curl or ws/do: ws.curl({...}).\n" +
		"Use ws/doc to discover curl arguments; managed credentials stay inside the daemon.\n" +
		"Curl calls require a writable permission level."
}
