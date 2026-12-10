package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const scratchRootCacheCap = 1024

// scratchRootReplyID uses only routing metadata, including cold summaries.
// Parent links are immutable, so successful resolutions survive cache cooling.
func (r *Runner) scratchRootReplyID(rec Record) (string, bool) {
	if !wsstate.ValidScratchSegment(rec.ReplyID) {
		return "", false
	}
	r.mu.Lock()
	root, ok := r.scratchRoots[rec.ReplyID]
	r.mu.Unlock()
	if ok {
		return root, true
	}
	id := rec.ReplyID
	seen := map[string]bool{}
	for depth := 0; ; depth++ {
		if !wsstate.ValidScratchSegment(rec.ReplyID) || seen[rec.ReplyID] {
			return "", false
		}
		seen[rec.ReplyID] = true
		if rec.Parent == nil {
			root = rec.ReplyID
			break
		}
		if depth >= 16 {
			return "", false
		}
		parent := rec.Parent
		if !wsstate.ValidScratchSegment(parent.ReplyID) || seen[parent.ReplyID] {
			return "", false
		}
		if parent.Kind != ParentLead && parent.Kind != ParentConversation {
			return "", false
		}
		next, found := r.memoryRecordOf(parent.ReplyID)
		if !found {
			if parent.Kind != ParentLead {
				return "", false
			}
			root = parent.ReplyID
			break
		}
		rec = next
	}
	r.mu.Lock()
	if r.scratchRoots == nil {
		r.scratchRoots = map[string]string{}
	}
	// Lineage is re-derived from routing metadata on misses. Arbitrary eviction
	// keeps both storage and eviction work bounded without another index.
	if _, exists := r.scratchRoots[id]; !exists && len(r.scratchRoots) >= scratchRootCacheCap {
		for cached := range r.scratchRoots {
			delete(r.scratchRoots, cached)
			break
		}
	}
	r.scratchRoots[id] = root
	r.mu.Unlock()
	return root, true
}

// scratchBinding resolves the canonical cache home once, never the scratch tree.
// Directory creation belongs to the first admitted file mutation.
func (r *Runner) scratchBinding(rec Record) wsfs.ScratchBinding {
	if rec.CompanionRole == companionRoleRigStudio || rec.WebResearchOnly {
		return wsfs.ScratchBinding{}
	}
	root, ok := r.scratchRootReplyID(rec)
	if !ok {
		return wsfs.ScratchBinding{}
	}
	r.scratchCacheOnce.Do(func() {
		home := r.opts.Config.CacheHome
		if home == "" {
			home = os.Getenv(wsstate.EnvCacheHome)
		}
		if home != "" && !filepath.IsAbs(home) {
			return
		}
		cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: r.opts.Config.CacheHome})
		if err == nil && filepath.IsAbs(cache) {
			r.scratchCacheRoot = cache
		}
	})
	if r.scratchCacheRoot == "" {
		return wsfs.ScratchBinding{}
	}
	return wsfs.ScratchBinding{CacheRoot: r.scratchCacheRoot, RootReplyID: root, ReplyID: rec.ReplyID, NoReadOnlyWrites: rec.Lead && r.opts.Backends[rec.Backend].Lifecycle.ReadOnlyLeadWriteApproval}
}

// decideScratchWrites snapshots the effective surface after binding and permission
// resolution. No profile or explicit environment allowlist is widened here.
func (c *conv) decideScratchWrites(rec Record, def Profile, spec *StartSpec, level PermissionLevel) {
	spec.ScratchWrites = false
	c.scratchWrites = false
	if spec.Ephemeral || spec.WebResearchOnly || rec.WebResearchOnly || !c.r.opts.Backends[rec.Backend].Lifecycle.FileWriteTools {
		return
	}
	// Capability markers other than the work role expose narrower tool sets.
	if rec.CompanionRole != "" && rec.CompanionRole != companionRoleWork {
		return
	}
	// Read-only leads retain their existing approval configuration.
	if c.r.scratchBinding(rec).NoReadOnlyWrites && level == PermissionReadOnly {
		return
	}
	if !rec.Lead && (!slices.Contains(def.WSTools, "fs.write") || !slices.Contains(def.WSTools, "fs.edit")) {
		return
	}
	session := spec.MCPSession
	if session == nil {
		return
	}
	c.r.mu.Lock()
	token := c.r.mcpTokens[session.Token]
	var files *wsfs.FileWriteSession
	var allowed string
	if token != nil && token.id == rec.ReplyID {
		files = token.fileWrites
		allowed = token.env[EnvAllowedTools]
	}
	c.r.mu.Unlock()
	if files == nil || !files.Scratch.Enabled() {
		return
	}
	if allowed != "" {
		names := strings.Split(allowed, ",")
		if !slices.Contains(names, "fs.write") || !slices.Contains(names, "fs.edit") {
			return
		}
	}
	authority := files.AuthorityForCall()
	switch level {
	case PermissionReadOnly:
		spec.ScratchWrites = authority == wsfs.AuthorityReadOnly && files.Scratch.WriteRoot(authority) != ""
	case PermissionWorkdirWrite, PermissionFull:
		spec.ScratchWrites = authority == wsfs.AuthorityFull || (authority == wsfs.AuthorityWorkdirWrite && filepath.IsAbs(files.Root))
	}
	c.scratchWrites = spec.ScratchWrites
}

func (r *Runner) scratchGuidance(rec Record, level PermissionLevel, enabled bool) string {
	if !enabled {
		return ""
	}
	scratch := r.scratchBinding(rec)
	if !scratch.Enabled() || scratch.WriteRoot(wsfs.Authority(level)) == "" {
		return ""
	}
	if rec.Lead {
		return fmt.Sprintf("Session scratchpad `%s`: temporary files and handoffs shared with child agents; created on first ws/fs.write and deleted after 7 days idle.", scratch.SessionDir())
	}
	if level == PermissionReadOnly {
		return fmt.Sprintf("Shared session scratchpad `%s` is read-only for you; your writable folder is `%s` via ws/fs.write / ws/fs.edit, created on first write; deleted after 7 days idle.", scratch.SessionDir(), scratch.ChildDir())
	}
	return fmt.Sprintf("Shared session scratchpad `%s`: read/write temporary files and handoffs; created on first ws/fs.write and deleted after 7 days idle.", scratch.SessionDir())
}
