package mcp

import (
	"container/list"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.BoardJSONPageSource = (*DashboardSessionSource)(nil)

// ReadPageBoardJSON reads the same served page using immutable keyed nodes.
// It never renders the legacy topic HTML or materializes the aggregate board.
func (src *DashboardSessionSource) ReadPageBoardJSON(reg wsdashboard.Registration, lang string, timing *wsdashboard.ServerTiming) (wsdashboard.PageContent, bool, error) {
	return src.readPageLangTiming(reg, lang, timing, true)
}

type boardJSONTopicMemo struct {
	revision string
	unit     wswhiteboard.TopicProjectionUnit
	watch    []string
}

type boardJSONMemoEntry struct {
	base, stamp, shared string
	stampOK             bool
	lastUsed            uint64
	board               boardRender
	topics              map[string]boardJSONTopicMemo
}

// These source-wide caps bound retained dependency keys, markup and watches.
const (
	boardNodeCacheMaxBytes   = 32 << 20
	boardNodeCacheMaxEntries = 8192
)

type boardNodeEntry struct {
	key   string
	value wswhiteboard.NodeRender
	watch []string
	bytes int
}

type boardNodeCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	lru     list.List
	bytes   int
}

func (c *boardNodeCache) get(key string) (wswhiteboard.NodeRender, []string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.lru.MoveToFront(e)
		v := e.Value.(boardNodeEntry)
		return v.value, v.watch, true
	}
	return wswhiteboard.NodeRender{}, nil, false
}

func (c *boardNodeCache) remove(e *list.Element) {
	v := e.Value.(boardNodeEntry)
	delete(c.entries, v.key)
	c.bytes -= v.bytes
	c.lru.Remove(e)
}

func estimateNodeRenderBytes(v wswhiteboard.NodeRender) int {
	n := len(v.Fragment.Hash) + len(v.Fragment.Kind) + len(v.Fragment.HTML) + 64
	if f := v.Fragment.Frame; f != nil {
		n += len(f.Key) + len(f.Topic) + len(f.Entry) + len(f.Sandbox) + 96
		for _, r := range f.Relay {
			n += len(r) + 16
		}
	}
	return n
}

func (c *boardNodeCache) put(key string, value wswhiteboard.NodeRender, watch []string) {
	size := len(key) + estimateNodeRenderBytes(value) + 256 // list/map/struct bookkeeping, besides retained text
	for _, p := range watch {
		size += len(p) + 16
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.remove(e)
	}
	if size > boardNodeCacheMaxBytes {
		return
	}
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
	}
	v := boardNodeEntry{key: key, value: value, watch: slices.Clone(watch), bytes: size}
	c.entries[key] = c.lru.PushFront(v)
	c.bytes += size
	for len(c.entries) > boardNodeCacheMaxEntries || c.bytes > boardNodeCacheMaxBytes {
		c.remove(c.lru.Back())
	}
}

func (c *boardNodeCache) forget(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, e := range c.entries {
		if strings.HasPrefix(key, prefix) {
			c.remove(e)
		}
	}
}

func (src *DashboardSessionSource) renderBoardJSONTiming(key string, record sessionRecord, replyID, lang string, reasked map[int]int64, pre boardMailInput, timing *wsdashboard.ServerTiming) (boardRender, bool) {
	snap := wsdevassets.Current()
	started := timing.Start()
	decision := "miss"
	defer func() { timing.End("board", started, decision) }()
	assetRevision, err := wswhiteboard.AssetRevisionFor(snap)
	if err != nil {
		return boardRender{}, false
	}
	if !pre.ready {
		pre.print, pre.marker, pre.hasMarker, _ = src.sessionMailStateMemo(replyID, key)
		pre.ready = true
	}
	memoKey := replyID + "\x00" + lang + fmt.Sprintf("/assets/%d", assetRevision)
	sharedBase := boardMemoSharedBaseWithMarker(record, lang, reasked, pre.print, pre.marker, pre.hasMarker)
	base := boardMemoBaseFromShared(sharedBase, record)
	m := &src.boards
	m.mu.Lock()
	prev, had := m.jsonEntries[memoKey]
	m.mu.Unlock()
	var stamp string
	if had {
		stamp = boardWatchStamp(prev.board.watch)
		if prev.base == base && prev.stampOK && stamp == prev.stamp && src.BoardAgentStamp(replyID, prev.board.agents) == prev.board.agentStamp {
			m.mu.Lock()
			if cur, ok := m.jsonEntries[memoKey]; ok && cur.base == base && cur.stamp == prev.stamp && cur.stampOK && cur.board.agentStamp == prev.board.agentStamp {
				cur.lastUsed = m.nextUse()
				m.jsonEntries[memoKey] = cur
			}
			m.mu.Unlock()
			decision = "hit"
			return prev.board, true
		}
	}
	shared := sharedBase
	if had {
		shared += boardWatchStamp(prev.board.externalWatch)
	}
	images := prev.board.imagePaths
	if !had || prev.board.imageRevision != record.boardRevision {
		images = servedImagePaths(record)
	}
	topics := map[string]boardJSONTopicMemo{}
	board, ok := src.renderBoardJSONFor(snap, key, record, replyID, lang, images, pre, func(out *boardRender) wswhiteboard.BoardJSONReuse {
		// Both layers include the asset generation and the legacy shared/watch inputs.
		namespace := memoKey + "\x00" + shared + "\x00"
		return wswhiteboard.BoardJSONReuse{
			Topic: func(id, revision string, build func() (wswhiteboard.TopicProjectionUnit, error)) (wswhiteboard.TopicProjectionUnit, error) {
				if old, found := prev.topics[id]; found && prev.shared == shared && old.revision == revision {
					topics[id] = old
					out.watch = append(out.watch, old.watch...)
					out.externalWatch = append(out.externalWatch, old.watch...)
					return old.unit, nil
				}
				start := len(out.externalWatch)
				unit, err := build()
				if err == nil {
					topics[id] = boardJSONTopicMemo{revision: revision, unit: unit, watch: slices.Clone(out.externalWatch[start:])}
				}
				return unit, err
			},
			Node: func(key string, render func() (wswhiteboard.NodeRender, error)) (wswhiteboard.NodeRender, error) {
				key = namespace + key
				if value, watch, ok := m.nodes.get(key); ok {
					out.watch = append(out.watch, watch...)
					out.externalWatch = append(out.externalWatch, watch...)
					return value, nil
				}
				start := len(out.externalWatch)
				value, err := render()
				if err == nil {
					m.nodes.put(key, value, out.externalWatch[start:])
				}
				return value, err
			},
		}
	})
	if !ok {
		return board, false
	}
	entry := boardJSONMemoEntry{base: base, board: board, stamp: stamp, stampOK: had && slices.Equal(prev.board.watch, board.watch), shared: shared, topics: topics}
	if m.beforeStore != nil {
		m.beforeStore()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if wsdevassets.Current() != snap {
		return board, true
	}
	if m.jsonEntries == nil {
		m.jsonEntries = map[string]boardJSONMemoEntry{}
	}
	if _, replaces := m.jsonEntries[memoKey]; !replaces {
		for len(m.jsonEntries) >= boardMemoMax {
			evictOldestMemo(m.jsonEntries, func(e boardJSONMemoEntry) uint64 { return e.lastUsed })
		}
	}
	entry.lastUsed = m.nextUse()
	m.jsonEntries[memoKey] = entry
	return board, true
}

func (src *DashboardSessionSource) renderBoardJSONFor(snap *wsdevassets.Snapshot, key string, record sessionRecord, replyID, lang string, images []string, pre boardMailInput, reuse func(*boardRender) wswhiteboard.BoardJSONReuse) (boardRender, bool) {
	out := boardRender{imagePaths: images, imageRevision: record.boardRevision}
	// BuildView only reads the state: the served page never begins a render
	// or writes a file, so the stored board is untouched.
	// The ticket files the panels list, the ticket status directories the
	// topic badges resolve against, and the file images a topic body shows
	// change without a nudge, so the page names them (PageContent.Watch).
	watch := func(path string) {
		out.watch = append(out.watch, path)
		out.externalWatch = append(out.externalWatch, path)
	}
	for _, path := range images {
		watch(path)
	}
	in := servedViewInput(record, replyID)
	in.SkipDeferredContent = true
	in.Observe = src.boards.observe
	agents := src.boardAgents(replyID)
	in.Agents = agents
	in.Tickets = &whiteboardTickets{root: record.Root, watch: watch}
	docImageSrc := in.DocImageSrc
	in.DocImageSrc = func(path string) string {
		watch(docImagePath(record.Root, path))
		return docImageSrc(path)
	}
	in.Panels = servedWhiteboardPanels(record, key, replyID, lang, watch, func() ([]mailboxHistoryRecord, error) {
		return readMailboxHistory("", key)
	}, src.loadReplies)
	// An armed wait shows as long as its process runs, and a process can
	// die leaving its marker: no watched file reports that, so the page
	// names the process.
	if pre.ready {
		if pre.hasMarker {
			out.pids = []int{pre.marker.PID}
		}
	} else if marker, ok, _ := wsmailbox.ReadListeningMarker(key); ok {
		out.pids = []int{marker.PID}
	}
	var view wswhiteboard.View
	if record.boardDisplay != nil {
		view = wswhiteboard.BuildProjectedView(record.boardDisplay, in)
	} else {
		view = wswhiteboard.BuildView(record.Whiteboard, in)
	}
	out.agents, out.agentStamp = agents.captured()
	view.Lang = lang

	regions, projection, err := wswhiteboard.ProjectBoardFor(snap, view, reuse(&out))
	if err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
		return boardRender{}, false
	}
	incarnation := ""
	if meta := record.boardMetadata(); meta != nil && meta.LoadedAt != "" {
		incarnation = ` data-board-incarnation="` + template.HTMLEscapeString(meta.LoadedAt) + `"`
	}
	marker := fmt.Sprintf(`<template data-history-images="%s"%s></template>`, boardWatchStamp(images), incarnation)
	// Shell extension returns a local copy; topic fragment maps stay shared.
	shell, _ := projection.Fragment(projection.Shell.Ref)
	projection = projection.WithShellHTML(shell.HTML + marker)
	out.regions, out.projection = regions, projection
	return out, true
}
