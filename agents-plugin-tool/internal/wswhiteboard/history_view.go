package wswhiteboard

import "slices"

func (p *BoardDisplayProjection) historyView(in ViewInput) View {
	observeView(in, "build-projected-view/topics")
	if p.history.observe != nil {
		p.history.observe("build-projected-view/topics")
	}
	board := p.board
	board.Topics, board.Items = nil, nil
	facts := map[string]topicFacts{}
	present := map[string]bool{}
	for _, t := range p.topics {
		present[t.Metadata.Name] = true
		doc := t.Metadata
		doc.Entries = t.Entries
		if slices.ContainsFunc(p.board.Topics, func(d TopicDoc) bool { return d.Name == doc.Name }) {
			board.Topics = append(board.Topics, doc)
		}
		facts[doc.Name] = t.Facts
		observeView(in, "build-topic-view")
	}
	for _, item := range p.board.Items {
		if present[item.Topic] {
			board.Items = append(board.Items, item)
		}
	}
	if in.Held == nil {
		in.Held = p.held
	}
	buildInput := in
	if in.Closed != nil {
		buildInput.Closed = &ClosedWindow{N: len(p.topics)}
	}
	view := buildViewFacts(&board, buildInput, facts, p.projectedReferences(board, in), &p.board)
	if in.Closed != nil {
		names := closedWindowNames(&p.board)
		end := min(min(max(0, in.Closed.From), len(names))+max(0, in.Closed.N), len(names))
		view.ClosedNext, view.ClosedMore = end, len(names)-end
	}
	p.historyDependencies(&view, in)
	return view
}

// Only summary metadata participates in cross-topic context. In particular this
// pass creates no nonrequested TopicViews, streams, timelines, or panel diffs.
func (p *BoardDisplayProjection) historyDependencies(view *View, in ViewInput) {
	board := &p.board
	states := map[string]TopicStateView{}
	declarations := map[string]waitingDeclaration{}
	for name, f := range p.history.facts {
		states[name] = f.State
		declarations[name] = f.Waiting
	}
	waiting := board.waitingTopicsFrom(in.Tickets, states, declarations)
	var order []string
	known := map[string]bool{}
	add := func(name string) {
		if !known[name] {
			known[name] = true
			order = append(order, name)
		}
	}
	for _, item := range board.Items {
		add(item.Topic)
	}
	for _, doc := range board.Topics {
		add(doc.Name)
	}
	live, capped := orderTopics(order, board, p.history.facts)
	order = append(slices.Clone(live), capped...)
	loaded := map[string]bool{}
	for _, name := range live {
		loaded[name] = in.Closed == nil
	}
	from, n := 0, ClosedCap
	if in.Closed != nil {
		from, n = max(0, in.Closed.From), max(0, in.Closed.N)
	}
	from = min(from, len(capped))
	end := min(from+n, len(capped))
	for _, name := range capped[from:end] {
		loaded[name] = true
	}
	selected := map[string]*TopicView{}
	for i := range view.Topics {
		selected[view.Topics[i].Name] = &view.Topics[i]
	}
	for i := range view.DeferredTopics {
		selected[view.DeferredTopics[i].Name] = &view.DeferredTopics[i]
	}
	for name, t := range selected {
		w := waiting[name]
		t.WaitingReady = w.Ready
		t.WaitingDropped = w.HasDropped
		t.Dependencies = w.Targets
		t.Waiters = nil
		for i := range t.Dependencies {
			dep := &t.Dependencies[i]
			if loaded[dep.Topic] {
				dep.Anchor = topicAnchor(dep.Topic)
			}
		}
	}
	for _, name := range order {
		for _, dep := range waiting[name].Targets {
			if t := selected[dep.Topic]; t != nil {
				waiter := DependencyView{Label: board.TopicLabel(name)}
				if loaded[name] || in.Closed != nil && !board.topicClosed(name) {
					waiter.Anchor = topicAnchor(name)
				}
				t.Waiters = append(t.Waiters, waiter)
			}
		}
	}
}

// ClosedTopicsProjection loads only the requested closed window's display tails.
// Selection and reads share the board lock so the window belongs to one generation.
func (b *BoardDB) ClosedTopicsProjection(from, n int) (*BoardDisplayProjection, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := closedWindowNames(b.state)
	from = min(max(from, 0), len(names))
	end := min(from+max(n, 0), len(names))
	return b.historyTopicsLocked(names[from:end], DisplayTail)
}

// Closed topics with open items stay on the live board, outside the closed cap.
func closedWindowNames(s *State) []string {
	known, open := map[string]bool{}, map[string]bool{}
	for _, doc := range s.Topics {
		known[doc.Name] = true
	}
	for _, item := range s.Items {
		known[item.Topic] = true
		open[item.Topic] = open[item.Topic] || item.Status == StatusOpen
	}
	var names []string
	for i := len(s.ClosedTopics) - 1; i >= 0; i-- {
		name := s.ClosedTopics[i]
		if known[name] && !open[name] {
			names = append(names, name)
		}
	}
	return names
}
