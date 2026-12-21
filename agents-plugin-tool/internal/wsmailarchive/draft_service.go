package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// Draft lifecycle service over the v1 mail_drafts store (no schema bump).
//
// The durable mail_drafts row (Draft) carries content, recipients, the
// pending AI diff and the undo stack. Metadata that has no column in the
// v1 schema — the source conversation identity, the legacy proposal-alias
// state, AI-vs-human edit marks and the send outcome — lives in the
// mail_draft_side table, a lazily created side table (CREATE TABLE IF NOT
// EXISTS on first service use, inside the same transaction as the draft
// write). A version-1 archive without the side table is adopted unchanged
// (adoption only requires the v1 inventory to be present), rows created
// through the raw CreateDraft simply have no side row and read back with
// synthesized defaults, and an older binary ignores the extra table while
// the draft rows themselves stay fully readable: T0/T1 compatible.
//
// Every mutation is one Store transaction: link check, revision CAS,
// content write, blob reference replacement and side upsert commit or roll
// back together, so there is no window between a CAS check and a relink
// (the store mutex plus the single connection serialize writers, and the
// UPDATE predicate repeats revision — and, for AI commits, the session
// link — as belt and braces). Undo snapshots are a bounded stack of prior
// content inside undo_stack_json; they never carry the session link, tab
// state or pending diff, so undo can neither restore a stale privacy link
// nor resurrect a settled item.

const (
	// DraftAliasPending is the alias state of a draft no human action has
	// settled yet (the legacy proposal view reads this as pending).
	DraftAliasPending = "pending"
	// DraftAliasSent marks a draft settled by a successful human send.
	DraftAliasSent = "sent"
	// DraftAliasDismissed marks a draft settled by explicit human deletion.
	DraftAliasDismissed = "dismissed"
)

// MaxDraftUndoSnapshots bounds the per-draft undo stack (oldest dropped).
const MaxDraftUndoSnapshots = 20

var (
	// ErrDraftNoPendingDiff reports apply/discard against a draft with no
	// pending AI diff attached.
	ErrDraftNoPendingDiff = errors.New("wsmailarchive: no pending AI diff")
	// ErrDraftNothingToUndo reports undo against an empty undo stack.
	ErrDraftNothingToUndo = errors.New("wsmailarchive: nothing to undo")
)

// DraftAttachmentRef is one canonical attachment reference on a draft.
// Exactly one payload identity is present: SHA256 names a committed,
// scope-owned archive blob, or ExternalLink+URL is a retained external
// large-file link (metadata only, never fetched). Raw filesystem paths are
// never accepted or stored.
type DraftAttachmentRef struct {
	SHA256       string `json:"sha256,omitempty"`
	Filename     string `json:"filename,omitempty"`
	MIME         string `json:"mime,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	ExternalLink bool   `json:"external_link,omitempty"`
	URL          string `json:"url,omitempty"`
}

// attachmentSHAs returns the committed-blob identities of the ref set
// (external links excluded), in first-seen order.
func attachmentSHAs(refs []DraftAttachmentRef) []string {
	out := []string{}
	seen := map[string]struct{}{}
	for _, r := range refs {
		if r.ExternalLink || r.SHA256 == "" {
			continue
		}
		if _, dup := seen[r.SHA256]; dup {
			continue
		}
		seen[r.SHA256] = struct{}{}
		out = append(out, r.SHA256)
	}
	return out
}

// DraftPendingDiff is the durable form of a pending AI edit. Its JSON
// shape mirrors the wschat PendingAIDiff contract exactly (empty recipient
// vectors are explicit removals and must survive the round trip).
type DraftPendingDiff struct {
	BaseRevision     int64    `json:"base_revision"`
	SessionKey       string   `json:"session_key"`
	Summary          string   `json:"summary,omitempty"`
	ProposedTo       []string `json:"proposed_to"`
	ProposedCC       []string `json:"proposed_cc"`
	ProposedBCC      []string `json:"proposed_bcc"`
	ProposedSubject  string   `json:"proposed_subject"`
	ProposedBody     string   `json:"proposed_body"`
	RecipientChanged bool     `json:"recipient_changed"`
	CreatedAt        string   `json:"created_at"`
}

// DraftSideMeta is the durable side record for one draft. It outlives the
// draft row when the draft is settled (sent or explicitly deleted) so the
// legacy proposal alias (proposal_id == draft_id) keeps resolving to the
// settled state without a second Chat proposal row.
type DraftSideMeta struct {
	DraftID                 string `json:"draft_id"`
	PluginID                string `json:"plugin_id"`
	WorkspaceExtID          string `json:"workspace_ext_id"`
	SourceConversationExtID string `json:"source_conversation_ext_id,omitempty"`
	AliasState              string `json:"alias_state"`
	HumanEdited             bool   `json:"human_edited"`
	AIEdited                bool   `json:"ai_edited"`
	LastEditedBy            string `json:"last_edited_by,omitempty"` // "human" | "ai" | ""
	ClientMsgID             string `json:"client_msg_id,omitempty"`
	ResultExtMsgID          string `json:"result_ext_msg_id,omitempty"`
	CreatedAt               string `json:"created_at"`
	UpdatedAt               string `json:"updated_at"`
}

// EffectiveAliasState folds side state with draft existence: a side row
// still saying pending whose draft row is gone was settled by a raw delete
// (an explicit CAS delete through this service settles the side row
// itself; the raw store delete cannot). Callers resolving the legacy
// alias must use this so a vanished draft never reads as still pending.
func (side DraftSideMeta) EffectiveAliasState(draftExists bool) string {
	if !draftExists && side.AliasState == DraftAliasPending {
		return DraftAliasDismissed
	}
	if side.AliasState == "" {
		return DraftAliasPending
	}
	return side.AliasState
}

// DraftWithSide pairs a draft row with its side metadata.
type DraftWithSide struct {
	Draft Draft
	Side  DraftSideMeta
}

const draftSideTableDDL = `CREATE TABLE IF NOT EXISTS mail_draft_side (
	draft_id                    TEXT PRIMARY KEY,
	plugin_id                   TEXT NOT NULL,
	workspace_ext_id            TEXT NOT NULL,
	source_conversation_ext_id  TEXT NOT NULL DEFAULT '',
	alias_state                 TEXT NOT NULL DEFAULT 'pending' CHECK (alias_state IN ('pending', 'sent', 'dismissed')),
	human_edited                INTEGER NOT NULL DEFAULT 0,
	ai_edited                   INTEGER NOT NULL DEFAULT 0,
	last_edited_by              TEXT NOT NULL DEFAULT '',
	client_msg_id               TEXT NOT NULL DEFAULT '',
	result_ext_msg_id           TEXT NOT NULL DEFAULT '',
	created_at                  TEXT NOT NULL,
	updated_at                  TEXT NOT NULL
)`

const draftSideIndexDDL = `CREATE INDEX IF NOT EXISTS idx_mail_draft_side_scope
	ON mail_draft_side(plugin_id, workspace_ext_id, alias_state)`

const draftSideColumns = `draft_id, plugin_id, workspace_ext_id, source_conversation_ext_id,
	alias_state, human_edited, ai_edited, last_edited_by, client_msg_id, result_ext_msg_id,
	created_at, updated_at`

func ensureDraftSideTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, draftSideTableDDL); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, draftSideIndexDDL)
	return err
}

func scanSideRow(row interface{ Scan(dest ...any) error }) (DraftSideMeta, error) {
	var side DraftSideMeta
	var human, ai int64
	err := row.Scan(&side.DraftID, &side.PluginID, &side.WorkspaceExtID, &side.SourceConversationExtID,
		&side.AliasState, &human, &ai, &side.LastEditedBy, &side.ClientMsgID, &side.ResultExtMsgID,
		&side.CreatedAt, &side.UpdatedAt)
	side.HumanEdited = human != 0
	side.AIEdited = ai != 0
	return side, err
}

func readSideTx(ctx context.Context, tx *sql.Tx, draftID string) (DraftSideMeta, bool, error) {
	side, err := scanSideRow(tx.QueryRowContext(ctx,
		`SELECT `+draftSideColumns+` FROM mail_draft_side WHERE draft_id = ?`, draftID))
	if errors.Is(err, sql.ErrNoRows) {
		return DraftSideMeta{}, false, nil
	}
	if err != nil {
		return DraftSideMeta{}, false, err
	}
	return side, true, nil
}

// synthSide derives default side metadata for a draft created through the
// raw store API (which knows nothing of the side table).
func synthSide(cur Draft) DraftSideMeta {
	return DraftSideMeta{
		DraftID: cur.DraftID, PluginID: cur.PluginID, WorkspaceExtID: cur.WorkspaceExtID,
		AliasState: DraftAliasPending, CreatedAt: cur.CreatedAt, UpdatedAt: cur.UpdatedAt,
	}
}

func upsertSideTx(ctx context.Context, tx *sql.Tx, side DraftSideMeta) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO mail_draft_side(`+draftSideColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(draft_id) DO UPDATE SET
			plugin_id = excluded.plugin_id,
			workspace_ext_id = excluded.workspace_ext_id,
			source_conversation_ext_id = excluded.source_conversation_ext_id,
			alias_state = excluded.alias_state,
			human_edited = excluded.human_edited,
			ai_edited = excluded.ai_edited,
			last_edited_by = excluded.last_edited_by,
			client_msg_id = excluded.client_msg_id,
			result_ext_msg_id = excluded.result_ext_msg_id,
			updated_at = excluded.updated_at`,
		side.DraftID, side.PluginID, side.WorkspaceExtID, side.SourceConversationExtID,
		side.AliasState, boolToInt(side.HumanEdited), boolToInt(side.AIEdited), side.LastEditedBy,
		side.ClientMsgID, side.ResultExtMsgID, side.CreatedAt, side.UpdatedAt)
	return err
}

// --- JSON column helpers -------------------------------------------------

func normalizeRecipients(in []string) []string {
	out := []string{}
	for _, r := range in {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseRecipients(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("%w: bad recipients json", ErrInvalidDraft)
	}
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

func marshalRecipients(in []string) string {
	raw, _ := json.Marshal(normalizeRecipients(in))
	return string(raw)
}

func draftRecipients(d Draft) (to, cc, bcc []string, err error) {
	if to, err = parseRecipients(d.ToJSON); err != nil {
		return nil, nil, nil, err
	}
	if cc, err = parseRecipients(d.CcJSON); err != nil {
		return nil, nil, nil, err
	}
	if bcc, err = parseRecipients(d.BccJSON); err != nil {
		return nil, nil, nil, err
	}
	return to, cc, bcc, nil
}

func parseAttachments(d Draft) ([]DraftAttachmentRef, error) {
	if strings.TrimSpace(d.AttachmentsJSON) == "" {
		return []DraftAttachmentRef{}, nil
	}
	var out []DraftAttachmentRef
	if err := json.Unmarshal([]byte(d.AttachmentsJSON), &out); err != nil {
		return nil, fmt.Errorf("%w: bad attachments json", ErrInvalidDraft)
	}
	if out == nil {
		return []DraftAttachmentRef{}, nil
	}
	return out, nil
}

func marshalAttachments(refs []DraftAttachmentRef) (string, error) {
	if refs == nil {
		refs = []DraftAttachmentRef{}
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return "", fmt.Errorf("%w: attachments: %v", ErrInvalidDraft, err)
	}
	return string(raw), nil
}

func parsePending(d Draft) (*DraftPendingDiff, error) {
	if strings.TrimSpace(d.PendingAIDiffJSON) == "" {
		return nil, nil
	}
	var p DraftPendingDiff
	if err := json.Unmarshal([]byte(d.PendingAIDiffJSON), &p); err != nil {
		return nil, fmt.Errorf("%w: bad pending diff json", ErrInvalidDraft)
	}
	if p.ProposedTo == nil {
		p.ProposedTo = []string{}
	}
	if p.ProposedCC == nil {
		p.ProposedCC = []string{}
	}
	if p.ProposedBCC == nil {
		p.ProposedBCC = []string{}
	}
	return &p, nil
}

type draftUndoSnapshot struct {
	// ResultRevision is the revision the mutation that pushed this
	// snapshot produced. Undo is only valid immediately at that revision:
	// any later edit pushes its own snapshot on top, so the top entry's
	// ResultRevision always equals the current revision in a stack built
	// solely through this service. A mismatch means the stack was written
	// outside the service and undo fails closed.
	ResultRevision int64                `json:"result_revision"`
	To             []string             `json:"to"`
	CC             []string             `json:"cc"`
	BCC            []string             `json:"bcc"`
	Subject        string               `json:"subject"`
	Body           string               `json:"body"`
	Attachments    []DraftAttachmentRef `json:"attachments"`
	ReplyThreadID  string               `json:"reply_thread_id"`
	InReplyTo      string               `json:"in_reply_to"`
}

func parseUndoStack(d Draft) ([]draftUndoSnapshot, error) {
	if strings.TrimSpace(d.UndoStackJSON) == "" {
		return nil, nil
	}
	var out []draftUndoSnapshot
	if err := json.Unmarshal([]byte(d.UndoStackJSON), &out); err != nil {
		return nil, fmt.Errorf("%w: bad undo stack json", ErrInvalidDraft)
	}
	return out, nil
}

func marshalUndoStack(stack []draftUndoSnapshot) (string, error) {
	if stack == nil {
		stack = []draftUndoSnapshot{}
	}
	raw, err := json.Marshal(stack)
	if err != nil {
		return "", fmt.Errorf("%w: undo stack: %v", ErrInvalidDraft, err)
	}
	return string(raw), nil
}

func snapshotOf(d Draft, resultRevision int64) (draftUndoSnapshot, error) {
	to, cc, bcc, err := draftRecipients(d)
	if err != nil {
		return draftUndoSnapshot{}, err
	}
	atts, err := parseAttachments(d)
	if err != nil {
		return draftUndoSnapshot{}, err
	}
	return draftUndoSnapshot{
		ResultRevision: resultRevision, To: to, CC: cc, BCC: bcc,
		Subject: d.Subject, Body: d.Body, Attachments: atts,
		ReplyThreadID: d.ReplyThreadID, InReplyTo: d.InReplyTo,
	}, nil
}

// pushUndo appends the pre-mutation content snapshot, dropping the oldest
// entries beyond MaxDraftUndoSnapshots.
func pushUndo(stack []draftUndoSnapshot, snap draftUndoSnapshot) []draftUndoSnapshot {
	stack = append(stack, snap)
	if len(stack) > MaxDraftUndoSnapshots {
		stack = append([]draftUndoSnapshot{}, stack[len(stack)-MaxDraftUndoSnapshots:]...)
	}
	return stack
}

// retainedSHAs is the blob reference set to store after a content change:
// the new attachments' blobs plus every blob an undo snapshot still
// references, so undo can restore attachments whose blobs would otherwise
// already be orphaned (and unreferenceable) by the edit that removed them.
func retainedSHAs(atts []DraftAttachmentRef, stack []draftUndoSnapshot) []string {
	seen := map[string]struct{}{}
	out := []string{}
	add := func(sha string) {
		if sha == "" {
			return
		}
		if _, dup := seen[sha]; dup {
			return
		}
		seen[sha] = struct{}{}
		out = append(out, sha)
	}
	for _, sha := range attachmentSHAs(atts) {
		add(sha)
	}
	for _, snap := range stack {
		for _, sha := range attachmentSHAs(snap.Attachments) {
			add(sha)
		}
	}
	sort.Strings(out)
	return out
}

func validateAttachmentRefs(refs []DraftAttachmentRef) ([]DraftAttachmentRef, error) {
	out := make([]DraftAttachmentRef, 0, len(refs))
	for _, ref := range refs {
		ref.Filename = strings.TrimSpace(ref.Filename)
		ref.MIME = strings.TrimSpace(ref.MIME)
		if ref.SizeBytes < 0 {
			return nil, fmt.Errorf("%w: attachment size_bytes must be >= 0", ErrInvalidDraft)
		}
		if ref.ExternalLink {
			if ref.SHA256 != "" || strings.TrimSpace(ref.URL) == "" {
				return nil, fmt.Errorf("%w: external attachment requires a url and no sha256", ErrInvalidDraft)
			}
			out = append(out, ref)
			continue
		}
		if strings.TrimSpace(ref.URL) != "" {
			return nil, fmt.Errorf("%w: non-external attachment must not carry a url", ErrInvalidDraft)
		}
		sha, ok := normalizeSHA(ref.SHA256)
		if !ok {
			return nil, fmt.Errorf("%w: malformed attachment sha256 %q", ErrInvalidDraft, ref.SHA256)
		}
		ref.SHA256 = sha
		out = append(out, ref)
	}
	return out, nil
}

func draftContentEmpty(d Draft) bool {
	to, cc, bcc, err := draftRecipients(d)
	if err != nil {
		return false
	}
	atts, err := parseAttachments(d)
	if err != nil {
		return false
	}
	return strings.TrimSpace(d.Subject) == "" && strings.TrimSpace(d.Body) == "" &&
		len(to) == 0 && len(cc) == 0 && len(bcc) == 0 && len(atts) == 0
}

func recipientsChanged(a, b []string) bool {
	if len(a) != len(b) {
		return true
	}
	counts := map[string]int{}
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		counts[v]--
		if counts[v] < 0 {
			return true
		}
	}
	return false
}

// --- creation ------------------------------------------------------------

// NewDraft is the service-level create input: typed fields instead of the
// store row's JSON strings.
type NewDraft struct {
	DraftID                 string
	PluginID                string
	WorkspaceExtID          string
	Origin                  string // "" defaults to "human"
	AILinkedSessionKey      string
	TabOpen                 bool
	HasNoticeDot            bool
	ReplyThreadID           string
	InReplyTo               string
	To                      []string
	CC                      []string
	BCC                     []string
	Subject                 string
	Body                    string
	Attachments             []DraftAttachmentRef
	SourceConversationExtID string
}

func newDraftRow(in NewDraft) (Draft, DraftSideMeta, error) {
	atts, err := validateAttachmentRefs(in.Attachments)
	if err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	attsJSON, err := marshalAttachments(atts)
	if err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	d := Draft{
		DraftID: in.DraftID, PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceExtID,
		Origin: in.Origin, AILinkedSessionKey: in.AILinkedSessionKey,
		TabOpen: in.TabOpen, HasNoticeDot: in.HasNoticeDot,
		ReplyThreadID: in.ReplyThreadID, InReplyTo: in.InReplyTo,
		ToJSON: marshalRecipients(in.To), CcJSON: marshalRecipients(in.CC), BccJSON: marshalRecipients(in.BCC),
		Subject: in.Subject, Body: in.Body, AttachmentsJSON: attsJSON,
	}
	d, err = normalizeDraft(d)
	if err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	if !validID(d.DraftID) {
		d.DraftID = uuid.NewString()
	}
	side := DraftSideMeta{
		DraftID: d.DraftID, PluginID: d.PluginID, WorkspaceExtID: d.WorkspaceExtID,
		SourceConversationExtID: in.SourceConversationExtID,
		AliasState:              DraftAliasPending,
		LastEditedBy:            d.Origin,
	}
	return d, side, nil
}

// CreateDraftWithSide inserts a draft and its side row atomically at
// revision 1. Attachment blobs must already be committed and owned in the
// draft's scope (see Draft.BlobSHAs); the whole create rolls back otherwise.
func (s *Store) CreateDraftWithSide(ctx context.Context, in NewDraft) (DraftWithSide, error) {
	d, side, err := newDraftRow(in)
	if err != nil {
		return DraftWithSide{}, err
	}
	atts, _ := parseAttachments(d)
	shas := attachmentSHAs(atts)
	now := formatArchiveTime(s.nowUTC())
	var out DraftWithSide
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		var exists int64
		if err := tx.QueryRowContext(shielded,
			`SELECT EXISTS(SELECT 1 FROM mail_drafts WHERE draft_id = ?)`, d.DraftID).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return fmt.Errorf("%w: %q", ErrDraftExists, d.DraftID)
		}
		if err := requireScopeOwnedBlobsTx(shielded, tx, d.PluginID, d.WorkspaceExtID, shas); err != nil {
			return err
		}
		row := d
		row.Revision = 1
		row.CreatedAt, row.UpdatedAt = now, now
		row.BlobSHAs = []string{}
		if err := insertDraftRowTx(shielded, tx, row, shas); err != nil {
			return err
		}
		row.BlobSHAs = append(row.BlobSHAs, shas...)
		side.CreatedAt, side.UpdatedAt = now, now
		if err := upsertSideTx(shielded, tx, side); err != nil {
			return err
		}
		out = DraftWithSide{Draft: row, Side: side}
		return nil
	})
	if err != nil {
		return DraftWithSide{}, err
	}
	return out, nil
}

// CreateAIDraft is CreateDraftWithSide for AI-initiated drafts: origin is
// forced to "ai" and the session link must be nonblank (byte-exact). The
// caller (host layer) owns the authorization checks; this is the store
// level belt and braces so a linked draft can never be minted unlinked.
func (s *Store) CreateAIDraft(ctx context.Context, in NewDraft) (DraftWithSide, error) {
	if strings.TrimSpace(in.AILinkedSessionKey) == "" {
		return DraftWithSide{}, fmt.Errorf("%w: ai draft requires a linked session", ErrInvalidDraft)
	}
	in.Origin = "ai"
	return s.CreateDraftWithSide(ctx, in)
}

// --- reads ---------------------------------------------------------------

func draftWithSideTx(ctx context.Context, tx *sql.Tx, d Draft) (DraftWithSide, error) {
	side, ok, err := readSideTx(ctx, tx, d.DraftID)
	if err != nil {
		return DraftWithSide{}, err
	}
	if !ok {
		side = synthSide(d)
	}
	return DraftWithSide{Draft: d, Side: side}, nil
}

func getDraftRowTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, draftID string, linkedSession *string) (Draft, bool, error) {
	query := `SELECT ` + draftColumns + ` FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`
	args := []any{draftID, pluginID, workspaceExtID}
	if linkedSession != nil {
		query += ` AND ai_linked_session_key = ?`
		args = append(args, *linkedSession)
	}
	d, err := scanDraftRow(tx.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, false, nil
	}
	if err != nil {
		return Draft{}, false, err
	}
	return d, true, nil
}

// GetDraftWithSide returns the draft and its side metadata in scope, with
// blob references populated. A draft created outside this service reads
// back with synthesized side defaults.
func (s *Store) GetDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string) (DraftWithSide, bool, error) {
	return s.getDraftWithSide(ctx, pluginID, workspaceExtID, draftID, nil)
}

// GetLinkedDraftWithSide is GetDraftWithSide filtered in SQL by the exact
// session link: a draft linked to another session (or unlinked) is
// indistinguishable from an absent one, and its content is never read.
func (s *Store) GetLinkedDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID, sessionKey string) (DraftWithSide, bool, error) {
	if strings.TrimSpace(sessionKey) == "" {
		return DraftWithSide{}, false, nil
	}
	return s.getDraftWithSide(ctx, pluginID, workspaceExtID, draftID, &sessionKey)
}

func (s *Store) getDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string, linkedSession *string) (DraftWithSide, bool, error) {
	var out DraftWithSide
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		found = false
		d, ok, err := getDraftRowTx(shielded, tx, pluginID, workspaceExtID, draftID, linkedSession)
		if err != nil || !ok {
			return err
		}
		shas, err := draftBlobsTx(shielded, tx, d.DraftID)
		if err != nil {
			return err
		}
		d.BlobSHAs = shas
		out, err = draftWithSideTx(shielded, tx, d)
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	return out, found, err
}

// ListDraftsWithSideBounded lists drafts newest-first under an SQL LIMIT
// with side metadata joined in the same query. Blob references are not
// hydrated. With linkedOnly set, only drafts linked to exactly
// sessionKey are read (the filter is in SQL).
func (s *Store) ListDraftsWithSideBounded(ctx context.Context, pluginID, workspaceExtID, sessionKey string, linkedOnly bool, limit int) ([]DraftWithSide, error) {
	limit = normalizeDraftListLimit(limit)
	if linkedOnly && strings.TrimSpace(sessionKey) == "" {
		return []DraftWithSide{}, nil
	}
	where := `d.plugin_id = ? AND d.workspace_ext_id = ?`
	args := []any{pluginID, workspaceExtID}
	if linkedOnly {
		where += ` AND d.ai_linked_session_key = ?`
		args = append(args, sessionKey)
	}
	args = append(args, limit)
	out := []DraftWithSide{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		out = out[:0]
		rows, err := tx.QueryContext(shielded, `
			SELECT `+prefixedColumns(draftColumns, "d")+`, `+prefixedSideColumns("s")+`
			FROM mail_drafts d
			LEFT JOIN mail_draft_side s ON s.draft_id = d.draft_id
			WHERE `+where+`
			ORDER BY d.updated_at DESC, d.draft_id ASC LIMIT ?`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			combined, err := scanDraftWithSideRow(rows)
			if err != nil {
				return err
			}
			out = append(out, combined)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func prefixedColumns(columns, prefix string) string {
	normalized := strings.NewReplacer("\n", " ", "\t", " ").Replace(columns)
	parts := strings.Split(normalized, ", ")
	for i := range parts {
		parts[i] = prefix + "." + strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ", ")
}

func prefixedSideColumns(prefix string) string {
	return prefixedColumns(draftSideColumns, prefix)
}

func scanDraftWithSideRow(row interface{ Scan(dest ...any) error }) (DraftWithSide, error) {
	var d Draft
	var tabOpen, notice int64
	var sideID, sidePlugin, sideWS, sideCreated, sideUpdated sql.NullString
	var sideSource, sideAlias, sideLast, sideClient, sideResult sql.NullString
	var sideHuman, sideAI sql.NullInt64
	err := row.Scan(
		&d.DraftID, &d.PluginID, &d.WorkspaceExtID, &d.Revision, &d.Origin,
		&d.AILinkedSessionKey, &tabOpen, &notice, &d.ReplyThreadID, &d.InReplyTo,
		&d.ToJSON, &d.CcJSON, &d.BccJSON, &d.Subject, &d.Body, &d.AttachmentsJSON,
		&d.PendingAIDiffJSON, &d.UndoStackJSON, &d.CreatedAt, &d.UpdatedAt,
		&sideID, &sidePlugin, &sideWS, &sideSource, &sideAlias, &sideHuman, &sideAI,
		&sideLast, &sideClient, &sideResult, &sideCreated, &sideUpdated)
	if err != nil {
		return DraftWithSide{}, err
	}
	d.TabOpen = tabOpen != 0
	d.HasNoticeDot = notice != 0
	d.BlobSHAs = []string{}
	out := DraftWithSide{Draft: d}
	if !sideID.Valid {
		out.Side = synthSide(d)
		return out, nil
	}
	out.Side = DraftSideMeta{
		DraftID: sideID.String, PluginID: sidePlugin.String, WorkspaceExtID: sideWS.String,
		SourceConversationExtID: sideSource.String, AliasState: sideAlias.String,
		HumanEdited: sideHuman.Int64 != 0, AIEdited: sideAI.Int64 != 0,
		LastEditedBy: sideLast.String, ClientMsgID: sideClient.String, ResultExtMsgID: sideResult.String,
		CreatedAt: sideCreated.String, UpdatedAt: sideUpdated.String,
	}
	return out, nil
}

// LookupDraftSide resolves a draft_id alone (the legacy proposal alias is
// keyed by draft_id globally) to its side metadata plus whether the draft
// row still exists. No scope is taken: the side row itself carries scope.
func (s *Store) LookupDraftSide(ctx context.Context, draftID string) (DraftSideMeta, bool, error) {
	var side DraftSideMeta
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		row, ok, err := readSideTx(shielded, tx, draftID)
		if err != nil || !ok {
			return err
		}
		side, found = row, true
		return nil
	})
	return side, found, err
}

// DraftExists reports whether a draft row with this ID exists in any scope.
func (s *Store) DraftExists(ctx context.Context, draftID string) (bool, error) {
	var exists bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var n int64
		if err := tx.QueryRowContext(shielded,
			`SELECT EXISTS(SELECT 1 FROM mail_drafts WHERE draft_id = ?)`, draftID).Scan(&n); err != nil {
			return err
		}
		exists = n != 0
		return nil
	})
	return exists, err
}

// --- transactional mutation core -----------------------------------------

// mutateDraft runs one revision-checked mutation in a single transaction:
// scope-exact read, optional exact-link check, revision CAS, apply, blob
// validation, the beforeCommit hook, then the UPDATE whose predicate
// repeats revision (and link, for AI commits). expectedLink non-nil means
// "the stored ai_linked_session_key must equal this value" — checked
// BEFORE the revision so a foreign session learns nothing (no conflict
// revision, no not-found distinction). beforeCommit runs inside the
// transaction after apply: it must be replay-safe (the store replays on
// SQLITE_BUSY), fast, and must never call back into this Store (the store
// mutex is held). Reading other stores boundedly (the host's folder-grant
// prefs) is the intended use, mirroring CreateProposal's BeforeCommit.
func (s *Store) mutateDraft(
	ctx context.Context,
	pluginID, workspaceExtID, draftID string,
	expectedRevision int64,
	expectedLink *string,
	beforeCommit func(ctx context.Context, tx *sql.Tx) error,
	apply func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error),
) (DraftWithSide, error) {
	if expectedRevision < 1 {
		return DraftWithSide{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	now := formatArchiveTime(s.nowUTC())
	var out DraftWithSide
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		cur, ok, err := getDraftRowTx(shielded, tx, pluginID, workspaceExtID, draftID, nil)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, draftID, pluginID, workspaceExtID)
		}
		if expectedLink != nil && cur.AILinkedSessionKey != *expectedLink {
			return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftAccessDenied, draftID, pluginID, workspaceExtID)
		}
		if cur.Revision != expectedRevision {
			return &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
		}
		side, hasSide, err := readSideTx(shielded, tx, cur.DraftID)
		if err != nil {
			return err
		}
		if !hasSide {
			side = synthSide(cur)
		}
		next, nextSide, err := apply(cur, side)
		if err != nil {
			return err
		}
		if next.DraftID != cur.DraftID || next.PluginID != cur.PluginID || next.WorkspaceExtID != cur.WorkspaceExtID {
			return fmt.Errorf("%w: mutation must not move a draft across scope", ErrInvalidDraft)
		}
		if expectedLink != nil && next.AILinkedSessionKey != *expectedLink {
			return fmt.Errorf("%w: AI mutation must not change the session link", ErrInvalidDraft)
		}
		next, err = normalizeDraft(next)
		if err != nil {
			return err
		}
		var shas []string
		if next.BlobSHAs != nil {
			shas, err = normalizeBlobs(next.BlobSHAs)
			if err != nil {
				return err
			}
			if err := requireScopeOwnedBlobsTx(shielded, tx, cur.PluginID, cur.WorkspaceExtID, shas); err != nil {
				return err
			}
		}
		if beforeCommit != nil {
			if err := beforeCommit(shielded, tx); err != nil {
				return err
			}
		}
		query := `
			UPDATE mail_drafts SET origin = ?, ai_linked_session_key = ?, tab_open = ?, has_notice_dot = ?,
				reply_thread_id = ?, in_reply_to = ?, to_json = ?, cc_json = ?, bcc_json = ?,
				subject = ?, body = ?, attachments_json = ?, pending_ai_diff_json = ?, undo_stack_json = ?,
				revision = revision + 1, updated_at = ?
			WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ? AND revision = ?`
		args := []any{
			next.Origin, next.AILinkedSessionKey, boolToInt(next.TabOpen), boolToInt(next.HasNoticeDot),
			next.ReplyThreadID, next.InReplyTo, emptyDefault(next.ToJSON, "[]"), emptyDefault(next.CcJSON, "[]"),
			emptyDefault(next.BccJSON, "[]"), next.Subject, next.Body, emptyDefault(next.AttachmentsJSON, "[]"),
			next.PendingAIDiffJSON, emptyDefault(next.UndoStackJSON, "[]"), now,
			cur.DraftID, cur.PluginID, cur.WorkspaceExtID, expectedRevision,
		}
		if expectedLink != nil {
			query += ` AND ai_linked_session_key = ?`
			args = append(args, *expectedLink)
		}
		res, err := tx.ExecContext(shielded, query, args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
		}
		if shas != nil {
			if err := replaceDraftBlobsTx(shielded, tx, cur.DraftID, shas); err != nil {
				return err
			}
			next.BlobSHAs = append([]string{}, shas...)
		} else {
			refs, err := draftBlobsTx(shielded, tx, cur.DraftID)
			if err != nil {
				return err
			}
			next.BlobSHAs = refs
		}
		next.Revision = expectedRevision + 1
		next.CreatedAt = cur.CreatedAt
		next.UpdatedAt = now
		nextSide.UpdatedAt = now
		if nextSide.CreatedAt == "" {
			nextSide.CreatedAt = side.CreatedAt
		}
		if err := upsertSideTx(shielded, tx, nextSide); err != nil {
			return err
		}
		out = DraftWithSide{Draft: next, Side: nextSide}
		return nil
	})
	if err != nil {
		return DraftWithSide{}, err
	}
	return out, nil
}

func applyContent(next *Draft, to, cc, bcc []string, subject, body string, atts []DraftAttachmentRef, replyThreadID, inReplyTo string) error {
	attsJSON, err := marshalAttachments(atts)
	if err != nil {
		return err
	}
	next.ToJSON = marshalRecipients(to)
	next.CcJSON = marshalRecipients(cc)
	next.BccJSON = marshalRecipients(bcc)
	next.Subject = subject
	next.Body = body
	next.AttachmentsJSON = attsJSON
	next.ReplyThreadID = replyThreadID
	next.InReplyTo = inReplyTo
	return nil
}

// DraftContentEdit is a human content patch: nil fields keep the current
// value, non-nil fields replace it (an explicit empty recipient list or
// attachment set clears that field — removals are never mishandled as
// "unspecified").
type DraftContentEdit struct {
	Subject       *string
	Body          *string
	To            *[]string
	CC            *[]string
	BCC           *[]string
	ReplyThreadID *string
	InReplyTo     *string
	Attachments   *[]DraftAttachmentRef
}

// EditDraft applies a human content edit at expectedRevision: pushes an
// undo snapshot of the prior content, marks the draft human-edited, and
// preserves the session link, tab state and any pending AI diff (whose
// base revision now simply no longer matches, so a stale apply fails).
func (s *Store) EditDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, edit DraftContentEdit) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			to, cc, bcc, err := draftRecipients(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if edit.To != nil {
				to = normalizeRecipients(*edit.To)
			}
			if edit.CC != nil {
				cc = normalizeRecipients(*edit.CC)
			}
			if edit.BCC != nil {
				bcc = normalizeRecipients(*edit.BCC)
			}
			subject, body := cur.Subject, cur.Body
			if edit.Subject != nil {
				subject = *edit.Subject
			}
			if edit.Body != nil {
				body = *edit.Body
			}
			replyThreadID, inReplyTo := cur.ReplyThreadID, cur.InReplyTo
			if edit.ReplyThreadID != nil {
				replyThreadID = *edit.ReplyThreadID
			}
			if edit.InReplyTo != nil {
				inReplyTo = *edit.InReplyTo
			}
			if edit.Attachments != nil {
				atts, err = validateAttachmentRefs(*edit.Attachments)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
			}
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			snap, err := snapshotOf(cur, expectedRevision+1)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack = pushUndo(stack, snap)
			next := cur
			if err := applyContent(&next, to, cc, bcc, subject, body, atts, replyThreadID, inReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.BlobSHAs = retainedSHAs(atts, stack)
			side.HumanEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// SetDraftTabOpen is the close/open-tab mutation: revision-checked, but
// never a delete and never linked to undo. Opening clears the notice dot;
// closing preserves it (the drafts list still signals the unread AI tab).
func (s *Store) SetDraftTabOpen(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, open bool) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.TabOpen = open
			if open {
				next.HasNoticeDot = false
			}
			next.BlobSHAs = nil
			return next, side, nil
		})
}

func validSessionKey(key string) bool {
	return strings.TrimSpace(key) != "" && key == strings.TrimSpace(key)
}

// LinkDraft attaches the draft to exactly sessionKey (human action).
// A privacy transition invalidates any pending AI diff: the pending
// proposal was made under the old link and must never become applyable
// under a different one. Link changes are not undoable.
func (s *Store) LinkDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, sessionKey string) (DraftWithSide, error) {
	if !validSessionKey(sessionKey) {
		return DraftWithSide{}, fmt.Errorf("%w: session key must be nonblank without surrounding whitespace", ErrInvalidDraft)
	}
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.AILinkedSessionKey = sessionKey
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// UnlinkDraft detaches the draft from its AI session (human action),
// making it private. Like LinkDraft it clears any pending AI diff and is
// not undoable.
func (s *Store) UnlinkDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.AILinkedSessionKey = ""
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// ApplyPendingDraftDiff lands the pending AI proposal on the draft. The
// caller's expected revision must be current, and the pending diff's
// base revision must be exactly one behind it (the proposal commit's own
// revision): any later mutation makes the diff stale and the apply fails
// with a revision conflict (the draft and the pending diff are left
// untouched; a fresh proposal is required).
// Landing pushes an undo snapshot (so the apply itself is undoable) and
// marks the content AI-edited.
func (s *Store) ApplyPendingDraftDiff(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			pending, err := parsePending(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if pending == nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNoPendingDiff, draftID)
			}
			// The pending diff was attached at BaseRevision and its own
			// commit produced BaseRevision+1. Any later mutation (human
			// edit, tab change, another proposal) moves past that, making
			// the diff stale: apply then conflicts and changes nothing.
			if pending.BaseRevision != cur.Revision-1 {
				return Draft{}, DraftSideMeta{}, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: pending.BaseRevision + 1}
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			snap, err := snapshotOf(cur, expectedRevision+1)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack = pushUndo(stack, snap)
			next := cur
			if err := applyContent(&next, pending.ProposedTo, pending.ProposedCC, pending.ProposedBCC,
				pending.ProposedSubject, pending.ProposedBody, atts, cur.ReplyThreadID, cur.InReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = retainedSHAs(atts, stack)
			side.AIEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// DiscardPendingDraftDiff drops the pending AI proposal without touching
// content. It is revision-checked, pushes no undo snapshot and does not
// settle the alias.
func (s *Store) DiscardPendingDraftDiff(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			pending, err := parsePending(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if pending == nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNoPendingDiff, draftID)
			}
			next := cur
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// UndoDraft restores the newest undo snapshot's content at
// expectedRevision. The snapshot's ResultRevision must equal the current
// revision (matching-revision undo); undo restores content only — never
// the session link, tab state or a pending diff (any pending diff is
// cleared, since its base no longer describes the content) — and it can
// never un-send a settled draft because settled drafts no longer exist.
func (s *Store) UndoDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if len(stack) == 0 {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNothingToUndo, draftID)
			}
			top := stack[len(stack)-1]
			if top.ResultRevision != cur.Revision {
				return Draft{}, DraftSideMeta{}, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: cur.Revision}
			}
			stack = stack[:len(stack)-1]
			next := cur
			if err := applyContent(&next, top.To, top.CC, top.BCC, top.Subject, top.Body,
				top.Attachments, top.ReplyThreadID, top.InReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = retainedSHAs(top.Attachments, stack)
			side.HumanEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// settleDraftTx deletes the draft row (CAS) and settles its side row in
// the same transaction, so the legacy alias resolves to the settled state
// immediately and atomically with the draft's disappearance.
func (s *Store) settleDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, settle func(side DraftSideMeta) DraftSideMeta) (DraftSideMeta, error) {
	if expectedRevision < 1 {
		return DraftSideMeta{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	now := formatArchiveTime(s.nowUTC())
	var out DraftSideMeta
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		cur, ok, err := getDraftRowTx(shielded, tx, pluginID, workspaceExtID, draftID, nil)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, draftID, pluginID, workspaceExtID)
		}
		if cur.Revision != expectedRevision {
			return &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
		}
		side, hasSide, err := readSideTx(shielded, tx, cur.DraftID)
		if err != nil {
			return err
		}
		if !hasSide {
			side = synthSide(cur)
		}
		if _, err := deleteDraftTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, true); err != nil {
			return err
		}
		side = settle(side)
		side.UpdatedAt = now
		if err := upsertSideTx(shielded, tx, side); err != nil {
			return err
		}
		out = side
		return nil
	})
	if err != nil {
		return DraftSideMeta{}, err
	}
	return out, nil
}

// DeleteDraftWithSide is the explicit, CAS-guarded permanent delete: the
// draft row and its blob references go away (orphaned blobs collected),
// and the side row settles the alias as dismissed.
func (s *Store) DeleteDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftSideMeta, error) {
	return s.settleDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, func(side DraftSideMeta) DraftSideMeta {
		side.AliasState = DraftAliasDismissed
		return side
	})
}

// SettleDraftSent records a completed human send against a draft and
// removes the draft row in the same CAS transaction. Send retries are
// idempotent because the host derives the adapter client_msg_id
// deterministically from the draft ID; a retry after a crash between the
// adapter send and this settle re-derives the same client_msg_id, gets
// the committed result back without a second adapter send, and settles.
func (s *Store) SettleDraftSent(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, clientMsgID, resultExtMsgID string) (DraftSideMeta, error) {
	return s.settleDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, func(side DraftSideMeta) DraftSideMeta {
		side.AliasState = DraftAliasSent
		side.ClientMsgID = clientMsgID
		side.ResultExtMsgID = resultExtMsgID
		return side
	})
}

// --- AI proposals ----------------------------------------------------------

// DraftAIProposal is one AI edit proposal against a linked draft. Nil
// fields keep the draft's current values; non-nil recipient slices are
// the full proposed vectors (explicit removals included).
type DraftAIProposal struct {
	Summary string
	Subject *string
	Body    *string
	To      *[]string
	CC      *[]string
	BCC     *[]string
}

// DraftCommitCheck is invoked inside the propose transaction, after the
// link+revision checks and immediately before the write, with the source
// folder IDs resolved from the draft's reply references inside that same
// transaction. It mirrors CreateProposal's BeforeCommit: replay-safe,
// fast, and must not call back into the archive Store. Returning an error
// aborts the proposal with no write.
type DraftCommitCheck func(sourceFolderIDs []string) error

// ProposeDraftEdit records one AI edit against the draft linked to exactly
// sessionKey at expectedRevision. If the draft is empty or untouched by
// the human, the proposal fills it immediately (pushing an undo snapshot)
// and directFill reports true. Otherwise it attaches a pending diff whose
// base_revision is the current revision; RecipientChanged compares the
// full proposed recipient vectors against the current ones.
//
// The commit-time source folders are re-resolved inside the mutation
// transaction (so a thread moved or revoked after the caller's pre-check
// is seen in its current folders) and handed to check for the host's
// per-folder grant re-check.
func (s *Store) ProposeDraftEdit(ctx context.Context, pluginID, workspaceExtID, draftID, sessionKey string, expectedRevision int64, proposal DraftAIProposal, check DraftCommitCheck) (DraftWithSide, bool, error) {
	if !validSessionKey(sessionKey) {
		return DraftWithSide{}, false, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftAccessDenied, draftID, pluginID, workspaceExtID)
	}
	directFill := false
	out, err := s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, &sessionKey,
		func(txCtx context.Context, tx *sql.Tx) error {
			if check == nil {
				return nil
			}
			// Re-resolve inside this transaction from the stored refs.
			// The row was just read in this tx; re-reading the two ref
			// columns keeps this hook independent of apply ordering.
			var inReplyTo, replyThreadID string
			if err := tx.QueryRowContext(txCtx,
				`SELECT in_reply_to, reply_thread_id FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
				draftID, pluginID, workspaceExtID).Scan(&inReplyTo, &replyThreadID); err != nil {
				return err
			}
			folders := []string{}
			if strings.TrimSpace(inReplyTo) != "" || strings.TrimSpace(replyThreadID) != "" {
				ids, err := sourceFoldersByReplyTx(txCtx, tx, pluginID, workspaceExtID, inReplyTo, replyThreadID)
				if err != nil {
					return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftAccessDenied, draftID, pluginID, workspaceExtID)
				}
				folders = ids
			}
			return check(folders)
		},
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			to, cc, bcc, err := draftRecipients(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			proposedTo, proposedCC, proposedBCC := to, cc, bcc
			if proposal.To != nil {
				proposedTo = normalizeRecipients(*proposal.To)
			}
			if proposal.CC != nil {
				proposedCC = normalizeRecipients(*proposal.CC)
			}
			if proposal.BCC != nil {
				proposedBCC = normalizeRecipients(*proposal.BCC)
			}
			subject, body := cur.Subject, cur.Body
			if proposal.Subject != nil {
				subject = *proposal.Subject
			}
			if proposal.Body != nil {
				body = *proposal.Body
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next := cur
			if draftContentEmpty(cur) || !side.HumanEdited {
				stack, err := parseUndoStack(cur)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				snap, err := snapshotOf(cur, expectedRevision+1)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				stack = pushUndo(stack, snap)
				if err := applyContent(&next, proposedTo, proposedCC, proposedBCC, subject, body, atts, cur.ReplyThreadID, cur.InReplyTo); err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				undoJSON, err := marshalUndoStack(stack)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				next.UndoStackJSON = undoJSON
				next.PendingAIDiffJSON = ""
				next.BlobSHAs = retainedSHAs(atts, stack)
				side.AIEdited = true
				side.LastEditedBy = "ai"
				directFill = true
				return next, side, nil
			}
			pending := DraftPendingDiff{
				BaseRevision: cur.Revision, SessionKey: sessionKey, Summary: proposal.Summary,
				ProposedTo: proposedTo, ProposedCC: proposedCC, ProposedBCC: proposedBCC,
				ProposedSubject: subject, ProposedBody: body,
				RecipientChanged: recipientsChanged(proposedTo, to) || recipientsChanged(proposedCC, cc) || recipientsChanged(proposedBCC, bcc),
				CreatedAt:        formatArchiveTime(s.nowUTC()),
			}
			raw, err := json.Marshal(pending)
			if err != nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: pending diff: %v", ErrInvalidDraft, err)
			}
			next.PendingAIDiffJSON = string(raw)
			next.BlobSHAs = nil
			directFill = false
			return next, side, nil
		})
	if err != nil {
		return DraftWithSide{}, false, err
	}
	return out, directFill, nil
}

// sourceFoldersByReplyTx is SourceFoldersByReply bound to an existing
// transaction, returning folder IDs. It mirrors the public lookup's
// semantics exactly (same resolver, same fail-closed reference checks) so
// commit-time resolution inside a draft mutation sees the same folders a
// pre-check would, at the transaction's serialization point. The temp
// fallback map is dropped before returning success.
func sourceFoldersByReplyTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, inReplyTo, replyThreadID string) ([]string, error) {
	if inReplyTo != "" && !validID(inReplyTo) {
		return nil, fmt.Errorf("%w: in_reply_to is blank", ErrInvalidThreadQuery)
	}
	if replyThreadID != "" && !validID(replyThreadID) {
		return nil, fmt.Errorf("%w: reply_thread_id is blank", ErrInvalidThreadQuery)
	}
	hasParent, hasThread := inReplyTo != "", replyThreadID != ""
	if !hasParent && !hasThread {
		return nil, fmt.Errorf("%w: in_reply_to or reply_thread_id is required", ErrInvalidThreadQuery)
	}
	workspaceWhere, workspaceArgs := threadWorkspaceScope(pluginID, workspaceExtID)
	resolver, err := populateThreadFallbackMap(ctx, tx, pluginID, workspaceExtID,
		"mail_archive_messages m", workspaceWhere, workspaceArgs)
	if err != nil {
		return nil, err
	}
	dropTemp := func() {
		_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+threadFallbackMapTable)
	}
	targetsSet := map[string]bool{}
	addTarget := func(id string) {
		if validID(id) {
			targetsSet[id] = true
		}
	}
	threadMessageFound := false
	if hasParent {
		node, err := resolver.node(inReplyTo)
		if err != nil {
			dropTemp()
			return nil, err
		}
		if !node.found {
			dropTemp()
			return nil, fmt.Errorf("%w: in_reply_to %q does not resolve in scope", ErrInvalidThreadQuery, inReplyTo)
		}
		root, err := resolver.walk(inReplyTo, node)
		if err != nil {
			dropTemp()
			return nil, err
		}
		addTarget(root)
	}
	if hasThread {
		addTarget(replyThreadID)
		node, err := resolver.node(replyThreadID)
		if err != nil {
			dropTemp()
			return nil, err
		}
		if node.found {
			threadMessageFound = true
			root, err := resolver.walk(replyThreadID, node)
			if err != nil {
				dropTemp()
				return nil, err
			}
			addTarget(root)
		}
	}
	if len(targetsSet) == 0 {
		dropTemp()
		return nil, fmt.Errorf("%w: reply references do not resolve in scope", ErrInvalidThreadQuery)
	}
	targets := make([]string, 0, len(targetsSet))
	for target := range targetsSet {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	memberArgs := append([]any{}, workspaceArgs...)
	for _, target := range targets {
		memberArgs = append(memberArgs, target)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT (`+threadIDExprSQL+`) AS tid, m.folder_ext_id
		FROM mail_archive_messages m
		WHERE `+workspaceWhere+` AND (`+threadIDExprSQL+`) IN (`+placeholders(len(targets))+`)`,
		memberArgs...)
	if err != nil {
		dropTemp()
		return nil, err
	}
	folders := map[string]struct{}{}
	hits := map[string]bool{}
	for rows.Next() {
		var tid, folder string
		if err := rows.Scan(&tid, &folder); err != nil {
			rows.Close()
			dropTemp()
			return nil, err
		}
		hits[tid] = true
		if validID(folder) {
			folders[folder] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		dropTemp()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		dropTemp()
		return nil, err
	}
	if hasThread && !threadMessageFound && !hits[replyThreadID] {
		dropTemp()
		return nil, fmt.Errorf("%w: reply_thread_id %q does not resolve in scope", ErrInvalidThreadQuery, replyThreadID)
	}
	dropTemp()
	out := make([]string, 0, len(folders))
	for folderExtID := range folders {
		out = append(out, folderExtID)
	}
	sort.Strings(out)
	return out, nil
}
