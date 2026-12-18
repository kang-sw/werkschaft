package wswhiteboard

// BoardSearchHit carries a final mode-specific display title and score.
// Entry is the exact historical identity for entries and only a seek anchor
// for panels (Panel) and items or answers (ID). Indices address UTF-16 units.
// VisibleAfter counts renderable timeline entries after Entry within its topic;
// paired/hidden entries and the undated item prefix do not contribute. A nil
// value means the hit has no historical seek anchor.
type BoardSearchHit struct {
	Kind      string  `json:"kind"`
	Topic     string  `json:"topic"`
	ID        string  `json:"id,omitempty"`
	Entry     string  `json:"entry,omitempty"`
	Panel     string  `json:"panel,omitempty"`
	EntryKind string  `json:"entryKind,omitempty"`
	Title     string  `json:"title"`
	Hint      string  `json:"hint"`
	At        int64   `json:"at"`
	Score     float64 `json:"score"`
	// Settled permits explicit historical navigation, even without a seek anchor.
	Settled      bool  `json:"settled,omitempty"`
	VisibleAfter *int  `json:"visibleAfter,omitempty"`
	Indices      []int `json:"indices,omitempty"`
}

// BoardSearchResponse describes one stable scan. A second invalidation
// returns the latest observed revision with Complete false and no hits.
type BoardSearchResponse struct {
	Revision int              `json:"revision"`
	Complete bool             `json:"complete"`
	Results  []BoardSearchHit `json:"results"`
}
