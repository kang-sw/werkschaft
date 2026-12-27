package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const migrationCompactionOrigin = "migration"

// migrationSeed carries destination-lead initialization state into Runner.create
// without widening the public CreateLead contract. Set only by createMigratedLead.
type migrationSeed struct {
	stage               *CloneStage
	checkpoint          string
	notice              MigrationNotice
	label               string
	holdDuringMigration bool
	preallocatedKey     string
	ensureLead          bool
}

// formatRotationRereads counts worktree text lines for summary paths, filters
// unreadable paths on auto-extracted fallbacks, and formats the reread index.
// Shared by finishExternalSessionRotation and migrationCheckpoint.
func formatRotationRereads(root, wsKey string, paths []string, autoFallback bool) (string, []string) {
	if len(paths) == 0 {
		return "", nil
	}
	counts := wsdashboard.CountWorktreeTextLines(root, paths, wscompact.RereadLineScanBytes)
	effective := paths
	if autoFallback {
		// Index only readable text among auto-extracted tool paths.
		readable := make([]string, 0, len(paths))
		for _, p := range paths {
			if _, ok := counts[p]; ok {
				readable = append(readable, p)
			}
		}
		effective = readable
	}
	return wscompact.FormatRereadIndex(effective, counts, wsKey), effective
}

// migrationCheckpoint produces a restore checkpoint for a migrated destination
// lead without rotating, cutting an audit envelope, running the summarizer
// ladder, or mutating the source conversation in any way.
//
// If the source Record holds an unconsumed completed PendingCompaction note,
// that note is reused directly. Otherwise the checkpoint is assembled via the
// mechanical path of rotateExternalSession: only the bounded capture drain and
// record snapshot run on the actor; ring/audit reads and flattening run off the
// actor.
func (c *conv) migrationCheckpoint() (string, error) {
	checkpoint, _, err := c.migrationCheckpointSnapshot(nil)
	return checkpoint, err
}

// migrationTurnSnap identifies one conversation incarnation and the work
// admitted on it. A completed or cancelled compaction can be idle again by
// the time the off-actor reads finish.
type migrationTurnSnap struct {
	source                                    *conv
	sends, pageInputs, turnGen, cmpGeneration uint64
	cmpCount                                  int
}

func (c *conv) migrationTurnSnapLocked() migrationTurnSnap {
	return migrationTurnSnap{
		source: c, sends: c.sends, pageInputs: c.pageInputs, turnGen: c.turnGen.Load(),
		cmpGeneration: c.cmpGeneration, cmpCount: c.cmpCount,
	}
}

func (s migrationTurnSnap) compactionChangedLocked(c *conv) bool {
	return s.cmpGeneration != c.cmpGeneration || s.cmpCount != c.cmpCount
}

// changedLocked reports whether c admitted a send or page input, or started
// a turn, since s was captured. Caller holds c.mu.
func (s migrationTurnSnap) changedLocked(c *conv) bool {
	return c.sends != s.sends || c.pageInputs != s.pageInputs || c.turnGen.Load() != s.turnGen
}

// migrationSourceSnapshot runs on the source actor. Check the same boundary
// used by readiness, including transitions that may have started during I/O.
func (c *conv) migrationSourceSnapshot(prior *migrationTurnSnap) (Record, migrationTurnSnap, error) {
	r := c.r
	r.mu.Lock()
	transition := r.convs[c.id] != c || r.closing || r.expiring[c.id] != nil || r.unparking[c.id] != nil ||
		(prior != nil && prior.source != c)
	r.mu.Unlock()
	c.mu.Lock()
	rec := c.rec
	closed := c.closed || c.parkedOut || rec.ClosedAt != "" || rec.handedOff()
	snap := c.migrationTurnSnapLocked()
	blockers := c.snapshotBlockersLocked(prior, transition)
	c.mu.Unlock()
	switch {
	case closed:
		return rec, snap, errClosed
	case rec.RetiredNonRecoverable || r.RetiredByMove(c.id):
		return rec, snap, &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationRetired}
	case r.isChildRecord(rec):
		return rec, snap, &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationChild}
	case rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" || rec.WebResearchOnly:
		return rec, snap, &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationCompanion}
	case !rec.Lead || c.isForeign():
		return rec, snap, &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationNotHosted}
	case len(blockers) > 0:
		return rec, snap, &wsdashboard.SessionMigrationRefusal{Blockers: blockers}
	}
	return rec, snap, nil
}

// migrationCloneLifecycle is the post-freeze Clone safety check: source turns
// and compactions admitted after the frozen snapshot are ordinary activity and
// do not veto publication, while closed/retired/replaced/transitioning source
// identities still do.
func (c *conv) migrationCloneLifecycle(prior *migrationTurnSnap) error {
	r := c.r
	r.mu.Lock()
	transition := r.convs[c.id] != c || r.closing || r.expiring[c.id] != nil || r.unparking[c.id] != nil ||
		(prior != nil && prior.source != nil && prior.source != c)
	r.mu.Unlock()
	c.mu.Lock()
	rec := c.rec
	closed := c.closed || c.parkedOut || rec.ClosedAt != "" || rec.handedOff()
	c.mu.Unlock()
	switch {
	case closed:
		return errClosed
	case rec.RetiredNonRecoverable || r.RetiredByMove(c.id):
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationRetired}
	case r.isChildRecord(rec):
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationChild}
	case rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" || rec.WebResearchOnly:
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationCompanion}
	case !rec.Lead || c.isForeign():
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationNotHosted}
	case transition:
		return &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	return nil
}

func (c *conv) recheckCloneSnapshot(snap migrationTurnSnap) error {
	var err error
	if !c.do(func() { err = c.migrationCloneLifecycle(&snap) }) || errors.Is(err, errClosed) {
		return c.r.closedMigrationRefusal(c.id)
	}
	return err
}

// migrationCheckpointSnapshot is migrationCheckpoint that also answers the
// source's turn generation captured in the same actor step as the record.
func (c *conv) migrationCheckpointSnapshot(prior *migrationTurnSnap) (string, migrationTurnSnap, error) {
	if c == nil || c.r == nil {
		return "", migrationTurnSnap{}, errors.New("migration checkpoint: conversation is nil")
	}
	frozen, snap, err := c.freezeMigration(context.Background(), prior)
	if err != nil {
		return "", migrationTurnSnap{}, err
	}
	checkpoint, _, err := c.r.foldMigration(context.Background(), frozen, false)
	if err != nil {
		return "", migrationTurnSnap{}, err
	}
	return checkpoint, snap, nil
}

// createMigratedLead opens a fresh idle hosted lead at targetRoot copying the
// source lead's launch options and stored permission selection, seeded with
// seed.checkpoint (rewriting source attachment URLs to the new reply-id) and
// seed.notice for the first turn's <ws-restore> and <ws-ambient> blocks.
func (r *Runner) createMigratedLead(src Record, targetRoot string, seed migrationSeed) (State, error) {
	if r == nil {
		return State{}, errors.New("runner is nil")
	}
	label := seed.label
	if label == "" {
		label = r.leadLabelOf(src)
	}
	wbOnly := src.WhiteboardOnly
	seedCopy := seed
	opts := LeadOptions{
		TierBundle:             src.TierBundle,
		Label:                  label,
		Model:                  src.Model,
		Provider:               src.Provider,
		Effort:                 src.Effort,
		PermissionMode:         src.PermissionMode,
		PluginIsolation:        leadPluginIsolation(src.PluginIsolation),
		AccountSlotID:          src.AccountSlotID,
		ConvHistoryAccess:      src.ConvHistoryAccess,
		CurlAccess:             src.topLevelInteractiveLead() && src.CurlAccess,
		ComputerUseAccess:      src.ComputerUseAccess,
		ExtChatAccess:          slices.Clone(src.ExtChatAccess),
		WhiteboardFirst:        &wbOnly,
		UserMessagePreRouter:   src.UserMessagePreRouter,
		DashboardControlAccess: src.DashboardControlAccess,
		migrationSeed:          &seedCopy,
	}
	// The remote binding moves only while its profile still resolves: a
	// deleted or unreadable profile drops the grant (fail-closed) instead of
	// blocking the migration.
	if remote, profile := src.computerUseRemote(); remote {
		if _, err := r.computerUseRemoteProfile(profile); err == nil {
			opts.ComputerUseRemoteAccess, opts.ComputerUseRemoteProfile = true, profile
		}
	}

	if src.ReplyID != "" {
		srcDir := wsdashboard.SessionDir(r.opts.Dir, src.ReplyID)
		level, explicit, strategy, strategySet, err := r.cachedPermissionSelectionStrategy(src.ReplyID, srcDir)
		if err != nil {
			return State{}, fmt.Errorf("read source permission selection: %w", err)
		}
		if explicit && level != "" {
			opts.PermissionLevel = level
			opts.permissionUser = true
			opts.PermissionFullAck = level == PermissionFull
			if strategySet && strategy == ApprovalStrategyNativeAuto &&
				level == PermissionWorkdirWrite && r.supportsNativeClassification(src.Backend) {
				opts.ApprovalStrategy = ApprovalStrategyNativeAuto
			}
		}
	}

	profile, prepared, err := r.prepareLeadOptions(src.Backend, opts)
	if err != nil {
		return State{}, err
	}
	return r.create(profile, targetRoot, &prepared, nil)
}

// discardMigratedLead completely removes a newly created destination lead on
// migration rollback: closes its conversation loop, clears all runner in-memory
// maps and caches, deletes its meta/durable records and label/permission state,
// and removes its session directory.
func (r *Runner) discardMigratedLead(id string) error {
	if r == nil {
		return errors.New("runner is nil")
	}
	id = strings.TrimSpace(id)
	if !wsdashboard.ValidReplyID(id) {
		return fmt.Errorf("discard migrated lead: invalid reply-id %q", id)
	}

	r.mu.Lock()
	c := r.convs[id]
	r.mu.Unlock()

	var closeErr error
	if c != nil {
		c.do(func() {
			closeErr = c.close()
		})
		if closeErr != nil {
			// Keep discarding: a partial destination must not survive a
			// rollback because its close failed. A conversation whose close
			// failed stays open and its loop keeps running, so do not wait
			// for it; the in-memory maps and durable records still go.
			closeErr = fmt.Errorf("close destination: %w", closeErr)
		} else {
			// Wait for the conversation loop to exit (stopping mail watch,
			// timers, and closing its live slot) before removing its
			// directory and records.
			<-c.done
		}
	}

	l := r.summaryLock(id)
	l.Lock()
	r.summaryMu.Lock()
	if c == nil || r.summaryOwners[id] == c {
		delete(r.summaryOwners, id)
	}
	r.summaryMu.Unlock()
	l.Unlock()

	r.mu.Lock()
	if cur, ok := r.convs[id]; ok && (c == nil || cur == c) {
		// A migration destination is always a parentless lead.
		r.removeResidentLocked(cur, Record{ReplyID: id})
		r.liveOwners.CompareAndDelete(id, cur)
	}
	r.liveOwners.CompareAndDelete(id, parkedOwnerSentinel)
	if r.escalations != nil {
		r.escalations.forgetRoot(id)
	}
	r.removeClosedLocked(id)
	delete(r.parkedMailFlush, id)
	delete(r.parked, id)
	delete(r.parkedSlotCursor, id)
	parkStop := r.parkStop[id]
	delete(r.parkStop, id)
	delete(r.deadRefusals, id)
	delete(r.mcpNamespaces, id)
	r.mu.Unlock()
	if parkStop != nil {
		parkStop()
	}

	r.leadLabelMu.Lock()
	delete(r.createdLeadLabels, id)
	r.leadLabelMu.Unlock()

	dir := wsdashboard.SessionDir(r.opts.Dir, id)
	err := errors.Join(closeErr, r.rollbackImportedLead(id, dir))
	if r.durableRecords != nil && r.durableRecords != r.meta {
		err = errors.Join(err, r.durableRecords.DeleteDurableAgentRecord(context.Background(), id))
	}
	return err
}

// rewriteMigrationAttachmentURLs replaces every exact
// /s/<srcReplyID>/attachment/<name> occurrence in text with
// /s/<dstReplyID>/attachment/<name>, matching internal/mcp's whiteboard
// rewriter: prefixed paths (foo/s/...), extra trailing segments
// (/s/.../attachment/x.png/sub), traversal segments (., ..), and other
// sessions' reply-ids are left untouched.
func rewriteMigrationAttachmentURLs(text, srcReplyID, dstReplyID string) (string, bool) {
	needle := "/s/" + srcReplyID + "/attachment/"
	if !strings.Contains(text, needle) {
		return text, false
	}
	replacement := "/s/" + dstReplyID + "/attachment/"
	var b strings.Builder
	pos := 0
	changed := false
	for pos < len(text) {
		rel := strings.Index(text[pos:], needle)
		if rel < 0 {
			if changed {
				b.WriteString(text[pos:])
			}
			break
		}
		idx := pos + rel
		afterPrefix := idx + len(needle)
		if isMigrationAttachmentURLMatch(text, idx, afterPrefix) {
			if !changed {
				b.Grow(len(text))
				changed = true
			}
			b.WriteString(text[pos:idx])
			b.WriteString(replacement)
			pos = afterPrefix
			continue
		}
		if changed {
			b.WriteString(text[pos:afterPrefix])
		}
		pos = afterPrefix
	}
	if !changed {
		return text, false
	}
	return b.String(), true
}

func isMigrationAttachmentURLMatch(text string, start, afterPrefix int) bool {
	if start > 0 && isMigrationAttachmentLeftCont(text[start-1]) {
		return false
	}
	rest := text[afterPrefix:]
	nameLen := 0
	for nameLen < len(rest) && isMigrationAttachmentNameChar(rest[nameLen]) {
		nameLen++
	}
	if nameLen == 0 {
		return false
	}
	name := rest[:nameLen]
	if name == "." || name == ".." {
		return false
	}
	if nameLen < len(rest) && rest[nameLen] == '/' {
		return false
	}
	return true
}

func isMigrationAttachmentLeftCont(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
		ch == '_' || ch == '-' || ch == '.' || ch == '~' || ch == '/'
}

func isMigrationAttachmentNameChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
		ch == '.' || ch == '_' || ch == '-'
}
