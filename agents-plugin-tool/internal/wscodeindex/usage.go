package wscodeindex

import (
	"context"
	"errors"
)

// usage.go is the Slice 2 hybrid path for Group B (usage and call sites)
// and Group C (lexical zones) kinds: a fast text prefilter over the live
// worktree files, then bounded on-demand AST classification of each match.
// Nothing is written to the code index store.

// Group B (usage) and Group C (lexical zone) query and row kinds. A Group B
// hit carries exactly one canonical kind, by priority KindPossibleCall >
// KindImport > KindTypeRef > KindRef; the query kind KindRef is the Group B
// umbrella that matches all four, while the narrower ones match only their
// own canonical kind. A Group C hit carries the zone of the match's start
// byte. The two groups are independent: one match can yield one Group B row
// and one Group C row, never two rows of one group.
const (
	KindPossibleCall = "possible_call"
	KindImport       = "import"
	KindTypeRef      = "type_ref"
	KindRef          = "ref"
	KindCode         = "code"
	KindComment      = "comment"
	KindString       = "string"
)

// Meta flags on KindPossibleCall rows: a Tier 1 syntactic call expression,
// or a Tier 2 heuristic candidate (indirect callee, callback argument, macro
// invocation or macro body, or ERROR/MISSING-touching AST).
const (
	MetaSyntacticCall = "syntactic-call"
	MetaPossibleCall  = "possible-call"
)

// UsageFileCap bounds the candidate files (files with at least one line
// matching the pattern, taken in path order) one SearchUsage classifies.
const UsageFileCap = 200

// Lower-bound notice prefixes of SearchUsage; LowerBoundNote recognizes
// them. Each note starts with its prefix and states that counts and pages
// are lower bounds.
const (
	// usageFileCapNotePrefix starts the note added when more than
	// UsageFileCap files matched; it also hints how to narrow.
	usageFileCapNotePrefix = "candidate file cap "
	// usageEarlyExitNotePrefix starts the note added when classification
	// stopped once Tier 1 rows alone reached Offset+Limit+1.
	usageEarlyExitNotePrefix = "classification stopped early "
	// usageRowCapNotePrefix starts the note added when a tier's retained
	// rows reached RowCap.
	usageRowCapNotePrefix = "usage row cap "
)

// UsageNotePossibleCall is the honest caveat SearchUsage adds whenever
// KindPossibleCall (directly or through KindRef) is requested.
const UsageNotePossibleCall = "possible_call is syntactic, not LSP-resolved: indirect/callback/macro calls may be missed or over-reported"

// UsageKind reports whether k is a Group B or Group C query kind.
func UsageKind(k string) bool {
	switch k {
	case KindPossibleCall, KindImport, KindTypeRef, KindRef, KindCode, KindComment, KindString:
		return true
	}
	return false
}

// UsageResult is SearchUsage's answer. Rows hold the first Offset+Limit
// Tier 1 rows followed by the first Offset+Limit Tier 2 rows (not paged: the
// caller merges, sorts by (tier, path, start, end, kind) and windows), each
// tier already in that order and deduplicated on (path, start, end, kind).
// Every row has Start == End (the match's one-based line), Sig is the
// trimmed line (clipped as Tier 3 lines are), QName and Name are the
// syntactic callee or target identifier for Group B rows and empty for Group
// C rows. Confirmed and Candidates count every Tier 1 and Tier 2 row found
// (lower bounds when Notes carries a LowerBoundNote). Status is "",
// downloading, offline, partial or disabled when some candidate files could
// not be classified for want of a grammar; their matches are left to the
// caller's Tier 3 text fill. Notes lists lower-bound notices first.
type UsageResult struct {
	Rows                  []Row
	Confirmed, Candidates int
	Status                string
	Notes                 []string
}

// SearchUsage answers the Group B/C kinds in q.Kinds (Group A kinds there
// are ignored; q.MatchIn is ignored) over the live files of the worktree at
// opts.Root, reading files exactly as SearchText does (git grep --untracked
// prefilter, respectIgnore, q.Include, opts.OpenDirty, symlink and .git
// guards, NUL sniff, 8 MiB file bound, 256 MiB scan budget). Candidate files
// are processed in path order up to UsageFileCap; each candidate whose
// grammar is available and whose size is within the extraction bound is
// parsed on demand, holding one of the manager's shared parse slots, and
// each RE2 match on each line is classified by the smallest named node
// enclosing its start byte. Classification stops early once Tier 1 rows
// alone reach q.Offset+q.Limit+1. opts.SharedDir is not used and nothing is
// written to any store. opts.Disabled classifies nothing and reports status
// disabled.
func (m *Manager) SearchUsage(ctx context.Context, opts Options, q Query, respectIgnore bool) (UsageResult, error) {
	return UsageResult{}, errors.New("wscodeindex: usage search is not implemented")
}
