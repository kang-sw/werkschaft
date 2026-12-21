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
// raw store API (which knows nothing of the side table). It deliberately
// does not infer HumanEdited from content: reads and lean summaries stay
// cheap metadata projections. Protection becomes accurate on mutation —
// mutateDraft runs normalizeHumanAuthoredSide before any service mutation
// (link, tab, AI proposal, …) can overwrite the content.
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

// humanAuthoredContent reports whether cur's current nonempty content
// must be treated as human-authored for AI-proposal protection
// (Decision 4): an AI proposal against such a draft attaches a pending
// diff instead of filling it directly. True when the side row already
// marks a human edit, or when the draft is human-origin, nonempty, and
// carries no AI-authorship marker. The latter covers rows written before
// creation-time content set HumanEdited (side HumanEdited=false with
// LastEditedBy="human") and raw rows without a side row, which
// synthesize LastEditedBy="" (see synthSide) and are covered the same way
// at mutation time. A LastEditedBy="ai" marker excludes the draft: AI
// direct fills of a human-origin empty draft are AI-authored content,
// so a later AI proposal may still fill them directly (with undo).
// AI-origin drafts are never human-authored by creation alone.
func humanAuthoredContent(cur Draft, side DraftSideMeta) bool {
	if draftContentEmpty(cur) {
		return false
	}
	if side.HumanEdited {
		return true
	}
	if side.LastEditedBy == "ai" {
		return false
	}
	return cur.Origin == "human"
}

// normalizeHumanAuthoredSide folds humanAuthoredContent into the side
// row so a legacy or raw human draft becomes durably marked at its
// first service mutation, before the mutation's own apply logic (in
// particular the AI-proposal direct-fill decision) reads the marker.
func normalizeHumanAuthoredSide(cur Draft, side DraftSideMeta) DraftSideMeta {
	if humanAuthoredContent(cur, side) {
		side.HumanEdited = true
		if side.LastEditedBy == "" {
			side.LastEditedBy = "human"
		}
	}
	return side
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
		// A human draft created with populated content (body, subject,
		// recipients or attachments) is human-authored from the start:
		// an AI proposal after linking must attach a pending diff, not
		// overwrite it (Decision 4). Empty human drafts and AI-origin
		// drafts stay unmarked so the direct-fill path (with undo) is
		// preserved for them.
		HumanEdited:  d.Origin == "human" && !draftContentEmpty(d),
		LastEditedBy: d.Origin,
	}
	return d, side, nil
}

// CreateDraftWithSide inserts a draft and its side row atomically at
// revision 1. Attachment blobs must already be committed and owned in the
// draft's scope (see Draft.BlobSHAs); the whole create rolls back otherwise.
func (s *Store) CreateDraftWithSide(ctx context.Context, in NewDraft) (DraftWithSide, error) {
	return s.createDraftWithSide(ctx, in, nil)
}

// CreateAIDraftChecked is CreateAIDraft with a trusted commit-time
// check (see DraftCommitCheck): inside the create transaction, after
// blob validation and before the insert, the source folders for the
// new draft's reply references (plus its source-conversation folder)
// are resolved from current archive state and handed to check. The
// host re-verifies live session/plugin allowlist and per-folder
// grants there, so a thread moved or revoked after the caller's
// pre-check still denies the create with no row written.
func (s *Store) CreateAIDraftChecked(ctx context.Context, in NewDraft, check DraftCommitCheck) (DraftWithSide, error) {
	if strings.TrimSpace(in.AILinkedSessionKey) == "" {
		return DraftWithSide{}, fmt.Errorf("%w: ai draft requires a linked session", ErrInvalidDraft)
	}
	in.Origin = "ai"
	return s.createDraftWithSide(ctx, in, check)
}

func (s *Store) createDraftWithSide(ctx context.Context, in NewDraft, check DraftCommitCheck) (DraftWithSide, error) {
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
		if check != nil {
			folders, err := commitSourceFoldersTx(shielded, tx, d.PluginID, d.WorkspaceExtID,
				d.InReplyTo, d.ReplyThreadID, side.SourceConversationExtID)
			if err != nil {
				return err
			}
			if err := check(folders); err != nil {
				return err
			}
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
