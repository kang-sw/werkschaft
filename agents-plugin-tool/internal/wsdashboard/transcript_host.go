package wsdashboard

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Transcript host: caller-scoped search and verbatim reads over one
// conversation's retained ring and audit history (every compaction epoch,
// including archived session dirs). The mcp transcript tools consume it; no
// conv_history_access gate applies here — the resolved target is the scope.

const (
	TranscriptSourceAudit = "audit"
	TranscriptSourceRing  = "ring"

	// Bounds (reuse existing paging limits; L6 states them in tool descriptions).
	TranscriptSearchLimitDefault = wsconvidx.DefaultSearchLimit  // 20
	TranscriptSearchLimitMax     = wsconvidx.MaxSearchLimit      // 50
	TranscriptSearchBytesDefault = wsconvidx.DefaultReadMaxBytes // 16 KiB response budget (sum of snippet bytes)
	TranscriptSearchBytesMax     = wsconvidx.MaxReadMaxBytes     // 64 KiB
	TranscriptSnippetMax         = auditLineMax                  // 1024 B per hit snippet (match-centred excerpt)
	TranscriptReadLimitDefault   = 20
	TranscriptReadLimitMax       = 100
	TranscriptContextMax         = 20       // before/after each, records
	TranscriptReadBytesDefault   = 64 << 10 // response budget (sum of record text bytes)
	TranscriptReadBytesMax       = 1 << 20  // = auditRangeDefault; a larger body continues via next_cursor
	// Audit scan budget per search request = auditSearchBudget (64 MiB; package var so tests can shrink it).
)

var (
	ErrTranscriptNotOwned   = errors.New("transcript: target is not the caller or an owned descendant")
	ErrTranscriptBadRequest = errors.New("transcript: bad request") // wrap with detail via fmt.Errorf("%w: ...")
	ErrTranscriptBadCursor  = errors.New("transcript: invalid or stale cursor")
)

type TranscriptSearchRequest struct {
	CallerReplyID string   // verified caller (set by mcp from the hosted session; never from args)
	CallerWSKey   string   // caller's ws session key (scrubbed from output)
	TargetReplyID string   // from TranscriptResolveTarget; "" = caller
	Query         string   // optional when kinds/since/until filter
	Sources       []string // nil/empty = both
	Kinds         []string
	SinceMs       int64  // 0 = unbounded
	UntilMs       int64  // 0 = unbounded
	Order         string // "newest" (default) | "oldest"
	Limit         int
	Cursor        string
	MaxBytes      int
}

type TranscriptHit struct {
	Source          string `json:"source"`
	ID              string `json:"id"` // audit Envelope.ID or ring entry name (== wscompact OmittedRange IDs)
	Kind            string `json:"kind"`
	Timestamp       string `json:"timestamp"`        // RFC 3339 UTC (nanos)
	CompactionEpoch int    `json:"compaction_epoch"` // # compaction cuts strictly before this hit (0 = before first cut)
	CutID           string `json:"cut_id,omitempty"` // nearest preceding compaction cut (audit KindCompaction ID or ring compact marker)
	Snippet         string `json:"snippet"`
	CallID          string `json:"call_id,omitempty"`
	Tool            string `json:"tool,omitempty"`
}

type TranscriptSearchResponse struct {
	Hits           []TranscriptHit `json:"hits"`
	NextCursor     string          `json:"next_cursor,omitempty"`
	ScanCapped     bool            `json:"scan_capped"`
	HistoryEvicted bool            `json:"history_evicted"`
	Indexing       string          `json:"indexing,omitempty"` // "partial" when the ring index is not fully reconciled
}

type TranscriptReadRequest struct {
	CallerReplyID, CallerWSKey, TargetReplyID string // as above
	Source                                    string // required: "audit" | "ring"
	ID                                        string // optional; with id: the record plus Before preceding / After following records of that source
	Before                                    int
	After                                     int
	Cursor                                    string // continues a previous read forward (also resumes inside a record truncated by MaxBytes)
	Limit                                     int    // records per page when paging without id (oldest retained first, forward)
	MaxBytes                                  int
}

type TranscriptRecord struct {
	Source    string `json:"source"`
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Timestamp string `json:"timestamp"`
	CallID    string `json:"call_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Text      string `json:"text"`                // verbatim retained body (scrubbed), or the byte slice within budget
	Bytes     int    `json:"bytes"`               // full retained size of this record's text
	Offset    int    `json:"offset,omitempty"`    // byte offset of Text within the record (continuation slices)
	Truncated bool   `json:"truncated,omitempty"` // Text ends before Bytes; next_cursor resumes it
	Match     bool   `json:"match,omitempty"`     // the record named by req.ID
}

type TranscriptReadResponse struct {
	Records        []TranscriptRecord `json:"records"`
	NextCursor     string             `json:"next_cursor,omitempty"`
	HistoryEvicted bool               `json:"history_evicted"` // requested id/span predates retained history
}

// AgentWSKeyLookupHost is the optional agent host side-effect-free lookup of
// a ws session key's ReplyID (wsagent.Runner). Without it, key-form targets
// resolve only when they name no one (refused like any foreign target).
type AgentWSKeyLookupHost interface {
	LookupReplyIDByWSKey(wsKey string) (string, bool)
}

// TranscriptResolveTarget: target "" or the caller itself → callerReplyID. Otherwise target is a ws session key or
// "id:<reply-id>"; succeeds only when the target's lineage reaches callerReplyID: live/parked via the agent host
// lineage, closed/archived via the persisted record parent chain. Anything else (sibling, unrelated, other project,
// unknown) → ErrTranscriptNotOwned with the SAME message (no existence oracle).
func (d *Daemon) TranscriptResolveTarget(ctx context.Context, callerReplyID, target string) (string, error) {
	return d.TranscriptResolveTargetFor(ctx, callerReplyID, "", target)
}

// TranscriptResolveTargetFor also checks the authenticated caller's live
// router binding. The key comes from the hosted connection, never tool args.
func (d *Daemon) TranscriptResolveTargetFor(ctx context.Context, callerReplyID, callerKey, target string) (string, error) {
	callerReplyID = strings.TrimSpace(callerReplyID)
	if d == nil || !ValidReplyID(callerReplyID) {
		return "", ErrTranscriptNotOwned
	}
	target = strings.TrimSpace(target)
	if target == "" || target == callerReplyID {
		return callerReplyID, nil
	}
	var id string
	if rest, ok := strings.CutPrefix(target, "id:"); ok {
		id = strings.TrimSpace(rest)
	} else if host, ok := d.agents.(AgentWSKeyLookupHost); ok {
		id, _ = host.LookupReplyIDByWSKey(target)
	}
	if id == callerReplyID {
		return callerReplyID, nil
	}
	if _, ok := d.transcriptOwns(callerReplyID, callerKey, id); !ok {
		return "", ErrTranscriptNotOwned
	}
	return id, nil
}

// transcriptOwns returns the target key from the same snapshot used for
// authorization so a disappearing record cannot defeat output scrubbing.
func (d *Daemon) transcriptOwns(caller, callerKey, target string) (string, bool) {
	if !ValidReplyID(caller) || !ValidReplyID(target) || caller == target {
		return "", false
	}
	snap, ok := d.agentRecord(target)
	if !ok {
		return "", false
	}
	targetKey := snap.WSKey
	if snap.Lead && targetKey != "" && callerKey != "" {
		if host, ok := d.agents.(interface {
			RouterTranscriptOwns(callerID, callerKey, leadID string) bool
		}); ok && host.RouterTranscriptOwns(caller, callerKey, target) {
			return targetKey, true
		}
	}
	// Ordinary ownership walks only upwards from the requested target.
	for depth := 0; snap.Parent != nil && depth < maxMetaLineageDepth; depth++ {
		parent := snap.Parent.ReplyID
		if parent == caller {
			return targetKey, true
		}
		if !ValidReplyID(parent) || parent == target {
			return "", false
		}
		if snap, ok = d.agentRecord(parent); !ok {
			return "", false
		}
	}
	return "", false
}

// transcriptScope is one request's resolved target and retained sources.
type transcriptScope struct {
	caller, id string
	secrets    []string
	live       wsredact.LiveLookup
	ringDir    string      // retained ring dir (hot or archived), "" when none
	audit      auditViewer // nil when the audit store is unavailable
	ringExcl   []string    // ring kinds duplicating audit capture (C1 rule)
	fp         string      // caller/target binding for cursors
}

func (d *Daemon) transcriptScope(caller, callerKey, target string) (transcriptScope, error) {
	caller = strings.TrimSpace(caller)
	if d == nil || !ValidReplyID(caller) {
		return transcriptScope{}, ErrTranscriptNotOwned
	}
	target = strings.TrimSpace(target)
	if target == "" {
		target = caller
	}
	var targetKey string
	if target != caller {
		var ok bool
		targetKey, ok = d.transcriptOwns(caller, callerKey, target)
		if !ok {
			return transcriptScope{}, ErrTranscriptNotOwned
		}
	}
	sc := transcriptScope{caller: caller, id: target, fp: caller + "\x00" + target, live: d.liveTokens()}
	for _, k := range []string{callerKey, d.transcriptWSKey(caller), targetKey} {
		if k = strings.TrimSpace(k); k != "" {
			sc.secrets = append(sc.secrets, k)
		}
	}
	sc.ringDir = d.transcriptRingDir(target)
	sc.audit = d.auditViewerFor()
	if sc.audit != nil {
		sc.ringExcl = transcriptRingDuplicates()
	}
	return sc, nil
}

func (d *Daemon) transcriptWSKey(id string) string {
	snap, _ := d.agentRecord(id)
	return snap.WSKey
}

// transcriptRingDir is the target's retained ring dir: the hot session dir,
// else its archived copy via coldReader (explicit historical access: no ring
// lease, no hot-cache residency). "" when the history expired.
func (d *Daemon) transcriptRingDir(id string) string {
	hot := SessionDir(d.dir, id)
	if st, err := os.Stat(hot); err == nil && st.IsDir() {
		return wslive.RingDir(hot)
	}
	r := pageReader{dir: d.dir, index: d.index, archive: d.archive}.coldReader(id)
	if r.coldID == id && r.coldDir != "" {
		return wslive.RingDir(r.coldDir)
	}
	return ""
}

// transcriptRingDuplicates mirrors wscompact's flattener rule: ring kinds the
// audit stream captures itself are dropped when audit is available.
func transcriptRingDuplicates() []string {
	out := []string{wslive.RingTools, wslive.RingTurn, wslive.RingCompact, wslive.RingPermissionDenied}
	if wsaudit.KindUser.InCaptureScope() {
		out = append(out, wslive.RingUser)
	}
	if wsaudit.KindAssistantText.InCaptureScope() {
		out = append(out, wslive.RingReply)
	}
	return out
}

func (sc transcriptScope) scrub(s string) string {
	if s == "" {
		return s
	}
	return wscompact.Scrub(sc.live.Mask(s), sc.secrets...)
}

// ringIndexed makes the target's ring index current enough to query and
// reports whether it is only partially reconciled.
func (d *Daemon) transcriptRingIndexed(ctx context.Context, sc transcriptScope) (partial bool) {
	if d.convIdx == nil {
		return true
	}
	if d.live.hasOwner(sc.id) {
		d.FlushConvIndexDeltas()
	}
	indexed, _, err := d.convIdx.SessionIndexed(ctx, sc.id)
	if err != nil {
		return true
	}
	if !indexed {
		if sc.ringDir == "" {
			return false
		}
		recs, err := wslive.ReadRingRecordsForReconcile(sc.ringDir)
		if err != nil {
			return true
		}
		return d.convIdx.ReconcileSession(ctx, sc.id, d.sessionWorkspace(sc.id), recs) != nil
	}
	return d.ensureConvSessionIndexed(ctx, sc.id) != nil
}

// transcriptExpired reports that the target's whole history is gone (archive
// expiry / retention): no ring dir, no indexed ring rows, no audit events.
func (d *Daemon) transcriptExpired(ctx context.Context, sc transcriptScope) bool {
	if sc.ringDir != "" {
		return false
	}
	if d.convIdx != nil {
		if indexed, _, err := d.convIdx.SessionIndexed(ctx, sc.id); err != nil || indexed {
			return false
		}
	}
	if sc.audit != nil {
		p, err := readWholeHistory(ctx, sc.audit, sc.id, transcriptAuditQuery(1))
		if err != nil || len(p.Events) > 0 {
			return false
		}
	}
	return true
}

func transcriptStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func transcriptTool(ev *wsaudit.Envelope) string {
	if ev.Kind == wsaudit.KindToolCall || ev.Kind == wsaudit.KindToolResult {
		return ev.Subkind
	}
	return ""
}

// Transcript reads share compaction's renderer but include every retained kind.
func transcriptAuditText(ev wsaudit.Envelope, sc transcriptScope) string {
	return sc.scrub(wscompact.RenderAuditText(ev, sc.secrets))
}

// transcriptRingText renders one ring record as the flattener does; a compact
// marker (the flattener's cut, never an event) falls back to its display text.
func transcriptRingText(rec wslive.RingRecord, sc transcriptScope) string {
	evs := wscompact.FlattenSpan(wscompact.FlattenInput{Ring: []wslive.RingRecord{rec}, Secrets: sc.secrets}).Events()
	if len(evs) == 1 {
		return sc.scrub(evs[0].Text)
	}
	return sc.scrub(wsconvidx.DisplayText(rec.RingEntry))
}
