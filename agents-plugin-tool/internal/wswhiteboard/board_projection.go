package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// NodeRender is a cached, theme-free node or body and its host hydration flags.
type NodeRender struct {
	Fragment      RenderedFragment
	Mermaid, Math bool
}

// NodeReuse reuses the complete dependency key. The caller namespaces keys by
// asset revision and external render inputs (file/watch stamps). Render closures
// are never nested and never call NodeReuse. Returned values must be immutable.
type NodeReuse func(key string, render func() (NodeRender, error)) (NodeRender, error)

// TopicProjectionUnit is immutable after build, including its maps and slices.
type TopicProjectionUnit struct {
	Projection    TopicProjection
	Fragments     map[string]RenderedFragment
	Mermaid, Math bool
}

// TopicProjectionReuse uses the same topicRevision as legacy TopicReuse. Its
// caller owns the same external invalidation and asset-revision namespace.
type TopicProjectionReuse func(name, revision string, build func() (TopicProjectionUnit, error)) (TopicProjectionUnit, error)

// BoardJSONReuse optionally reuses whole topics and individual nodes/bodies.
type BoardJSONReuse struct {
	Topic TopicProjectionReuse
	Node  NodeReuse
}

// BoardProjection is immutable after build and safe to share across goroutines.
// Consumers of Snapshot and DeltaFrom must also treat returned maps as immutable.
type BoardProjection struct {
	Rev         string
	Shell       BoardShellState
	Order       []string
	Topics      map[string]TopicProjection
	Fragments   map[string]RenderedFragment
	topicHashes map[string]string
}

// ProjectBoard projects the served board using a captured current asset source.
func ProjectBoard(view View, reuse BoardJSONReuse) (Regions, *BoardProjection, error) {
	return ProjectBoardFor(wsdevassets.Current(), view, reuse)
}

// ProjectBoardFor renders keyed nodes directly, never rendering topic HTML for
// LazyHistory views. Non-lazy board-shell templates may render deferred topics
// through the legacy path, just as RenderUnitsFor does.
func ProjectBoardFor(snap *wsdevassets.Snapshot, view View, reuse BoardJSONReuse) (Regions, *BoardProjection, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return Regions{}, nil, fmt.Errorf("whiteboard page assets: %w", err)
	}
	view.Layout = LayoutFull
	p := pageDataBase(view, a)
	p.lazyAssets = a
	board := &BoardProjection{Order: make([]string, 0, len(view.Topics)), Topics: map[string]TopicProjection{}, Fragments: map[string]RenderedFragment{}, topicHashes: map[string]string{}}
	for _, t := range view.Topics {
		build := func() (TopicProjectionUnit, error) { return p.projectTopic(t, reuse.Node) }
		var unit TopicProjectionUnit
		if reuse.Topic != nil {
			unit, err = reuse.Topic(t.Name, p.topicRevision(t), build)
		} else {
			unit, err = build()
		}
		if err != nil {
			return Regions{}, nil, fmt.Errorf("whiteboard topic %s: %w", t.Name, err)
		}
		board.Order = append(board.Order, t.Name)
		board.Topics[t.Name] = unit.Projection
		board.topicHashes[t.Name] = projectionHash(unit.Projection)
		for k, f := range unit.Fragments {
			board.Fragments[k] = f
		}
		p.Mermaid = p.Mermaid || unit.Mermaid
		p.hasMath = p.hasMath || unit.Math
	}
	// Clear projection-only marker hosts before the legacy trailing shell renders
	// deferred history. Lazy shells never render those topics at all.
	p.projection = nil
	p.bodySlots = nil
	clear(p.docs)
	clear(p.entries)
	var shell, panels strings.Builder
	if err = p.tmpl.ExecuteTemplate(&shell, "board-shell", p); err != nil {
		return Regions{}, nil, err
	}
	for _, panel := range view.Panels {
		if err = p.tmpl.ExecuteTemplate(&panels, "panel", p.PanelOf(panel)); err != nil {
			return Regions{}, nil, err
		}
	}
	f := renderedFragment(FragmentNode, shell.String(), nil)
	board.Fragments[f.Hash] = f
	board.Shell = BoardShellState{Ref: f.Hash, Mermaid: p.Mermaid, Math: p.hasMath, CountPolicy: p.CountPolicy, CountAcks: p.CountAcks, LazyHistory: p.LazyHistory}
	board.Rev = BoardJSONRevPrefix + projectionHash(struct {
		Shell  BoardShellState
		Order  []string
		Topics map[string]string
	}{board.Shell, board.Order, board.topicHashes})
	return Regions{Panels: template.HTML(panels.String()), Mermaid: p.Mermaid, Math: p.hasMath, CountPolicy: p.CountPolicy, CountAcks: p.CountAcks}, board, nil
}

func projectionHash(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("whiteboard projection key: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func renderedFragment(kind, html string, frame *FramedDocSpec) RenderedFragment {
	return RenderedFragment{Hash: projectionHash(struct {
		Kind, HTML string
		Frame      *FramedDocSpec
	}{kind, html, frame}), Kind: kind, HTML: html, Frame: frame}
}

func fragmentSlot(f RenderedFragment) template.HTML {
	return template.HTML(BoardJSONSlotOpen + f.Hash + BoardJSONSlotClose)
}

// Snapshot returns the complete immutable wire snapshot (without copying).
func (b *BoardProjection) Snapshot() BoardJsonSnapshot {
	return BoardJsonSnapshot{Rev: b.Rev, BoardShell: b.Shell, TopicOrder: b.Order, Topics: b.Topics, ContentDict: b.Fragments}
}

// DeltaFrom returns false only for an identical canonical revision. A nil
// baseline emits all topics, order, shell and fragments against an empty rev.
func (b *BoardProjection) DeltaFrom(prev *BoardProjection) (BoardJsonDelta, bool) {
	if prev != nil && b.Rev == prev.Rev {
		return BoardJsonDelta{}, false
	}
	d := BoardJsonDelta{Rev: b.Rev, TopicUpserts: map[string]TopicDelta{}, ContentDict: map[string]RenderedFragment{}}
	if prev != nil {
		d.BaseRev = prev.Rev
	}
	if prev == nil || !reflect.DeepEqual(b.Order, prev.Order) {
		d.TopicOrder = &b.Order
	}
	if prev == nil || b.Shell != prev.Shell {
		shell := b.Shell
		d.BoardShell = &shell
	}
	needed := map[string]bool{}
	for _, name := range b.Order {
		if prev == nil || b.topicHashes[name] != prev.topicHashes[name] {
			t := b.Topics[name]
			d.TopicUpserts[name] = t
			topicFragmentRefs(t, needed)
		}
	}
	if d.BoardShell != nil {
		needed[b.Shell.Ref] = true
	}
	for hash := range needed {
		if prev != nil {
			if _, ok := prev.Fragments[hash]; ok {
				continue
			}
		}
		d.ContentDict[hash] = b.Fragments[hash]
	}
	if prev != nil {
		for name := range prev.Topics {
			if _, ok := b.Topics[name]; !ok {
				d.TopicRemoves = append(d.TopicRemoves, name)
			}
		}
		for hash := range prev.Fragments {
			if _, ok := b.Fragments[hash]; !ok {
				d.ContentEvict = append(d.ContentEvict, hash)
			}
		}
	}
	sort.Strings(d.TopicRemoves)
	sort.Strings(d.ContentEvict)
	return d, true
}

func topicFragmentRefs(t TopicProjection, out map[string]bool) {
	if t.HeadlineRef != "" {
		out[t.HeadlineRef] = true
	}
	for _, n := range t.Nodes {
		out[n.Ref] = true
		for _, ref := range n.Slots {
			out[ref] = true
		}
	}
}

func assembleNode(t TopicProjection, fragments map[string]RenderedFragment, key string) string {
	n := t.Nodes[key]
	html := fragments[n.Ref].HTML
	if len(n.Children) > 0 || strings.Contains(html, BoardJSONChildren) {
		var children strings.Builder
		for _, child := range n.Children {
			children.WriteString(assembleNode(t, fragments, child))
		}
		html = strings.Replace(html, BoardJSONChildren, children.String(), 1)
	}
	for _, ref := range n.Slots {
		html = strings.ReplaceAll(html, BoardJSONSlotOpen+ref+BoardJSONSlotClose, fragments[ref].HTML)
	}
	return html
}

func withTopicHash(html, hash string) string {
	at := strings.IndexByte(html, '>')
	return html[:at] + ` data-th="` + hash + `"` + html[at:]
}

// AssembleTopicHTML returns exactly a legacy TopicUnit.HTML, including data-th.
func (b *BoardProjection) AssembleTopicHTML(name string) (string, bool) {
	t, ok := b.Topics[name]
	if !ok {
		return "", false
	}
	return withTopicHash(assembleNode(t, b.Fragments, t.Root), t.Th), true
}

// AssembleBoardHTML is the byte-identical compatibility serialization.
func (b *BoardProjection) AssembleBoardHTML() string {
	var out strings.Builder
	for _, name := range b.Order {
		html, _ := b.AssembleTopicHTML(name)
		out.WriteString(html)
		out.WriteString(b.Topics[name].After)
	}
	out.WriteString(b.Fragments[b.Shell.Ref].HTML)
	return out.String()
}

// ThemeFragment pins the request theme on frame documents without changing the
// canonical hash. Panel, diff and reply fragments may themselves contain frames.
func ThemeFragment(f RenderedFragment, theme string) RenderedFragment {
	f.HTML = string(ThemeFrames(template.HTML(f.HTML), theme))
	return f
}
