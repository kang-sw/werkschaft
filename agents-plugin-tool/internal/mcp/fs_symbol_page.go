package mcp

import "github.com/kang-sw/devenv/internal/wscodeindex"

// fsSymbolPage is one page across all three tiers. The handler appends
// any text hits to Result.Rows after the definitions (and, for usage and
// zone kinds, the classified rows) and sets NextOffset
// in that combined order. Query.Offset and Query.Limit are the requested
// page bounds, even when the text search used a smaller window.
type fsSymbolPage struct {
	Query       wscodeindex.Query
	Result      wscodeindex.Result
	TextCount   int  // total matching lines before paging, if counted
	TextCounted bool // false when definitions filled the page
	// Usage marks a kind set with usage or zone kinds (Group B/C), whose
	// Tier 1 and 2 rows are classified text hits rather than definitions.
	Usage bool
	// EmptyMessage, when set, replaces the text reply's "no matches." for a
	// page with no rows.
	EmptyMessage string
}
