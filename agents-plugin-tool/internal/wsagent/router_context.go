package wsagent

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// routerAttachmentMax bounds the attachment metadata a prompt lists; the
// total count is always reported.
const routerAttachmentMax = 16

// routerQuery is classifier input: the user's own text (or the structured
// board body when Board) plus attachment metadata. It never carries file
// bodies, picked element text or console lines.
type routerQuery struct {
	Text        string
	Board       bool
	Attachments []routerAttachment
}

// routerAttachment is metadata only. Files and images carry a name, MIME
// type and staged path; picks and consoles carry their page and size.
type routerAttachment struct {
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Path     string `json:"path,omitempty"`
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"`
	Lines    int    `json:"lines,omitempty"`
}

// explore reports whether an explorer target may be offered: non-board
// input carrying its own text or attachment metadata. An attachment-only
// send is classified like any other; uncertain intent stays on the Lead.
func (q routerQuery) explore() bool {
	return !q.Board && (strings.TrimSpace(q.Text) != "" || len(q.Attachments) != 0)
}

func (q routerQuery) equal(o routerQuery) bool {
	return q.Text == o.Text && q.Board == o.Board && slices.Equal(q.Attachments, o.Attachments)
}

// routerAttachments lists every upload, reference, pick and console of e.
// Routing names resolved uploads and references; without it the stored
// image paths are the only file evidence.
func routerAttachments(e wsinbox.Entry) []routerAttachment {
	var out []routerAttachment
	if e.Routing != nil {
		for _, a := range e.Routing.Attachments {
			kind := "file"
			if strings.HasPrefix(strings.ToLower(a.MIME), "image/") {
				kind = "image"
			}
			out = append(out, routerAttachment{Kind: kind, Name: a.Name, MIME: a.MIME, Path: a.Path})
		}
	} else {
		for _, path := range e.Images {
			out = append(out, routerAttachment{Kind: "image", Name: filepath.Base(path), Path: path})
		}
	}
	for _, p := range e.Picks {
		out = append(out, routerAttachment{Kind: "web_pick", URL: p.URL, Selector: p.Selector})
	}
	for _, l := range e.Consoles {
		out = append(out, routerAttachment{Kind: "console_log", URL: l.URL, Lines: len(l.Lines)})
	}
	return out
}

// routerLeadState is the Lead's delivery state as one c.mu snapshot. A busy
// Lead with no process yet is treated as turn-replacing: its harness steer
// semantics are unknown, so the stricter threshold applies.
type routerLeadState struct {
	busy, replacesTurn bool
}

func (c *conv) routerLeadState() routerLeadState {
	c.mu.Lock()
	busy, proc := c.turn || c.rec.TurnOpen, c.proc
	c.mu.Unlock()
	if proc == nil {
		return routerLeadState{busy: busy, replacesTurn: busy}
	}
	return routerLeadState{busy: busy, replacesTurn: controlsFor(proc).replacesTurn}
}

// Project only recent user and Lead text from the hosted ring. Never load
// cold segments, replay a conversation, or include tool arguments or mail.
// The returned state is the snapshot the prompt describes.
func (c *conv) routerPrompt(lead Record, targets routerTargets, roster []routerAgent, query routerQuery, exploreImages bool) (string, routerLeadState) {
	scrub := func(text string) string { return wscompact.Scrub(text, lead.WSKey) }
	for i := range roster {
		roster[i].Topic = scrub(roster[i].Topic)
		roster[i].Query = scrub(roster[i].Query)
	}
	type report struct {
		Agent  string `json:"agent"`
		Route  string `json:"route"`
		Query  string `json:"query"`
		Status string `json:"status"`
		Answer string `json:"answer,omitempty"`
	}
	data := struct {
		Targets            map[string]string  `json:"targets"`
		LeadBusy           bool               `json:"lead_busy"`
		ReplacesTurn       bool               `json:"replaces_turn"`
		ExploreReadsImages bool               `json:"explore_reads_images"`
		LeadTail           []string           `json:"lead_tail"`
		Users              []string           `json:"recent_user_messages"`
		Routes             []report           `json:"recent_routes"`
		Roster             []routerAgent      `json:"roster"`
		BoardIndex         json.RawMessage    `json:"board_index,omitempty"`
		Board              bool               `json:"board,omitempty"`
		Query              string             `json:"query"`
		AttachmentCount    int                `json:"attachment_count,omitempty"`
		Attachments        []routerAttachment `json:"attachments,omitempty"`
	}{
		Targets: make(map[string]string, len(targets)), Roster: roster, Board: query.Board, Query: scrub(query.Text),
		BoardIndex:         c.routerBoardIndex(lead),
		ExploreReadsImages: exploreImages, AttachmentCount: len(query.Attachments),
	}
	for name, target := range targets {
		data.Targets[name] = target.description
	}
	for _, a := range query.Attachments[:min(len(query.Attachments), routerAttachmentMax)] {
		a.Name, a.MIME = scrub(routerPrefix(a.Name, 256)), scrub(routerPrefix(a.MIME, 128))
		a.Path, a.URL = scrub(routerPrefix(a.Path, 1024)), scrub(routerPrefix(a.URL, 512))
		a.Selector = scrub(routerPrefix(a.Selector, 256))
		data.Attachments = append(data.Attachments, a)
	}
	state := c.routerLeadState()
	data.LeadBusy, data.ReplacesTurn = state.busy, state.replacesTurn
	tail, _ := wslive.ReadPinnedRingTail(wslive.RingDir(c.dir), 64)
	for i := len(tail) - 1; i >= 0; i-- {
		switch tail[i].Kind {
		case wslive.RingUser:
			if len(data.Users) < 6 {
				data.Users = append(data.Users, scrub(routerPrefix(tail[i].Text, 512)))
			}
		case wslive.RingReply:
			if len(data.LeadTail) < 3 {
				data.LeadTail = append(data.LeadTail, scrub(routerPrefix(tail[i].Text, 1024)))
			}
		}
	}
	slices.Reverse(data.Users)
	slices.Reverse(data.LeadTail)
	history := c.r.RouterHistory(c.id).Cards
	for _, card := range history[max(0, len(history)-6):] {
		data.Routes = append(data.Routes, report{
			Agent: card.Agent, Route: card.Route, Query: scrub(routerPrefix(card.Query, 512)),
			Status: card.Status, Answer: scrub(routerPrefix(card.Answer, 768)),
		})
	}
	raw, _ := json.Marshal(data)
	return string(raw), state
}

const routerBoardIndexMaxBytes = 4096

// Consume only the resident publication, outside conv.mu. Decode before masking:
// a key may contain JSON escapes, and keyless publishers cannot mask the Lead key.
// Keep the publisher's allocation intact; reject invalid or oversized snapshots.
func (c *conv) routerBoardIndex(lead Record) json.RawMessage {
	provider := c.r.opts.RouterBoardIndex
	if provider == nil {
		return nil
	}
	raw := provider.RouterBoardIndex(lead.ReplyID)
	if len(raw) == 0 || len(raw) > routerBoardIndexMaxBytes {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var index map[string]any
	if !json.Valid([]byte(raw)) || decoder.Decode(&index) != nil || index == nil {
		return nil
	}
	var mask func(any) any
	mask = func(value any) any {
		switch v := value.(type) {
		case string:
			if lead.WSKey != "" {
				return strings.ReplaceAll(v, lead.WSKey, wsredact.Mask)
			}
		case []any:
			for i := range v {
				v[i] = mask(v[i])
			}
		case map[string]any:
			for key, item := range v {
				v[key] = mask(item)
			}
		}
		return value
	}
	masked, err := json.Marshal(mask(index))
	if err != nil || len(masked) > routerBoardIndexMaxBytes {
		return nil
	}
	return masked
}

// Preserve the complete answer verbatim. Citations are an additional index
// of source locations and links in that answer, never a rewrite of the text.
var routerCitation = regexp.MustCompile(`https?://[^\s<>"'\x60\]\)]+|(?:[A-Za-z]:)?[\pL\pN_./+@\\-]+\.[\pL\pN_-]+(?::[0-9]+(?::[0-9]+)?(?:[-–][0-9]+)?|#L[0-9]+(?:-L?[0-9]+)?)`)

func routerCitations(answer string) []string {
	seen := make(map[string]bool)
	var out []string
	left := routerCitationMaxBytes
	for _, ref := range routerCitation.FindAllString(routerPrefix(answer, routerAnswerMaxBytes), 2*routerMaxCitations) {
		ref = strings.TrimRight(ref, ".,;!?")
		if seen[ref] || len(ref) > left {
			continue
		}
		out = append(out, ref)
		seen[ref] = true
		left -= len(ref)
		if len(out) == routerMaxCitations {
			break
		}
	}
	return out
}
