package wsagent

import (
	"errors"
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// curlWSTool is the ws tool name a worker's launch allowlist must carry.
const curlWSTool = "curl"

// The two per-turn hints differ only in stored credential slots.
const (
	curlAmbientBase  = "HTTP requests: ws/curl, or ws.curl({...}) in ws/do, while this session is writable. The daemon sends them, outside your native shell's network sandbox. "
	curlLeadAmbient  = curlAmbientBase + "It can also use stored credential slots that are shared or granted to this session."
	curlChildAmbient = curlAmbientBase + "A request that needs a stored credential slot is not sent at once: it returns state pending with an approval_id. Do other work or end your turn; a notice wakes you. Once approved, repeat the exact same call."
)

const (
	curlOwnerRefusal   = "curl requires an open hosted lead or subagent session"
	curlBindingRefusal = "the session changed since this HTTP request was admitted"
)

// curlAuthority is one conversation's record and live permission level, read
// from memory in a single step. It exists only for an eligible conversation.
type curlAuthority struct {
	rec   Record
	level PermissionLevel
}

// managed reports whether stored HTTP auth slots may be used without an
// approval of the single request.
func (a curlAuthority) managed() bool { return a.rec.topLevelInteractiveLead() }

// CurlAccessRefusal says why conversation id may not use curl now, "" when it
// may: an open lead or subagent whose live permission level is writable. It
// reads memory only.
func (r *Runner) CurlAccessRefusal(id string) string {
	_, why := r.curlAuthority(id)
	return why
}

func (r *Runner) curlAuthority(id string) (curlAuthority, string) {
	r.mu.Lock()
	closing, c := r.closing, r.convs[id]
	r.mu.Unlock()
	if closing {
		return curlAuthority{}, "curl is unavailable while the daemon is closing"
	}
	if c == nil {
		return curlAuthority{}, curlOwnerRefusal
	}
	return c.curlAuthority()
}

func (c *conv) curlAuthority() (curlAuthority, string) {
	c.mu.Lock()
	rec, level := c.rec, c.workerPermissionLevel
	rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	open := !c.closed && !c.parkedOut && c.silent == nil
	c.mu.Unlock()
	if !open || rec.ClosedAt != "" || rec.handedOff() || rec.CompanionRole != "" || rec.WebResearchOnly || rec.isBoardSidecar() {
		return curlAuthority{}, curlOwnerRefusal
	}
	selected, explicit, err := c.r.cachedPermissionSelection(rec.ReplyID, c.dir)
	if rec.Lead {
		level, _, err = c.r.resolveLeadPermission(rec, selected, explicit, err)
	} else if err == nil && explicit && selected.rank() < level.rank() {
		// A narrowed selection is stored before the loop publishes the level.
		level = selected
	}
	if err != nil {
		return curlAuthority{}, fmt.Sprintf("curl cannot resolve the current permission level: %v", err)
	}
	switch level {
	case PermissionWorkdirWrite, PermissionFull:
		return curlAuthority{rec: rec, level: level}, ""
	case PermissionReadOnly:
		return curlAuthority{}, "curl is unavailable under the read-only permission level"
	default:
		return curlAuthority{}, "curl cannot resolve the current permission level"
	}
}

// curlJobSession is a request's session for conversation owner at open
// generation gen. It belongs to the runner, not to an MCP connection: it
// outlives the token, turn and process that asked for the request, and every
// call re-reads the live conversation. It fails closed once the owner stops
// being eligible or its generation, directories or scratchpad change.
func (r *Runner) curlJobSession(owner string, gen uint64) (wsdashboard.CurlSession, error) {
	admitted, why := r.curlAuthority(owner)
	if why != "" {
		return wsdashboard.CurlSession{}, errors.New(why)
	}
	if admitted.rec.OpenGen != gen {
		return wsdashboard.CurlSession{}, errors.New(curlBindingRefusal)
	}
	root, cwd, scratch := admitted.rec.Root, admitted.rec.workDir(), r.scratchBinding(admitted.rec)
	current := func() (curlAuthority, error) {
		now, why := r.curlAuthority(owner)
		if why != "" {
			return curlAuthority{}, errors.New(why)
		}
		if now.rec.OpenGen != gen || now.rec.Root != root || now.rec.workDir() != cwd ||
			!sameScratchpad(scratch, r.scratchBinding(now.rec)) {
			return curlAuthority{}, errors.New(curlBindingRefusal)
		}
		return now, nil
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, owner)
	admission := &r.permissionSlot(owner, dir).admission
	files := &wsfs.FileWriteSession{
		Root: root, Cwd: cwd, Scratch: scratch,
		// The level is read live, so a change between writable levels keeps
		// the request; curl never writes past the workdir-write boundary.
		Authority: wsfs.Authority(admitted.level), LiveAuthority: true,
		CurrentAuthority: func() wsfs.Authority {
			now, err := current()
			if err != nil {
				return ""
			}
			return wsfs.Authority(now.level)
		},
		HoldAuthority: func() func() {
			admission.RLock()
			return admission.RUnlock
		},
		Grants: func() wsfs.CapabilityGrants {
			if _, err := current(); err != nil {
				return wsfs.CapabilityGrants{}
			}
			return r.liveCapabilityGrants(owner, dir)
		},
	}
	session := wsdashboard.CurlSession{
		Files:     files,
		Authorize: func() error { _, err := current(); return err },
		ManagedAllowed: func() bool {
			now, err := current()
			return err == nil && now.managed()
		},
		Granted: func(slotID string) bool {
			now, err := current()
			return err == nil && slotID != "" && now.managed() && slices.Contains(now.rec.CurlSlotGrants, slotID)
		},
	}
	if !admitted.managed() && admitted.rec.Parent != nil {
		// It keeps only the binding: an open request outlives this session.
		session.RequestApproval = func(a wsdashboard.CurlApproval) (wsdashboard.CurlApprovalResult, error) {
			return r.requestCurlApproval(owner, gen, a)
		}
	}
	return session, nil
}

// sameScratchpad ignores the harness-specific read-only policy, which a
// harness switch may change without moving the scratchpad.
func sameScratchpad(a, b wsfs.ScratchBinding) bool {
	return a.CacheRoot == b.CacheRoot && a.RootReplyID == b.RootReplyID && a.ReplyID == b.ReplyID
}

// curlAccessAmbient is computed for each turn from memory, outside cached
// ambient and steering. A worker whose launch did not get the tool gets none.
func (c *conv) curlAccessAmbient() string {
	if c.r == nil || !c.rec.Lead && !slices.Contains(c.workerAllowedTools, curlWSTool) {
		return ""
	}
	authority, why := c.curlAuthority()
	if why != "" {
		return ""
	}
	if authority.managed() {
		return curlLeadAmbient
	}
	return curlChildAmbient
}
