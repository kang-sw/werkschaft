package holderhub

import (
	"context"
	"fmt"
	"sync"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// cutoverChildAcked classifies one inventory child. acked is true only for
// an exited child whose exit the original consumer already acknowledged;
// known is false for empty or unknown lifecycle states, which are never
// eligible for retirement.
func cutoverChildAcked(st core.Status) (acked, known bool) {
	switch st.State {
	case "exited":
		return st.Acked, true
	case "pending", "running", "cleanup_pending", "reserved":
		return false, true
	default:
		return false, false
	}
}

func stopCutoverHolder(ctx context.Context, cacheDir, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner) error {
	record := entry.Record
	client, err := attachCutoverHolder(ctx, record)
	if err != nil {
		return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
	}
	defer func() {
		if client != nil {
			_ = client.Close()
		}
	}()

	// Any dropped or lost event count on our intervening connection voids
	// the orphan-stop evidence; the holder is still preserved untouched.
	// The same handler watches for a foreign consumer displacing one of
	// this connection's dead-owner orphan-only claims (a detached event
	// for a guarded child); AttachmentEpoch alone cannot prove this,
	// because it survives detach.
	var degradedMu sync.Mutex
	degraded := false
	guarded := make(map[string]bool)
	displaced := false
	eventHandler := func(ev core.Event) {
		if ev.Dropped != 0 || ev.LostBefore != 0 {
			degradedMu.Lock()
			degraded = true
			degradedMu.Unlock()
		}
		if ev.Op == "detached" {
			degradedMu.Lock()
			if guarded[ev.ChildID] {
				displaced = true
			}
			degradedMu.Unlock()
		}
	}
	client.SetEventHandler(eventHandler)
	isDegraded := func() bool {
		degradedMu.Lock()
		defer degradedMu.Unlock()
		return degraded
	}
	guardChild := func(id string) {
		degradedMu.Lock()
		guarded[id] = true
		degradedMu.Unlock()
	}
	isDisplaced := func() bool {
		degradedMu.Lock()
		defer degradedMu.Unlock()
		return displaced
	}

	children, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
	}
	tracked := make(map[string]bool)
	var running []string
	var unackedExited []core.Status
	firstUnacked := ""
	var ordinaryRefusal error
	for _, st := range children {
		acked, known := cutoverChildAcked(st)
		if !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
		}
		if st.State == "exited" && !st.Acked {
			if firstUnacked == "" {
				firstUnacked = st.ChildID
			}
			unackedExited = append(unackedExited, st)
			continue
		}
		if st.State == "running" {
			tracked[st.ChildID] = true
			running = append(running, st.ChildID)
		} else if !acked {
			if ordinaryRefusal == nil {
				ordinaryRefusal = fmt.Errorf("holder %s child %s is %s; refusing cutover stop until the original owner settles it", entry.Name, st.ChildID, st.State)
			}
		}
	}
	if firstUnacked != "" {
		// A pre-existing unacked exit refuses the ordinary path intact: no
		// orphan stop of siblings, because the new exits could push
		// terminal retention past its bound and evict the unacked result
		// the original owner has not settled. The dead-owner exception
		// below is the only way past this refusal, and only under its
		// full proof.
		if owner == nil || record.BinaryHash != owner.proof.ContentHash {
			return fmt.Errorf("holder %s child %s has a pre-existing unacked exit; refusing cutover stop until the original owner settles it", entry.Name, firstUnacked)
		}
		if ordinaryRefusal != nil {
			return ordinaryRefusal
		}
		if len(running) == 0 {
			return stopCutoverHolderForDeadOwner(ctx, client, dir, kind, entry, owner, children, unackedExited, isDegraded, guardChild, isDisplaced)
		}
		// Mixed dead-owner inventory: a pre-existing unacked exit plus
		// running siblings. The retention-preservation rationale above
		// protects the original owner's chance to settle, but the owner
		// is OS-proven dead under a hash-matched proof, so no Ack can
		// ever arrive. Orphan-stop each running sibling that is
		// provably detached (AttachOrphan success); a foreign-held
		// sibling refuses outright. A stop that fails or stalls falls
		// through to the verified-termination fallback, which re-proves
		// detachment for every unacked child before any signal.
		for _, id := range running {
			fence, err := attachOrphanCutoverHolder(ctx, client, id, 0)
			if err != nil {
				return fmt.Errorf("holder %s child %s is attached to another consumer; refusing dead-owner cutover stop", entry.Name, id)
			}
			if err := stopCutoverChild(ctx, client, id, fence.AttachmentEpoch); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
		}
		// Release the orphan-stop attachments on a fresh connection so
		// the claims below are first claims on this connection (a
		// second AttachOrphan for the same child on one connection
		// would self-displace) and their events stay watched.
		_ = client.Close()
		client, err = attachCutoverHolder(ctx, record)
		if err != nil {
			return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
		}
		client.SetEventHandler(eventHandler)
		current, err := collectCutoverInventory(ctx, client)
		if err != nil {
			return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
		}
		allExited := true
		var nowUnacked []core.Status
		for _, st := range current {
			acked, known := cutoverChildAcked(st)
			if !known {
				return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
			}
			if !acked && st.State == "exited" {
				nowUnacked = append(nowUnacked, st)
			}
			if st.State != "exited" {
				allExited = false
				if !acked && st.State != "running" {
					return fmt.Errorf("holder %s child %s is %s; refusing dead-owner cutover stop until the original owner settles it", entry.Name, st.ChildID, st.State)
				}
			}
		}
		if allExited {
			return stopCutoverHolderForDeadOwner(ctx, client, dir, kind, entry, owner, current, nowUnacked, isDegraded, guardChild, isDisplaced)
		}
		return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
	}
	if ordinaryRefusal != nil {
		return ordinaryRefusal
	}
	if len(tracked) == 0 {
		return shutdownCutoverHolder(ctx, client, dir, kind, entry)
	}

	// Non-retiring orphan stop, only where safe: AttachOrphan succeeds only
	// while no connection holds the child, so a refusal (owned, unsupported,
	// or ordering uncertain) never displaces the current consumer. The
	// holder stays alive either way and the exit stays in its RAM.
	stoppedOrphan := false
	for _, id := range running {
		fence, err := attachOrphanCutoverHolder(ctx, client, id, 0)
		if err != nil {
			continue
		}
		stoppedOrphan = true
		if err := stopCutoverChild(ctx, client, id, fence.AttachmentEpoch); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if owner != nil && record.BinaryHash == owner.proof.ContentHash {
				// Graceful orphan stop failed after detachment was
				// proven: the verified-termination fallback re-proves
				// detachment and owner death before any signal.
				// Reconnect first, mirroring the mixed dead-owner path
				// above: this connection still holds the child from the
				// AttachOrphan claim, so the fallback's fresh claim on
				// the same connection would replace its own attachment
				// and self-deliver a detached event for the old epoch,
				// tripping isDisplaced and refusing an otherwise fully
				// proven fallback. Closing releases the claim so the
				// fallback claims are first claims on the fresh
				// connection; installing the same event handler keeps
				// the shared degraded/displaced evidence, so a genuine
				// foreign displacement still refuses.
				_ = client.Close()
				fresh, err := attachCutoverHolder(ctx, record)
				if err != nil {
					return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
				}
				client = fresh
				client.SetEventHandler(eventHandler)
				return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
			}
			return fmt.Errorf("holder %s child %s orphan stop failed: %w", entry.Name, id, err)
		}
	}
	if stoppedOrphan {
		// Release our attachment so the original consumer can reclaim and
		// Ack through its normal durable path, then poll on a fresh client.
		_ = client.Close()
		client, err = attachCutoverHolder(ctx, record)
		if err != nil {
			return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
		}
		client.SetEventHandler(eventHandler)
		if isDegraded() {
			return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
		}
	}

	// Bounded wait for the original consumer's own Ack. This starter never
	// calls Ack, and Shutdown is permitted only after every tracked child
	// is observed exited-and-acked. Listed holders poll only the pending
	// tracked children by Status (with one complete final inventory
	// revalidation before retirement); tenant-capable Core holders, whose
	// children Status cannot address from the root client, poll complete
	// inventories. Either way polls back off exponentially, and timeout
	// diagnostics report a count and one ID, never every ID.
	wait := time.NewTimer(cutoverStopAckWait)
	defer wait.Stop()
	pollInterval := cutoverStopPollInterval
	ackedObserved := make(map[string]bool)
	pending := make(map[string]bool, len(tracked))
	for id := range tracked {
		pending[id] = true
	}
	for {
		waitCount := 0
		waitFirst := ""
		if tenantCapable(client) {
			current, err := collectCutoverInventory(ctx, client)
			if err != nil {
				return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
			}
			present := make(map[string]bool)
			unackedCount := 0
			for _, st := range current {
				acked, known := cutoverChildAcked(st)
				if !known {
					return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
				}
				present[st.ChildID] = acked
				if acked {
					ackedObserved[st.ChildID] = true
				}
				if !acked {
					tracked[st.ChildID] = true
					if unackedCount == 0 {
						waitFirst = st.ChildID
					}
					unackedCount++
				}
			}
			for id := range tracked {
				if _, ok := present[id]; !ok && !ackedObserved[id] {
					return fmt.Errorf("holder %s child %s disappeared before original-consumer Ack", entry.Name, id)
				}
			}
			if unackedCount == 0 {
				return shutdownCutoverHolder(ctx, client, dir, kind, entry)
			}
			waitCount = unackedCount
		} else {
			for _, id := range running {
				if !pending[id] {
					continue
				}
				st, err := statusCutoverChild(ctx, client, id)
				if err != nil {
					return fmt.Errorf("holder %s child %s status: %w", entry.Name, id, err)
				}
				acked, known := cutoverChildAcked(st)
				if !known {
					return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
				}
				if acked {
					ackedObserved[st.ChildID] = true
					delete(pending, id)
				}
			}
			if len(pending) == 0 {
				// Complete final revalidation: any child not observed
				// exited-and-acked (including one that appeared or
				// exited during the stop) refuses retirement intact.
				finalChildren, err := collectCutoverInventory(ctx, client)
				if err != nil {
					return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
				}
				unackedCount := 0
				for _, st := range finalChildren {
					acked, known := cutoverChildAcked(st)
					if !known {
						return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
					}
					if !acked {
						if unackedCount == 0 {
							waitFirst = st.ChildID
						}
						unackedCount++
					}
				}
				if unackedCount > 0 {
					return fmt.Errorf("holder %s %d children remain without original-consumer Ack (first: %s)", entry.Name, unackedCount, waitFirst)
				}
				return shutdownCutoverHolder(ctx, client, dir, kind, entry)
			}
			waitCount = len(pending)
			for _, id := range running {
				if pending[id] {
					waitFirst = id
					break
				}
			}
		}
		poll := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			if owner != nil && record.BinaryHash == owner.proof.ContentHash {
				// The Ack wait stalled: under a hash-matched dead-owner
				// proof no original consumer can ever Ack, so the
				// verified-termination fallback is the remaining
				// consented path. It refuses unless every unacked
				// child is provably detached right now.
				return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
			}
			return fmt.Errorf("holder %s %d children remain without original-consumer Ack (first: %s)", entry.Name, waitCount, waitFirst)
		case <-poll.C:
		}
		pollInterval = nextCutoverStopPollInterval(pollInterval)
	}
}

// stopCutoverHolderForDeadOwner retires one holder under the scoped
// dead-owner exception. Entry conditions already established by the caller:
// the proof is format-valid and its owner was OS-proven dead at stop start,
// the authenticated record's BinaryHash equals the proof hash, and the
// complete inventory contains at least one exited-unacked child and no
// non-exited child. This routine re-verifies death, then positively claims
// every unacked exited child with AttachOrphan from its next sequence (so
// no replay is consumed and no Ack is issued): the claim succeeds only
// while no other connection holds the child. A claim refusal, a foreign
// displacement observed on this connection, degraded event evidence, or a
// final inventory that is not exactly the initial exclusively-exited set
// refuses with the holder untouched (beyond admitting our own orphan-only
// attachments, which release when this client closes). Only then does the
// shared verified Shutdown retire the holder.
func stopCutoverHolderForDeadOwner(ctx context.Context, client *core.Client, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner, children, unackedExited []core.Status, isDegraded func() bool, guardChild func(string), isDisplaced func() bool) error {
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s dead-owner cutover stop refused: %w", entry.Name, err)
	}
	if isDegraded() {
		return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
	}
	for _, st := range unackedExited {
		guardChild(st.ChildID)
		fence, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, st.NextSeq)
		if err != nil {
			return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing dead-owner cutover stop: %w", entry.Name, st.ChildID, err)
		}
		if fence.Status.ChildID != st.ChildID || fence.Status.State != "exited" {
			return fmt.Errorf("holder %s child %s claim returned state %q; refusing dead-owner cutover stop", entry.Name, st.ChildID, fence.Status.State)
		}
	}
	if isDisplaced() {
		return fmt.Errorf("holder %s child attachment was displaced by another consumer; refusing dead-owner cutover stop", entry.Name)
	}
	if isDegraded() {
		return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
	}
	finalChildren, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
	}
	if len(finalChildren) != len(children) {
		return fmt.Errorf("holder %s inventory changed during dead-owner cutover stop", entry.Name)
	}
	present := make(map[string]bool, len(finalChildren))
	for _, st := range finalChildren {
		if _, known := cutoverChildAcked(st); !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
		}
		if st.State != "exited" {
			return fmt.Errorf("holder %s child %s is %s; refusing dead-owner cutover stop without an exclusively exited inventory", entry.Name, st.ChildID, st.State)
		}
		present[st.ChildID] = true
	}
	for _, st := range children {
		if !present[st.ChildID] {
			return fmt.Errorf("holder %s child %s disappeared during dead-owner cutover stop", entry.Name, st.ChildID)
		}
	}
	if isDisplaced() {
		return fmt.Errorf("holder %s child attachment was displaced by another consumer; refusing dead-owner cutover stop", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s dead-owner cutover stop refused: %w", entry.Name, err)
	}
	return shutdownCutoverHolder(ctx, client, dir, kind, entry)
}

// forceTerminateCutoverHolder is the verified-termination fallback for a
// residual live prior-minor holder under the dead-owner exception: the
// graceful Protocol stop (orphan stop plus original-consumer Ack wait,
// or the exclusively-exited claim) failed or stalled. It may fire only
// when every guard holds at decision time:
//
//   - the proof hash equals the authenticated record's BinaryHash and
//     the record validates against its filename (authentication was
//     already required by the namespace census);
//   - the proof owner is re-verified OS-dead immediately before the
//     signal (a reused owner PID or indeterminate query refuses);
//   - a fresh complete inventory contains only exited-acked, exited-
//     unacked or running children, and every unacked child is positively
//     re-claimed detached (AttachOrphan succeeds now for each), so no
//     foreign consumer holds any child; degraded or displaced event
//     evidence on this connection also refuses.
//
// Only then is core.TerminateVerifiedHolderProcess invoked, which itself
// re-proves the record's OS start+image identity bound to the target
// (Windows process handle / POSIX leader guard), signals, verifies the
// exit, and reclaims the record. Ack is never issued and no exit is
// fabricated; the record unlink is awaited boundedly afterwards. Any
// refusal leaves the holder untouched.
func forceTerminateCutoverHolder(ctx context.Context, client *core.Client, cacheDir, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner, isDegraded func() bool, guardChild func(string), isDisplaced func() bool) error {
	record := entry.Record
	signal, outcome := "none", "refused"
	defer func() { emitTargetedHolderAudit(ctx, kind, record, signal, outcome) }()
	if owner == nil || record.BinaryHash != owner.proof.ContentHash {
		return fmt.Errorf("holder %s verified termination refused: dead-owner proof does not match the authenticated holder", entry.Name)
	}
	if !entry.Authenticated {
		return fmt.Errorf("holder %s verified termination refused: holder record did not authenticate", entry.Name)
	}
	if err := record.Validate(entry.Name); err != nil {
		return fmt.Errorf("holder %s verified termination refused: holder record is invalid: %w", entry.Name, err)
	}
	if isDegraded() || isDisplaced() {
		return fmt.Errorf("holder %s verified termination refused: child attachment evidence is degraded or displaced", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s verified termination refused: %w", entry.Name, err)
	}
	children, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s verified termination refused: inventory recheck failed: %w", entry.Name, err)
	}
	claimed := 0
	for _, st := range children {
		acked, known := cutoverChildAcked(st)
		if !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q; refusing verified termination", entry.Name, st.ChildID, st.State)
		}
		if acked {
			continue
		}
		guardChild(st.ChildID)
		switch st.State {
		case "exited":
			fence, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, st.NextSeq)
			if err != nil {
				return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing verified termination: %w", entry.Name, st.ChildID, err)
			}
			if fence.Status.ChildID != st.ChildID || fence.Status.State != "exited" {
				return fmt.Errorf("holder %s child %s claim returned state %q; refusing verified termination", entry.Name, st.ChildID, fence.Status.State)
			}
		case "running":
			if _, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, 0); err != nil {
				return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing verified termination: %w", entry.Name, st.ChildID, err)
			}
		default:
			return fmt.Errorf("holder %s child %s is %s; refusing verified termination", entry.Name, st.ChildID, st.State)
		}
		claimed++
	}
	if claimed == 0 {
		return fmt.Errorf("holder %s verified termination refused: no unacked child remained for the fallback", entry.Name)
	}
	if isDegraded() || isDisplaced() {
		return fmt.Errorf("holder %s verified termination refused: child attachment evidence is degraded or displaced", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s verified termination refused: %w", entry.Name, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The seam re-proves identity itself and may refuse before signalling,
	// so the audit names the operation, not an OS signal.
	signal, outcome = "verified-terminate", "error"
	if err := cutoverTerminateVerifiedHolder(ctx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir}, record); err != nil {
		return fmt.Errorf("holder %s verified termination failed: %w", entry.Name, err)
	}
	outcome = "terminated"
	return waitCutoverRecordUnlink(ctx, dir, kind, entry.Name)
}

// shutdownCutoverHolder retires a holder whose complete inventory is already
// eligible (every child exited-and-acked, no children, or the dead-owner
// exclusively-exited exception verified by stopCutoverHolderForDeadOwner). The result is
// verified rather than trusted to Remaining accounting: retirement must be
// shutting down with nothing remaining and nothing newly stopped, because a
// newly stopped child would have an unconsumed exit. The record unlink is
// then awaited boundedly.
func shutdownCutoverHolder(ctx context.Context, client *core.Client, dir, kind string, entry core.Discovered) (err error) {
	defer func() {
		outcome := "shutdown"
		if err != nil {
			outcome = "error"
		}
		emitTargetedHolderAudit(ctx, kind, entry.Record, "rpc-shutdown", outcome)
	}()
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	result, err := client.Shutdown(rpcCtx, core.ShutdownOptions{})
	cancel()
	if err != nil {
		return fmt.Errorf("holder %s shutdown failed: %w", entry.Name, err)
	}
	if !result.ShuttingDown || len(result.Remaining) > 0 || len(result.Stopped) > 0 {
		return fmt.Errorf("holder %s shutdown was not verified idle: shutting_down=%v stopped=%v remaining=%d", entry.Name, result.ShuttingDown, result.Stopped, len(result.Remaining))
	}
	return waitCutoverRecordUnlink(ctx, dir, kind, entry.Name)
}

func waitCutoverRecordUnlink(ctx context.Context, dir, kind, name string) error {
	wait := time.NewTimer(holderPreflightRPCTimeout)
	defer wait.Stop()
	pollInterval := cutoverStopPollInterval
	for {
		scan, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if _, ok := scan.json[name]; !ok {
			return nil
		}
		poll := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			return fmt.Errorf("holder record %s still present after shutdown", name)
		case <-poll.C:
		}
		pollInterval = nextCutoverStopPollInterval(pollInterval)
	}
}

func attachCutoverHolder(ctx context.Context, record core.Record) (*core.Client, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return core.Attach(rpcCtx, record)
}

func collectCutoverInventory(ctx context.Context, client *core.Client) ([]core.Status, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return collectHolderInventory(rpcCtx, client)
}

func attachOrphanCutoverHolder(ctx context.Context, client *core.Client, id string, from uint64) (core.Fence, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.AttachOrphan(rpcCtx, id, from)
}

func stopCutoverChild(ctx context.Context, client *core.Client, id string, epoch uint64) error {
	return cutoverStopChild(ctx, client, id, epoch)
}

func statusCutoverChild(ctx context.Context, client *core.Client, id string) (core.Status, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.Status(rpcCtx, id)
}

// cutoverStopChild is the child Stop RPC seam: production forwards to
// Client.Stop under the holder preflight RPC timeout, while package tests
// substitute an injected failure so the verified-termination fallback after
// a failed orphan stop can be exercised without ever stopping (or
// signalling) a real child process.
var cutoverStopChild = func(ctx context.Context, client *core.Client, id string, epoch uint64) error {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.Stop(rpcCtx, id, epoch)
}
