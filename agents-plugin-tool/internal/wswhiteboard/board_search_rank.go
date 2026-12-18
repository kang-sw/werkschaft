package wswhiteboard

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// BoardSearch ranks a single scan of normalized plain-text candidates.
// It is request-owned and must not be used concurrently.
type BoardSearch struct {
	mode, query string
	fuzzy       *boardSearchQuery
	jump, bare  string
	hits        []BoardSearchHit
	seen        map[boardSearchKey]int
}
type boardSearchKey struct{ kind, topic, target string }

// NewBoardSearch creates a scorer without retaining a corpus or result cache.
func NewBoardSearch(mode, query string) *BoardSearch {
	return &BoardSearch{mode: mode, query: boardSearchTrim(query), hits: make([]BoardSearchHit, 0), seen: make(map[boardSearchKey]int)}
}

func boardSearchTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r == '\uFEFF' || (unicode.IsSpace(r) && r != '\u0085') })
}
func boardSearchLower(s string) string {
	// ASCII and Korean syllables/Jamo need no contextual or expanding casing.
	// Leave all other Unicode to full default casing (including final sigma).
	upper := false
	for _, r := range s {
		upper = upper || r >= 'A' && r <= 'Z'
		if r >= 128 && !(r >= 0xAC00 && r <= 0xD7A3 || r >= 0x1100 && r <= 0x11FF || r >= 0x3130 && r <= 0x318F) {
			return cases.Lower(language.Und).String(s)
		}
	}
	if !upper {
		return s
	}
	return strings.ToLower(s)
}
func boardSearchWeight(kind string, quick bool) float64 {
	switch kind {
	case "board-topic":
		if quick {
			return 1000
		}
		return 400
	case "board-panel":
		if quick {
			return 700
		}
		return 300
	case "board-item":
		if quick {
			return 550
		}
		return 220
	case "board-entry":
		if quick {
			return 500
		}
		return 180
	case "board-answer":
		if quick {
			return 480
		}
		return 140
	case "board-body":
		if quick {
			return 460
		}
		return 100
	}
	return 0
}
func boardSearchIdentity(r BoardSearchHit) boardSearchKey {
	target := r.Topic
	switch r.Kind {
	case "board-item", "board-answer":
		target = r.ID
	case "board-panel":
		target = r.Panel
	case "board-entry", "board-body":
		target = r.Entry
	}
	if target == "" {
		target = r.Title
	}
	return boardSearchKey{r.Kind, r.Topic, target}
}

// Add accepts one normalized row; synthesized latest panels are separate rows.
// Existing Score and Indices fields are ignored.
func (s *BoardSearch) Add(ctx context.Context, row BoardSearchHit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.mode != "quick" && s.mode != "board" && s.mode != "jump" {
		return fmt.Errorf("invalid board search mode %q", s.mode)
	}
	if boardSearchWeight(row.Kind, false) == 0 {
		return nil
	}
	if err := s.prepare(ctx); err != nil {
		return err
	}
	key := boardSearchIdentity(row)
	row.Score = 0
	row.Indices = nil
	title := row.Title
	q := s.query
	switch s.mode {
	case "quick":
		if q == "" {
			return nil
		}
		if row.Kind == "board-item" && row.ID != "" {
			row.Title = "(" + row.ID + ") " + title
		}
		score, indices, ok, err := s.fuzzy.score(ctx, row.Title, false)
		if err != nil {
			return err
		}
		if ok {
			row.Score = boardSearchWeight(row.Kind, true) + score + 120
			row.Indices = indices
		} else {
			extra := row.Hint
			switch row.Kind {
			case "board-topic":
				extra = row.Topic
			case "board-item":
				extra = title
				if row.ID != "" {
					extra = row.ID + " (" + row.ID + ") " + title
				}
			case "board-entry", "board-answer", "board-body":
				id := row.Entry
				if row.Kind == "board-answer" || id == "" {
					id = row.ID
				}
				extra = id + " " + title
			}
			score, _, ok, err = s.fuzzy.score(ctx, extra, true)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			row.Score = boardSearchWeight(row.Kind, true) + score
		}
	case "board":
		if q == "" && (row.Kind == "board-answer" || row.Kind == "board-body") {
			return nil
		}
		if row.ID != "" {
			row.Title = "(" + row.ID + ") " + title
		}
		score := float64(100)
		if q != "" {
			var ok bool
			var err error
			score, _, ok, err = s.fuzzy.score(ctx, row.Title+" "+row.Hint+" "+row.Topic, row.Kind == "board-body")
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
		row.Score = boardSearchWeight(row.Kind, false) + score
	case "jump":
		row.Score = s.jumpScore(row)
		if row.Kind == "board-item" && row.ID != "" {
			row.Title = "(" + row.ID + ") " + title
		} else if row.Title == "" && (row.Kind == "board-entry" || row.Kind == "board-panel") {
			row.Title = row.Entry
			if row.Title == "" {
				row.Title = row.Panel
			}
		}
		if row.Score <= 0 {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if i, ok := s.seen[key]; ok {
		if s.less(row, s.hits[i]) {
			s.hits[i] = row
		}
	} else {
		s.seen[key] = len(s.hits)
		s.hits = append(s.hits, row)
	}
	return nil
}

// jumpScore depends only on identities, so misses can skip text rendering.
func (s *BoardSearch) jumpScore(row BoardSearchHit) float64 {
	stripped, bare := s.jump, s.bare
	row.Score = 0
	if row.Kind == "board-item" && row.ID != "" {
		id := boardSearchLower(row.ID)
		switch {
		case stripped == "":
			row.Score = 200
		case id == stripped || id == bare:
			row.Score = 1000
		case strings.HasPrefix(id, stripped) || (bare != "" && strings.HasPrefix(id, bare)):
			row.Score = 700
		case bare != "" && strings.Contains(id, bare):
			row.Score = 400
		}
	} else if (row.Kind == "board-entry" || row.Kind == "board-panel") && (row.Entry != "" || row.Panel != "") {
		tag := row.Entry
		if tag == "" {
			tag = row.Panel
		}
		entry, panel := boardSearchLower(tag), boardSearchLower(row.Panel)
		digits := boardSearchDigits(entry)
		switch {
		case stripped == "":
			if row.Kind == "board-panel" {
				row.Score = 120
			}
		case entry == stripped || (panel != "" && panel == stripped) || (bare != "" && digits == bare):
			row.Score = 950
		case strings.HasPrefix(entry, stripped) || (panel != "" && strings.HasPrefix(panel, stripped)) || (bare != "" && strings.HasPrefix(digits, bare)):
			row.Score = 620
		case strings.Contains(entry, stripped) || (bare != "" && strings.Contains(digits, bare)):
			row.Score = 320
		}
	}
	return row.Score
}
func boardSearchDigits(s string) string {
	if strings.HasPrefix(s, "e") || strings.HasPrefix(s, "p") {
		return s[1:]
	}
	return s
}
func (s *BoardSearch) less(a, b BoardSearchHit) bool {
	if s.mode == "quick" {
		aw, bw := boardSearchWeight(a.Kind, true), boardSearchWeight(b.Kind, true)
		if aw != bw {
			return aw > bw
		}
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	return a.At > b.At
}

// Results returns every match in stable rank order, including an empty slice.
// A cancellable merge sort avoids an uninterruptible library sort.
func (s *BoardSearch) Results(ctx context.Context) ([]BoardSearchHit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]BoardSearchHit, len(s.hits))
	copy(out, s.hits)
	tmp := make([]BoardSearchHit, len(out))
	for width := 1; width < len(out); width *= 2 {
		for start := 0; start < len(out); start += 2 * width {
			mid, end := min(start+width, len(out)), min(start+2*width, len(out))
			i, j := start, mid
			for k := start; k < end; k++ {
				if k%256 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				if i < mid && (j >= end || !s.less(out[j], out[i])) {
					tmp[k] = out[i]
					i++
				} else {
					tmp[k] = out[j]
					j++
				}
			}
		}
		out, tmp = tmp, out
	}
	for i := range out {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		out[i].Indices = append([]int(nil), out[i].Indices...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func boardSearchBoundary(c uint16) bool {
	return strings.ContainsRune("/_.:(-", rune(c)) || c == 0xFEFF || (unicode.IsSpace(rune(c)) && c != 0x85)
}

type boardSearchQuery struct {
	units  []uint16
	prefix []int
}

func (s *BoardSearch) prepare(ctx context.Context) error {
	if s.fuzzy != nil {
		return ctx.Err()
	}
	q, err := newBoardSearchQuery(ctx, s.query)
	if err != nil {
		return err
	}
	s.fuzzy = q
	s.jump = boardSearchTrim(strings.TrimSuffix(strings.TrimPrefix(boardSearchLower(s.query), "("), ")"))
	s.bare = boardSearchDigits(s.jump)
	return ctx.Err()
}
func newBoardSearchQuery(ctx context.Context, query string) (*boardSearchQuery, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lower := boardSearchLower(boardSearchTrim(query))
	q := utf16.Encode([]rune(lower))
	prefix := make([]int, len(q))
	for i, j := 1, 0; i < len(q); i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		for j > 0 && q[i] != q[j] {
			j = prefix[j-1]
		}
		if q[i] == q[j] {
			j++
		}
		prefix[i] = j
	}
	return &boardSearchQuery{q, prefix}, ctx.Err()
}
func boardSearchFuzzy(ctx context.Context, text, query string, compact bool) (float64, []int, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, false, err
	}
	q, err := newBoardSearchQuery(ctx, query)
	if err != nil {
		return 0, nil, false, err
	}
	return q.score(ctx, text, compact)
}
func (query *boardSearchQuery) score(ctx context.Context, text string, compact bool) (float64, []int, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, false, err
	}
	q, prefix := query.units, query.prefix
	if len(q) == 0 {
		return 0, []int{}, true, nil
	}
	lowerText := boardSearchLower(text)
	// A BMP first unit must occur in any exact or subsequence match. Reject
	// common Korean misses before allocating a UTF-16 copy of the whole body.
	if q[0] < 0xD800 || q[0] > 0xDFFF {
		if !strings.ContainsRune(lowerText, rune(q[0])) {
			return 0, nil, false, ctx.Err()
		}
	}
	lower := utf16.Encode([]rune(lowerText))
	if len(lower) == 0 {
		return 0, nil, false, nil
	}

	for i, j := 0, 0; i < len(lower); i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, nil, false, err
			}
		}
		for j > 0 && lower[i] != q[j] {
			j = prefix[j-1]
		}
		if lower[i] == q[j] {
			j++
		}
		if j == len(q) {
			at := i - len(q) + 1
			indices := make([]int, len(q))
			for n := range indices {
				if n%256 == 0 {
					if err := ctx.Err(); err != nil {
						return 0, nil, false, err
					}
				}
				indices[n] = at + n
			}
			score := 200 + float64(len(q))*10 - float64(at)*0.5
			if at == 0 {
				score += 80
			} else if boardSearchBoundary(lower[at-1]) {
				score += 45
			}
			if len(lower) == len(q) {
				score += 60
			}
			return score, indices, true, nil
		}
	}
	indices := make([]int, 0)
	score := float64(0)
	last := -2
	qi := 0
	for i, c := range lower {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, nil, false, err
			}
		}
		if c != q[qi] {
			continue
		}
		indices = append(indices, i)
		switch {
		case i == 0:
			score += 28
		case i == last+1:
			score += 20
		case boardSearchBoundary(lower[i-1]):
			score += 16
		default:
			score += 4
		}
		last = i
		qi++
		if qi == len(q) {
			break
		}
	}
	if qi < len(q) {
		return 0, nil, false, nil
	}
	span := 1
	if len(indices) > 1 {
		span = indices[len(indices)-1] - indices[0] + 1
	}
	if compact && span > max(40, len(q)*6) {
		return 0, nil, false, nil
	}
	score -= float64(span-len(q)) * 0.6
	return max(1, score), indices, true, nil
}
