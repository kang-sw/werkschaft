package wswhiteboard

import "html/template"

func (p *pageData) projectionBody(key, kind string, dep any, sources []string, render func() template.HTML) (RenderedFragment, error) {
	b := p.projection
	nr, err := p.reuseNode(b.dependencyKey(p, "body:"+kind, dep, sources), func() (NodeRender, error) {
		p.frameSpec = nil
		nr, err := p.captureRender(kind, func() (template.HTML, error) { return render(), nil })
		if kind == FragmentFramedDoc {
			nr.Fragment = renderedFragment(kind, nr.Fragment.HTML, p.frameSpec)
		}
		return nr, err
	})
	if err != nil {
		return RenderedFragment{}, err
	}
	b.fragments[nr.Fragment.Hash] = nr.Fragment
	p.bodySlots[key] = nr.Fragment
	return nr.Fragment, nil
}

func (p *pageData) prepareProjectionBodies(t TopicView) error {
	if t.Doc != "" {
		dep := struct {
			Name, Doc, At string
			Marks         []BlockMark
			Stale         bool
		}{t.Name, t.Doc, t.BodyUpdatedAt, t.DocMarks, t.DocStale}
		f, err := p.projectionBody("doc:"+t.Name, FragmentFramedDoc, dep, []string{t.Doc}, func() template.HTML {
			p.observeRender("render/doc-body")
			page, math := p.Mermaid, p.hasMath
			p.Mermaid, p.hasMath = false, false
			p.framing, p.inDoc, p.relays = true, true, nil
			html := p.renderDoc(t.Doc, t.DocMarks)
			p.framing, p.inDoc = false, false
			html = p.framedDoc(t.Name, "", html, t.DocStale, p.Mermaid, p.hasMath, p.relays, p.assets, t.BodyUpdatedAt)
			p.Mermaid, p.hasMath = page, math
			return html
		})
		if err != nil {
			return err
		}
		p.docs[t.Name] = fragmentSlot(f)
	}
	if t.Head != nil || t.Recap != "" {
		kind := FragmentBlock
		if t.SummaryHead() != nil {
			kind = FragmentInline
		}
		f, err := p.projectionBody("recap:"+t.Name, kind, struct{ Name, Source string }{t.Name, t.Summary()}, []string{t.Summary()}, func() template.HTML { return p.RecapHTML(t) })
		if err != nil {
			return err
		}
		p.projection.topic.HeadlineRef = f.Hash
	}
	live := lazyLiveEntries(t, p.LazyHistory)
	seen := map[string]bool{}
	var entry func(EntryView) error
	entry = func(e EntryView) error {
		if seen[e.ID] {
			return nil
		}
		seen[e.ID] = true
		if e.IsReply() {
			if _, err := p.projectionBody("reply:"+e.ID, FragmentReply, struct{ ID, Text string }{e.ID, e.Text}, []string{e.Text}, func() template.HTML { return p.EntryOf(e).ReplyHTML() }); err != nil {
				return err
			}
		}
		if e.Kind == EntryPanel && e.HasBody() && (!p.LazyHistory || !e.Historical) {
			old, src := "", ""
			if e.Diff != nil {
				old = e.Diff.old
			}
			if e.Mockup != nil && p.MockupSrc != nil {
				src = p.MockupSrc(e.ID, e.Mockup.SHA256)
			}
			kind := FragmentPanel
			if e.Diff != nil {
				kind = FragmentPanelDiff
			}
			dep := struct {
				Topic, ID, Text, Old, MockupSrc string
				Mockup                          *MockupMeta
				Prior, Current                  VersionRef
			}{t.Name, e.ID, e.Text, old, src, e.Mockup, e.Prior, e.VersionRef()}
			f, err := p.projectionBody("panel:"+e.ID, kind, dep, []string{e.Text, old}, func() template.HTML { return p.panelHTML(t.Name, e, p.assets) })
			if err != nil {
				return err
			}
			p.entries[e.ID] = fragmentSlot(f)
		}
		if e.PairedReply != nil {
			return entry(*e.PairedReply)
		}
		return nil
	}
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, e := range timelineEntries(page) {
			if live != nil && !live[e.ID] {
				continue
			}
			if err := entry(e); err != nil {
				return err
			}
		}
	}
	return nil
}
