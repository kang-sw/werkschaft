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
	// Tickets, when non-nil, lets the response-only structural warnings
	// resolve the ticket:<stem> targets of waiting topics. It runs under
	// the board lock and must do bounded, read-only, fail-open lookups
	// without acquiring session or board locks. A resolver that also
	// implements TicketLeaseResolver supplies lease awareness. Nil skips
	// every ticket-aware warning.
	Tickets TicketResolver
}
