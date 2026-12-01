package mcp

import (
	"fmt"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// AgentCompactionReader is an optional read-only extension of AgentRunner /
// AgentHost. It reads the same in-memory counter exposed by State.Compactions.
type AgentCompactionReader interface {
	CompactionCount(replyID string) (int, bool)
}

const whiteboardSeenSessionCap = 1024
const whiteboardSeenItemCap = 2048

// WhiteboardSeen is daemon-owned, independent of connection and board-slot
// lifetimes. All state is disposable RAM; a cold/evicted entry shows titles.
type WhiteboardSeen struct {
	mu       sync.Mutex
	reader   AgentCompactionReader
	sessions map[string]*whiteboardSeenSession
	clock    uint64
}

type whiteboardSeenSession struct {
	epoch    int
	hasEpoch bool
	seen     map[int]struct{}
	used     uint64
}

func NewWhiteboardSeen(reader AgentCompactionReader) *WhiteboardSeen {
	return &WhiteboardSeen{reader: reader, sessions: map[string]*whiteboardSeenSession{}}
}

// Standalone fixtures share the same bounded, conservative fallback. Production
// injects its own daemon instance at startup; no state belongs to a Server.
var fallbackWhiteboardSeen = NewWhiteboardSeen(nil)

func (t *WhiteboardSeen) session(key string) *whiteboardSeenSession {
	if t.sessions == nil {
		t.sessions = map[string]*whiteboardSeenSession{}
	}
	st := t.sessions[key]
	if st == nil {
		if len(t.sessions) >= whiteboardSeenSessionCap {
			var oldest string
			var used uint64 = ^uint64(0)
			for key, candidate := range t.sessions {
				if candidate.used < used {
					oldest, used = key, candidate.used
				}
			}
			delete(t.sessions, oldest)
		}
		st = &whiteboardSeenSession{seen: map[int]struct{}{}}
		t.sessions[key] = st
	}
	t.clock++
	st.used = t.clock
	if t.reader != nil {
		if epoch, ok := t.reader.CompactionCount(wsmailbox.ReplyID(key)); ok && (!st.hasEpoch || epoch > st.epoch) {
			st.epoch, st.hasEpoch = epoch, true
			st.seen = map[int]struct{}{}
		}
	}
	return st
}

func (st *whiteboardSeenSession) mark(id int) {
	if _, ok := st.seen[id]; ok {
		return
	}
	if len(st.seen) >= whiteboardSeenItemCap {
		// IDs rise over the board's lifetime: retire the oldest remembered ask.
		oldest := id
		for known := range st.seen {
			if known < oldest {
				oldest = known
			}
		}
		delete(st.seen, oldest)
		if oldest == id {
			return
		}
	}
	st.seen[id] = struct{}{}
}

// observe and remind hold one lock through epoch refresh and marking so two
// connections cannot both emit titles for the same item in the same epoch.
func (t *WhiteboardSeen) observe(key string, ids []int) {
	if t == nil {
		t = fallbackWhiteboardSeen
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.session(key)
	for _, id := range ids {
		st.mark(id)
	}
}

func (t *WhiteboardSeen) remind(key string, topics []wswhiteboard.TopicOpenAsks) string {
	if t == nil {
		t = fallbackWhiteboardSeen
	}
	if len(topics) == 0 {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.session(key)
	var sb strings.Builder
	for _, topic := range topics {
		labels := make([]string, 0, len(topic.Items))
		for _, item := range topic.Items {
			label := wswhiteboard.FormatID(item.ID)
			if _, seen := st.seen[item.ID]; !seen {
				label += fmt.Sprintf(" %q", shortOpenAskTitle(item.Title))
			}
			labels = append(labels, label)
			st.mark(item.ID)
		}
		fmt.Fprintf(&sb, "info: topic %s already had open asks before this edit: %s — if any are now stale, patch or supersede them.\n", topic.Topic, strings.Join(labels, ", "))
	}
	return sb.String()
}

func shortOpenAskTitle(title string) string {
	runes := []rune(strings.Join(strings.Fields(wswhiteboard.Plain(title)), " "))
	if len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return string(runes)
}

// A loaded board can reuse IDs for different asks in the same epoch.
func (t *WhiteboardSeen) forget(key string) {
	if t == nil {
		t = fallbackWhiteboardSeen
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.sessions, key)
}
