package wscodeindex

import "slices"

// TextNoteExactName is added when the returned page holds a text row from a
// file in which an exact-name pattern was matched as a word-bounded name.
const TextNoteExactName = "text rows from code files the index did not fully serve are word-bounded matches of the exact name, not confirmed definitions"

// TextNoteAnchored is added when a line-anchored definition search that was
// truncated or searched in full as text returns no row.
const TextNoteAnchored = `no definition or text rows for this line-anchored pattern: text matching applies ^ and $ to whole source lines, not symbol names, so a truncated or text-only search can miss a name; use \bName\b to find it in the text`

// TextFallbackNotes returns the notes a definition-name search adds for its
// text tier. rows is the combined page of index, usage and text rows as
// returned, before any display rewriting of paths; truncated reports that the
// search was truncated. Without q.ExactName there are no notes.
func (q Query) TextFallbackNotes(rows []Row, truncated bool) []string {
	if !q.ExactName {
		return nil
	}
	// The same choice searchText makes for its Indexable files.
	if q.SkipIndexed && usageNamePattern(q) != nil {
		if slices.ContainsFunc(rows, func(r Row) bool { return r.Kind == kindText && Indexable(r.Path) }) {
			return []string{TextNoteExactName}
		}
		return nil
	}
	if len(rows) == 0 && (truncated || !q.SkipIndexed) && usageLineAnchored(q) {
		return []string{TextNoteAnchored}
	}
	return nil
}
