package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// A structured "follow up with Lead" send names an Explore card by id. The
// daemon expands that card from the owning Lead's router history into the
// delivered entry, after the user's own fields, so the Lead sees the full
// answer, its citations and the original attachment paths. Router history
// is RAM-only: a missing, foreign or evicted card, and a viewer that may not
// read history, all get the same unavailable notice.

const (
	routerCardIDMaxBytes = 256
	// The history already bounds every card; these clamps keep the
	// delivered context bounded even against a host that does not.
	handoffQueryMaxBytes     = 8 << 10
	handoffAnswerMaxBytes    = 64 << 10
	handoffCitationsMaxBytes = 8 << 10
	handoffMaxCitations      = 64
	handoffMaxAttachments    = 16
)

// routerHandoffUnavailable replaces the card context whenever the card
// cannot be read.
const routerHandoffUnavailable = "[Explore handoff] The Explore answer this message follows up on is no longer available. Ask the user if you need its details."

var errRouterCardID = errors.New("router_card_id must be a string of at most 256 bytes")

// routerCardID accepts only a JSON string; null, numbers and objects are
// refused so a malformed client never silently loses its handoff.
type routerCardID string

func (id *routerCardID) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || raw[0] != '"' {
		return errRouterCardID
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(s) > routerCardIDMaxBytes {
		return errRouterCardID
	}
	*id = routerCardID(s)
	return nil
}

// routerHandoffContext is the trusted context for cardID. Only a trusted
// local, same-origin viewer of its own open hosted Lead reads history,
// matching GET /s/<reply-id>/router.
func (d *Daemon) routerHandoffContext(r *http.Request, replyID, cardID, dir string) string {
	local, own := TrustedWrite(r)
	host, ok := d.agents.(RouterHistoryHost)
	if !local || !own || crossSiteFetch(r) || !ok || !d.routerSessionOpen(replyID) {
		return routerHandoffUnavailable
	}
	for _, card := range host.RouterHistory(replyID).Cards {
		if card.ID == cardID {
			return formatRouterHandoff(card, wsinbox.AttachmentsDir(dir))
		}
	}
	return routerHandoffUnavailable
}

func formatRouterHandoff(card RouterCard, attachDir string) string {
	var b strings.Builder
	b.WriteString("[Explore handoff] The user is following up on this Explore answer from the pre-router.\n")
	fmt.Fprintf(&b, "Question: %s\n", clampUTF8(card.Query, handoffQueryMaxBytes))
	if card.Status != "" {
		fmt.Fprintf(&b, "Status: %s\n", clampUTF8(card.Status, 32))
	}
	b.WriteString("Answer:\n")
	if answer := clampUTF8(card.Answer, handoffAnswerMaxBytes); strings.TrimSpace(answer) != "" {
		b.WriteString(answer)
	} else {
		b.WriteString("(no answer)")
	}
	b.WriteString("\n")
	left := handoffCitationsMaxBytes
	for i, cite := range card.Citations {
		if i == handoffMaxCitations || len(cite) > left {
			break
		}
		if i == 0 {
			b.WriteString("Citations:\n")
		}
		left -= len(cite)
		fmt.Fprintf(&b, "- %s\n", cite)
	}
	listed := 0
	for _, a := range card.Attachments {
		if listed == handoffMaxAttachments {
			break
		}
		if !sessionAttachment(attachDir, a.Path) {
			continue
		}
		if listed == 0 {
			b.WriteString("Attachments of the original message (open them with your file tools):\n")
		}
		listed++
		note := ""
		if info, err := os.Lstat(a.Path); err != nil || !info.Mode().IsRegular() {
			note = " (no longer available)"
		}
		fmt.Fprintf(&b, "- %s (%s): %s%s\n", clampUTF8(a.Name, 256), clampUTF8(a.MIME, 128), a.Path, note)
	}
	return strings.TrimRight(b.String(), "\n")
}

// sessionAttachment admits only a file directly inside this Lead's own
// attachments directory.
func sessionAttachment(attachDir, path string) bool {
	if _, ok := wsinbox.AttachmentName(attachDir, path); ok {
		return true
	}
	if _, ok := wsinbox.TextAttachmentName(attachDir, path); ok {
		return true
	}
	_, ok := wsinbox.BinAttachmentName(attachDir, path)
	return ok
}

// clampUTF8 cuts s to at most n bytes on a rune boundary.
func clampUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
