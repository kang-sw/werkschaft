package mcp

import (
	"encoding/json"
	"fmt"
	"html/template"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.TopicRangeSource = (*DashboardSessionSource)(nil)

// ReadTopicRange uses only metadata admission and a bounded indexed seek.
// Unthemed JSON shares the existing history memo's dependency validation,
// session forgetting, LRU record cap and byte cap. ThemeFrames runs afterwards
// in the HTTP route, so a cached answer never pins a different viewer's theme.
func (src *DashboardSessionSource) ReadTopicRange(reg wsdashboard.Registration, lang, name string, query wsdashboard.TopicRangeQuery) (wsdashboard.TopicRange, bool) {
	query.Limit = wswhiteboard.ClampDisplayLimit(query.Limit)
	key := fmt.Sprintf("%s\x00%s\x00range\x00%q\x00%t\x00%d\x00%d", reg.ReplyID, lang, name, query.Before, query.Cursor, query.Limit)
	agentStamp := func(ids []string) string { return src.BoardAgentStamp(reg.ReplyID, ids) }
	tickets := func(root string) func(string) (string, bool) {
		return func(stem string) (string, bool) { return src.ticketDirs.status(root, stem) }
	}
	memo := !wswhiteboard.DevAssetsOn()
	if memo {
		if root, board, ok := src.peekHistoryBoard(reg); ok {
			if frags, hit := src.history.lookup(key, board, []string{name}, tickets(root), src.historyImageSrc(root, reg.ReplyID), agentStamp); hit && len(frags) == 1 {
				var out wsdashboard.TopicRange
				if json.Unmarshal([]byte(frags[0].HTML), &out) == nil {
					return out, true
				}
			}
		}
	}
	sessionKey, _, record, ok, err := src.lookupRecordMode(reg, boardReadMetadata, true, false)
	if !ok || err != nil || record.Whiteboard == nil {
		return wsdashboard.TopicRange{}, false
	}
	var rows *wswhiteboard.TopicRangeRows
	found := src.store.boards.peekHeld(record.Root, sessionKey, func(b *wswhiteboard.BoardDB) {
		rows, record.boardRevision, record.boardHeld, err = b.TopicRange(name, query.Cursor, query.Limit, query.Before)
		record.boardInstance = b.Instance()
	})
	if !found || err != nil || rows == nil {
		return wsdashboard.TopicRange{}, false
	}
	board := topicHistoryBoard(record.Root, record.boardInstance, record.boardRevision, record.boardHeld)
	resolver := &recordedTickets{status: tickets(record.Root), seen: map[string]ticketDep{}}
	agents := src.boardAgents(reg.ReplyID)
	in := servedViewInput(record, reg.ReplyID)
	in.Tickets, in.Agents = resolver, agents
	var images []imageDep
	imageSrc := src.historyImageSrc(record.Root, reg.ReplyID)
	in.ImageSrc = func(path string) string {
		s := imageSrc(path)
		images = append(images, imageDep{path: path, src: s})
		return s
	}
	// Capture topic badge dependencies too. They can change the row's linked
	// render context independently of the SQLite generation.
	if meta := rows.Metadata(); meta != nil {
		for _, doc := range meta.Topics {
			if doc.Name == name {
				for _, stem := range doc.Tickets {
					resolver.TicketStatus(stem)
				}
			}
		}
	}
	if memo {
		src.history.built(key)
	}
	html, err := wswhiteboard.RenderRangeRows(rows, in, lang)
	if err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
		return wsdashboard.TopicRange{}, false
	}
	meta := rows.Metadata()
	out := wsdashboard.TopicRange{Topic: name, RowsHTML: html, FirstSeq: rows.FirstSeq, LastSeq: rows.LastSeq, Remaining: rows.Remaining, Incarnation: meta.LoadedAt, Revision: meta.Seq}
	if memo {
		raw, _ := json.Marshal(out)
		ids, stamp := agents.captured()
		src.history.store(key, board, resolver.seen, map[string]bool{name: true}, map[string]topicHistoryEntry{name: {html: template.HTML(raw), images: images}}, ids, stamp)
		src.history.rendered(name)
	}
	return out, true
}
