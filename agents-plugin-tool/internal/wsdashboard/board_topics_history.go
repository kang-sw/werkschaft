package wsdashboard

import (
	"context"
	"maps"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// boardTopicsHistory extends only this request's immutable render. Warm names
// stay entirely in RAM; cold reads/rendering are bounded to missing names.
func (d *Daemon) boardTopicsHistory(pr pageRender, replyID, lang, theme string, names []string) pageRender {
	if !pr.ok || pr.regions == nil {
		return pr
	}
	pr.board, _ = pr.boardTopics(context.Background(), nil)
	if pr.board == nil {
		return pr
	}
	missing := []string{}
	want := map[string]bool{}
	for _, name := range names {
		if _, found := pr.board.topics[name]; !found && !want[name] {
			missing = append(missing, name)
			want[name] = true
		}
	}
	if len(missing) == 0 || d.index == nil {
		return pr
	}
	session, ok := d.index.Session(replyID)
	if !ok || session.Registration.Agent {
		return pr
	}
	source := d.source
	if adapter, ok := source.(agentSessions); ok {
		source = adapter.inner
	}
	var fragments []wswhiteboard.TopicFragment
	switch src := source.(type) {
	case TopicTailSource:
		// /closed uses the lazy display tail, so its data-th must match this
		// restore. Full-history HTML has different hashes once a topic has gaps.
		fragments, ok = src.ReadTopicTail(session.Registration, lang, missing, wswhiteboard.DisplayTail)
	case TopicHistorySource:
		fragments, ok = src.ReadTopicHistory(session.Registration, lang, missing, "")
	default:
		return pr
	}
	if !ok {
		// Optional sources may have no board/history for this session. Keep
		// serving warm names and omit unresolved names as older daemons do.
		return pr
	}
	board := *pr.board
	board.order = append([]string(nil), board.order...)
	board.topics = maps.Clone(board.topics)
	for _, fragment := range fragments {
		if !want[fragment.Name] {
			continue
		}
		split := splitBoardTopics(string(wswhiteboard.ThemeFrames(fragment.HTML, theme)))
		if split == nil || len(split.order) != 1 || split.order[0] != fragment.Name {
			continue
		}
		board.order = append(board.order, fragment.Name)
		board.topics[fragment.Name] = split.topics[fragment.Name]
		delete(want, fragment.Name)
	}
	pr.board = &board
	return pr
}
