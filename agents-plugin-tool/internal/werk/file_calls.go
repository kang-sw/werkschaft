package werk

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// canonicalFileTool maps a daemon-advertised alias to the name the handler sees.
func canonicalFileTool(tool string) string {
	switch tool {
	case "fs_write", "fs.write":
		return "fs.write"
	case "fs_edit", "fs.edit":
		return "fs.edit"
	default:
		return ""
	}
}

func canonicalExecLaunch(tool string) string {
	switch tool {
	case "exec_locked", "exec.locked":
		return "exec.locked"
	case "exec_run", "exec.run":
		return "exec.run"
	case "exec_shell", "exec.shell":
		return "exec.shell"
	case "exec_spawn", "exec.spawn":
		return "exec.spawn"
	default:
		return ""
	}
}

type activeMutationCall struct {
	ctx                                                context.Context
	id, tool                                           string
	args                                               map[string]any
	recorded, reask, approving, explicit, execAdmitted bool
	// On do calls, explicit holds the operator grant for the whole script.
	innerRecorded map[string]bool
	innerApproved map[string]bool
}

func (a *Agent) beginMutationCall(ctx context.Context, id, tool string, raw json.RawMessage, reask, explicit bool) (func(), error) {
	var args map[string]any
	if id == "" || json.Unmarshal(raw, &args) != nil || args == nil {
		return nil, errors.New("the mutation needs an identity and object arguments")
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	if a.mutationCall != nil {
		return nil, errors.New("another mutating call is active")
	}
	a.mutationCall = &activeMutationCall{ctx: ctx, id: id, tool: tool, args: args, reask: reask, explicit: explicit}
	return func() {
		a.mutationMu.Lock()
		a.mutationCall = nil
		a.mutationMu.Unlock()
	}, nil
}

// matchesInnerFileCall is checked under mutationMu. Inner exec launches keep
// the direct call's exact-match validation.
func (active *activeMutationCall) matchesInnerFileCall(id, tool string, outer *wsfs.FileCallOuter) bool {
	return active != nil && active.tool == "do" && outer != nil && outer.Seq > 0 &&
		active.id == outer.ID && id == outer.ID+"#"+strconv.Itoa(outer.Seq) &&
		canonicalFileTool(tool) != "" && !active.innerRecorded[id] && !active.approving && active.ctx.Err() == nil
}

// ApproveFileCall obtains or confirms the operator grant for the active
// scoped call before MCP enters its permission admission guard.
func (a *Agent) ApproveFileCall(ctx context.Context, call wsfs.FileCall) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.cfg.Approve == nil {
		return nil
	}
	var args map[string]any
	if json.Unmarshal(call.Arguments, &args) != nil {
		return errors.New("invalid mutation arguments")
	}
	a.mutationMu.Lock()
	active := a.mutationCall
	matches := active.matchesInnerFileCall(call.ID, call.Tool, call.Outer)
	if call.Outer == nil {
		matches = active != nil && active.id == call.ID && active.tool == call.Tool && reflect.DeepEqual(active.args, args) &&
			!active.recorded && !active.approving && active.ctx.Err() == nil
	}
	if !matches {
		a.mutationMu.Unlock()
		return errors.New("no matching file call is waiting for approval")
	}
	if active.explicit {
		a.mutationMu.Unlock()
		return nil
	}
	active.approving = true
	a.mutationMu.Unlock()

	preview := call.Arguments
	reask := active.reask
	if call.Outer != nil {
		preview, _ = json.Marshal(map[string]any{"script": call.Outer.Script, "tool": call.Tool, "arguments": args})
		// Inner approval is never replayed: replaying the outer script could
		// repeat effects from before this write reached its approval gate.
		reask = false
	}
	explicit, err := a.permitMutation(ctx, functionCall{CallID: call.ID, reask: reask}, call.Tool, preview, true)
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	active.approving = false
	if err != nil {
		return err
	}
	if a.mutationCall != active || active.ctx.Err() != nil || ctx.Err() != nil {
		return errors.New("the file call is no longer active")
	}
	active.explicit = explicit
	return nil
}

// ApproveOutsideFileCall obtains one-shot operator approval through ask for
// the active direct or inner file call outside every write root. Prior grants
// never skip this prompt; an inner grant approves only that inner call.
func (a *Agent) ApproveOutsideFileCall(ctx context.Context, call wsfs.FileCall, ask func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ask == nil || a.cfg.Approve == nil {
		return errors.New("outside file approval requires a live operator approval broker")
	}
	var args map[string]any
	if json.Unmarshal(call.Arguments, &args) != nil {
		return errors.New("invalid mutation arguments")
	}
	a.mutationMu.Lock()
	active := a.mutationCall
	matches := active.matchesInnerFileCall(call.ID, call.Tool, call.Outer)
	if call.Outer == nil {
		matches = active != nil && active.id == call.ID && active.tool == call.Tool && reflect.DeepEqual(active.args, args) &&
			!active.recorded && !active.approving && active.ctx.Err() == nil
	}
	if !matches {
		a.mutationMu.Unlock()
		return errors.New("no matching file call is waiting for approval")
	}
	active.approving = true
	// A deferred direct workdir-write call keeps explicit=false, so its
	// reask still has a pending marker. If authority changed before admission,
	// a pre-dispatch permitMutation may already have written dispatch and set
	// explicit=true; then this prompt needs a fresh pending marker for recovery.
	// Inner calls are never replayed, even when the outer script was a reask.
	reask := call.Outer == nil && active.reask && !active.explicit
	a.mutationMu.Unlock()
	defer func() { a.mutationMu.Lock(); active.approving = false; a.mutationMu.Unlock() }()
	if a.Authority() == AuthorityReadOnly {
		return errors.New("this read-only lead cannot approve an outside file call")
	}
	if !reask {
		if err := a.writeApproval("approval_pending", call.ID); err != nil {
			return err
		}
	}
	if err := ask(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.Authority() == AuthorityReadOnly {
		return errors.New("the lead became read-only while the file call was waiting")
	}
	if err := a.writeApproval("approval_dispatch", call.ID); err != nil {
		return err
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	if a.mutationCall != active || active.ctx.Err() != nil || ctx.Err() != nil {
		return errors.New("the file call is no longer active")
	}
	if call.Outer == nil {
		active.explicit = true
	} else {
		if active.innerApproved == nil {
			active.innerApproved = make(map[string]bool)
		}
		active.innerApproved[call.ID] = true
	}
	return nil
}

// RecordFileCall is called from the authenticated MCP handler while it
// holds the target. It accepts one intent per direct or inner file call.
func (a *Agent) RecordFileCall(ctx context.Context, call wsfs.FileCall) error {
	return a.recordMutation(ctx, call.ID, call.Tool, call.Arguments, fileIntentLine{K: "file_intent", CallID: call.ID, Intent: &call.Intent}, call.Authority, call.Outer)
}

func (a *Agent) RecordExecLaunch(ctx context.Context, call execjob.ModelLaunch) error {
	if call.JobID == "" || canonicalExecLaunch(call.Tool) == "" {
		return errors.New("the exec launch needs a hosted job")
	}
	return a.recordMutation(ctx, call.ID, call.Tool, call.Arguments, execJobLine{K: "exec_job", CallID: call.ID, JobID: call.JobID}, "", nil)
}

func (a *Agent) recordMutation(ctx context.Context, id, tool string, raw json.RawMessage, row any, fileAuthority wsfs.Authority, outer *wsfs.FileCallOuter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return errors.New("invalid mutation arguments")
	}
	a.mutationMu.Lock()
	active := a.mutationCall
	matches := active.matchesInnerFileCall(id, tool, outer)
	if outer == nil {
		matches = active != nil && active.id == id && active.tool == tool && reflect.DeepEqual(active.args, args) && !active.recorded && !active.approving &&
			(a.cfg.Approve == nil || canonicalExecLaunch(tool) == "" || active.execAdmitted)
	}
	if !matches {
		a.mutationMu.Unlock()
		return errors.New("no matching unrecorded mutation is active")
	}
	if err := active.ctx.Err(); err != nil {
		a.mutationMu.Unlock()
		return err
	}
	if a.cfg.Approve != nil && !(active.explicit || (outer != nil && active.innerApproved[id])) && fileAuthority == wsfs.AuthorityWorkdirWrite {
		a.mutationMu.Unlock()
		return errors.New("the scoped file call needs operator approval")
	}
	if outer != nil {
		if active.innerRecorded == nil {
			active.innerRecorded = make(map[string]bool)
		}
		active.innerRecorded[id] = true
	} else {
		active.recorded = true
	}
	err := a.log.addBarrier(row)
	a.mutationMu.Unlock()
	if err != nil {
		return err
	}
	if err := a.log.Flush(); err != nil {
		return err
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	if a.mutationCall != active {
		return errors.New("the mutation is no longer active")
	}
	if err := active.ctx.Err(); err != nil {
		return err
	}
	return ctx.Err()
}
