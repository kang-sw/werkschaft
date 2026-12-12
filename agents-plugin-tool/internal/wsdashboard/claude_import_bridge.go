package wsdashboard

import (
	"context"
	"encoding/json"
	"time"
)

// ClaudeImportBridge is the daemon seam behind the native Claude transcript
// import routes (/api/claude-import/*): launch validation, the structured
// summarization call on the ephemeral pool, and hosted lead creation with
// staged import files. wsdashboard cannot import wsagent; cmd/ws-mcp adapts
// the runner and the pool to this interface. A nil bridge disables the
// import routes (404).
type ClaudeImportBridge interface {
	// PrepareLaunch decodes and validates a job's "launch" object with the
	// same field values, checks, errors and status codes as /agents/leads
	// (no permission_level) and /agents/leads/permission (permission_level
	// set), carrying the user's permission authority: the caller has passed
	// TrustedWrite. An empty approval_strategy or permission_mode is
	// treated as omitted. A refusal implements interface{ HTTPStatus() int }.
	// It runs before any preprocessing and creates nothing.
	PrepareLaunch(launch json.RawMessage) (ClaudeImportLaunch, error)
	// Summarize runs one structured summarization call on the ephemeral
	// pool. The summarizer target resolves over the compaction-summary tier
	// route for the launch harness, falling back to the launch's own
	// harness/model/effort/provider. It honours ctx (cancel on DELETE or
	// daemon shutdown), validates the reply against req.ResponseSchema and
	// applies both two-phase timeouts.
	Summarize(ctx context.Context, launch ClaudeImportLaunch, req ClaudeImportSummaryRequest) (string, error)
	// CreateLead creates the hosted lead. Before the session is published
	// it moves every file of stagingDir into the new session directory; if
	// that or any later step fails, it removes the session directory and
	// returns an error, so no session is registered. It returns the new
	// session's reply id. The session opens idle: no turn is sent.
	CreateLead(launch ClaudeImportLaunch, stagingDir string) (replyID string, err error)
}

// ClaudeImportLaunch is a validated launch. The plain fields echo the
// request for summarizer fallback and display; Handle is bridge-owned and
// opaque to wsdashboard.
type ClaudeImportLaunch struct {
	Root     string
	Harness  string
	Model    string
	Effort   string
	Provider string
	Handle   any
}

// ClaudeImportSummaryRequest is one summarization call.
type ClaudeImportSummaryRequest struct {
	SystemPrompt         string
	Prompt               string
	ResponseSchema       json.RawMessage
	ResponseStartTimeout time.Duration
	InferenceTimeout     time.Duration
	// Role attributes the call in the ephemeral call log.
	Role string
}
