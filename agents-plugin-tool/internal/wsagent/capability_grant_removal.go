package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// capability_grant_removal.go routes capability-grant *removal* notices
// (explicit revoke and every cascade drop) without ever waking, unparking or
// starting the grantee. Grant *added* notices keep the Deliver path in
// capability_grant.go unchanged.
//
// The delivery class is decided synchronously at the mutation, on the
// target's own loop when it is resident: a running turn (c.turn) takes the
// notice as a steered system notice through enqueueInputLocked, exactly as
// Deliver queued it before; any other state (idle, waiting, parked or
// closing) stages the notice text on the target's permissionSelection,
// keyed to the record's OpenGen, and it rides the next genuine turn as
// passive input. Staging is RAM-only and bounded; grants.History remains
// the persisted audit. Native/persisted narrowing commits before either
// delivery class runs, so permission state never waits on notice delivery.

// errGrantTargetGone reports that a removal target closed or vanished
// between snapshot and mutation; cascade treats it as a skip.
var errGrantTargetGone = errors.New("capability grant removal target is gone")

// grantRemovalNotice is one staged removal text on a permissionSelection.
// seq numbers it for exact passive acknowledgement; openGen scopes it to
// one open incarnation, so a close/reopen can never receive it.
type grantRemovalNotice struct {
	seq     uint64
	openGen uint64
	text    string
}

const (
	maxGrantRemovalNotices = maxGrantHistory
	maxGrantRemovalBytes   = maxGrantHistory * (1 << 10)
)

// grantRemovalBlockName frames staged removal notices in a turn's input.
const grantRemovalBlockName = "ws-grant"

// grantRemovalReport is one removal to report: its granter, the removed
// grant (already combined for an explicit revoke) and the change wording.
type grantRemovalReport struct {
	by     string
	grant  capabilityGrant
	change string
}

func removalReports(grants []capabilityGrant, reasons []string) []grantRemovalReport {
	reports := make([]grantRemovalReport, 0, len(grants))
	for i, g := range grants {
		reports = append(reports, grantRemovalReport{by: g.By, grant: g, change: "removed (" + reasons[i] + ")"})
	}
	return reports
}

// combinedRemovalGrant merges an explicit revoke's removed grants into the
// single notice the revoke has always sent.
func combinedRemovalGrant(removed []capabilityGrant) capabilityGrant {
	combined := removed[0]
	for _, g := range removed[1:] {
		combined.ID += ", " + g.ID
		combined.Paths = append(combined.Paths, g.Paths...)
		combined.Commands = append(combined.Commands, g.Commands...)
		if g.Authority.rank() > combined.Authority.rank() {
			combined.Authority = g.Authority
		}
	}
	return combined
}

// removalNativeState is the native-state wording for a removal at level.
// A resident target reports its loop's dirtyPermission exactly as the old
// notice path did; a parked target has no loop state, so a narrowing is
// reported pending on the per-turn-write-grants backends whose next launch
// applies it.
func (r *Runner) removalNativeState(rec Record, level PermissionLevel, c *conv, narrowed bool) string {
	native := grantNativeState(rec, capabilityGrant{}, level, "", r.lifecycle(rec.Backend))
	dirty := narrowed
	if c != nil {
		dirty = c.dirtyPermission
	}
	if dirty && r.lifecycle(rec.Backend).PerTurnWriteGrants {
		native = GrantNativePending
	}
	return native
}

// reportGrantRemovals logs and delivers removal notices synchronously.
// Resident callers run on the target loop, so the c.turn check and a steer
// enqueue are atomic against turn transitions: this function must not be
// called off-loop with a non-nil c. A nil c (parked target) always stages.
// A failed steer enqueue falls back to staging rather than waking later.
func (r *Runner) reportGrantRemovals(c *conv, rec Record, reports []grantRemovalReport, native string) {
	if len(reports) == 0 {
		return
	}
	texts := make([]string, 0, len(reports))
	for _, rep := range reports {
		r.logGrantNotice(rec.ReplyID, rep.by, rep.grant, rep.change, native)
		texts = append(texts, compactGrantRemovalNotice(rep.grant, rep.change, native))
	}
	if rec.Lead || rec.Parent == nil {
		return
	}
	if c == nil || !c.turn {
		r.stageGrantRemovalNotices(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec.OpenGen, texts)
		return
	}
	for i, rep := range reports {
		if err := c.enqueueGrantRemovalSteer(rep.by, texts[i]); err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: capability removal steer: %v\n", rec.ReplyID, err)
			r.stageGrantRemovalNotices(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec.OpenGen, texts[i:i+1])
		}
	}
}

// enqueueGrantRemovalSteer queues one system-notice steer on the running
// turn under the same locks Deliver's send path uses (wmu, then mu inside
// enqueueInputLocked, which also rechecks migration admission). The caller
// is the target loop, so the entry cannot outlive the turn it steers into:
// the loop cannot end the turn while this runs. It never re-enters the loop
// through Deliver/open/act.
func (c *conv) enqueueGrantRemovalSteer(by, text string) error {
	if err := c.r.migrationAdmissionError(c.id); err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	_, err := c.enqueueInputLocked(text, false, false, AgentAddress(by), true)
	return err
}

// stageGrantRemovalNotices appends bounded RAM notices to the target's
// permissionSelection under its current OpenGen. The oldest notices drop
// first when the bounds are exceeded; grants.History keeps the audit.
func (r *Runner) stageGrantRemovalNotices(id, dir string, openGen uint64, texts []string) {
	if len(texts) == 0 {
		return
	}
	slot := r.permissionSlot(id, dir)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	for _, text := range texts {
		slot.grantRemovalSeq++
		slot.grantRemovalNotices = append(slot.grantRemovalNotices, grantRemovalNotice{seq: slot.grantRemovalSeq, openGen: openGen, text: text})
	}
	total := 0
	for _, n := range slot.grantRemovalNotices {
		total += len(n.text)
	}
	for len(slot.grantRemovalNotices) > maxGrantRemovalNotices || total > maxGrantRemovalBytes {
		if len(slot.grantRemovalNotices) == 0 {
			break
		}
		total -= len(slot.grantRemovalNotices[0].text)
		slot.grantRemovalNotices[0] = grantRemovalNotice{}
		slot.grantRemovalNotices = slot.grantRemovalNotices[1:]
	}
	if len(slot.grantRemovalNotices) == 0 {
		slot.grantRemovalNotices = nil
	}
}

// releaseGrantRemovalNotices drops notices from generations that have
// successfully closed. Keep the current and newer generations because a
// close can race a staged notice for a later open incarnation. The present
// slot is deliberately looked up without creating one, and this is RAM-only.
func (r *Runner) releaseGrantRemovalNotices(id, dir string, openGen uint64) {
	slot := r.permissionSlotIfPresent(id, dir)
	if slot == nil {
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if len(slot.grantRemovalNotices) == 0 {
		return
	}
	kept := slot.grantRemovalNotices[:0]
	for _, n := range slot.grantRemovalNotices {
		if n.openGen >= openGen {
			kept = append(kept, n)
		}
	}
	clear(slot.grantRemovalNotices[len(kept):])
	if len(kept) == 0 {
		slot.grantRemovalNotices = nil
		return
	}
	slot.grantRemovalNotices = kept
}

func compactGrantRemovalNotice(g capabilityGrant, change, native string) string {
	text := grantNoticeText(g, change, native)
	if len(text) <= maxGrantRemovalBytes {
		return text
	}
	// Keep the removal reason and grant identity when arbitrary note/reach
	// detail would exceed the bounded passive hand-off.
	return fmt.Sprintf("Capability grant %s: %s. Native: %s.", g.ID, change, native)
}

// renderGrantRemovalNotices returns the framed staged notices for openGen
// (dropping stale-generation ones) and their exact-ack takes. Held seqs are
// already riding an unaccepted steer reservation and stay out.
func (r *Runner) renderGrantRemovalNotices(c *conv, id, dir string, openGen uint64) (string, []passiveTake) {
	slot := r.permissionSlotIfPresent(id, dir)
	if slot == nil {
		return "", nil
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if len(slot.grantRemovalNotices) == 0 {
		return "", nil
	}
	kept := slot.grantRemovalNotices[:0]
	var b strings.Builder
	var takes []passiveTake
	for _, n := range slot.grantRemovalNotices {
		if n.openGen != openGen {
			continue // stale close/reopen: never delivered
		}
		kept = append(kept, n)
		if c.grantNoticeHeld(slot, n.seq) {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("<" + grantRemovalBlockName + ">\n")
		}
		b.WriteString(strings.ReplaceAll(n.text, "</"+grantRemovalBlockName, "<\\/"+grantRemovalBlockName) + "\n")
		takes = append(takes, passiveTake{grantSlot: slot, grantSeq: n.seq})
	}
	clear(slot.grantRemovalNotices[len(kept):])
	slot.grantRemovalNotices = kept
	if b.Len() == 0 {
		return "", nil
	}
	b.WriteString("</" + grantRemovalBlockName + ">")
	return b.String(), takes
}

// ackGrantRemoval drops one exact staged notice accepted by a send.
func (slot *permissionSelection) ackGrantRemoval(seq uint64) {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	for i, n := range slot.grantRemovalNotices {
		if n.seq == seq {
			slot.grantRemovalNotices[i] = grantRemovalNotice{}
			copy(slot.grantRemovalNotices[i:], slot.grantRemovalNotices[i+1:])
			clear(slot.grantRemovalNotices[len(slot.grantRemovalNotices)-1:])
			slot.grantRemovalNotices = slot.grantRemovalNotices[:len(slot.grantRemovalNotices)-1]
			if len(slot.grantRemovalNotices) == 0 {
				slot.grantRemovalNotices = nil
			}
			return
		}
	}
}

func (c *conv) grantNoticeHeld(slot *permissionSelection, seq uint64) bool {
	check := func(takes []passiveTake) bool {
		for _, take := range takes {
			if take.grantSlot == slot && take.grantSeq == seq {
				return true
			}
		}
		return false
	}
	if check(c.passiveTook) {
		return true
	}
	for _, steer := range c.steered {
		if steer.passive != nil && check(steer.passive.takes) {
			return true
		}
	}
	for _, steer := range c.rec.DurableSteers {
		if steer.passive != nil && check(steer.passive.takes) {
			return true
		}
	}
	return false
}

// notePassiveGrantNarrowed marks a parked or historical narrowing so the next
// launch rearms as a native narrowing (rearmGrantLaunch), mirroring recovery.
func (r *Runner) notePassiveGrantNarrowed(id, dir string, level, current PermissionLevel) {
	if level.rank() >= current.rank() || current.rank() == 0 {
		return
	}
	slot := r.permissionSlot(id, dir)
	slot.mu.Lock()
	slot.grantRecoveryNarrowed = true
	slot.mu.Unlock()
}

// grantRemovalSnapshot classifies a removal target under r.mu only; the
// caller acts without r.mu held. A resident loop, a parked or historical record
// with its incarnation generation, an in-flight wake to wait for, or gone.
type grantRemovalSnapshot struct {
	c          *conv
	rec        Record
	gen        uint64
	openGen    uint64
	historical bool
	wait       <-chan struct{}
	gone       bool
}

func (r *Runner) grantRemovalSnapshot(id string) grantRemovalSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.convs[id]; c != nil {
		return grantRemovalSnapshot{c: c}
	}
	if ch := r.unparking[id]; ch != nil {
		return grantRemovalSnapshot{wait: ch}
	}
	rec, ok := r.closedRecordLocked(id)
	if !ok || rec.ClosedAt != "" || rec.handedOff() {
		return grantRemovalSnapshot{gone: true}
	}
	if r.parked[id] {
		return grantRemovalSnapshot{rec: rec, gen: r.convGen[id], openGen: rec.OpenGen}
	}
	if !r.historicalLocked(id) || rec.retiredHistory || retainedPiBackend(rec.Backend) {
		return grantRemovalSnapshot{gone: true}
	}
	return grantRemovalSnapshot{rec: rec, gen: r.convGen[id], openGen: rec.OpenGen, historical: true}
}

func (r *Runner) stillPassiveGrantTarget(id string, snap grantRemovalSnapshot) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.convGen[id] != snap.gen || r.convs[id] != nil || r.unparking[id] != nil {
		return false
	}
	rec, ok := r.closedRecordLocked(id)
	if !ok || rec.OpenGen != snap.openGen || !sameGrantParent(rec.Parent, snap.rec.Parent) || rec.ClosedAt != "" || rec.handedOff() {
		return false
	}
	if snap.historical {
		return !r.parked[id] && r.historicalLocked(id) && !rec.retiredHistory && !retainedPiBackend(rec.Backend)
	}
	return r.parked[id]
}

func sameGrantParent(a, b *ParentRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && a.ReplyID == b.ReplyID
}

// runGrantRemoval runs a removal mutation against a resident loop or a
// parked or historical record, never waking the target. The resident branch
// runs onResident on the loop (which acquires admission itself, as before); a
// loop that parked out mid-flight reclassifies. The passive branch takes the
// target admission lock, then ancestor read locks via holdGrantAdmission, and
// rechecks the generation and wake race under grantRendezvous before mutating
// and staging. No r.mu is held
// across I/O or callbacks on either branch.
func (r *Runner) runGrantRemoval(id string, caller AgentCaller, onResident func(c *conv) error, onPassive func(rec Record) error) error {
	var lastFailed *conv
	for {
		if r.quit != nil {
			select {
			case <-r.quit:
				return errGrantTargetGone
			default:
			}
		}
		snap := r.grantRemovalSnapshot(id)
		switch {
		case snap.gone:
			return errGrantTargetGone
		case snap.wait != nil:
			<-snap.wait
			continue
		case snap.c != nil:
			if snap.c == lastFailed {
				// The same loop refused do() twice without parking out
				// (closed or silent): it will never run the mutation.
				return errGrantTargetGone
			}
			var err error
			if snap.c.do(func() { err = onResident(snap.c) }) {
				return err
			}
			lastFailed = snap.c
			continue
		default:
			release := r.holdGrantAdmission(snap.rec, caller)
			slot := r.permissionSlot(snap.rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, snap.rec.ReplyID))
			slot.grantRendezvous.Lock()
			if !r.stillPassiveGrantTarget(id, snap) {
				slot.grantRendezvous.Unlock()
				release()
				continue
			}
			err := onPassive(snap.rec)
			slot.grantRendezvous.Unlock()
			release()
			return err
		}
	}
}

// computeCascadeGrantRemoval drops every grant grantReason rejects and
// persists the narrowing. The caller holds target admission then ancestor
// locks. Shared by the resident loop and parked paths.
func (r *Runner) computeCascadeGrantRemoval(rec Record, dir string) (removed []capabilityGrant, reasons []string, level, current PermissionLevel, err error) {
	grants := r.grantsOf(rec.ReplyID, dir)
	current, _, err = r.residentPermissionSelection(rec.ReplyID, dir)
	keep := grants.Active[:0]
	for _, g := range grants.Active {
		if reason := r.grantReason(rec, g); reason != "" {
			removed, reasons = append(removed, g), append(reasons, reason)
			grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: reason, Summary: grantSummary(g)})
		} else {
			keep = append(keep, g)
		}
	}
	grants.Active = keep
	level = grants.appliedLevel()
	if level.rank() == 0 || level.rank() > current.rank() {
		level = current
	}
	if err == nil && len(removed) > 0 {
		err = r.writePermissionGrants(rec.ReplyID, dir, level, grants)
	}
	return removed, reasons, level, current, err
}

// computeRevokeGrants validates and persists an explicit revoke under
// target admission. Shared by the resident loop and parked paths; caller
// access constraints (caller ceiling, explicit target selection, granter
// or its strict ancestor may revoke) are unchanged.
func (r *Runner) computeRevokeGrants(caller AgentCaller, req AgentRevokeRequest, rec Record, dir string) ([]capabilityGrant, PermissionLevel, PermissionLevel, error) {
	const tool = "agent.revoke"
	ceiling, err := r.grantCeiling(caller.Parent)
	if err != nil || ceiling.rank() < PermissionWorkdirWrite.rank() {
		return nil, "", "", grantForbidden(tool, "caller must currently be workdir-write or full")
	}
	current, explicit, err := r.residentPermissionSelection(rec.ReplyID, dir)
	if err != nil || !explicit {
		return nil, "", "", grantForbidden(tool, "target must have an explicit permission selection")
	}
	grants := r.grantsOf(rec.ReplyID, dir)
	var removed []capabilityGrant
	var keep []capabilityGrant
	for _, g := range grants.Active {
		if !req.All && g.ID != req.GrantID {
			keep = append(keep, g)
			continue
		}
		allowed := g.By == caller.Parent.ReplyID
		if !allowed {
			granter, ok := r.memoryRecordOf(g.By)
			allowed = ok && r.grantAncestor(caller.Parent, granter)
		}
		if !allowed {
			return nil, "", "", grantForbidden(tool, "only the original granter or a strict ancestor of the granter may revoke")
		}
		removed = append(removed, g)
	}
	if len(removed) == 0 {
		return nil, "", "", &requestError{status: http.StatusNotFound, msg: tool + ": no matching active grant"}
	}
	grants.Active = keep
	at := r.opts.Now().UTC().Format(time.RFC3339Nano)
	narrowed := false
	for _, g := range removed {
		grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: caller.Parent.ReplyID, At: at, Reason: GrantReasonExplicit, Summary: grantSummary(g)})
		narrowed = narrowed || g.Applied && g.Authority != ""
	}
	level := current
	if narrowed {
		level = grants.appliedLevel()
		if level.rank() == 0 || level.rank() > current.rank() {
			level = current
		}
	}
	if err := r.writePermissionGrants(rec.ReplyID, dir, level, grants); err != nil {
		return nil, "", "", err
	}
	return removed, level, current, nil
}
