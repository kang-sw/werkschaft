package wsagent

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// FSCutoverSupport records a live-verified native file tool removal mechanism.
// Since and the launch binary must pass the same version gate as exec cutover.
// This runtime descriptor and StartSpec.FSCutover are additive T0 fields.
type FSCutoverSupport struct {
	Since string
	Tools []string
}

type fsCutoverInputs struct {
	binding bool
	binary  string
	level   PermissionLevel
	files   *wsfs.FileWriteSession
}

// fsCutoverReplacement is the complete daemon file surface a worker must admit.
// It names only tools that replace a native file tool: code.symbols is
// admitted beside fs.grep (ChildSafeWSTools) but replaces nothing, so a
// profile allowlist without it keeps the cutover.
func fsCutoverReplacement(level PermissionLevel) []string {
	tools := []string{"fs.read", "fs.grep", "fs.list", "fs.glob"}
	if level == PermissionWorkdirWrite || level == PermissionFull {
		tools = append(tools, "fs.edit", "fs.write")
	}
	return tools
}

// fsRolloutOn defaults on: backend bucket, all, then bare key. Only explicit
// off values opt out. It is read only at process start.
func (c *conv) fsRolloutOn(rec Record) bool {
	resolver := c.rolloutResolver(rec)
	values, err := resolver.ListScalars(rec.WSKey, wsconfig.ItemFSNativeToolRemoval)
	if err != nil {
		return true
	}
	byKey := make(map[string]string, len(values))
	for _, value := range values {
		byKey[value.Key] = value.Value
	}
	for _, key := range []string{
		wsconfig.ItemFSNativeToolRemoval + "." + rec.Backend,
		wsconfig.ItemFSNativeToolRemoval + ".all",
		wsconfig.ItemFSNativeToolRemoval,
	} {
		if value := strings.TrimSpace(byKey[key]); value != "" {
			return !switchOff(strings.ToLower(value))
		}
	}
	return true
}

// fsCutoverFor returns a reason only when the switch is on and a required
// replacement is unavailable. An off or unreadable switch is silent.
func (c *conv) fsCutoverFor(rec Record, def Profile, in fsCutoverInputs) (bool, string) {
	if !c.fsRolloutOn(rec) {
		return false, ""
	}
	reg := c.r.opts.Backends[rec.Backend]
	if reg.FSCutover == nil {
		return false, "the harness has no verified native file tool removal"
	}
	if ok, why := c.cutoverVersionFor(rec, reg.FSCutover.Since, in.binary); !ok {
		return false, why
	}
	if !in.binding {
		return false, "the process has no trusted ws-mcp binding (stdio or bridge fallback)"
	}
	if rec.CompanionRole == companionRoleRigStudio {
		return false, "Rig Studio keeps its pack-confined native file tools"
	}
	if in.level != PermissionReadOnly && in.level != PermissionWorkdirWrite && in.level != PermissionFull {
		return false, "the launch permission level is unresolved"
	}
	if !rec.Lead {
		for _, name := range fsCutoverReplacement(in.level) {
			if !slices.Contains(def.WSTools, name) {
				return false, "the profile's ws tools have no " + name + " to replace the native file tools with"
			}
		}
	}
	if in.level != PermissionReadOnly {
		if !reg.Lifecycle.FileWriteTools || in.files == nil {
			return false, "the daemon's file write path is not bound"
		}
		authority := in.files.AuthorityForCall()
		if authority != wsfs.AuthorityFull &&
			(authority != wsfs.AuthorityWorkdirWrite || !filepath.IsAbs(in.files.Root)) {
			return false, "the daemon's file write binding admits no write level"
		}
	}
	return true, ""
}

// decideFSCutover runs after file-write binding and permission resolution, before
// the backend can publish Started. Projection uses the existing holder-bound
// NativeReadsRemovedHolder fact; no live permission selection can change it.
func (c *conv) decideFSCutover(rec Record, def Profile, spec *StartSpec, level PermissionLevel) {
	in := fsCutoverInputs{level: level}
	reg := c.r.opts.Backends[rec.Backend]
	if reg.FSCutover != nil {
		in.binary = harnessBinaryOfFor(reg, c.r.lookPathFn(), c.r.harnessResolver())
	}
	if session := spec.MCPSession; session != nil && session.Token != "" {
		c.r.mu.Lock()
		if token := c.r.mcpTokens[session.Token]; token != nil && token.id == rec.ReplyID {
			in.binding, in.files = true, token.fileWrites
		}
		c.r.mu.Unlock()
	}
	on, why := c.fsCutoverFor(rec, def, in)
	spec.FSCutover = on
	if why != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: keeps its native file tools: %s\n", rec.ReplyID, why)
	}
}

// rejoinFSCutover restores removal only for the actual launched holder. Pi's
// read-only -nbt launch shares this fact; reattaching never builds new flags.
func (c *conv) rejoinFSCutover(rec Record) bool {
	return c.r.opts.Backends[rec.Backend].FSCutover != nil && nativeReadsRemovedForRecord(rec)
}
