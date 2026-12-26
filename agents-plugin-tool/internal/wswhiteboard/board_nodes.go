package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

// Children are discovered before invoking a reuse closure. A leaf executes with
// nodeLeaf set, so helper templates inside it never create nested cache calls.
type projectionBuilder struct {
	reuse     NodeReuse
	topic     TopicProjection
	fragments map[string]RenderedFragment
	parent    *nodeChildren
	context   string
	badges    map[*TopicState]stateBadgeView
	settled   map[string]int
}

type nodeChildren struct {
	key  string
	keys []string
}

type askGroupData struct {
	askGroup
	Page *pageData
}
type gapData struct {
	timelinePart
	Page *pageData
}

func (p *pageData) AskGroupOf(g askGroup) askGroupData { return askGroupData{g, p} }
func (p *pageData) GapNode(g timelinePart) (template.HTML, error) {
	return p.Node("gap", gapData{g, p})
}
func (p *pageData) InputNode(h inputHeader) (template.HTML, error) { return p.Node("input", h) }
func (p *pageData) NodeChildren() template.HTML                    { return p.nodeChildren }

func (p *pageData) observeRender(stage string) {
	if p.observe != nil {
		p.observe(stage)
	}
}

func (p *pageData) nodeTemplate(name string, data any) (template.HTML, error) {
	var out strings.Builder
	err := p.tmpl.ExecuteTemplate(&out, name, data)
	return template.HTML(out.String()), err
}

func shellNode(name string) bool {
	switch name {
	case "topic", "stream", "history", "live", "row", "fold", "asks", "group":
		return true
	}
	return false
}

// Node is the shared SSR/projection template dispatch. The legacy composite
// assembles the same shell and leaf templates with literal children. Projection
// executes the child composite first and caches a shell containing only the
// children sentinel. Shell keys deliberately omit children and body references.
func (p *pageData) Node(name string, data any) (template.HTML, error) {
	if name == "doc" && !data.(topicData).HasFold() {
		return "", nil
	}
	shell := shellNode(name)
	if p.projection == nil || p.nodeLeaf {
		if p.projection == nil {
			p.observeRender("render/node")
		}
		old := p.nodeChildren
		defer func() { p.nodeChildren = old }()
		if shell {
			children, err := p.nodeTemplate("children-"+name, data)
			if err != nil {
				return "", err
			}
			p.nodeChildren = children
		}
		return p.nodeTemplate("node-"+name, data)
	}
	b := p.projection
	parent := b.parent
	key, kind, match := nodeIdentity(name, data)
	children := &nodeChildren{key: key}
	// mark: where this node's children start recording entry facts.
	mark := len(b.topic.EntriesOrder)
	if shell {
		b.parent = children
		_, err := p.nodeTemplate("children-"+name, data)
		b.parent = parent
		if err != nil {
			return "", err
		}
	}
	// Repeated groups and owner input headers have no unique legacy attribute.
	// nth-child is a compound selector evaluated among element siblings only.
	if name == "group" || name == "input" || name == "gap" {
		match += fmt.Sprintf(":nth-child(%d)", len(parent.keys)+1)
	}
	if name == "input" {
		// A retained owner message can occur in several iteration rows. Scope
		// its identity to the row and position, while reusing identical bytes.
		key = parent.key + ":" + key + ":" + strconv.Itoa(len(parent.keys))
	}
	dep, sources := p.nodeDependencies(name, data)
	render := func() (NodeRender, error) {
		p.observeRender("render/node")
		oldChildren, oldLeaf := p.nodeChildren, p.nodeLeaf
		p.nodeChildren, p.nodeLeaf = template.HTML(BoardJSONChildren), true
		defer func() { p.nodeChildren, p.nodeLeaf = oldChildren, oldLeaf }()
		return p.captureRender(FragmentNode, func() (template.HTML, error) { return p.nodeTemplate("node-"+name, data) })
	}
	nr, err := p.reuseNode(b.dependencyKey(p, "node:"+name, dep, sources), render)
	if err != nil {
		return "", err
	}
	if nr.Fragment.HTML == "" {
		return "", nil
	}
	f := nr.Fragment
	b.fragments[f.Hash] = f
	n := NodeProjection{Kind: kind, Ref: f.Hash, Match: match, Children: children.keys, Slots: fragmentSlots(f.HTML)}
	if _, exists := b.topic.Nodes[key]; exists {
		return "", fmt.Errorf("duplicate node %s", key)
	}
	b.topic.Nodes[key] = n
	if parent != nil {
		parent.keys = append(parent.keys, key)
	} else {
		b.topic.Root = key
	}
	p.recordNodeFacts(key, name, data, mark)
	return "", nil
}

func fragmentSlots(html string) []string {
	var refs []string
	for {
		_, rest, ok := strings.Cut(html, BoardJSONSlotOpen)
		if !ok {
			return refs
		}
		ref, tail, ok := strings.Cut(rest, BoardJSONSlotClose)
		if !ok {
			return refs
		}
		refs = append(refs, ref)
		html = tail
	}
}

func nodeIdentity(name string, data any) (key, kind, match string) {
	key = name
	switch name {
	case "topic":
		return key, NodeTopic, "section.topic"
	case "head":
		return key, NodeHead, ".tophead"
	case "recap":
		return key, NodeRecap, ".trecap"
	case "doc":
		return key, NodeDoc, ".tdoc"
	case "stream":
		return key, NodeStream, ".topic-stream"
	case "history":
		return key, NodeStream, ".wb-history"
	case "live":
		return key, NodeStream, ".history-live"
	case "asks":
		return key, NodeAsks, ".wb-asks"
	case "treply":
		return key, NodeStatic, ".wb-treply"
	case "group":
		d := data.(askGroupData)
		return "group:" + d.Kind + ":" + strconv.Itoa(d.Asks[0].Item.ID), NodeGroup, map[bool]string{true: ".checks", false: ".acks"}[d.Kind == "check"]
	case "row":
		d := data.(timelineData)
		return "row:" + d.Key, NodeRow, `.timeline-row[data-row="` + d.Key + `"]`
	case "fold":
		d := data.(rowData)
		key = "system:" + d.Systems[0].ID
		return key, NodeFold, `details.system-run[data-key="` + key + `"]`
	case "entry":
		d := data.(entryData)
		return d.ID, NodeEntry, "#" + d.ID
	case "timelineask":
		d := data.(timelineData)
		return "ask:" + strconv.Itoa(d.Item.ID), NodeAsk, `article.timeline-ask[data-history-item="` + strconv.Itoa(d.Item.ID) + `"]`
	case "answer":
		d := data.(timelineData)
		return "answer:" + d.Key, NodeAnswer, "#" + d.Key
	case "input":
		d := data.(inputHeader)
		return "input:" + d.InboxID + ":" + strconv.FormatInt(d.SentAt, 10), NodeInput, ".owner-input"
	case "gap":
		d := data.(gapData)
		return fmt.Sprintf("gap:%d:%d", d.After, d.Before), NodeGap, ".history-gap"
	case "policy", "ack", "check":
		d := data.(itemData)
		id := "item-" + strconv.Itoa(d.ID)
		match = "#" + id
		if name == "check" && d.Status != StatusOpen {
			match = "#check-" + strconv.Itoa(d.ID)
		}
		return id, NodeCard, match
	}
	panic("unknown whiteboard node " + name)
}

func (p *pageData) reuseNode(key string, render func() (NodeRender, error)) (NodeRender, error) {
	var nr NodeRender
	var err error
	if p.projection.reuse == nil {
		nr, err = render()
	} else {
		nr, err = p.projection.reuse(key, render)
	}
	p.Mermaid = p.Mermaid || nr.Mermaid
	p.hasMath = p.hasMath || nr.Math
	return nr, err
}

func (p *pageData) captureRender(kind string, render func() (template.HTML, error)) (NodeRender, error) {
	previous, prevMath := p.Mermaid, p.hasMath
	p.Mermaid, p.hasMath = false, false
	html, err := render()
	nr := NodeRender{Fragment: renderedFragment(kind, string(html), nil), Mermaid: p.Mermaid, Math: p.hasMath}
	p.Mermaid, p.hasMath = previous || nr.Mermaid, prevMath || nr.Math
	return nr, err
}

// writeNodeHTML hashes assembled immutable pieces without allocating a rich
// section string. The legacy th still reads every byte in the changed topic;
// SHA-256 cannot reuse a digest when bytes are inserted before retained bodies.
func writeNodeHTML(out io.Writer, t TopicProjection, fragments map[string]RenderedFragment, key string) {
	n := t.Nodes[key]
	html := fragments[n.Ref].HTML
	before, after, children := strings.Cut(html, BoardJSONChildren)
	writeSlots := func(raw string) {
		for {
			at, end, replacement := len(raw), 0, ""
			for _, ref := range n.Slots {
				marker := BoardJSONSlotOpen + ref + BoardJSONSlotClose
				if i := strings.Index(raw, marker); i >= 0 && i < at {
					at, end, replacement = i, i+len(marker), fragments[ref].HTML
				}
			}
			io.WriteString(out, raw[:at])
			if end == 0 {
				return
			}
			io.WriteString(out, replacement)
			raw = raw[end:]
		}
	}
	writeSlots(before)
	if children {
		for _, child := range n.Children {
			writeNodeHTML(out, t, fragments, child)
		}
		writeSlots(after)
	}
}

func (p *pageData) projectTopic(t TopicView, reuse NodeReuse) (TopicProjectionUnit, error) {
	previous, prevMath := p.Mermaid, p.hasMath
	p.Mermaid, p.hasMath = false, false
	b := &projectionBuilder{reuse: reuse, topic: topicSemantics(t), fragments: map[string]RenderedFragment{}, context: p.projectionContext()}
	p.projection = b
	p.bodySlots = map[string]RenderedFragment{}
	defer func() {
		p.projection = nil
		p.bodySlots = nil
		p.Mermaid, p.hasMath = previous || p.Mermaid, prevMath || p.hasMath
	}()
	if err := p.prepareProjectionBodies(t); err != nil {
		return TopicProjectionUnit{}, err
	}
	after, err := p.nodeTemplate("topic", p.TopicOf(t))
	if err != nil {
		return TopicProjectionUnit{}, err
	}
	b.topic.After = string(after)
	b.topic.Mermaid, b.topic.Math = p.Mermaid, p.hasMath
	hasher := sha256.New()
	writeNodeHTML(hasher, b.topic, b.fragments, b.topic.Root)
	io.WriteString(hasher, string(after))
	b.topic.Th = hex.EncodeToString(hasher.Sum(nil))[:16]
	// Bodies prepared for history that the templates omitted are not retained.
	refs := map[string]bool{}
	topicFragmentRefs(b.topic, refs)
	for ref := range b.fragments {
		if !refs[ref] {
			delete(b.fragments, ref)
		}
	}
	p.observeRender("project/topic-digest")
	return TopicProjectionUnit{Projection: b.topic, digest: projectionHash(b.topic), Fragments: b.fragments, Mermaid: p.Mermaid, Math: p.hasMath}, nil
}
