package wsdashboard

import (
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// railInboxAnswers extends entryFiles with a mutation-fenced parsed inbox view.
// The fence is shared with the inbox listing cache, including runner mutations.
// No files are touched on unchanged sweeps, or for sessions without open asks.
type railInboxAnswers struct {
	revision      [4]uint64
	drained, held []wsinbox.Record
}

type railAskContext struct {
	reasked map[int]int64
	held    map[int]bool
	settled int64
}

func (c *entryFiles) railOpenAsks(s Session, dir string, contexts ...railAskContext) Session {
	var context railAskContext
	if len(contexts) > 0 {
		context = contexts[0]
	}
	if s.OpenAskIDs == "" || c == nil {
		return s
	}
	c.railMu.Lock()
	defer c.railMu.Unlock()
	rev := wsinbox.Revision(dir)
	cached, ok := c.railAnswers[s.ReplyID]
	if !ok || cached.revision != rev {
		drained, de := c.readDrained(s.ReplyID, dir)
		held, he := c.readHeld(dir)
		claimed, ce := c.readClaimed(dir)
		if de != nil || he != nil || ce != nil {
			return s
		}
		held = append(claimed, held...)
		cached = railInboxAnswers{revision: rev, drained: drained, held: held}
		if c.railAnswers == nil {
			c.railAnswers = map[string]railInboxAnswers{}
		}
		// A concurrent mutation leaves this revision stale, forcing a refresh.
		c.railAnswers[s.ReplyID] = cached
	}
	marks := sentMarks(cached.drained, cached.held, context.reasked, context.settled)
	answered := make(map[string]bool, len(marks))
	for _, mark := range marks {
		answered[mark.ID] = true
	}
	ids := strings.Fields(s.OpenAskIDs)
	kept := ids[:0]
	count := 0
	for _, id := range ids {
		if !answered[id] {
			kept = append(kept, id)
			n, _ := strconv.Atoi(id)
			if !context.held[n] {
				count++
			}
		}
	}
	s.OpenAskIDs = strings.Join(kept, " ")
	// CountPolicy already excludes board-held items; never increase that count.
	if context.held != nil {
		s.CountPolicy = count
	} else {
		s.CountPolicy = max(0, min(s.CountPolicy, len(kept)))
	}
	return s
}
