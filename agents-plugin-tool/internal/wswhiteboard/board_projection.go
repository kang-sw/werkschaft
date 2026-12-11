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
	digest        string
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
	Rev           string
	Shell         BoardShellState
	Order         []string
	Topics        map[string]TopicProjection
	units         map[string]TopicProjectionUnit
	shellFragment RenderedFragment
	observe       func(string)
	topicHashes   map[string]string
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
	board := &BoardProjection{Order: make([]string, 0, len(view.Topics)), Topics: map[string]TopicProjection{}, units: map[string]TopicProjectionUnit{}, observe: p.observe, topicHashes: map[string]string{}}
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
		board.topicHashes[t.Name] = unit.digest
		board.units[t.Name] = unit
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
	board.shellFragment = f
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

// Fragment resolves a hash without materializing the board-wide dictionary.
// Topic maps are immutable and shared; the top-level index has one entry per topic.
func (b *BoardProjection) Fragment(hash string) (RenderedFragment, bool) {
	if hash == b.Shell.Ref {
		return b.shellFragment, true
	}
	for _, unit := range b.units {
		if f, ok := unit.Fragments[hash]; ok {
			return f, true
		}
	}
	return RenderedFragment{}, false
}

// Fragments flattens an independent dictionary for full snapshots and inspection.
// Mutation paths keep the immutable per-topic maps instead of calling this method.
func (b *BoardProjection) Fragments() map[string]RenderedFragment {
	out := map[string]RenderedFragment{b.Shell.Ref: b.shellFragment}
	for _, unit := range b.units {
		for hash, f := range unit.Fragments {
			out[hash] = f
			if b.observe != nil {
				b.observe("project/fragment-copy")
			}
		}
	}
	return out
}

// WithShellHTML returns a projection-local copy, leaving cached units and the
// original projection untouched. Callers may extend a shell before publication.
func (b *BoardProjection) WithShellHTML(html string) *BoardProjection {
	out := *b
	out.shellFragment = renderedFragment(FragmentNode, html, nil)
	out.Shell.Ref = out.shellFragment.Hash
	sum := sha256.Sum256([]byte(b.Rev + "\x00" + out.Shell.Ref))
	out.Rev = BoardJSONRevPrefix + hex.EncodeToString(sum[:])
	return &out
}

// Snapshot returns a complete wire snapshot with a fresh flattened dictionary.
func (b *BoardProjection) Snapshot() BoardJsonSnapshot {
	return BoardJsonSnapshot{Rev: b.Rev, BoardShell: b.Shell, TopicOrder: b.Order, Topics: b.Topics, ContentDict: b.Fragments()}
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
			if _, ok := prev.Fragment(hash); ok {
				continue
			}
		}
		d.ContentDict[hash], _ = b.Fragment(hash)
		if b.observe != nil {
			b.observe("project/fragment-copy")
		}
	}
	if prev != nil {
		for name := range prev.Topics {
			if _, ok := b.Topics[name]; !ok {
				d.TopicRemoves = append(d.TopicRemoves, name)
			}
		}
		// Only changed/removed units can release references. Shared units have
		// the same digest and immutable map, so never scan their fragments.
		evict := map[string]bool{}
		for name, old := range prev.units {
			if b.topicHashes[name] == prev.topicHashes[name] {
				continue
			}
			for hash := range old.Fragments {
				if _, ok := b.Fragment(hash); !ok {
					evict[hash] = true
				}
			}
		}
		if _, ok := b.Fragment(prev.Shell.Ref); !ok {
			evict[prev.Shell.Ref] = true
		}
		for hash := range evict {
			d.ContentEvict = append(d.ContentEvict, hash)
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
	return withTopicHash(assembleNode(t, b.units[name].Fragments, t.Root), t.Th), true
}

// AssembleBoardHTML is the byte-identical compatibility serialization.
func (b *BoardProjection) AssembleBoardHTML() string {
	var out strings.Builder
	for _, name := range b.Order {
		html, _ := b.AssembleTopicHTML(name)
		out.WriteString(html)
		out.WriteString(b.Topics[name].After)
	}
	out.WriteString(b.shellFragment.HTML)
	return out.String()
}

// ThemeFragment pins the request theme on frame documents without changing the
// canonical hash. Panel, diff and reply fragments may themselves contain frames.
func ThemeFragment(f RenderedFragment, theme string) RenderedFragment {
	f.HTML = string(ThemeFrames(template.HTML(f.HTML), theme))
	return f
}
