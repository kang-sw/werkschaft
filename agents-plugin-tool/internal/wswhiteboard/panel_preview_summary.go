package wswhiteboard

import (
	"container/list"
	"encoding/json"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

// PanelRevisionVisualKind classifies an opaque visual block updated inside a
// panel revision summary.
type PanelRevisionVisualKind uint8

const (
	PanelRevisionVisualNone PanelRevisionVisualKind = iota
	PanelRevisionVisualChart
	PanelRevisionVisualMermaid
)

// PanelRevisionBlock is one compact changed block extracted for an Option 1
// panel revision preview.
type PanelRevisionBlock struct {
	Markdown    string
	VisualKind  PanelRevisionVisualKind
	VisualTitle string
}

// PanelRevisionSummary holds the Option 1 semantic summary for a partial
// update between two immutable panel revisions.
type PanelRevisionSummary struct {
	Kicker       string
	Blocks       []PanelRevisionBlock
	OtherChanges int
}

const (
	panelSummaryCacheMaxEntries = 1024
	panelSummaryCacheMaxBytes   = 2 << 20
	panelSummaryCacheOverhead   = 384

	panelSummaryMaxBlocks      = 4
	panelSummaryMaxKickerRunes = 80
	panelSummaryMaxBlockRunes  = 240
	panelSummaryMaxTableRows   = 4
	panelSummaryMaxMetricsLine = 3
)

type panelSummaryCacheEntry struct {
	key              panelDiffCacheKey
	oldText, curText string
	summary          *PanelRevisionSummary
	ok               bool
	cost             int
}

type panelSummaryCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	bytes      int
	ll         *list.List // front = most recently used
	items      map[panelDiffCacheKey]*list.Element
}

func newPanelSummaryCache(maxEntries, maxBytes int) *panelSummaryCache {
	if maxEntries < 0 {
		maxEntries = 0
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &panelSummaryCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[panelDiffCacheKey]*list.Element),
	}
}

var globalPanelSummaryCache = newPanelSummaryCache(panelSummaryCacheMaxEntries, panelSummaryCacheMaxBytes)

func (c *panelSummaryCache) size() (entries, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items), c.bytes
}

func panelSummaryCacheCost(key panelDiffCacheKey, priorText, curText string, s *PanelRevisionSummary) int {
	cost := panelSummaryCacheOverhead + len(key.priorID) + len(key.curID) + len(priorText) + len(curText)
	if s != nil {
		cost += len(s.Kicker)
		for _, b := range s.Blocks {
			cost += 32 + len(b.Markdown) + len(b.VisualTitle)
		}
	}
	return cost
}

func clonePanelSummary(s *PanelRevisionSummary) *PanelRevisionSummary {
	if s == nil {
		return nil
	}
	cp := *s
	if s.Blocks != nil {
		cp.Blocks = append([]PanelRevisionBlock(nil), s.Blocks...)
	}
	return &cp
}

func (c *panelSummaryCache) get(key panelDiffCacheKey, priorText, curText string) (*PanelRevisionSummary, bool, bool) {
	c.mu.Lock()
	el, found := c.items[key]
	if !found {
		c.mu.Unlock()
		return nil, false, false
	}
	e := el.Value.(*panelSummaryCacheEntry)
	c.mu.Unlock()
	if e.oldText != priorText || e.curText != curText {
		return nil, false, false
	}
	out := clonePanelSummary(e.summary)
	ok := e.ok
	c.mu.Lock()
	if cur, exists := c.items[key]; exists && cur == el {
		c.ll.MoveToFront(cur)
	}
	c.mu.Unlock()
	return out, ok, true
}

func (c *panelSummaryCache) put(key panelDiffCacheKey, priorText, curText string, s *PanelRevisionSummary, ok bool) {
	cost := panelSummaryCacheCost(key, priorText, curText, s)
	if c.maxEntries <= 0 || c.maxBytes <= 0 || cost > c.maxBytes {
		return
	}
	storedKey := panelDiffCacheKey{
		priorID: strings.Clone(key.priorID),
		curID:   strings.Clone(key.curID),
		priorFP: key.priorFP,
		curFP:   key.curFP,
	}
	var stored *PanelRevisionSummary
	if s != nil {
		stored = &PanelRevisionSummary{
			Kicker:       strings.Clone(s.Kicker),
			OtherChanges: s.OtherChanges,
		}
		if len(s.Blocks) > 0 {
			stored.Blocks = make([]PanelRevisionBlock, len(s.Blocks))
			for i, b := range s.Blocks {
				stored.Blocks[i] = PanelRevisionBlock{
					Markdown:    strings.Clone(b.Markdown),
					VisualKind:  b.VisualKind,
					VisualTitle: strings.Clone(b.VisualTitle),
				}
			}
		}
	}
	e := &panelSummaryCacheEntry{
		key:     storedKey,
		oldText: strings.Clone(priorText),
		curText: strings.Clone(curText),
		summary: stored,
		ok:      ok,
		cost:    cost,
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, exists := c.items[storedKey]; exists {
		c.removeLocked(el)
	}
	for len(c.items) >= c.maxEntries || c.bytes+cost > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
	c.items[storedKey] = c.ll.PushFront(e)
	c.bytes += cost
}

func (c *panelSummaryCache) removeLocked(el *list.Element) {
	e := el.Value.(*panelSummaryCacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.bytes -= e.cost
}

// SummarizePanelRevision computes a bounded Option 1 semantic preview summary
// for an immutable (prior, cur) panel revision pair, reusing diffPanelMemoized
// and a bounded summary LRU cache. Returns (nil, false) when the caller should
// fall back to the existing top-lead preview.
func SummarizePanelRevision(prior, cur Entry) (*PanelRevisionSummary, bool) {
	if prior.Mockup != nil || cur.Mockup != nil {
		return nil, false
	}
	if strings.TrimSpace(prior.Text) == "" || strings.TrimSpace(cur.Text) == "" {
		return nil, false
	}
	key := panelDiffCacheKeyFor(prior.ID, cur.ID, prior.Text, cur.Text)
	if s, ok, hit := globalPanelSummaryCache.get(key, prior.Text, cur.Text); hit {
		return s, ok
	}
	s, ok := computePanelRevisionSummary(prior, cur)
	globalPanelSummaryCache.put(key, prior.Text, cur.Text, s, ok)
	return clonePanelSummary(s), ok
}

type summaryGroup struct {
	kicker          string
	blocks          []PanelRevisionBlock
	overflow        int
	headingFallback string
	pendingMetrics  []string
}

func (g *summaryGroup) flushMetrics() {
	if len(g.pendingMetrics) == 0 {
		return
	}
	line := strings.Join(g.pendingMetrics, " · ")
	g.pendingMetrics = nil
	g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(line, panelSummaryMaxBlockRunes)})
}

func (g *summaryGroup) addMetric(text string) {
	text = normalizeSummaryInline(text)
	if text == "" {
		return
	}
	g.pendingMetrics = append(g.pendingMetrics, text)
	if len(g.pendingMetrics) >= panelSummaryMaxMetricsLine {
		g.flushMetrics()
	}
}

func (g *summaryGroup) addBlock(b PanelRevisionBlock) {
	if b.VisualKind == PanelRevisionVisualNone && strings.TrimSpace(b.Markdown) == "" {
		return
	}
	g.blocks = append(g.blocks, b)
}

type summaryCollector struct {
	groups []*summaryGroup
	index  map[string]*summaryGroup
}

func newSummaryCollector() *summaryCollector {
	return &summaryCollector{index: make(map[string]*summaryGroup)}
}

func (c *summaryCollector) group(kicker string) *summaryGroup {
	kicker = truncateSummaryRunes(normalizeSummaryInline(kicker), panelSummaryMaxKickerRunes)
	if g, ok := c.index[kicker]; ok {
		return g
	}
	g := &summaryGroup{kicker: kicker}
	c.index[kicker] = g
	c.groups = append(c.groups, g)
	return g
}

func (c *summaryCollector) build() (*PanelRevisionSummary, bool) {
	var nonEmpty []*summaryGroup
	for _, g := range c.groups {
		g.flushMetrics()
		if len(g.blocks) == 0 && g.headingFallback != "" {
			g.blocks = append(g.blocks, PanelRevisionBlock{Markdown: truncateSummaryRunes(g.headingFallback, panelSummaryMaxBlockRunes)})
		}
		if len(g.blocks) > 0 {
			nonEmpty = append(nonEmpty, g)
		}
	}
	if len(nonEmpty) == 0 {
		return nil, false
	}
	primary := nonEmpty[0]
	shown := primary.blocks
	other := primary.overflow
	if len(shown) > panelSummaryMaxBlocks {
		other += len(shown) - panelSummaryMaxBlocks
		shown = shown[:panelSummaryMaxBlocks]
	}
	if len(nonEmpty) > 1 {
		other += len(nonEmpty) - 1
	}
	return &PanelRevisionSummary{
		Kicker:       primary.kicker,
		Blocks:       append([]PanelRevisionBlock(nil), shown...),
		OtherChanges: other,
	}, true
}

func computePanelRevisionSummary(prior, cur Entry) (*PanelRevisionSummary, bool) {
	d := diffPanelMemoized(prior, cur)
	if d == nil || len(d.edits) == 0 {
		return nil, false
	}
	oldSrc := []byte(prior.Text)
	curSrc := []byte(cur.Text)
	oldUnits := bodyUnits(panelDiffParser.Parse(text.NewReader(oldSrc)), oldSrc)
	curUnits := bodyUnits(panelDiffParser.Parse(text.NewReader(curSrc)), curSrc)
	if len(oldUnits)*len(curUnits) > maxDiffCells {
		return nil, false
	}

	type pairedViewEntry struct {
		edit    blockEdit
		oldTree *wsvTree
		curTree *wsvTree
		diff    *wsViewDiff
	}
	pairedByEdit := make(map[int]pairedViewEntry)
	oldPairedWSV := 0
	curPairedWSV := 0
	wsvTotal := 0
	changed := 0
	hasAddOrMod := false

	for idx, edit := range d.edits {
		if edit.Block < 0 || edit.Block > len(curUnits) || edit.oldFrom < 0 || edit.oldTo < edit.oldFrom || edit.oldTo > len(oldUnits) {
			return nil, false
		}
		switch edit.Kind {
		case MarkNew:
			changed++
			hasAddOrMod = true
		case MarkDel:
			changed += edit.oldTo - edit.oldFrom
		case MarkMod:
			if oldView, curView := pairedWSViews(edit, oldUnits, curUnits); oldView != nil {
				oldViewRaw := oldView.source(oldSrc)
				curViewRaw := curView.source(curSrc)
				vd, oldTree, curTree := diffWSViewPreservingWSTags(oldViewRaw, curViewRaw)
				if vd == nil {
					return nil, false
				}
				oldPairedWSV++
				curPairedWSV++
				wsvTotal += max(wsvLeafUnitCount(oldTree.root), wsvLeafUnitCount(curTree.root))
				changed += vd.Added + vd.Modified + vd.Removed
				if vd.Added > 0 || vd.Modified > 0 {
					hasAddOrMod = true
				}
				pairedByEdit[idx] = pairedViewEntry{
					edit:    edit,
					oldTree: oldTree,
					curTree: curTree,
					diff:    vd,
				}
				continue
			}
			changed++
			hasAddOrMod = true
		}
	}

	total := max(len(oldUnits)-oldPairedWSV, len(curUnits)-curPairedWSV) + wsvTotal
	if !hasAddOrMod || total == 0 || changed*10 >= total*7 {
		return nil, false
	}

	collector := newSummaryCollector()
	for idx, edit := range d.edits {
		if edit.Kind != MarkNew && edit.Kind != MarkMod {
			continue
		}
		if pv, ok := pairedByEdit[idx]; ok {
			extractWSViewSummary(collector, pv.oldTree, pv.curTree, pv.diff)
			continue
		}
		if edit.Block >= len(curUnits) {
			continue
		}
		unit := curUnits[edit.Block]
		kicker := nearestMDHeading(curUnits, curSrc, edit.Block)
		if unit.node.Kind() == ast.KindHeading {
			headingText := normalizeSummaryInline(mdPlainText(unit.node, curSrc))
			if headingText != "" {
				g := collector.group(headingText)
				if g.headingFallback == "" {
					g.headingFallback = headingText
				}
			}
			continue
		}
		if unit.node.Kind() == ast.KindHTMLBlock {
			continue
		}
		g := collector.group(kicker)
		if unit.node.Kind() == extast.KindTable {
			var oldTable ast.Node
			if edit.Kind == MarkMod && edit.oldFrom < edit.oldTo && edit.oldFrom < len(oldUnits) && oldUnits[edit.oldFrom].node.Kind() == extast.KindTable {
				oldTable = oldUnits[edit.oldFrom].node
			}
			extractMDTableSummary(g, oldTable, oldSrc, unit.node, curSrc)
			continue
		}
		if unit.node.Kind() == ast.KindListItem {
			body := normalizeSummaryInline(mdPlainText(unit.node, curSrc))
			if body != "" {
				g.addBlock(PanelRevisionBlock{Markdown: "- " + truncateSummaryRunes(body, panelSummaryMaxBlockRunes)})
			}
			continue
		}
		if wsBlock, ok := unit.node.(*wsViewBlock); ok {
			if tree := parseWSView(wsBlock.source(curSrc), &pageData{preserveWSTags: true}); tree != nil {
				extractNewWSViewRootSummary(g, tree)
			}
			continue
		}
		if fcb, ok := unit.node.(*ast.FencedCodeBlock); ok && strings.EqualFold(strings.TrimSpace(string(fcb.Language(curSrc))), "mermaid") {
			g.addBlock(PanelRevisionBlock{VisualKind: PanelRevisionVisualMermaid})
			continue
		}
		body := normalizeSummaryInline(mdPlainText(unit.node, curSrc))
		if body != "" {
			g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(body, panelSummaryMaxBlockRunes)})
		}
	}

	return collector.build()
}

func wsvLeafUnitCount(u *wsvUnit) int {
	if u == nil {
		return 0
	}
	if u.tag == "li" {
		n := 1
		for _, c := range u.children {
			n += wsvLeafUnitCount(c)
		}
		return n
	}
	if wsvWrappers[u.tag] || u.tag == "v:beat" || u.tag == "v:step" {
		n := 0
		if u.head != "" {
			n = 1
		}
		for _, c := range u.children {
			n += wsvLeafUnitCount(c)
		}
		return n
	}
	return 1
}

func nearestMDHeading(units []bodyUnit, src []byte, blockIdx int) string {
	for i := blockIdx - 1; i >= 0; i-- {
		if units[i].node.Kind() == ast.KindHeading {
			if h := normalizeSummaryInline(mdPlainText(units[i].node, src)); h != "" {
				return h
			}
		}
	}
	return ""
}

func mdPlainText(root ast.Node, src []byte) string {
	var b strings.Builder
	var skipStack []string
	skipNestedList := root.Kind() == ast.KindListItem
	var walk func(ast.Node)
	walk = func(n ast.Node) {
		switch n.Kind() {
		case ast.KindHTMLBlock:
			return
		case ast.KindRawHTML:
			rh := n.(*ast.RawHTML)
			for i := 0; i < rh.Segments.Len(); i++ {
				seg := rh.Segments.At(i)
				raw := string(seg.Value(src))
				if len(skipStack) == 0 && isPreservedWSTag(raw) {
					b.WriteString(raw)
					continue
				}
				updateDangerousTagStack(&skipStack, raw)
			}
			return
		case ast.KindList:
			if skipNestedList && n != root {
				return
			}
		case ast.KindText:
			if len(skipStack) > 0 {
				return
			}
			tn := n.(*ast.Text)
			b.Write(tn.Segment.Value(src))
			if tn.SoftLineBreak() || tn.HardLineBreak() {
				b.WriteByte(' ')
			}
			return
		case ast.KindString:
			if len(skipStack) > 0 {
				return
			}
			b.Write(n.(*ast.String).Value)
			return
		case ast.KindCodeSpan:
			if len(skipStack) > 0 {
				return
			}
			var inner strings.Builder
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if tn, ok := c.(*ast.Text); ok {
					inner.Write(tn.Segment.Value(src))
					if tn.SoftLineBreak() || tn.HardLineBreak() {
						inner.WriteByte(' ')
					}
				} else if sn, ok := c.(*ast.String); ok {
					inner.Write(sn.Value)
				}
			}
			writeCodeSpan(&b, inner.String())
			return
		case ast.KindFencedCodeBlock, ast.KindCodeBlock:
			if len(skipStack) > 0 {
				return
			}
			if fcb, ok := n.(*ast.FencedCodeBlock); ok && strings.EqualFold(strings.TrimSpace(string(fcb.Language(src))), "mermaid") {
				return
			}
			for i := 0; i < n.Lines().Len(); i++ {
				seg := n.Lines().At(i)
				if line := strings.TrimSpace(string(seg.Value(src))); line != "" {
					writeCodeSpan(&b, line)
					break
				}
			}
			return
		}
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c)
		}
		if len(skipStack) == 0 && (n.Kind() == ast.KindParagraph || n.Kind() == ast.KindHeading || n.Kind() == ast.KindBlockquote) {
			b.WriteByte(' ')
		}
	}
	walk(root)
	return b.String()
}

func writeCodeSpan(b *strings.Builder, code string) {
	if strings.ContainsAny(code, "\r\n") {
		code = strings.ReplaceAll(code, "\r\n", " ")
		code = strings.ReplaceAll(code, "\n", " ")
		code = strings.ReplaceAll(code, "\r", " ")
	}
	ticks := codeSpanFence(code)
	b.WriteString(ticks)
	if strings.HasPrefix(code, "`") || strings.HasSuffix(code, "`") {
		b.WriteByte(' ')
		b.WriteString(code)
		b.WriteByte(' ')
	} else {
		b.WriteString(code)
	}
	b.WriteString(ticks)
}

func codeSpanFence(code string) string {
	maxRun := 0
	run := 0
	for i := 0; i < len(code); i++ {
		if code[i] == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", maxRun+1)
}

func isSafeWSTagAttrName(name string) bool {
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "on") {
		return false
	}
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isPreservedWSTag(raw string) bool {
	if len(raw) < 9 || raw[0] != '<' || raw[len(raw)-1] != '>' {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "</ws:wref") || strings.HasPrefix(lower, "</ws:act") {
		prefixLen := len("</ws:act")
		if strings.HasPrefix(lower, "</ws:wref") {
			prefixLen = len("</ws:wref")
		}
		return strings.TrimSpace(lower[prefixLen:len(lower)-1]) == ""
	}
	var prefixLen int
	switch {
	case strings.HasPrefix(lower, "<ws:wref"):
		prefixLen = len("<ws:wref")
	case strings.HasPrefix(lower, "<ws:act"):
		prefixLen = len("<ws:act")
	default:
		return false
	}
	if prefixLen >= len(lower) {
		return false
	}
	next := lower[prefixLen]
	if next != ' ' && next != '\t' && next != '\n' && next != '\r' && next != '/' && next != '>' {
		return false
	}
	// Require exactly one complete HTML tag token with safe attributes so
	// trailing markup (e.g. <script>) cannot ride along in the same segment.
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	tt := z.Next()
	if tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken {
		return false
	}
	if len(z.Raw()) != len(raw) {
		return false
	}
	name, hasAttr := z.TagName()
	tag := strings.ToLower(string(name))
	if tag != "ws:wref" && tag != "ws:act" {
		return false
	}
	for hasAttr {
		key, _, more := z.TagAttr()
		hasAttr = more
		if !isSafeWSTagAttrName(string(key)) {
			return false
		}
	}
	return true
}

func updateDangerousTagStack(stack *[]string, raw string) {
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return
		case xhtml.StartTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if wsvDangerous[tag] || tag == "svg" || tag == "canvas" {
				*stack = append(*stack, tag)
			}
		case xhtml.EndTagToken:
			if len(*stack) > 0 {
				name, _ := z.TagName()
				tag := strings.ToLower(string(name))
				if (*stack)[len(*stack)-1] == tag {
					*stack = (*stack)[:len(*stack)-1]
				}
			}
		}
	}
}

func extractMDTableRows(table ast.Node, src []byte) ([]string, [][]string) {
	var header []string
	var rows [][]string
	for r := table.FirstChild(); r != nil; r = r.NextSibling() {
		if r.Kind() != extast.KindTableHeader && r.Kind() != extast.KindTableRow {
			continue
		}
		var cells []string
		for c := r.FirstChild(); c != nil; c = c.NextSibling() {
			if c.Kind() != extast.KindTableCell {
				continue
			}
			cells = append(cells, normalizeSummaryInline(mdPlainText(c, src)))
		}
		if r.Kind() == extast.KindTableHeader {
			header = cells
		} else {
			rows = append(rows, cells)
		}
	}
	return header, rows
}

func tableRowKey(cells []string) string {
	return strings.Join(cells, "\x00")
}

func formatTableRowBullet(cells []string) string {
	var nonEmpty []string
	for _, c := range cells {
		if c != "" {
			nonEmpty = append(nonEmpty, c)
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	if len(nonEmpty) == 1 {
		return "- " + truncateSummaryRunes(nonEmpty[0], panelSummaryMaxBlockRunes)
	}
	return "- " + truncateSummaryRunes(nonEmpty[0]+": "+strings.Join(nonEmpty[1:], ", "), panelSummaryMaxBlockRunes)
}

func extractMDTableSummary(g *summaryGroup, oldTable ast.Node, oldSrc []byte, curTable ast.Node, curSrc []byte) {
	curHeader, curRows := extractMDTableRows(curTable, curSrc)
	var changed [][]string
	if oldTable == nil {
		changed = curRows
	} else {
		oldHeader, oldRows := extractMDTableRows(oldTable, oldSrc)
		oldSet := make(map[string]int, len(oldRows))
		for _, row := range oldRows {
			oldSet[tableRowKey(row)]++
		}
		for _, row := range curRows {
			k := tableRowKey(row)
			if oldSet[k] > 0 {
				oldSet[k]--
				continue
			}
			changed = append(changed, row)
		}
		if len(changed) == 0 && len(curHeader) > 0 && tableRowKey(curHeader) != tableRowKey(oldHeader) {
			changed = append(changed, curHeader)
		}
	}
	if oldTable == nil && len(changed) == 0 && len(curHeader) > 0 {
		changed = append(changed, curHeader)
	}
	emitted := 0
	for _, row := range changed {
		line := formatTableRowBullet(row)
		if line == "" {
			continue
		}
		if emitted >= panelSummaryMaxTableRows {
			g.overflow++
			continue
		}
		g.addBlock(PanelRevisionBlock{Markdown: line})
		emitted++
	}
}

func extractNewWSViewRootSummary(g *summaryGroup, tree *wsvTree) {
	if tree == nil || tree.root == nil {
		return
	}
	node := tree.root.node
	if title := normalizeSummaryInline(wsvAttr(node, "title")); title != "" {
		g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(title, panelSummaryMaxBlockRunes)})
		return
	}
	if body := normalizeSummaryInline(wsvSummaryPlain(node)); body != "" {
		g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(body, panelSummaryMaxBlockRunes)})
	}
}

func extractWSViewSummary(collector *summaryCollector, oldTree, curTree *wsvTree, vd *wsViewDiff) {
	if curTree == nil || vd == nil {
		return
	}
	for _, item := range vd.Items {
		if item.Kind != MarkNew && item.Kind != MarkMod {
			continue
		}
		loc := item.Locator
		isHead := false
		if strings.HasSuffix(loc, "/@head") {
			loc = strings.TrimSuffix(loc, "/@head")
			isHead = true
		}
		node := curTree.nodes[loc]
		if node == nil {
			continue
		}
		kicker := wsvLocationKicker(curTree, node)
		if isHead {
			head := wsvHeadSummary(node, oldTree, loc)
			if head != "" {
				g := collector.group(kicker)
				g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(head, panelSummaryMaxBlockRunes)})
			}
			continue
		}
		tag := strings.ToLower(node.Data)
		switch tag {
		case "v:chart":
			g := collector.group(kicker)
			g.flushMetrics()
			title := extractChartTitle(node, curTree)
			g.addBlock(PanelRevisionBlock{
				VisualKind:  PanelRevisionVisualChart,
				VisualTitle: truncateSummaryRunes(normalizeSummaryInline(title), panelSummaryMaxKickerRunes),
			})
		case "v:mermaid":
			g := collector.group(kicker)
			g.flushMetrics()
			title := extractMermaidTitle(node, curTree)
			g.addBlock(PanelRevisionBlock{
				VisualKind:  PanelRevisionVisualMermaid,
				VisualTitle: truncateSummaryRunes(normalizeSummaryInline(title), panelSummaryMaxKickerRunes),
			})
		case "v:metric":
			g := collector.group(kicker)
			if text := wsvMetricSummary(node); text != "" {
				g.addMetric(text)
			}
		case "v:kv":
			g := collector.group(kicker)
			g.flushMetrics()
			if text := wsvKVSummary(node); text != "" {
				g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(text, panelSummaryMaxBlockRunes)})
			}
		case "v:callout", "v:card":
			g := collector.group(kicker)
			g.flushMetrics()
			if visual, ok := wsvNestedVisualChange(node, curTree, oldTree, loc); ok {
				g.addBlock(visual)
				continue
			}
			if text := wsvTitledContainerSummary(node); text != "" {
				g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(text, panelSummaryMaxBlockRunes)})
			}
		case "table":
			g := collector.group(kicker)
			g.flushMetrics()
			extractWSViewTableSummary(g, item, node)
		case "li":
			g := collector.group(kicker)
			g.flushMetrics()
			if text := normalizeSummaryInline(wsvSummaryPlain(node)); text != "" {
				g.addBlock(PanelRevisionBlock{Markdown: "- " + truncateSummaryRunes(text, panelSummaryMaxBlockRunes)})
			}
		case "v:figure":
			g := collector.group(kicker)
			g.flushMetrics()
			if visual, ok := wsvNestedVisualOnly(node, curTree); ok {
				g.addBlock(visual)
				continue
			}
			title := normalizeSummaryInline(firstNonEmpty(wsvAttr(node, "title"), wsvAttr(node, "caption"), wsvSummaryPlain(node)))
			if title != "" {
				g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(title, panelSummaryMaxBlockRunes)})
			}
		default:
			if wsvDangerous[tag] {
				continue
			}
			g := collector.group(kicker)
			g.flushMetrics()
			if visual, ok := wsvNestedVisualOnly(node, curTree); ok {
				g.addBlock(visual)
				continue
			}
			if text := normalizeSummaryInline(wsvSummaryPlain(node)); text != "" {
				g.addBlock(PanelRevisionBlock{Markdown: truncateSummaryRunes(text, panelSummaryMaxBlockRunes)})
			}
		}
	}
}

func wsvLocationKicker(tree *wsvTree, node *xhtml.Node) string {
	var parts []string
	add := func(label string) {
		label = normalizeSummaryInline(label)
		if label == "" || slices.Contains(parts, label) {
			return
		}
		parts = append(parts, label)
	}

	// Nearest preceding heading sibling at the same wrapper level.
	for prev := node.PrevSibling; prev != nil; prev = prev.PrevSibling {
		if prev.Type == xhtml.ElementNode && isHTMLHeadingTag(strings.ToLower(prev.Data)) {
			add(wsvSummaryPlain(prev))
			break
		}
	}

	// Walk enclosing containers, prioritizing tabs and titled cards/sections.
	var articleTitle string
	for cur := node.Parent; cur != nil; cur = cur.Parent {
		if cur.Type != xhtml.ElementNode {
			continue
		}
		tag := strings.ToLower(cur.Data)
		switch tag {
		case "v:tab":
			add(firstNonEmpty(wsvAttr(cur, "label"), wsvAttr(cur, "title"), wsvAttr(cur, "value")))
		case "v:card", "v:callout", "v:step", "v:beat", "v:drawer", "v:figure":
			add(firstNonEmpty(wsvAttr(cur, "title"), wsvAttr(cur, "label")))
		case "v:article":
			if articleTitle == "" {
				articleTitle = firstNonEmpty(wsvAttr(cur, "title"), wsvAttr(cur, "eyebrow"))
			}
		}
		if len(parts) >= 2 {
			break
		}
	}
	if len(parts) == 0 && articleTitle != "" {
		add(articleTitle)
	}
	if len(parts) == 0 && isHTMLHeadingTag(strings.ToLower(node.Data)) {
		return normalizeSummaryInline(wsvSummaryPlain(node))
	}
	if len(parts) > 2 {
		parts = parts[:2]
	}
	slices.Reverse(parts)
	return strings.Join(parts, " · ")
}

func isHTMLHeadingTag(tag string) bool {
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return true
	}
	return false
}

func wsvHeadSummary(node *xhtml.Node, oldTree *wsvTree, loc string) string {
	tag := strings.ToLower(node.Data)
	if tag == "v:tabs" {
		oldLabels := map[string]string{}
		if oldTree != nil && oldTree.nodes[loc] != nil {
			for c := oldTree.nodes[loc].FirstChild; c != nil; c = c.NextSibling {
				if c.Type == xhtml.ElementNode && strings.ToLower(c.Data) == "v:tab" {
					oldLabels[wsvAttr(c, "value")] = normalizeSummaryInline(wsvAttr(c, "label"))
				}
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == xhtml.ElementNode && strings.ToLower(c.Data) == "v:tab" {
				val := wsvAttr(c, "value")
				label := normalizeSummaryInline(wsvAttr(c, "label"))
				if label != "" && oldLabels[val] != label {
					return label
				}
			}
		}
		return ""
	}
	return normalizeSummaryInline(firstNonEmpty(
		wsvAttr(node, "title"),
		wsvAttr(node, "label"),
		wsvAttr(node, "subtitle"),
		wsvAttr(node, "eyebrow"),
	))
}

func wsvMetricSummary(node *xhtml.Node) string {
	label := normalizeSummaryInline(wsvAttr(node, "label"))
	value := normalizeSummaryInline(wsvAttr(node, "value"))
	unit := normalizeSummaryInline(wsvAttr(node, "unit"))
	note := normalizeSummaryInline(firstNonEmpty(wsvAttr(node, "note"), wsvAttr(node, "delta")))
	val := value
	if unit != "" && value != "" && !strings.Contains(value, unit) {
		val = value + " " + unit
	}
	var out string
	switch {
	case label != "" && val != "":
		out = label + ": " + val
	case label != "":
		out = label
	case val != "":
		out = val
	default:
		out = normalizeSummaryInline(wsvSummaryPlain(node))
	}
	if note != "" && out != "" && utf8.RuneCountInString(note) <= 24 {
		out += " (" + note + ")"
	}
	return out
}

func wsvKVSummary(node *xhtml.Node) string {
	k := normalizeSummaryInline(firstNonEmpty(wsvAttr(node, "k"), wsvAttr(node, "label")))
	v := normalizeSummaryInline(firstNonEmpty(wsvAttr(node, "v"), wsvAttr(node, "value")))
	switch {
	case k != "" && v != "":
		return k + ": " + v
	case k != "":
		return k
	case v != "":
		return v
	default:
		return normalizeSummaryInline(wsvSummaryPlain(node))
	}
}

func wsvTitledContainerSummary(node *xhtml.Node) string {
	title := normalizeSummaryInline(firstNonEmpty(wsvAttr(node, "title"), wsvAttr(node, "label")))
	body := normalizeSummaryInline(wsvSummaryPlain(node))
	switch {
	case title != "" && body != "":
		return title + ": " + body
	case title != "":
		return title
	default:
		return body
	}
}

func wsvNestedVisualChange(node *xhtml.Node, curTree, oldTree *wsvTree, loc string) (PanelRevisionBlock, bool) {
	if visual, ok := wsvNestedVisualOnly(node, curTree); ok {
		return visual, true
	}
	if oldTree == nil {
		return PanelRevisionBlock{}, false
	}
	oldNode := oldTree.nodes[loc]
	if oldNode == nil || strings.ToLower(oldNode.Data) != strings.ToLower(node.Data) {
		return PanelRevisionBlock{}, false
	}
	// If prose text inside an atomic card/callout is unchanged and an embedded
	// chart or mermaid source changed, report the visual update instead.
	if normalizeSummaryInline(wsvSummaryPlain(node)) != normalizeSummaryInline(wsvSummaryPlain(oldNode)) {
		return PanelRevisionBlock{}, false
	}
	curVisuals := collectWSVVisualSources(node, curTree)
	if len(curVisuals) == 0 {
		return PanelRevisionBlock{}, false
	}
	oldVisuals := collectWSVVisualSources(oldNode, oldTree)
	for i, cv := range curVisuals {
		if i >= len(oldVisuals) || cv.kind != oldVisuals[i].kind || cv.raw != oldVisuals[i].raw {
			return PanelRevisionBlock{
				VisualKind:  cv.kind,
				VisualTitle: truncateSummaryRunes(normalizeSummaryInline(cv.title), panelSummaryMaxKickerRunes),
			}, true
		}
	}
	return PanelRevisionBlock{}, false
}

type wsvVisualSource struct {
	kind  PanelRevisionVisualKind
	title string
	raw   string
}

func collectWSVVisualSources(root *xhtml.Node, tree *wsvTree) []wsvVisualSource {
	var out []wsvVisualSource
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n == nil {
			return
		}
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "v:chart" {
				out = append(out, wsvVisualSource{
					kind:  PanelRevisionVisualChart,
					title: extractChartTitle(n, tree),
					raw:   tree.source(n, false),
				})
				return
			}
			if tag == "v:mermaid" {
				out = append(out, wsvVisualSource{
					kind:  PanelRevisionVisualMermaid,
					title: extractMermaidTitle(n, tree),
					raw:   tree.source(n, false),
				})
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func wsvNestedVisualOnly(node *xhtml.Node, tree *wsvTree) (PanelRevisionBlock, bool) {
	if normalizeSummaryInline(wsvSummaryPlain(node)) != "" {
		return PanelRevisionBlock{}, false
	}
	var found *xhtml.Node
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if found != nil || n == nil {
			return
		}
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "v:chart" || tag == "v:mermaid" {
				found = n
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(node)
	if found == nil {
		return PanelRevisionBlock{}, false
	}
	if strings.ToLower(found.Data) == "v:chart" {
		return PanelRevisionBlock{
			VisualKind:  PanelRevisionVisualChart,
			VisualTitle: truncateSummaryRunes(normalizeSummaryInline(extractChartTitle(found, tree)), panelSummaryMaxKickerRunes),
		}, true
	}
	return PanelRevisionBlock{
		VisualKind:  PanelRevisionVisualMermaid,
		VisualTitle: truncateSummaryRunes(normalizeSummaryInline(extractMermaidTitle(found, tree)), panelSummaryMaxKickerRunes),
	}, true
}

func extractChartTitle(node *xhtml.Node, tree *wsvTree) string {
	if title := firstNonEmpty(wsvAttr(node, "title"), wsvAttr(node, "caption")); title != "" {
		return title
	}
	idxStr := wsvAttr(node, "data-wsv-chart-idx")
	if tree == nil || idxStr == "" {
		return ""
	}
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 || idx >= len(tree.charts) {
		return ""
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(tree.charts[idx].body), &spec); err != nil {
		return ""
	}
	switch t := spec["title"].(type) {
	case string:
		return t
	case map[string]any:
		if s, ok := t["text"].(string); ok {
			return s
		}
	}
	return ""
}

func extractMermaidTitle(node *xhtml.Node, tree *wsvTree) string {
	return firstNonEmpty(wsvAttr(node, "title"), wsvAttr(node, "caption"))
}

func extractWSViewTableSummary(g *summaryGroup, item wsViewDiffItem, curTable *xhtml.Node) {
	curRows := extractHTMLTableRows(curTable)
	var changed [][]string
	if item.Kind != MarkMod || item.Old == "" {
		changed = curRows
	} else {
		oldDoc, err := xhtml.Parse(strings.NewReader(item.Old))
		if err != nil {
			changed = curRows
		} else {
			oldRows := extractHTMLTableRows(oldDoc)
			oldSet := make(map[string]int, len(oldRows))
			for _, row := range oldRows {
				oldSet[tableRowKey(row)]++
			}
			for _, row := range curRows {
				k := tableRowKey(row)
				if oldSet[k] > 0 {
					oldSet[k]--
					continue
				}
				changed = append(changed, row)
			}
		}
	}
	emitted := 0
	for _, row := range changed {
		line := formatTableRowBullet(row)
		if line == "" {
			continue
		}
		if emitted >= panelSummaryMaxTableRows {
			g.overflow++
			continue
		}
		g.addBlock(PanelRevisionBlock{Markdown: line})
		emitted++
	}
}

func extractHTMLTableRows(root *xhtml.Node) [][]string {
	var rows [][]string
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && strings.ToLower(n.Data) == "tr" {
			var cells []string
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == xhtml.ElementNode {
					t := strings.ToLower(c.Data)
					if t == "td" || t == "th" {
						cells = append(cells, normalizeSummaryInline(wsvSummaryPlain(c)))
					}
				}
			}
			if len(cells) > 0 {
				rows = append(rows, cells)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return rows
}

func wsvSummaryPlain(root *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			if wsvDangerous[tag] || tag == "v:chart" || tag == "v:mermaid" || tag == "svg" || tag == "canvas" {
				return
			}
			if root.Data == "li" && n != root && (tag == "ul" || tag == "ol") {
				return
			}
			if tag == "v:term" {
				b.WriteString(firstNonEmpty(wsvAttr(n, "label"), wsvAttr(n, "title")))
				return
			}
			if tag == "ws:wref" || tag == "ws:act" {
				b.WriteString(serializeWSTag(n, tag))
				return
			}
			if tag == "code" {
				var inner strings.Builder
				var collectText func(*xhtml.Node)
				collectText = func(cur *xhtml.Node) {
					if cur.Type == xhtml.ElementNode {
						ct := strings.ToLower(cur.Data)
						if wsvDangerous[ct] || ct == "v:chart" || ct == "v:mermaid" || ct == "svg" || ct == "canvas" {
							return
						}
					}
					if cur.Type == xhtml.TextNode {
						inner.WriteString(cur.Data)
					}
					for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
						collectText(ch)
					}
				}
				collectText(n)
				if code := inner.String(); code != "" {
					writeCodeSpan(&b, code)
				}
				return
			}
		}
		if n.Type == xhtml.TextNode {
			b.WriteString(escapeLiteralWSTagsInText(n.Data))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "p" || tag == "br" || tag == "li" || isHTMLHeadingTag(tag) {
				b.WriteByte(' ')
			}
		}
	}
	walk(root)
	return b.String()
}

// escapeLiteralWSTagsInText backslash-escapes '<' before literal <ws:wref> or
// <ws:act> sequences found in DOM text nodes (e.g. from Markdown \<ws:wref/> or
// HTML entities &lt;ws:wref/&gt;) so the preview renderer keeps them as literal
// text instead of promoting them into live chips.
func escapeLiteralWSTagsInText(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '<' || !hasASCIIWSTagPrefix(s[i:]) {
			continue
		}
		escaped := false
		for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
			escaped = !escaped
		}
		if escaped {
			continue
		}
		b.WriteString(s[last:i])
		b.WriteByte('\\')
		b.WriteByte('<')
		last = i + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func hasASCIIWSTagPrefix(s string) bool {
	for _, prefix := range []string{"<ws:wref", "<ws:act", "</ws:wref", "</ws:act"} {
		if len(s) < len(prefix) || !hasASCIICasePrefix(s, prefix) {
			continue
		}
		if len(s) == len(prefix) {
			return true
		}
		c := s[len(prefix)]
		if c == '>' || c == '/' || c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			return true
		}
	}
	return false
}

func hasASCIICasePrefix(s, lowerPrefix string) bool {
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func serializeWSTag(n *xhtml.Node, tag string) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(tag)
	for _, a := range n.Attr {
		if a.Namespace != "" || !isSafeWSTagAttrName(a.Key) {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(strings.ToLower(a.Key))
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(a.Val))
		b.WriteByte('"')
	}
	if n.FirstChild == nil {
		b.WriteString("/>")
		return b.String()
	}
	b.WriteByte('>')
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(html.EscapeString(wsvSummaryPlain(c)))
	}
	b.WriteString("</")
	b.WriteString(tag)
	b.WriteByte('>')
	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// normalizeSummaryInline strips NUL/ASCII control characters and collapses
// whitespace into a single line without running an HTML tokenizer, keeping
// technical prose containing '<' and preserved <ws:wref>/<ws:act> tokens intact.
func normalizeSummaryInline(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if r == 0 || (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				inSpace = true
			}
			continue
		}
		if inSpace {
			b.WriteByte(' ')
			inSpace = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// stripSummaryHTMLTags strips raw HTML tags and dangerous subtrees; use only on
// actual raw HTML inputs, never on already-parsed AST or attribute plain text.
func stripSummaryHTMLTags(s string) string {
	z := xhtml.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	var skipStack []string
	for {
		tt := z.Next()
		switch tt {
		case xhtml.ErrorToken:
			return b.String()
		case xhtml.StartTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if wsvDangerous[tag] || tag == "svg" || tag == "canvas" {
				skipStack = append(skipStack, tag)
			}
		case xhtml.EndTagToken:
			if len(skipStack) > 0 {
				name, _ := z.TagName()
				tag := strings.ToLower(string(name))
				if skipStack[len(skipStack)-1] == tag {
					skipStack = skipStack[:len(skipStack)-1]
				}
			}
		case xhtml.TextToken:
			if len(skipStack) == 0 {
				b.WriteString(z.Token().Data)
			}
		}
	}
}

func truncateSummaryRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " ") + "…"
}
