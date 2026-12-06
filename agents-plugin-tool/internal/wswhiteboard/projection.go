package wswhiteboard

// Tail-bound display projection: the contract shared by the live dashboard
// read path, the board DB, and the /topic history route.
//
// A BoardDisplayProjection is an immutable, concurrency-safe read model of
// one board generation. It is never a truncated State handed to BuildView:
// it carries every non-entry field of the board (topic metadata, order,
// labels, close state, every item and hold) and, per topic, only a bounded
// entry selection plus exact facts derived from the topic's complete
// history:
//
//   - entries: at most DisplayTail most recent entries by entry_seq, plus
//     the extra entries the visible render needs regardless of age (the
//     current agent line, every current named panel version and the
//     predecessor a current-panel diff compares against, and the ask or
//     comment events open items point at);
//   - facts: exact renderable/log/panel-version counts, panel version
//     numbering, gap counts and clocks, item ask/answer/comment links,
//     topic state, waiting declaration, agent and topic relations, latest
//     agent/summary selections, update stamps, image paths and the stored
//     panel set, so that nothing visible depends on omitted entries.
//
// Equality contract: for every State s and tail t >= 1, the LazyHistory
// render of BuildProjectedView(ProjectState(s, t), in) equals the
// LazyHistory render of BuildView(s, in) byte for byte (every topic unit,
// data-th hash, and the board shell). BuildView keeps its signature and
// derives the same facts from the complete State, so both paths share one
// view builder. Internal reuse revisions (topicRevision) may differ.
//
// Visible rule (both paths): a topic's live timeline rows are the current
// agent line plus the latest Entry.Seq batch restricted to the topic's last
// DisplayTail entries by entry_seq, so an oversized batch splits across the
// history gap. Everything else is a gap whose count and clocks are exact.
// A lazy gap carries its exclusive entry_seq bounds as data-after (the
// live row before it, 0 when leading) and data-before (the live row after
// it).
//
// Cursor key: entry_seq, the numeric part of an entry ID ("e123" -> 123),
// which is globally unique per board (board_db.go entries.entry_seq). The
// per-update Entry.Seq batch number is never a cursor.
//
// <ws:wref> targets outside the selection resolve through a lookup backed
// by entries.entry_id point reads (memory when the board is fully loaded),
// cached per generation, never by scanning all entries.

// DisplayTail is N: the most recent history entries a projection keeps per
// topic, the visible cap of an oversized latest batch, the default /topic
// range page size, and the default tail-mode size.
const DisplayTail = 50

// RangeLimitMax is the hard maximum rows per topic of one /topic range page
// or tail-mode answer.
const RangeLimitMax = 200

// ClampDisplayLimit clamps an explicitly requested range limit or tail size
// into [1, RangeLimitMax]. An absent parameter selects DisplayTail before
// clamping applies.
func ClampDisplayLimit(n int) int {
	return min(max(n, 1), RangeLimitMax)
}
