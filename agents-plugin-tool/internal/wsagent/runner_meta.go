package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

var (
	_ wsdashboard.AgentPrivateIdentityHost = (*Runner)(nil)
	_ wsdashboard.AgentMetadataHost        = (*Runner)(nil)
	_ wsdashboard.AgentMetaHost            = (*Runner)(nil)
	_ wsdashboard.AgentRecordValidatorHost = (*Runner)(nil)
	_ wsdashboard.AgentWhiteboardHost      = (*Runner)(nil)
	_ wsdashboard.AgentPreRouterHost       = (*Runner)(nil)
	_ wsdashboard.SupportMetaHost          = (*Support)(nil)
)

// ValidateLegacyRecord delegates to ValidateLegacyRecord so StartDaemon can
// discover the legacy agent.json validator from opts.Agents automatically.
func (*Runner) ValidateLegacyRecord(rel, replyID string, raw []byte) error {
	return ValidateLegacyRecord(rel, replyID, raw)
}

// SetMeta binds the daemon's shared SQLite metadata store and startup snapshot
// before Start. Once bound, conversation records, permissions, hiring marks,
// durable agent records, and retired Pi purges persist exclusively through
// SQLite without writing legacy session sidecars. The daemon owns closing store.
func (r *Runner) SetMeta(store *wsmeta.Store, snap *wsmeta.Snapshot) {
	if r == nil || store == nil || snap == nil || r.started.Load() {
		return
	}
	r.bindWerkEfforts(store, snap)
	r.bindPiEfforts(store)
	r.meta = store
	r.metaSnap = snap
	r.durableRecords = store
	r.piPurgeMu.Lock()
	r.piPurgeStore = store
	r.piPurgeMu.Unlock()

	r.recordBaseMu.Lock()
	r.recordBase = make(map[string][]byte, len(snap.Records))
	for id, ar := range snap.Records {
		r.recordBase[id] = bytes.Clone(ar.JSON)
	}
	r.recordBaseMu.Unlock()

	for id, p := range snap.Permissions {
		slot := &permissionSelection{loaded: true, explicit: true}
		if p.State == "valid" {
			level := PermissionLevel(p.Level)
			if level.rank() == 0 {
				slot.err = fmt.Errorf("invalid permission_level for %s", id)
			} else {
				slot.level = level
				slot.delegated = p.Delegated
				slot.delegatedSet = p.DelegatedSet
				slot.rawBody = bytes.Clone(p.Body)
				var members map[string]json.RawMessage
				_ = json.Unmarshal(p.Body, &members)
				slot.strategy, slot.strategySet = parseApprovalStrategy(members)
				slot.grants, slot.err = parseCapabilityGrants(p.Body)
			}
		} else {
			msg := strings.TrimSpace(p.Error)
			if msg == "" {
				msg = fmt.Sprintf("invalid permission selection for %s", id)
			}
			slot.err = errors.New(msg)
		}
		slot.reconcileStoredLevel()
		r.perms.Store(id, slot)
	}

	r.hiredByReqMu.Lock()
	r.hiredByReq = make(map[string]string)
	for id, h := range snap.Hiring {
		if h.Hired && h.RequestID != "" {
			r.hiredByReq[h.RequestID] = id
		}
	}
	r.hiredByReqMu.Unlock()
}

func (r *Runner) persistSQLiteRecord(dir string, rec Record) error {
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = recordSchemaVersion
	}
	// Baselines are immutable: every writer replaces or deletes its slice.
	// Borrow only the current baseline, do the proof outside the lock, then
	// recheck identity before skipping. A rebase/delete forces the normal
	// marshal/diff path below, which always reads the current baseline.
	r.recordBaseMu.Lock()
	baseline := r.recordBase[rec.ReplyID]
	r.recordBaseMu.Unlock()
	if recordMatchesPlainJSON(rec, baseline) && r.recordBaseUnchanged(rec.ReplyID, baseline) {
		return nil
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	r.recordBaseMu.Lock()
	defer r.recordBaseMu.Unlock()
	if r.recordBase == nil {
		r.recordBase = map[string][]byte{}
	}
	ctx := context.Background()
	if prev, have := r.recordBase[rec.ReplyID]; have && len(prev) > 0 {
		patch, err := wsmeta.DiffJSONObjects(prev, raw)
		if err != nil {
			return err
		}
		if len(patch) == 0 {
			return nil
		}
		err = r.meta.PatchRecord(ctx, rec.ReplyID, patch)
		if errors.Is(err, wsmeta.ErrNoRecord) {
			err = r.meta.PutRecord(ctx, rec.ReplyID, "", raw)
		}
		if err != nil {
			return err
		}
	} else {
		if err := r.meta.PutRecord(ctx, rec.ReplyID, "", raw); err != nil {
			return err
		}
	}
	r.recordBase[rec.ReplyID] = bytes.Clone(raw)
	if observe := recordWritten.Load(); observe != nil {
		(*observe)(dir, rec)
	}
	return nil
}

// recordBaseUnchanged rejects replacements as well as deletion/recreation.
// Holding baseline keeps its allocation alive, so pointer equality cannot ABA
// through allocation reuse. No secondary per-session proof state is retained.
func (r *Runner) recordBaseUnchanged(id string, baseline []byte) bool {
	r.recordBaseMu.Lock()
	defer r.recordBaseMu.Unlock()
	current, have := r.recordBase[id]
	return have && len(baseline) > 0 && len(current) == len(baseline) &&
		&current[0] == &baseline[0] && bytes.Equal(current, baseline)
}

func (r *Runner) persistSQLiteHolderSeq(id, holderID string, seq uint64) error {
	if err := r.meta.SetHolderCursor(context.Background(), id, holderID, seq); err != nil {
		return err
	}
	r.recordBaseMu.Lock()
	if prev, ok := r.recordBase[id]; ok && len(prev) > 0 {
		var members map[string]json.RawMessage
		if err := json.Unmarshal(prev, &members); err == nil && members != nil {
			if seq == 0 {
				delete(members, "holder_seq")
			} else if rawSeq, err := json.Marshal(seq); err == nil {
				members["holder_seq"] = rawSeq
			}
			if updated, err := json.Marshal(members); err == nil {
				r.recordBase[id] = updated
			}
		}
	}
	r.recordBaseMu.Unlock()
	return nil
}

func (r *Runner) deleteMetaSession(id string) {
	if r.meta == nil || id == "" {
		return
	}
	r.recordBaseMu.Lock()
	delete(r.recordBase, id)
	r.recordBaseMu.Unlock()
	r.perms.Delete(id)
	r.hiredByReqMu.Lock()
	for reqID, rid := range r.hiredByReq {
		if rid == id {
			delete(r.hiredByReq, reqID)
		}
	}
	r.hiredByReqMu.Unlock()
	if err := r.meta.DeleteSession(context.Background(), id); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: delete session metadata: %v\n", id, err)
	}
}

func (r *Runner) markHired(replyID, requestID, label string) error {
	if r.meta == nil {
		return wsdashboard.MarkHired(r.opts.Dir, replyID, requestID, label)
	}
	cleanLabel := strings.TrimSpace(label)
	if err := r.meta.MarkHired(context.Background(), replyID, requestID, cleanLabel); err != nil {
		return err
	}
	r.hiredByReqMu.Lock()
	if r.hiredByReq == nil {
		r.hiredByReq = map[string]string{}
	}
	r.hiredByReq[requestID] = replyID
	r.hiredByReqMu.Unlock()
	if r.opts.OnHired != nil {
		r.opts.OnHired(replyID, requestID, cleanLabel)
	}
	return nil
}

// RecordByReplyID returns replyID's in-memory conversation record (open or
// closed) without touching agent.json on disk.
func (r *Runner) RecordByReplyID(replyID string) (Record, bool) {
	if r == nil || replyID == "" {
		return Record{}, false
	}
	return r.recordOf(replyID)
}

var _ wsdashboard.AgentClosedAtHost = (*Runner)(nil)

// AgentClosedAt follows memoryRecordOf: live conversation, closed cache, then
// closedIndex summary. It reads only closure without constructing metadata.
// Release r.mu before taking c.mu, as record() does.
func (r *Runner) AgentClosedAt(replyID string) (string, bool) {
	r.mu.Lock()
	c := r.convs[replyID]
	if c != nil {
		r.mu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.rec.ClosedAt, true
	}
	if rec, ok := r.closed[replyID]; ok {
		closedAt := rec.ClosedAt
		r.mu.Unlock()
		return closedAt, true
	}
	summary, ok := r.closedIndex[replyID]
	r.mu.Unlock()
	return summary.state.ClosedAt, ok
}

// HasActiveChildPlaybook reports whether parent currently has an open,
// resident direct child conversation with the exact Playbook stem whose
// live state corresponds to AgentRunning, AgentStarting, or AgentBackground.
// It reads only live r.convs and childrenIndex (never closed/cold/parked
// records or any storage path) and releases r.mu before taking c.mu.
func (r *Runner) HasActiveChildPlaybook(parent ParentRef, playbook string) bool {
	if r == nil || parent.ReplyID == "" || playbook == "" {
		return false
	}
	r.mu.Lock()
	r.ensureChildrenIndexLocked()
	ids := r.childrenIndex[parent]
	if len(ids) == 0 {
		r.mu.Unlock()
		return false
	}
	var live []*conv
	for id := range ids {
		if c := r.convs[id]; c != nil {
			live = append(live, c)
		}
	}
	r.mu.Unlock()
	for _, c := range live {
		if c.isActiveChildPlaybook(parent, playbook) {
			return true
		}
	}
	return false
}

func (c *conv) isActiveChildPlaybook(parent ParentRef, playbook string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.parkedOut || c.rec.ClosedAt != "" || c.rec.handedOff() {
		return false
	}
	if c.rec.Parent == nil || *c.rec.Parent != parent || c.rec.Playbook != playbook {
		return false
	}
	if c.turn || c.cmpActive || c.bgTasks > 0 {
		return true
	}
	if c.proc != nil {
		return false
	}
	held := c.held + len(c.rec.Mail) + len(c.rec.Queued) + len(c.rec.Reports)
	return held > 0 && c.lastErr == "" && c.unrequestedCmdWarn == ""
}

// AgentRecord implements wsdashboard.AgentMetadataHost using the runner's
// in-memory conversation records.
func (r *Runner) AgentRecord(replyID string) (wsdashboard.AgentRecordSnapshot, bool) {
	rec, ok := r.memoryRecordOf(replyID)
	if !ok {
		return wsdashboard.AgentRecordSnapshot{}, false
	}
	snap := wsdashboard.AgentRecordSnapshot{
		ReplyID:              rec.ReplyID,
		Label:                rec.Label,
		WSKey:                rec.WSKey,
		Profile:              rec.Profile,
		Playbook:             rec.Playbook,
		Provider:             rec.Provider,
		Role:                 rec.Role,
		Backend:              rec.Backend,
		Root:                 rec.Root,
		Model:                rec.Model,
		Effort:               rec.Effort,
		Lead:                 rec.Lead,
		CompanionRole:        rec.CompanionRole,
		MiniOwnerReplyID:     rec.MiniOwnerReplyID,
		WhiteboardOnly:       rec.Lead && rec.CompanionRole == "" && rec.WhiteboardOnly,
		UserMessagePreRouter: r.userMessagePreRouterCapable(rec) && rec.UserMessagePreRouter,
		ExtChatAccess:        slices.Clone(rec.ExtChatAccess),
		ConvHistoryAccess:    rec.ConvHistoryAccess,
		InjectedPromptBytes:  rec.InjectedPromptBytes,
		ClosedAt:             rec.ClosedAt,
		HandedOffAt:          rec.HandedOffAt,
		HolderID:             rec.HolderID,
		HostPID:              rec.HostPID,
		Tier:                 rec.Tier,
		TierBundle:           rec.TierBundle,
		TierBundleTier:       rec.bundleTier(),
	}
	snap.Cwd, snap.ActiveMs, snap.ActivityStartedAt = rec.Cwd, rec.ActiveMs, rec.ActivityStartedAt
	snap.CreatedAt, _ = time.Parse(time.RFC3339Nano, rec.CreatedAt)
	snap.LastActiveAt, _ = time.Parse(time.RFC3339Nano, rec.LastActiveAt)
	snap.UnreadMail = len(rec.Mail)
	// Read only the small resident lifecycle fields. General state projection
	// includes permission/resume helpers that this passive endpoint does not need.
	r.mu.Lock()
	c := r.convs[replyID]
	residentLevel := r.closedRows[replyID].PermissionLevel
	if summary, ok := r.closedIndex[replyID]; ok && residentLevel == "" {
		residentLevel = summary.state.PermissionLevel
	}
	r.mu.Unlock()
	if c != nil {
		c.mu.Lock()
		// State.PermissionLevel for a resident worker is its launch level.
		residentLevel = c.workerPermissionLevel
		snap.Status = StatusIdle
		if c.turn {
			snap.Status = StatusRunning
		} else if c.lastErr != "" {
			snap.Status = TurnFailed
		}
		// A waiting session owning observed live exec jobs stays alive even
		// without a turn process (never the pre-bind sentinel).
		snap.Alive = (c.proc != nil || r.observedExecLive(replyID) > 0) && !c.closed
		snap.Holding = c.holding && !c.closed
		c.mu.Unlock()
	} else {
		if rec.LastTurn != nil {
			snap.Status = rec.LastTurn.Result.Status
		}
		// A parked child can own a surviving job until BindExecJobs
		// rehydrates it; the closed and handed-off overrides below win.
		snap.Alive = r.observedExecLive(replyID) > 0
	}
	snap.Authority = r.projectedAuthority(rec, residentLevel)
	if rec.ClosedAt != "" {
		snap.Status, snap.Alive, snap.Holding = StatusClosed, false, false
		snap.ActivityStartedAt = 0
	} else if rec.handedOff() {
		snap.Status, snap.Alive, snap.Holding = StatusHandedOff, false, false
		snap.ActivityStartedAt = 0
	}
	if rec.ResolvedDefinition != nil {
		if raw, err := json.Marshal(rec.ResolvedDefinition); err == nil {
			snap.ResolvedDefinition = raw
		}
	}
	if rec.Parent != nil {
		snap.Parent = &wsdashboard.AgentRecordParent{
			Kind:    rec.Parent.Kind,
			ReplyID: rec.Parent.ReplyID,
		}
	}
	return snap, true
}

// AgentPrivateIDs freezes RAM-owned native identities without hydrating
// cold records. Copy conversation pointers under r.mu, then take their locks in
// the same order as memoryRecordOf; never hold r.mu while calling c.record.
func (r *Runner) AgentPrivateIDs() []string {
	r.mu.Lock()
	ids := make([]string, 0, 2*(len(r.convs)+len(r.closed))+len(r.closedIndex))
	conversations := make([]*conv, 0, len(r.convs))
	for id, c := range r.convs {
		ids = append(ids, id)
		conversations = append(conversations, c)
	}
	for id, rec := range r.closed {
		ids = append(ids, id, rec.SessionID)
	}
	for id, summary := range r.closedIndex {
		ids = append(ids, id, summary.privacySessionID)
	}
	r.mu.Unlock()
	for _, c := range conversations {
		c.mu.Lock()
		ids = append(ids, c.rec.SessionID)
		c.mu.Unlock()
	}
	return ids
}
