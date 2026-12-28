package wswhiteboard

import "time"

type Env struct {
	// RelatableAgent checks daemon conversation lineage; nil refuses additions.
	RelatableAgent func(replyID string) bool
	Now            time.Time
	// SourceRoot is the session's project root, the base a wb:panel
	// src="..." path resolves against and may not leave (ReadPanelSource).
	// Empty refuses every src.
	SourceRoot string
	// ResolvePanelSource authorizes a source and reserves it until release.
	// Nil keeps SourceRoot containment. Release must be non-nil on success.
	ResolvePanelSource func(string) (root, path string, release func(), err error)
	// ResolveChartSource reserves a local JSON source for one chart read.
	// Only charts may use the caller's scratchpad. Nil confines reads to
	// SourceRoot. A successful reservation always returns a release function.
	ResolveChartSource func(string) (root, path string, release func(), err error)
	// StatusAuthor, when non-empty, makes the call a sub-lead's status-only
	// write (status.go): only wb:log and new wb:panel commands inside an
	// existing open topic are accepted, and each log line and panel recap
	// is stored behind the attribution prefix naming StatusAuthor.
	StatusAuthor string
	// SkipLeadNudges marks a write whose result cannot reach the lead. The
	// stale, transition and rubber-stamp nudges are then not evaluated at all,
	// so no stale receipt is consumed and the next lead-visible write still
	// carries it.
	SkipLeadNudges bool
	// Tickets, when non-nil, resolves the status of the ticket:<stem>
	// targets of waiting topics into Outcome.WaitingReady candidates. It is
	// status-only and runs under the board lock, so it must do bounded,
	// read-only, fail-open lookups (stat-level, as render does) without
	// acquiring session or board locks; Apply never asks it for leases.
	// Nil collects no candidates.
	Tickets TicketResolver
}
