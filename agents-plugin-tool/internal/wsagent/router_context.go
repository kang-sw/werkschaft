package wsagent

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Project only recent user and Lead text from the hosted ring. Never load
// cold segments, replay a conversation, or include tool arguments or mail.
func (c *conv) routerPrompt(lead Record, targets routerTargets, roster []routerAgent, query string) string {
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
		Targets  map[string]string `json:"targets"`
		LeadBusy bool              `json:"lead_busy"`
		LeadTail []string          `json:"lead_tail"`
		Users    []string          `json:"recent_user_messages"`
		Routes   []report          `json:"recent_routes"`
		Roster   []routerAgent     `json:"roster"`
		Query    string            `json:"query"`
	}{Targets: make(map[string]string, len(targets)), Roster: roster, Query: scrub(query)}
	for name, target := range targets {
		data.Targets[name] = target.description
	}
	c.mu.Lock()
	data.LeadBusy = c.turn || c.rec.TurnOpen
	c.mu.Unlock()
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
	return string(raw)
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
