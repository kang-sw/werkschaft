package wsagent

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Companion handoff chat-history carry bounds: at most this many of the
// newest user and reply rows, holding at most this many text bytes, move to
// the replacement session's ring (SeedCompanionRing).
const (
	CompanionCarryEntries = 64
	CompanionCarryBytes   = 64 << 10
)

// CompanionHandoffCheckpoint builds a carry-forward checkpoint for companion
// conversation id from its ring dialog and current audit window, with residual
// (the Messenger digest) as the residual-details prose. It leaves
// the conversation untouched: a cross-harness handoff passes the result to
// the replacement session's launch prompt and then closes id.
func (r *Runner) CompanionHandoffCheckpoint(id, residual string) (string, error) {
	checkpoint, _, err := r.CompanionHandoffCarry(id, residual)
	return checkpoint, err
}

// CompanionHandoffCarry is CompanionHandoffCheckpoint plus the chat history
// to seed into the replacement session's ring (companionCarryHistory), both
// from one read of id's ring (served from RAM while id is still hosted).
func (r *Runner) CompanionHandoffCarry(id, residual string) (string, []wslive.RingRecord, error) {
	rec, ok := r.memoryRecordOf(id)
	if !ok || rec.CompanionRole == "" {
		return "", nil, fmt.Errorf("%s is not a companion conversation", id)
	}
	records, tools := r.companionHandoffEvidence(id)
	prior := r.loadPriorCompactionSummary(context.Background(), id)
	in := companionHandoffInput(rec, records, tools, prior, residual, r.LiveTokens)
	return wscompact.BuildCheckpoint(in), companionCarryHistory(records, CompanionCarryEntries, CompanionCarryBytes), nil
}

// companionHandoffInput is shared by synchronous carries and frozen pooled
// handoffs so a failed fold retains the exact mechanical checkpoint format.
func companionHandoffInput(rec Record, records []wslive.RingRecord, tools wscompact.ToolEvidenceSet, prior *wscompact.LeadSummary, residual string, live wsredact.LiveLookup) wscompact.CheckpointInput {
	dialog := wscompact.BuildRingDialog(wscompact.MaskRing(records, live), "ring", rec.WSKey)
	fields := wscompact.ProseFields()
	prose := make([]string, len(fields))
	if prior != nil {
		for i := range prose {
			if i < len(prior.Prose) {
				prose[i] = wscompact.Scrub(live.Mask(prior.Prose[i]))
			}
		}
	}
	if strings.TrimSpace(residual) != "" {
		// The Messenger digest is authored continuity prose: carried whole.
		prose[len(prose)-1] = wscompact.Scrub(live.Mask(residual))
	}
	return wscompact.CheckpointInput{
		Lead:         true,
		OmitChildren: true,
		Prose:        wscompact.WithCarryoverUnavailableNote(prose, wscompact.HasCarryoverUnavailableNote(prior)),
		Dialog:       dialog.Dialog,
		FailedTools:  tools.Records,
		Secrets:      []string{rec.WSKey},
		LiveTokens:   live,
	}
}

// companionCarryHistory picks the newest contiguous run of non-empty user
// and reply rows from records (oldest first), bounded by maxEntries rows and
// maxBytes of text. Each row keeps its original ring name, so a chained
// handoff that carries it again names the same entry and SeedRing skips it.
// Only the display fields survive: a reply's Source (a harness reply
// identity the codex and pi-rpc adapters seed duplicate suppression from at
// reattach) and every other kind (tools, mail, turn summaries, compactions,
// wakes) stay with the old session.
func companionCarryHistory(records []wslive.RingRecord, maxEntries, maxBytes int) []wslive.RingRecord {
	var out []wslive.RingRecord
	budget := maxBytes
	for i := len(records) - 1; i >= 0 && len(out) < maxEntries; i-- {
		rec := records[i]
		if rec.Kind != wslive.RingUser && rec.Kind != wslive.RingReply {
			continue
		}
		if strings.TrimSpace(rec.Text) == "" {
			continue
		}
		if len(rec.Text) > budget {
			break
		}
		budget -= len(rec.Text)
		out = append(out, wslive.RingRecord{
			RingEntry: wslive.RingEntry{Kind: rec.Kind, Origin: rec.Origin, Text: rec.Text, Truncated: rec.Truncated},
			Name:      rec.Name,
			At:        rec.At,
		})
	}
	slices.Reverse(out)
	return out
}

// SeedCompanionRing writes carry (CompanionHandoffCarry) into companion
// conversation id's ring as transcript history for its page and Messenger
// view. It only appends ring entries: nothing is delivered to id's process,
// whose launch prompt already carries the handoff checkpoint.
func (r *Runner) SeedCompanionRing(id string, carry []wslive.RingRecord) (int, error) {
	if len(carry) == 0 {
		return 0, nil
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || rec.CompanionRole == "" {
		return 0, fmt.Errorf("%s is not a companion conversation", id)
	}
	return wslive.SeedRing(wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, id)), carry)
}

// CompanionSessions lists the open companion conversations carrying role,
// newest first (CreatedUnixNano when both records carry it, else CreatedAt,
// then ReplyID). Open covers a live conversation and
// a parked one (rehydrated on its next delivery); closed and handed-off
// records are left out. The companion runtime uses it at start to reattach
// the single companion-body session a previous daemon left running instead
// of launching another.
func (r *Runner) CompanionSessions(role string) []Record {
	if role == "" {
		return nil
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	var out []Record
	for id := range r.parked {
		if rec, ok := r.closedRecordLocked(id); ok && r.convs[id] == nil && rec.CompanionRole == role && !rec.handedOff() && rec.CompanionHandoffTarget == "" {
			out = append(out, rec)
		}
	}
	r.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		rec, closed := c.rec, c.closed
		c.mu.Unlock()
		if closed || rec.CompanionRole != role || rec.ClosedAt != "" || rec.handedOff() || rec.CompanionHandoffTarget != "" {
			continue
		}
		out = append(out, rec)
	}
	out = slices.DeleteFunc(out, func(rec Record) bool {
		if rec.CompanionHandoffSource == "" {
			return false
		}
		source, ok := r.recordOf(rec.CompanionHandoffSource)
		return !ok || source.CompanionHandoffTarget != rec.ReplyID
	})
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].CreatedUnixNano, out[j].CreatedUnixNano; a != 0 && b != 0 && a != b {
			return a > b
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ReplyID > out[j].ReplyID
	})
	return out
}

// IsConversationOpen reports whether conversation id is live or parked: a
// delivery reaches it either way. IsConversationLive is the live-only test.
func (r *Runner) IsConversationOpen(id string) bool {
	if r.IsConversationLive(id) {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.parked[id] && r.convs[id] == nil
}

// RotateCompanion rotates companion session wsKey onto a fresh harness
// session at its next idle boundary, carrying a checkpoint rebuilt from its
// ring dialog, using pooled summaries when wired and mechanical fallback. The
// rotation does not resume the conversation; the next delivery starts the
// fresh session.
func (r *Runner) RotateCompanion(wsKey string) CompactResult {
	resume := false
	return r.compactSession(wsKey, "", &resume, nil, true, "")
}

// SwitchCompanionHarness switches the hosted session identified by wsKey onto
// spec's target harness in place (preserving WSKey and ring dialog). Because
// this is an in-process seam with no user authority, switches that would raise
// a legacy-derived permission level are refused with 403. A wired summary pool
// folds continuity off the actor before the switch, with mechanical fallback.
func (r *Runner) SwitchCompanionHarness(ctx context.Context, wsKey string, spec HarnessSwitchSpec) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	id, ok := r.replyIDByWSKey(wsKey)
	if !ok {
		return errUnknown
	}
	_, err := r.switchHarness(ctx, id, spec, false)
	return err
}

// HasUsableHarness reports whether the resident conversation identified by
// wsKey currently has a healthy, startable lead harness without waking any
// parked conversation. A sleeping/idle process (proc == nil) is startable and
// still usable; closed, hidden, sticky-failure, broken-MCP, quota-exhausted, or
// unregistered-harness sessions are not.
func (r *Runner) HasUsableHarness(wsKey string) bool {
	c := r.residentByWSKey(wsKey)
	if c == nil {
		return false
	}
	view := c.quotaView()
	c.mu.Lock()
	closed := c.closed
	hidden := c.hidden
	hasFailure := c.failure != nil
	mcpBrokenCount := len(c.mcpBroken)
	backend := c.rec.Backend
	c.mu.Unlock()
	if view.closed || closed || hidden || view.failure != nil || hasFailure || mcpBrokenCount != 0 {
		return false
	}
	nowMs := time.Now().UnixMilli()
	if r.opts.Now != nil {
		nowMs = r.opts.Now().UnixMilli()
	}
	if r.quotaExhausted(view, nowMs) {
		return false
	}
	return LeadProfileFor(backend, r.opts.Backends) != ""
}
