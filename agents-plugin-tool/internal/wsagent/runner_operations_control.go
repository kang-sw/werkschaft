package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// AnswerApproval answers the waiting tool permission prompt requestID of a
// lead conversation: allow runs the tool call as asked, deny refuses it
// with message for the model. A prompt is answered once: an id that is not
// waiting (answered from another tab, withdrawn, or of an ended process) is
// a conflict.
func (r *Runner) AnswerApproval(id, requestID string, allow bool, message string) (State, error) {
	return r.AnswerApprovalWithNonce(id, requestID, allow, message, "")
}

// AnswerApprovalWithNonce authorizes a root answer for exactly one child operation.
func (r *Runner) AnswerApprovalWithNonce(id, requestID string, allow bool, message, nonce string) (State, error) {
	return r.act(id, func(c *conv) error {
		if r.escalations != nil && (nonce != "" || r.escalations.Has(requestID)) {
			if c.proc == nil || c.closedMirror.Load() || c.parkedOut {
				r.escalations.OnRootExit(id)
				return &requestError{status: http.StatusConflict, msg: ErrEscalationNotFound.Error()}
			}
			_, err := r.escalations.Resolve(id, requestID, nonce, allow, message)
			if errors.Is(err, ErrEscalationUnauthorized) {
				return &requestError{status: http.StatusForbidden, msg: err.Error()}
			}
			if err != nil {
				return &requestError{status: http.StatusConflict, msg: err.Error()}
			}
			return nil
		}
		return c.answerApproval(requestID, allow, message)
	})
}

// SetPermissionMode changes an admitted lead conversation's permission mode.
// Like a model or effort change it applies at the next turn boundary,
// in-stream when the harness takes it; the mode the harness then reports is
// State.ActiveMode.
func (r *Runner) SetPermissionMode(id, mode string) (State, error) {
	return r.setPermissionMode(id, mode, false)
}

func (r *Runner) setPermissionMode(id, mode string, user bool) (State, error) {
	modes := LeadPermissionModes
	if rec, ok := r.memoryRecordOf(id); ok {
		modes = permissionModes(rec.Backend, []map[string]BackendRegistration{r.opts.Backends})
	}
	if !slices.Contains(modes, mode) {
		return State{}, categorized(ErrInvalidProfile, badRequest("permission_mode %q must be one of %s", mode, strings.Join(modes, ", ")))
	}
	return r.act(id, func(c *conv) error {
		return c.setNativePermissionMode(mode, user)
	})
}

// CloseConversation ends the conversation: its process stops, held
// messages are dropped, and its session directory stays readable. A spawned
// closed conversation refuses Send. Open descendants through conversation
// parents and a lead's hosted
// children (children.go), close first, deepest first. A conversation parent
// holding for this child refreshes its derived holding state. A
// conversation whose retiring holder could not be ended stays open and
// fails the close (errHolderNotEnded); a descendant that does stops the
// cascade before its ancestors close, so closing id again retries it.
func (r *Runner) CloseConversation(id string) (State, error) {
	st, _, err := r.closeConversation(id)
	return st, err
}

// closeConversation returns the deepest-first order on success, or a nil
// order if the cascade fails.
func (r *Runner) closeConversation(id string) (State, []string, error) {
	if c := r.resident(id); c != nil && c.silent != nil {
		st, err := c.closeRouterWhen(nil)
		return st, []string{id}, err
	}
	// Refuse before closing a mini or waiting for the Move's resume lock.
	if err := r.migrationAdmissionError(id); err != nil {
		return State{}, nil, err
	}
	unfenceMini, err := r.closeOwnedMiniForClose(id)
	if err != nil {
		return State{}, nil, err
	}
	defer unfenceMini()
	if r.opts.beforeOwnerCloseCascade != nil {
		r.opts.beforeOwnerCloseCascade(id)
	}
	// The jobs a predecessor left are known only once bound: a close
	// before that would close over jobs it cannot stop. The wait holds no
	// lock.
	if err := r.awaitExecBound(); err != nil {
		return State{}, nil, fmt.Errorf("close %s: %w", id, err)
	}
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if _, err := r.open(id); err != nil {
		return State{}, nil, err
	}
	descendants := r.descendants(id)
	order := append(descendants, id)
	st, err := r.closeCascade(id, order)
	if err != nil {
		return st, nil, err
	}
	return st, order, nil
}

func (r *Runner) closeConversationExpiry(id string, checkAge bool) (State, []string, error) {
	if err := r.migrationAdmissionError(id); err != nil {
		return State{}, nil, err
	}
	if err := r.awaitExecBound(); err != nil {
		return State{}, nil, fmt.Errorf("close %s: %w", id, err)
	}
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if _, err := r.open(id); err != nil {
		return State{}, nil, err
	}
	return r.closeConversationExpiryLocked(id, checkAge)
}

func (r *Runner) closeConversationExpiryLocked(id string, checkAge bool) (State, []string, error) {
	// Close exactly the descendants whose ancestry, incarnation, and quiet
	// state allowed expiry, revalidated under an admission fence before
	// closing any node.
	plan, quiet := r.planExpiry(id, checkAge)
	if !quiet {
		return State{}, nil, nil
	}
	st, err := r.closeExpiryCascade(id, plan)
	if err != nil {
		if errors.Is(err, errExpiryAborted) {
			return State{}, nil, nil
		}
		return st, nil, err
	}
	return st, plan.order, nil
}

func (r *Runner) closeExpiryCascade(id string, plan expiryPlan) (State, error) {
	if r.opts.beforeExpiryCascade != nil {
		r.opts.beforeExpiryCascade(id)
	}
	fences := r.fenceExec(plan.order)
	var markedExpiring []*conv
	clearExpiring := func() {
		for _, c := range markedExpiring {
			c.mu.Lock()
			c.expiring = false
			c.mu.Unlock()
		}
	}
	abortErr := func(from int, err error) (State, error) {
		r.rollbackExec(fences, plan.order[from:]...)
		clearExpiring()
		return State{}, err
	}
	abort := func(from int) (State, error) {
		return abortErr(from, errExpiryAborted)
	}
	// Rehydrate parked descendants before closing any node so unread mailbox
	// or inbox entries are claimed and validated together under the admission
	// fence. Any descendant woken since snapshot fails the generation check.
	for _, d := range plan.order {
		snap := plan.incarnations[d]
		if !snap.parked {
			continue
		}
		r.mu.Lock()
		stillParked := r.parked[d] && r.convs[d] == nil && r.unparking[d] == nil && r.convGen[d] == snap.gen
		r.mu.Unlock()
		if !stillParked {
			return abort(0)
		}
		c := r.unpark(d)
		if c == nil {
			return abort(0)
		}
		r.mu.Lock()
		same := r.convs[d] == c && r.convGen[d] == snap.gen+1
		newGen := r.convGen[d]
		r.mu.Unlock()
		if !same {
			return abort(0)
		}
		c.mu.Lock()
		if !c.expiring {
			c.expiring = true
			markedExpiring = append(markedExpiring, c)
		}
		c.mu.Unlock()
		plan.incarnations[d] = expiryIncarnation{conv: c, parked: false, gen: newGen, sends: snap.sends, settledN: snap.settledN, lastTurnMark: snap.lastTurnMark}
		if !c.do(func() {
			// Consume startConvWith's initial mail signal before running
			// mailChanged so a resident mailC token does not trip admitsExpiryTree
			// when the mailbox is actually empty.
			select {
			case <-c.mailC:
			default:
			}
			c.refreshHeld()
			if c.hasHeldInbox() {
				c.inboxChanged()
			}
			// Past the debounce: held child mail makes the tree non-quiet.
			c.flushMail()
		}) {
			return abort(0)
		}
	}
	expiringDone, newlyMarked, ok, missingRoot := r.admitsAndFenceExpiryTree(plan)
	markedExpiring = append(markedExpiring, newlyMarked...)
	if !ok {
		if missingRoot {
			return abortErr(0, errUnknown)
		}
		return abort(0)
	}
	defer func() {
		r.mu.Lock()
		for nid := range plan.treeNodes {
			if r.expiring[nid] == expiringDone {
				delete(r.expiring, nid)
			}
		}
		r.mu.Unlock()
		close(expiringDone)
	}()
	for i, d := range plan.order {
		if ok, missingRoot := r.admitsExpiryTree(plan, plan.order[i:]); !ok {
			if missingRoot {
				return abortErr(i, errUnknown)
			}
			return abort(i)
		}
		if err := r.stopExec(d); err != nil {
			return abortErr(i, fmt.Errorf("close %s: an exec job did not stop, so it and the sessions above it stay open: %w", d, err))
		}
		if d == id {
			break
		}
		if r.opts.beforeExpiryNodeClose != nil {
			r.opts.beforeExpiryNodeClose(d)
		}
		if _, err := r.closeOneExpiry(d, false, plan.incarnations[d], false, time.Time{}); err != nil {
			if errors.Is(err, errExpiryAborted) {
				return abort(i)
			}
			if errors.Is(err, errHolderNotEnded) || errors.Is(err, errDurableClose) {
				return abortErr(i, err)
			}
			r.rollbackExec(fences, d)
		}
	}
	if r.opts.beforeExpiryNodeClose != nil {
		r.opts.beforeExpiryNodeClose(id)
	}
	st, err := r.closeOneExpiry(id, true, plan.incarnations[id], plan.checkAge, plan.rootLastActive)
	if err != nil {
		r.rollbackExec(fences, id)
		clearExpiring()
		return st, err
	}
	r.releaseParent(id)
	return st, nil
}

// closeOneExpiry closes the exact snapshotted incarnation snap only if its
// quiet/expiry predicate still holds atomically under wmu+mu.
func (r *Runner) closeOneExpiry(id string, isRoot bool, snap expiryIncarnation, checkAge bool, rootLastActive time.Time) (State, error) {
	expected := snap.conv
	if expected == nil {
		return State{}, errExpiryAborted
	}
	var closedRec Record
	var commands []wslive.SlashCommand
	var closeErr error
	ok := expected.do(func() {
		if expected.closedMirror.Load() || expected.parkedOut {
			closeErr = errExpiryAborted
			return
		}
		closed, err := expected.closeIfPermitted(func() bool {
			return expected.expiryPermittedLocked(isRoot, snap, checkAge, rootLastActive)
		})
		if err != nil {
			closeErr = err
			return
		}
		if !closed {
			closeErr = errExpiryAborted
			return
		}
		closedRec = expected.record()
		commands = expected.cachedCommands()
	})
	if !ok {
		return State{}, errExpiryAborted
	}
	if closeErr != nil {
		return State{}, closeErr
	}
	st := expected.state()
	r.mu.Lock()
	if r.removeResidentLocked(expected, closedRec) {
		if r.escalations != nil {
			r.escalations.forgetRoot(id)
		}
		r.liveOwners.CompareAndDelete(id, expected)
		r.storeHydratedClosedLocked(closedRec, st)
		r.setClosedCommandsLocked(id, commands, len(commands) > 0)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return st, nil
}

type closeCascadeRecorder interface {
	nodeClosed(id string)
	nodeFailed(id string)
}

func (r *Runner) closeCascade(id string, order []string) (State, error) {
	return r.closeCascadeTracked(id, order, nil)
}

func (r *Runner) closeCascadeTracked(id string, order []string, recorder closeCascadeRecorder) (State, error) {
	// Fence the whole tree first, then stop each conversation's jobs (whole
	// process groups, no notice) before closing it, deepest first. A job
	// that fails to stop keeps its conversation and ancestors open. Roll
	// back only this cascade's fences. Committed worktree deletion keeps
	// both fences even if its queued close has already retired the owner.
	fences := r.fenceExec(order)
	for i, d := range order {
		if err := r.stopExec(d); err != nil {
			if recorder != nil {
				recorder.nodeFailed(d)
			}
			r.rollbackExec(fences, order[i:]...)
			return State{}, fmt.Errorf("close %s: an exec job did not stop, so it and the sessions above it stay open: %w", d, err)
		}
		if d == id {
			break
		}
		if _, err := r.closeOne(d); err != nil {
			if recorder != nil {
				recorder.nodeFailed(d)
			}
			// A descendant whose failed retirement stop left its holder
			// running refuses the close of every conversation above it.
			if errors.Is(err, errHolderNotEnded) || errors.Is(err, errDurableClose) {
				r.rollbackExec(fences, order[i:]...)
				return State{}, err
			}
			r.rollbackExec(fences, d)
			continue
		}
		if recorder != nil {
			recorder.nodeClosed(d)
		}
	}
	st, err := r.closeOne(id)
	if err != nil {
		if recorder != nil {
			recorder.nodeFailed(id)
		}
		r.rollbackExec(fences, id)
		return st, err
	}
	if recorder != nil {
		recorder.nodeClosed(id)
	}
	r.releaseParent(id)
	return st, nil
}

// releaseParent signals conversation id's conversation parent to refresh its
// derived holding state once id closed.
func (r *Runner) releaseParent(id string) {
	if rec, ok := r.memoryRecordOf(id); ok && rec.Parent != nil && rec.Parent.Kind == ParentConversation {
		if parent := r.resident(rec.Parent.ReplyID); parent != nil {
			parent.signalSpawn()
		}
	}
}

// closeOne closes conversation id alone.
func (r *Runner) closeOne(id string) (State, error) {
	return r.closeOneWhen(id, nil)
}

func (r *Runner) closeOneWhen(id string, permitted func(*conv) bool) (State, error) {
	if c := r.resident(id); c != nil && c.silent != nil {
		return c.closeRouterWhen(permitted)
	}
	var closedConv *conv
	var closedRec Record
	var commands []wslive.SlashCommand
	st, err := r.act(id, func(c *conv) error {
		if permitted == nil {
			if err := c.close(); err != nil {
				return err
			}
		} else {
			closed, err := c.closeIfPermitted(func() bool { return permitted(c) })
			if err != nil {
				return err
			}
			if !closed {
				return errExpiryAborted
			}
		}
		closedConv = c
		closedRec = c.record()
		commands = c.cachedCommands()
		return nil
	})
	if err != nil {
		return st, err
	}
	r.mu.Lock()
	if r.removeResidentLocked(closedConv, closedRec) {
		if r.escalations != nil {
			r.escalations.forgetRoot(id)
		}
		r.liveOwners.CompareAndDelete(id, closedConv)
		r.storeHydratedClosedLocked(closedRec, st)
		r.setClosedCommandsLocked(id, commands, len(commands) > 0)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return st, nil
}

// SetDashboardControlAccess toggles a hosted lead conversation's persisted
// ws/daemon.* dashboard-control opt-in without stopping a running process.
// Revocation takes effect immediately on server-side MCP dispatch; newly
// enabling takes effect after the next process start.
func (r *Runner) SetDashboardControlAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		return c.setDashboardControlAccess(enabled)
	})
}

// SetSettings changes the conversation's model or effort (nil leaves one
// unchanged, "" returns it to the harness default). The change applies at
// the next turn boundary: in-stream when the backend has a control for it,
// else by restarting the process on the same backend session.
func (r *Runner) SetSettings(id string, model, effort *string) (State, error) {
	if model != nil && *model != "" && !modelPattern.MatchString(*model) {
		return State{}, badRequest("model %q must match %s", *model, modelPattern.String())
	}
	if effort != nil && *effort != "" && !effortPattern.MatchString(*effort) {
		return State{}, badRequest("effort %q must be a lowercase word", *effort)
	}
	return r.companionChoiceAct(context.Background(), id, model != nil || effort != nil, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
		commit, err := c.prepareCompanionSettings(model, effort, save)
		if err != nil {
			return err
		}
		return commit()
	})
}

// SetConvHistoryAccess updates a lead conversation's persisted
// conv_history_access flag immediately without stopping a running process.
func (r *Runner) SetConvHistoryAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		return c.setConvHistoryAccess(enabled)
	})
}

// SetWhiteboardOnly updates a hosted lead session's sticky whiteboard_only flag
// immediately without stopping or restarting a running process.
func (r *Runner) SetWhiteboardOnly(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		_, err := c.setWhiteboardOnlyOp(enabled)
		return err
	})
}

// SetWhiteboardOnlyState implements wsdashboard.AgentWhiteboardHost.
func (r *Runner) SetWhiteboardOnlyState(id string, enabled bool) (int64, error) {
	var rev int64
	_, err := r.act(id, func(c *conv) error {
		var opErr error
		rev, opErr = c.setWhiteboardOnlyOp(enabled)
		return opErr
	})
	return rev, err
}

// SetUserMessagePreRouter implements wsdashboard.AgentPreRouterHost.
func (r *Runner) SetUserMessagePreRouter(id string, enabled bool) (int64, error) {
	var rev int64
	_, err := r.actDuringBoardRoute(id, func(c *conv) error {
		var opErr error
		rev, opErr = c.setUserMessagePreRouterOp(enabled)
		return opErr
	})
	return rev, err
}

// ConvHistoryAccess reports the live persisted conv_history_access flag for
// replyID from memory (zero disk I/O). Non-leads and unknown IDs return false.
func (r *Runner) ConvHistoryAccess(id string) bool {
	rec, ok := r.memoryRecordOf(id)
	return ok && rec.Lead && rec.ConvHistoryAccess
}

// ReviveLead unhides an archived lead or reopens a closed lead. Live leads are
// a no-op; child/worker sessions and unknown/pruned IDs return a clear error.
func (r *Runner) ReviveLead(id string) error {
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return err
	}
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	parked := r.parked[id]
	historical := closed && rec.historicalAssociation
	r.mu.Unlock()
	if !open && parked {
		if c = r.unpark(id); c != nil {
			open = true
		}
	}
	if !open && historical {
		if c = r.wakeHistorical(id); c != nil {
			open = true
		}
	}
	switch {
	case open:
		rRec := c.record()
		if err := r.retiredByMoveError(id, &rRec); err != nil {
			return err
		}
		if !rRec.Lead {
			return badRequest("revive applies to lead sessions only")
		}
		if c.state().Hidden {
			_, err := r.SetHidden(id, false)
			return err
		}
		return nil
	case closed:
		if err := r.retiredByMoveError(id, &rec); err != nil {
			return err
		}
		if !rec.Lead {
			return badRequest("revive applies to lead sessions only")
		}
		_, err := r.Reopen(id)
		return err
	default:
		if err := r.retiredByMoveError(id, nil); err != nil {
			return err
		}
		return errUnknown
	}
}

// A held Move source still takes input until recovery owns it. The
// destination fence is installed before publication and remains through
// rollback or commit, including the transition out of migrationHold.
func (r *Runner) migrationAdmissionError(id string) error {
	if r.provisionalMigrationDestination(id) || r.migrationRecoveryPending(id) {
		return conflict("session is unavailable during migration or recovery")
	}
	return nil
}

// open returns the open conversation id: errClosed for a closed one,
// errUnknown for one the runner never had.
func (r *Runner) open(id string) (*conv, error) {
	if err := r.migrationAdmissionError(id); err != nil {
		return nil, err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return nil, err
	}
	return r.openAdmitted(id)
}

// openAdmitted is open for an action that already passed archive admission.
func (r *Runner) openAdmitted(id string) (*conv, error) {
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	parked := r.parked[id]
	historical := closed && rec.historicalAssociation
	r.mu.Unlock()
	if !open && parked {
		// A parked child is open: rehydrate it from its record.
		if c := r.unpark(id); c != nil {
			return c, nil
		}
		r.mu.Lock()
		c, open = r.convs[id]
		rec, closed = r.closedRecordLocked(id)
		historical = closed && rec.historicalAssociation
		r.mu.Unlock()
	}
	if !open && historical {
		// A historical association is open: real work wakes it fresh.
		if c := r.wakeHistorical(id); c != nil {
			return c, nil
		}
		r.mu.Lock()
		c, open = r.convs[id]
		rec, closed = r.closedRecordLocked(id)
		r.mu.Unlock()
	}
	// Recheck after resolving the owner, including callers that bypass
	// archive promotion and arrivals during publication.
	switch {
	case open && c.silent != nil:
		return nil, errClosed
	case open:
		if err := r.migrationAdmissionError(id); err != nil {
			return nil, err
		}
		return c, nil
	case closed:
		return nil, endedError(rec)
	}
	return nil, errUnknown
}

// act runs fn in the conversation's loop and returns its state after.
func (r *Runner) act(id string, fn func(c *conv) error) (State, error) {
	return r.actWith(id, false, fn)
}

// actDuringBoardRoute runs fn in the loop while a board route pins it. Only
// immediate mode controls that must take effect during board work use this.
func (r *Runner) actDuringBoardRoute(id string, fn func(c *conv) error) (State, error) {
	return r.actWith(id, true, fn)
}

func (r *Runner) actWith(id string, duringBoard bool, fn func(c *conv) error) (State, error) {
	c, err := r.open(id)
	if err != nil {
		return State{}, err
	}
	if !c.do(func() {
		if c.closedMirror.Load() {
			err = endedError(c.record())
			return
		}
		if !duringBoard && c.boardRoute.Load() != nil {
			err = ErrConversationBusy
			return
		}
		err = fn(c)
	}) {
		if c.isParkedOut() {
			return r.actWith(id, duringBoard, fn)
		}
		return State{}, endedError(c.record())
	}
	err = awaitRotation(err)
	if err != nil {
		return State{}, err
	}
	return c.state(), nil
}

// SetExtChatAccess updates live, closed, or parked lead settings. Desired
// access is small mutable state (type 2); an identical update never persists.
func (r *Runner) SetExtChatAccess(id string, plugins []string) (State, error) {
	plugins, err := normalizeExtChatAccess(plugins)
	if err != nil {
		return State{}, err
	}
	rec, ok := r.recordOf(id)
	if !ok {
		return State{}, errUnknown
	}
	if !rec.Lead || rec.Parent != nil {
		return State{}, &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
	}
	r.mu.Lock()
	live := r.convs[id] != nil
	r.mu.Unlock()
	if live {
		return r.act(id, func(c *conv) error { return c.setExtChatAccess(plugins) })
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return closedState(rec), nil
	}
	// Serialize historical edits against reopen, without holding the runner's
	// global memory lock while persisting the changed record.
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return State{}, err
	}
	defer func() { unlock() }()
	r.mu.Lock()
	if r.convs[id] != nil {
		r.mu.Unlock()
		unlock()
		unlock = func() {}
		return r.act(id, func(c *conv) error { return c.setExtChatAccess(plugins) })
	}
	_, ok = r.closedIndex[id]
	r.mu.Unlock()
	if ok {
		rec, ok = r.loadClosedRecord(id)
	}
	if !ok {
		return State{}, errUnknown
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return closedState(rec), nil
	}
	rec.ExtChatAccess = slices.Clone(plugins)
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
		return State{}, err
	}
	r.mu.Lock()
	st := r.memoryClosedState(rec)
	st.ExtChatAccess = slices.Clone(plugins)
	st.ExtChatAccessEffective = slices.Clone(plugins)
	r.storeClosedLocked(rec, st)
	r.bumpClosedRevLocked(id)
	r.mu.Unlock()
	r.pruneClosedBase()
	unlock()
	unlock = func() {}
	r.notify(rec.ReplyID, rec.Root)
	return closedState(rec), nil
}

// ExtChatAccess reads only the runner's in-memory desired policy.
func (r *Runner) ExtChatAccess(id string) []string {
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil {
		return nil
	}
	return slices.Clone(rec.ExtChatAccess)
}

// Conversation statuses a State reports.
