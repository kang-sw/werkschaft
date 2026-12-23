package wswhiteboard

import (
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// A topic body edit leaves change marks: which blocks of the new body the
// edit added or rewrote, and where it deleted one. The page draws them as thin
// bars beside the body (assets/chg.js). Marks are cosmetic and best effort:
// blocks are matched by their text, so an occasional wrong pairing is
// acceptable, and nothing here may fail an update.

// Mark kinds.
const (
	MarkNew = "new" // a block the edit added
	MarkMod = "mod" // a block the edit rewrote
	MarkDel = "del" // a deletion point, just before the block (Block == block count: after the last)
)

// BlockMark marks block Block of a topic body, counted in bodyUnits order.
type BlockMark struct {
	Block int    `json:"b"`
	Kind  string `json:"k"`
}

// maxDiffCells bounds the block diff's work: a body pair past it gets no
// marks rather than a slow update.
const maxDiffCells = 1 << 20

// bodyUnit is one markable block of a parsed body.
type bodyUnit struct {
	node ast.Node
	// key identifies the block's content; equal keys match across edits.
	key string
}

// bodyUnits lists a body's markable blocks in document order: every leaf
// block (paragraph, heading, table, fenced or indented code, HTML block,
// thematic break), every list item for its own content (not its nested
// lists, whose items are units of their own), and the children of a
// blockquote.
func bodyUnits(doc ast.Node, src []byte) []bodyUnit {
	var out []bodyUnit
	collectUnits(doc, src, &out)
	return out
}

func collectUnits(parent ast.Node, src []byte, out *[]bodyUnit) {
	for c := parent.FirstChild(); c != nil; c = c.NextSibling() {
		switch c.Kind() {
		case ast.KindList, ast.KindBlockquote:
			collectUnits(c, src, out)
		case ast.KindListItem:
			*out = append(*out, bodyUnit{c, unitKey(c, src)})
			for sub := c.FirstChild(); sub != nil; sub = sub.NextSibling() {
				if sub.Kind() == ast.KindList {
					collectUnits(sub, src, out)
				}
			}
		default:
			*out = append(*out, bodyUnit{c, unitKey(c, src)})
		}
	}
}

// unitKey is a block's kind plus its whitespace-normalized text: inline text,
// code and HTML lines, a fence's language, and link destinations. A list
// item's key leaves out its nested lists. Whitespace collapses to single
// spaces (strings.Fields semantics) as the key is built, so no second
// Fields+Join pass allocates; invalid UTF-8 bytes pass through verbatim,
// exactly as Fields' subslices would.
func unitKey(root ast.Node, src []byte) string {
	var b strings.Builder
	pendingSpace := false
	writeNorm := func(chunk []byte) {
		for len(chunk) > 0 {
			r, size := utf8.DecodeRune(chunk)
			if r == utf8.RuneError && size == 1 {
				if pendingSpace {
					b.WriteByte(' ')
					pendingSpace = false
				}
				b.WriteByte(chunk[0])
				chunk = chunk[1:]
				continue
			}
			if unicode.IsSpace(r) {
				if b.Len() > 0 {
					pendingSpace = true
				}
			} else {
				if pendingSpace {
					b.WriteByte(' ')
					pendingSpace = false
				}
				b.Write(chunk[:size])
			}
			chunk = chunk[size:]
		}
	}
	writeNorm([]byte(root.Kind().String() + " "))
	if h, ok := root.(*ast.Heading); ok {
		writeNorm([]byte(strconv.Itoa(h.Level)))
	}
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if n != root && n.Kind() == ast.KindList {
			return ast.WalkSkipChildren, nil
		}
		if n.Type() == ast.TypeBlock {
			writeNorm([]byte("\n"))
		}
		lines := func() {
			for i := 0; i < n.Lines().Len(); i++ {
				seg := n.Lines().At(i)
				writeNorm(seg.Value(src))
			}
		}
		switch n := n.(type) {
		case *ast.Text:
			writeNorm(n.Segment.Value(src))
			writeNorm([]byte(" "))
		case *ast.String:
			writeNorm(n.Value)
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				seg := n.Segments.At(i)
				writeNorm(seg.Value(src))
			}
		case *ast.Link:
			writeNorm(n.Destination)
		case *ast.Image:
			writeNorm(n.Destination)
		case *ast.FencedCodeBlock:
			writeNorm(n.Language(src))
			writeNorm([]byte("\n"))
			lines()
		case *ast.CodeBlock, *ast.HTMLBlock, *wsViewBlock:
			lines()
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// blockKeyHash is a fast 64-bit fingerprint (FNV-1a plus the length) used to
// screen key equality before the exact string check: equal hashes still
// require equal normalized strings, so a collision can only cost time.
func blockKeyHash(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h ^ uint64(len(s))*1099511628211
}

// diffBodies marks what replacing oldBody with newBody changed, in newBody's
// block numbering: blocks with no match in the old body are new, blocks that
// rewrite an old one are modified, and old blocks left without a rewrite
// leave a deletion point. It returns nil when nothing changed at
// block granularity, or when the bodies are too large to diff.
func diffBodies(oldBody, newBody string) (marks []BlockMark) {
	// Cosmetic: a parser surprise must never fail the update.
	defer func() {
		if recover() != nil {
			marks = nil
		}
	}()
	keys := func(body string) []string {
		src := []byte(body)
		units := bodyUnits(docParser.Parse(text.NewReader(src)), src)
		out := make([]string, len(units))
		for i, u := range units {
			out[i] = u.key
		}
		return out
	}
	return diffKeys(keys(oldBody), keys(newBody))
}

// diffKeys matches the two block sequences by longest common subsequence,
// then aligns each stretch between matches by similarity (pairGap).
func diffKeys(old, cur []string) []BlockMark {
	var marks []BlockMark
	for _, edit := range pairBlocks(old, cur) {
		marks = append(marks, edit.BlockMark)
	}
	return marks
}

// blockEdit retains the old block range behind a mark for panel comparisons.
// Deletions at one point share a range; additions have an empty range.
type blockEdit struct {
	BlockMark
	oldFrom, oldTo int
}

func pairBlocks(old, cur []string) []blockEdit {
	n, m := len(old), len(cur)
	if n*m > maxDiffCells {
		return nil
	}
	// Hash screen plus the exact normalized-string check; hashes are computed
	// once per key instead of inside the O(n*m) LCS loops.
	var oldHash, curHash []uint64
	if n > 0 && m > 0 {
		oldHash = make([]uint64, n)
		for i, k := range old {
			oldHash[i] = blockKeyHash(k)
		}
		curHash = make([]uint64, m)
		for j, k := range cur {
			curHash[j] = blockKeyHash(k)
		}
	}
	equal := func(i, j int) bool { return oldHash[i] == curHash[j] && old[i] == cur[j] }
	// lcs[i][j] is the common subsequence length of old[i:] and cur[j:], held
	// flat with row width m+1.
	width := m + 1
	lcs := make([]int32, (n+1)*width)
	for i := n - 1; i >= 0; i-- {
		row, next := i*width, (i+1)*width
		for j := m - 1; j >= 0; j-- {
			if equal(i, j) {
				lcs[row+j] = lcs[next+j+1] + 1
			} else {
				lcs[row+j] = max(lcs[next+j], lcs[row+j+1])
			}
		}
	}
	var marks []blockEdit
	i, j, oi, cj := 0, 0, 0, 0 // oi, cj: start of the current gap
	for i < n && j < m {
		switch {
		case equal(i, j):
			marks = append(marks, pairGap(old[oi:i], cur[cj:j], oi, cj)...)
			i, j = i+1, j+1
			oi, cj = i, j
		case lcs[(i+1)*width+j] >= lcs[i*width+j+1]:
			i++
		default:
			j++
		}
	}
	marks = append(marks, pairGap(old[oi:], cur[cj:], oi, cj)...)
	sort.SliceStable(marks, func(i, j int) bool {
		a, b := marks[i], marks[j]
		if a.Block != b.Block {
			return a.Block < b.Block
		}
		return a.Kind == MarkDel && b.Kind != MarkDel
	})
	return marks
}

// pairThreshold is the least word overlap (Jaccard) at which a block of the
// same kind counts as the rewrite of an old one instead of a new block.
const pairThreshold = 0.3

// parsedBlockKey is a block key split once for similarity: its kind, its
// text, and the set of its words. pairGap parses each key once instead of
// re-splitting and re-set-building it for every candidate pair.
type parsedBlockKey struct {
	kind, text string
	words      map[string]struct{}
}

func parseBlockKey(key string) parsedBlockKey {
	kind, text, _ := strings.Cut(key, " ")
	words := make(map[string]struct{})
	for _, w := range strings.Fields(text) {
		words[w] = struct{}{}
	}
	return parsedBlockKey{kind: kind, text: text, words: words}
}

// similarity is how alike two block keys of one kind are, zero for different
// kinds: the larger of their word overlap and their shared start and end. A
// key is its kind, a space, then its text. This direct single-map form is
// the legacy algorithm ws_view_diff's O(n*m) pairing calls: keeping it here
// avoids building two parsed word sets per pair, while pairGap's pre-parsed
// keys reuse theirs across candidate pairs.
func similarity(a, b string) float64 {
	ka, ta, _ := strings.Cut(a, " ")
	kb, tb, _ := strings.Cut(b, " ")
	if ka != kb {
		return 0
	}
	words := map[string]int{}
	for _, w := range strings.Fields(ta) {
		words[w] |= 1
	}
	for _, w := range strings.Fields(tb) {
		words[w] |= 2
	}
	both := 0
	for _, in := range words {
		if in == 3 {
			both++
		}
	}
	return similarityScore(ta, tb, both, len(words))
}

func similarityParsed(a, b parsedBlockKey) float64 {
	if a.kind != b.kind {
		return 0
	}
	both := 0
	if len(a.words) <= len(b.words) {
		for w := range a.words {
			if _, ok := b.words[w]; ok {
				both++
			}
		}
	} else {
		for w := range b.words {
			if _, ok := a.words[w]; ok {
				both++
			}
		}
	}
	return similarityScore(a.text, b.text, both, len(a.words)+len(b.words)-both)
}

// similarityScore combines the word-set overlap with the shared start and
// end of the two texts. The shared start and end catch a one-word block
// whose word changed a little, which shares no whole word.
func similarityScore(ta, tb string, both, union int) float64 {
	if union == 0 {
		return 1
	}
	pre := 0
	for pre < min(len(ta), len(tb)) && ta[pre] == tb[pre] {
		pre++
	}
	suf := 0
	for suf < min(len(ta), len(tb))-pre && ta[len(ta)-1-suf] == tb[len(tb)-1-suf] {
		suf++
	}
	return max(float64(both)/float64(union), float64(pre+suf)/float64(max(len(ta), len(tb))))
}

// pairGap aligns one stretch between matched blocks in order, maximizing
// total similarity. A pair is modified, an unpaired new block is added, and
// consecutive unpaired old blocks share a deletion point. Offsets retain
// each block's identity in the complete old and current sequences.
func pairGap(old, cur []string, oldFrom, curFrom int) []blockEdit {
	n, m := len(old), len(cur)
	if n == 0 && m == 0 {
		return nil
	}
	if n == m {
		// A stretch that swaps blocks one for one, kind for kind, is a
		// rewrite of each, however little the text has in common.
		same := true
		for i := range old {
			ki, _, _ := strings.Cut(old[i], " ")
			kj, _, _ := strings.Cut(cur[i], " ")
			same = same && ki == kj
		}
		if same {
			marks := make([]blockEdit, n)
			for i := range marks {
				marks[i] = blockEdit{BlockMark{curFrom + i, MarkMod}, oldFrom + i, oldFrom + i + 1}
			}
			return marks
		}
	}
	// An empty-sided gap needs no word sets: every new block is added, and
	// every old block shares the one deletion point at its start. Parsing
	// hundreds of thousands of keys here would build a map per block for a
	// result the DP below can only reproduce.
	if n == 0 {
		marks := make([]blockEdit, m)
		for j := range marks {
			marks[j] = blockEdit{BlockMark{curFrom + j, MarkNew}, oldFrom, oldFrom}
		}
		return marks
	}
	if m == 0 {
		return []blockEdit{{BlockMark{curFrom, MarkDel}, oldFrom, oldFrom + n}}
	}
	// Pre-parse each key once (kind, text, word set); the DP below then reads
	// word sets instead of re-splitting both keys for every candidate pair.
	oldKeys := make([]parsedBlockKey, n)
	for i, k := range old {
		oldKeys[i] = parseBlockKey(k)
	}
	curKeys := make([]parsedBlockKey, m)
	for j, k := range cur {
		curKeys[j] = parseBlockKey(k)
	}
	sim := func(i, j int) float64 {
		if s := similarityParsed(oldKeys[i], curKeys[j]); s >= pairThreshold {
			return s
		}
		return 0
	}
	// best[i][j] is the best total similarity of old[i:] and cur[j:], held
	// flat with row width m+1. dir records, per interior cell, which move
	// reconstruction takes there - decided with the same values and the same
	// priority (pair, then delete, then add) reconstruction used, so the
	// float equality checks happen once, here, instead of per step.
	const (
		pairGapPair = iota
		pairGapDelete
		pairGapNew
	)
	width := m + 1
	best := make([]float64, (n+1)*width)
	var dir []byte
	if n > 0 && m > 0 {
		dir = make([]byte, n*m)
	}
	for i := n - 1; i >= 0; i-- {
		row, next := i*width, (i+1)*width
		for j := m - 1; j >= 0; j-- {
			s := sim(i, j)
			b := max(best[next+j], best[row+j+1])
			if s > 0 {
				b = max(b, best[next+j+1]+s)
			}
			best[row+j] = b
			switch {
			case s > 0 && b == best[next+j+1]+s:
				dir[i*m+j] = pairGapPair
			case b == best[next+j]:
				dir[i*m+j] = pairGapDelete
			default:
				dir[i*m+j] = pairGapNew
			}
		}
	}
	var marks []blockEdit
	deleted := -1 // the block number of the last deletion point written
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && dir[i*m+j] == pairGapPair:
			marks = append(marks, blockEdit{BlockMark{curFrom + j, MarkMod}, oldFrom + i, oldFrom + i + 1})
			i, j = i+1, j+1
		case i < n && (j == m || dir[i*m+j] == pairGapDelete):
			if deleted != curFrom+j {
				marks = append(marks, blockEdit{BlockMark{curFrom + j, MarkDel}, oldFrom + i, oldFrom + i + 1})
				deleted = curFrom + j
			} else {
				marks[len(marks)-1].oldTo = oldFrom + i + 1
			}
			i++
		default:
			marks = append(marks, blockEdit{BlockMark{curFrom + j, MarkNew}, oldFrom + i, oldFrom + i})
			j++
		}
	}
	return marks
}

var kindChange = ast.NewNodeKind("WhiteboardChange")

// changeNode is a change mark in a parsed body; it renders as an HTML comment
// the topic or panel script reads (assets/chg.js and assets/panel-diff.js).
type changeNode struct {
	ast.BaseBlock
	kind  string
	panel bool
}

func (n *changeNode) Kind() ast.NodeKind { return kindChange }

func (n *changeNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Mark": n.kind}, nil)
}

// afterLast is the kind of the mark that sits after the body's last block (a
// deletion at the end); the body's own marks never use it.
const afterLast = "delafter"

// applyMarks inserts marks into a parsed body. A mark outside the body's
// blocks (a stale mark after a parser difference) is dropped.
func applyMarks(doc ast.Node, src []byte, marks []BlockMark) {
	units := bodyUnits(doc, src)
	for _, mk := range marks {
		switch {
		case mk.Block >= 0 && mk.Block < len(units):
			node := units[mk.Block].node
			parent := node.Parent()
			parent.InsertBefore(parent, node, &changeNode{kind: mk.Kind})
		case mk.Kind == MarkDel && mk.Block == len(units) && len(units) > 0:
			node := units[len(units)-1].node
			parent := node.Parent()
			parent.InsertAfter(parent, node, &changeNode{kind: afterLast})
		}
	}
}

// renderChange writes a change mark as an HTML comment: a comment is no
// element, so it leaves :first-child and :last-child rules and the layout
// alone.
func renderChange(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		mark := n.(*changeNode)
		prefix := "wbchg:"
		if mark.panel {
			prefix = "wbpdg:"
		}
		_, _ = w.WriteString("<!--" + prefix + mark.kind + "-->\n")
	}
	return ast.WalkSkipChildren, nil
}
