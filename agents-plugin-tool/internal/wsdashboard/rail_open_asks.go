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
	session, _ := c.railOpenAsksComplete(s, dir, contexts...)
	return session
}

// railOpenAsksComplete also carries partial-fill retries to the shared rail
// source, whose stamp must remain invalid until all inbox entries are read.
func (c *entryFiles) railOpenAsksComplete(s Session, dir string, contexts ...railAskContext) (Session, bool) {
	var context railAskContext
	if len(contexts) > 0 {
		context = contexts[0]
	}
	if (s.OpenAskIDs == "" && s.OpenAckIDs == "") || c == nil {
		return s, true
	}
	c.railMu.Lock()
	defer c.railMu.Unlock()
	rev := wsinbox.Revision(dir)
	cached, ok := c.railAnswers[s.ReplyID]
	complete := true
	if !ok || cached.revision != rev {
		drained, dc, de := c.readDrainedComplete(s.ReplyID, dir)
		held, hc, he := c.readHeldComplete(s.ReplyID, dir)
		claimed, cc, ce := wsinbox.PendingClaimsWithinComplete(dir, fileCacheValidationInterval, nil)
		held = append(claimed, held...)
		cached = railInboxAnswers{revision: rev, drained: drained, held: held}
		if c.railAnswers == nil {
			c.railAnswers = map[string]railInboxAnswers{}
		}
		// Partial fills render below but retry next sweep. A concurrent mutation
		// leaves even a complete fill stale through the captured revision.
		complete = dc && hc && cc && de == nil && he == nil && ce == nil && rev == wsinbox.Revision(dir)
		if complete {
			c.railAnswers[s.ReplyID] = cached
		}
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
	// Fresh board holds recompute the unheld projection from the kept raw IDs
	// (covering a hydrated row whose projection was withheld); otherwise the
	// session's own projection only loses answered IDs.
	unheldIDs := strings.Fields(s.OpenUnheldAskIDs)
	if context.held != nil {
		unheldIDs = kept
	}
	unheld := make([]string, 0, len(unheldIDs))
	for _, id := range unheldIDs {
		n, _ := strconv.Atoi(id)
		if !answered[id] && !context.held[n] {
			unheld = append(unheld, id)
		}
	}
	s.OpenUnheldAskIDs = strings.Join(unheld, " ")
	// CountPolicy already excludes board-held items; never increase that count.
	if context.held != nil {
		s.CountPolicy = count
	} else {
		s.CountPolicy = max(0, min(s.CountPolicy, len(kept)))
	}
	ackIDs := strings.Fields(s.OpenAckIDs)
	ackKept := ackIDs[:0]
	for _, id := range ackIDs {
		n, _ := strconv.Atoi(id)
		if !answered[id] && !context.held[n] {
			ackKept = append(ackKept, id)
		}
	}
	s.OpenAckIDs = strings.Join(ackKept, " ")
	s.CountUnheldAcks = min(s.CountUnheldAcks, len(ackKept))
	return s, complete
}
