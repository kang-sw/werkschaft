package wsdashboard

import (
	"container/list"
	"html/template"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wslive"
)

// entryCacheCap bounds one session's cached entries: the live view plus a
// few recently fetched history pages. Past it the least recently used entry
// is evicted.
const entryCacheCap = 5 * wslive.RingCap

// Count both cache keys and rendered bytes; oversized entries still render but
// never enter the LRU.
const entryCacheBytes = 16 << 20

// entryCache holds each conversation entry's rendered HTML, per session, so
// markdown and the entry template run once per entry instead of once per
// region render: a ring entry file never changes once written. The daemon
// drops a session's entries when the session leaves the index.
type entryCache struct {
	mu       sync.Mutex
	sessions map[string]*sessionEntries
	// builds counts cache misses (a test seam).
	builds            int
	streaming         map[string]*streamingReplyMemo
	streamingOrder    []string // most recently acquired first; protected by mu
	streamingKeyBytes int
	streamingBuilds   atomic.Int64
}

type sessionEntries struct {
	order *list.List // of *cachedEntry, most recently used first
	byKey map[string]*list.Element
	bytes int
}

type cachedEntry struct {
	key      string
	fragment *entryRowFragment
	bytes    int
}

func newEntryCache() *entryCache { return &entryCache{sessions: map[string]*sessionEntries{}} }

// entryCacheKey is the entry's name plus every other input its HTML depends
// on. A mail line's HTML also depends on whether its body is still in the
// mailbox history, whether this daemon serves its peer, and the peer's
// label and role, and a user line's on which of its attachment files still exist
// (attachmentView), so a body leaving that ring, a peer leaving the index or
// renamed, or an attachment removed renders anew instead of freezing the old
// line into every later render. Mail-wake association/suppression also varies
// with the presented window. Language is an input too: viewers in two
// languages must not be handed each other's entries.
func entryCacheKey(e ConvEntry) string {
	var b strings.Builder
	b.WriteString(e.Lang + "\x00" + e.Key + "\x00" + strconv.FormatBool(e.HasBody) + "\x00" + strconv.FormatBool(e.PeerLinked) + "\x00" + e.PeerReplyID + "\x00" + e.PeerLabel)
	b.WriteString("\x00" + strconv.FormatBool(e.suppressPeerLeadBadge))
	b.WriteString(boardNavigationKey(e))
	b.WriteString("\x00wb-cont:" + strconv.FormatBool(e.WhiteboardContinuation) + ":" + strconv.FormatBool(e.WhiteboardContinues))
	b.WriteString("\x00" + strconv.FormatBool(e.MailWakeSuppressed) + "\x00" + strconv.FormatBool(e.MatchedMailWake()) + "\x00" + e.BoardNudgeState() + "\x00" + strconv.Itoa(e.MailBytes()))
	b.WriteString("\x00tok:" + strconv.FormatInt(e.TurnTok, 10) + ":" + strconv.FormatBool(e.TurnTokEst))
	// The turn start derives from At and DurationMs; neither is in the key.
	b.WriteString("\x00turn-start:" + e.TurnStartRFC)
	for _, seq := range sortedDoSeqs(e.DoAnchors) {
		b.WriteString("\x00do:" + seq + ":" + e.DoAnchors[seq])
	}
	for _, seq := range sortedFragmentSeqs(e.DoFrags) {
		f := e.DoFrags[seq]
		b.WriteString("\x00frag:" + seq + ":" + f.Key + ":" + f.Group + ":" + f.Parent + ":" + strconv.FormatBool(f.Head))
		b.WriteString(":" + strconv.Itoa(f.Count) + ":" + strconv.FormatInt(f.DurationMs, 10) + ":" + strconv.Itoa(f.In) + ":" + strconv.Itoa(f.Out))
	}
	for _, id := range sortedDoSeqs(e.DoOuter) {
		b.WriteString("\x00outer:" + id + ":" + e.DoOuter[id])
	}
	if entryHasMailbox(e) {
		b.WriteString("\x00mb:" + e.MailboxCtx.Dir + "\x00" + e.MailboxCtx.Branch)
	}
	for _, img := range e.Images {
		b.WriteString("\x00" + img.Src)
	}
	for _, part := range e.Content {
		if part.Selection != nil {
			for _, img := range part.Selection.Images {
				b.WriteString("\x00" + img.Src)
			}
		}
	}
	for _, block := range e.UserBlocks {
		for _, img := range block.Images {
			b.WriteString("\x00" + img.Src)
		}
	}
	for _, block := range e.UserBlocks {
		for _, part := range block.Content {
			if part.Selection != nil {
				for _, img := range part.Selection.Images {
					b.WriteString("\x00" + img.Src)
				}
			}
		}
	}
	return b.String()
}

// render returns the entry's cached HTML, building and caching it on a miss.
// A nil cache always builds. The build runs outside the lock; two streams
// missing the same entry at once both build it, and the result is the same.
func (c *entryCache) render(replyID string, e ConvEntry, build func() (template.HTML, error)) (template.HTML, error) {
	return c.renderFor(0, replyID, e, build)
}

// renderFor partitions the bounded LRU by captured asset generation. An old
// in-flight render can only populate its own generation, never a newer slot.
func (c *entryCache) renderFor(generation uint64, replyID string, e ConvEntry, build func() (template.HTML, error)) (template.HTML, error) {
	fragment, err := c.renderFragmentFor(generation, replyID, e, build)
	if err != nil {
		return "", err
	}
	return fragment.html, nil
}

func (c *entryCache) cacheKey(generation uint64, e ConvEntry) string {
	return strconv.FormatUint(generation, 10) + "\x00" + entryCacheKey(e)
}

func (c *entryCache) peekFragment(replyID, key string) (*entryRowFragment, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sessions[replyID]; s != nil {
		if el, ok := s.byKey[key]; ok {
			s.order.MoveToFront(el)
			return el.Value.(*cachedEntry).fragment, true
		}
	}
	return nil, false
}

// renderFragmentFor keeps validation beside the immutable cached HTML so lazy
// row construction validates an unchanged fragment only once, across renders.
func (c *entryCache) renderFragmentFor(generation uint64, replyID string, e ConvEntry, build func() (template.HTML, error)) (*entryRowFragment, error) {
	if c == nil {
		html, err := build()
		if err != nil {
			return nil, err
		}
		return &entryRowFragment{html: html}, nil
	}
	return c.renderFragmentWithKey(replyID, c.cacheKey(generation, e), build)
}

func (c *entryCache) renderFragmentWithKey(replyID, key string, build func() (template.HTML, error)) (*entryRowFragment, error) {
	if c == nil {
		html, err := build()
		if err != nil {
			return nil, err
		}
		return &entryRowFragment{html: html}, nil
	}
	c.mu.Lock()
	if s := c.sessions[replyID]; s != nil {
		if el, ok := s.byKey[key]; ok {
			s.order.MoveToFront(el)
			fragment := el.Value.(*cachedEntry).fragment
			c.mu.Unlock()
			return fragment, nil
		}
	}
	c.builds++
	c.mu.Unlock()

	html, err := build()
	if err != nil {
		return nil, err
	}
	fragment := &entryRowFragment{html: html}
	// Include fixed metadata and the decoded row key (at most the HTML size).
	bytes := fragment.byteCharge(key)
	if bytes > entryCacheBytes {
		return fragment, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[replyID]
	if s == nil {
		s = &sessionEntries{order: list.New(), byKey: map[string]*list.Element{}}
		c.sessions[replyID] = s
	}
	if el, ok := s.byKey[key]; ok {
		s.order.MoveToFront(el)
		return el.Value.(*cachedEntry).fragment, nil
	}
	s.byKey[key] = s.order.PushFront(&cachedEntry{key: key, fragment: fragment, bytes: bytes})
	s.bytes += bytes
	for s.order.Len() > entryCacheCap || s.bytes > entryCacheBytes {
		oldest := s.order.Back()
		s.order.Remove(oldest)
		entry := oldest.Value.(*cachedEntry)
		delete(s.byKey, entry.key)
		s.bytes -= entry.bytes
	}
	return fragment, nil
}

// drop forgets a session's cached entries.
func (c *entryCache) drop(replyID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.sessions, replyID)
	c.forgetStreamingLocked(replyID)
	c.mu.Unlock()
}

// size reports how many entries a session has cached (a test seam).
func (c *entryCache) size(replyID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sessions[replyID]; s != nil {
		return s.order.Len()
	}
	return 0
}

// buildCount reports the cache misses so far (a test seam).
func (c *entryCache) buildCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.builds
}
