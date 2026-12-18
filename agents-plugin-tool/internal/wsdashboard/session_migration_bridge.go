package wsdashboard

import "context"

// SessionMigrationBridge is the daemon seam behind the session rail's
// cross-workspace Clone/Move routes. wsdashboard cannot import wsagent; the
// agent runner implements it (cmd/ws-mcp wires it). A nil bridge disables
// the routes (404). Target enumeration and target-root admission stay in
// wsdashboard (the rail view); the bridge only inspects and migrates the
// source session.
type SessionMigrationBridge interface {
	// SessionMigrationReadiness inspects sourceReplyID without changing it:
	// eligibility (an open, top-level, non-companion hosted lead that no Move
	// retired), Clone's snapshot boundary and Move's active-resource guard.
	// An unknown session answers Eligible=false, Ineligible=MigrationUnknown
	// and a nil error; an error means the inspection itself failed.
	SessionMigrationReadiness(ctx context.Context, sourceReplyID string) (SessionMigrationReadiness, error)
	// ExecuteSessionMigration re-validates readiness for req.Mode, then
	// creates a fresh destination hosted lead at req.TargetRoot seeded from
	// the source (checkpoint, whiteboard, attachments, agenda, identity
	// notice). For MigrationMove it also moves the source's pending mail,
	// records the redirect tombstone and retires the source for good. Any
	// failure removes the partial destination and leaves the source
	// untouched. The caller has passed TrustedWrite and validated
	// TargetRoot against the live rail targets. A refusal implements
	// interface{ HTTPStatus() int }; a readiness refusal is a
	// *SessionMigrationRefusal.
	ExecuteSessionMigration(ctx context.Context, req SessionMigrationRequest) (SessionMigrationResult, error)
}

// SessionMigrationJobs extends a runner with durable dashboard admission.
// Existing direct callers can still execute a migration to completion.
// The dashboard installs the wake callback before starting the runner.
type SessionMigrationJobs interface {
	AdmitSessionMigration(context.Context, SessionMigrationRequest) (SessionMigrationResult, error)
	SessionMigrationViews() []SessionMigrationView
	SetSessionMigrationWake(func())
}

// SessionMigrationView is a bounded RAM projection. It never exposes keys,
// checkpoint evidence, or durable continuity data to a dashboard client.
type SessionMigrationView struct {
	JobID, SourceReplyID, ReplyID string
	Root, Label, Status           string
	Mode                          SessionMigrationMode
	Fallback                      bool
	// UpdatedAt is the unix-millisecond terminal transition time for a
	// completed/failed/canceled view (zero for active or unknown). The
	// dashboard bounds terminal notices and interim rows with it.
	UpdatedAt int64
}

const (
	MigrationPreparing   = "preparing"
	MigrationSummarizing = "summarizing"
	MigrationPublishing  = "publishing"
	MigrationCompleted   = "completed"
	MigrationCanceled    = "canceled"
	MigrationFailed      = "failed"
)

// SessionMigrationMode selects Clone or Move.
type SessionMigrationMode string

const (
	// MigrationClone keeps the source alive and unmodified.
	MigrationClone SessionMigrationMode = "clone"
	// MigrationMove retires the source for good and redirects its mailbox.
	MigrationMove SessionMigrationMode = "move"
)

// Ineligible reason codes (SessionMigrationReadiness.Ineligible). The JSON
// wire carries the code; the dashboard localizes it.
const (
	MigrationUnknown   = "unknown"    // no such session
	MigrationNotHosted = "not_hosted" // a terminal (CLI) session or a non-lead
	MigrationChild     = "child"      // a spawned child conversation
	MigrationCompanion = "companion"  // a companion or mini-assistant session
	MigrationClosed    = "closed"     // closed; reopen it first
	MigrationRetired   = "retired"    // already retired by a Move
)

// Blocker kinds (SessionMigrationBlocker.Kind). Clone checks only the
// snapshot boundary kinds (turn, compacting, holding, transition); Move
// checks every kind.
const (
	BlockTurn         = "turn"          // an open or busy turn
	BlockCompacting   = "compacting"    // a compaction is queued, running or rotating
	BlockHolding      = "holding"       // a held turn result awaits children
	BlockTransition   = "transition"    // unparking, expiring, closing or migrating
	BlockApprovals    = "approvals"     // pending tool approval prompts
	BlockMail         = "mail"          // mail claimed into an undelivered turn input or held by a collection
	BlockMailCapacity = "mail_capacity" // mailbox backlog exceeds the 200-envelope Move limit
	BlockChildren     = "children"      // open or active child/descendant agents
	BlockExec         = "exec"          // live agent or user exec jobs on the session or its descendants
	BlockExecUnbound  = "exec_unbound"  // exec-job tracking not yet bound after restart
	BlockWorktree     = "worktree"      // leased pooled worktrees (in-memory or on-disk lease)
)

// SessionMigrationBlocker is one reason a mode is refused. Items names the
// exact blocking resources where they have identities (child reply-ids,
// worktree paths, approval tools); Count is their number (or the job count).
type SessionMigrationBlocker struct {
	Kind  string   `json:"kind"`
	Count int      `json:"count,omitempty"`
	Items []string `json:"items,omitempty"`
}

// SessionMigrationReadiness is the bridge's preflight answer.
type SessionMigrationReadiness struct {
	SourceReplyID string `json:"reply_id"`
	SourceRoot    string `json:"root,omitempty"`
	Label         string `json:"label,omitempty"`
	JobID         string `json:"job_id,omitempty"`
	Status        string `json:"status,omitempty"`
	Eligible      bool   `json:"eligible"`
	Ineligible    string `json:"ineligible,omitempty"`
	// CloneReady and MoveReady are false whenever Eligible is false.
	CloneReady    bool                      `json:"clone_ready"`
	CloneBlockers []SessionMigrationBlocker `json:"clone_blockers,omitempty"`
	MoveReady     bool                      `json:"move_ready"`
	MoveBlockers  []SessionMigrationBlocker `json:"move_blockers,omitempty"`
}

// SessionMigrationRequest is one validated execute request.
type SessionMigrationRequest struct {
	SourceReplyID string
	Mode          SessionMigrationMode
	// TargetRoot is an absolute, cleaned workspace root or worktree path the
	// dashboard admitted from its live rail targets.
	TargetRoot string
}

// SessionMigrationResult names the created destination.
type SessionMigrationResult struct {
	ReplyID string               `json:"reply_id"`
	Mode    SessionMigrationMode `json:"mode"`
	Root    string               `json:"root"`
	// SourceRetired is true after a completed Move.
	SourceRetired bool   `json:"source_retired,omitempty"`
	JobID         string `json:"job_id,omitempty"`
	Status        string `json:"status,omitempty"`
}

// SessionMigrationRefusal is ExecuteSessionMigration's readiness refusal: the
// requested mode is blocked or the source is ineligible at execute time.
type SessionMigrationRefusal struct {
	Ineligible string
	Blockers   []SessionMigrationBlocker
}

func (e *SessionMigrationRefusal) Error() string {
	if e.Ineligible != "" {
		return "session migration refused: " + e.Ineligible
	}
	return "session migration refused: source has active resources"
}

// HTTPStatus answers 409 Conflict: the source's state, not the request, refuses.
func (e *SessionMigrationRefusal) HTTPStatus() int { return 409 }
