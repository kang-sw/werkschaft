package wsagent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// End-to-end attachment routing through the real dashboard POST handler and
// Runner: pre-staging, classifier metadata, Explore prompts, rich cards, the
// structured card handoff and lossless Lead forwarding. Lower-level staging,
// handoff formatting and prompt shapes are covered by their unit tests.

const routerBodySentinel = "FILE-BODY-SENTINEL"

var (
	// routerPNG is sniffed as image/png by the dashboard upload check.
	routerPNG = "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 24)
	// routerBigText exceeds the 8 KiB classifier query cap on its own.
	routerBigText = routerBodySentinel + "\n" + strings.Repeat("0123456789abcdef", (9<<10)/16)
)

func routerB64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// routerJSONText is s as it appears inside a JSON string.
func routerJSONText(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw[1 : len(raw)-1])
}

// classifierInput decodes the text-only classifier prompt of one request.
type classifierInput struct {
	Query           string             `json:"query"`
	AttachmentCount int                `json:"attachment_count"`
	Attachments     []routerAttachment `json:"attachments"`
}

func (rd *routerDashboard) classifierInput(t *testing.T, i int) (classifierInput, string) {
	t.Helper()
	reqs := rd.pool.requests()
	if len(reqs) <= i {
		t.Fatalf("classifier request %d missing (%d calls)", i, len(reqs))
	}
	var in classifierInput
	if err := json.Unmarshal([]byte(reqs[i].Prompt), &in); err != nil {
		t.Fatalf("classifier prompt %q: %v", reqs[i].Prompt, err)
	}
	return in, reqs[i].Prompt
}

func (rd *routerDashboard) attachDir() string {
	return wsinbox.AttachmentsDir(rd.runner.resident(rd.id).inbox)
}

// staged finds the named attachment in the classifier metadata, checks it
// was written into the owning Lead's attachments directory before
// classification, and returns its path.
func (rd *routerDashboard) staged(t *testing.T, in classifierInput, name, mime, body string) string {
	t.Helper()
	i := slices.IndexFunc(in.Attachments, func(a routerAttachment) bool { return a.Name == name })
	if i < 0 {
		t.Fatalf("attachment %q missing from classifier metadata %+v", name, in.Attachments)
	}
	a := in.Attachments[i]
	if a.MIME != mime || filepath.Dir(a.Path) != rd.attachDir() {
		t.Fatalf("attachment %+v, want %s under %s", a, mime, rd.attachDir())
	}
	if raw, err := os.ReadFile(a.Path); err != nil || string(raw) != body {
		t.Fatalf("staged %s holds %d bytes, %v", name, len(raw), err)
	}
	return a.Path
}

// leadEntry waits for the Lead's inbox entry id: the committed message the
// Lead's next turn reads. The fixture's Lead never starts a process, so the
// entry stays held instead of being claimed.
func (rd *routerDashboard) leadEntry(t *testing.T, id string) wsinbox.Entry {
	t.Helper()
	inbox := rd.runner.resident(rd.id).inbox
	var entry wsinbox.Entry
	wstestutil.Wait(t, "Lead entry "+id, func() (bool, string) {
		held, err := wsinbox.Held(inbox)
		for _, rec := range held {
			if rec.ID() == id {
				entry = rec.Entry
				return true, ""
			}
		}
		return false, fmt.Sprintf("%d held, %v", len(held), err)
	})
	return entry
}

func containsAll(t *testing.T, what, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("%s lacks %q:\n%s", what, w, s)
		}
	}
}

type routerAck struct {
	ID      string `json:"id"`
	Routed  bool   `json:"routed"`
	Steered *bool  `json:"steered"`
}

func (rd *routerDashboard) post(t *testing.T, body string) routerAck {
	t.Helper()
	var ack routerAck
	if err := json.Unmarshal(rd.request(t, http.MethodPost, "message", body), &ack); err != nil || ack.ID == "" {
		t.Fatalf("ack %+v %v", ack, err)
	}
	return ack
}

// A >8 KiB text file and an image route to a new explorer as metadata
// only; a later binary file reaches the reused explorer; the settled rich
// card is served as answer_html and handed to the Lead in full by id.
func TestRouterAttachmentDashboardExploreHandoff(t *testing.T) {
	rd := newRouterDashboard(t)
	r, id, pool := rd.runner, rd.id, rd.pool
	text := "What does [Text #1] say about the screenshot?"
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	first := rd.post(t, `{"text":"`+text+`",`+
		`"images":[{"name":"shot.png","data":"`+routerB64(routerPNG)+`","n":1}],`+
		`"textFiles":[{"name":"big.txt","data":"`+routerB64(routerBigText)+`","n":1}]}`)
	if !first.Routed {
		t.Fatalf("attachment send was not routed: %+v", first)
	}
	in, prompt := rd.classifierInput(t, 0)
	if in.Query != text || in.AttachmentCount != 2 || strings.Contains(prompt, routerBodySentinel) {
		t.Fatalf("classifier input %+v (body leaked: %t)", in, strings.Contains(prompt, routerBodySentinel))
	}
	image := rd.staged(t, in, "shot.png", "image/png", routerPNG)
	big := rd.staged(t, in, "big.txt", "text/plain", routerBigText)

	p := rd.backend.waitProc(t, 0)
	explore := p.nextSent(t)
	containsAll(t, "new explorer prompt", explore, routerJSONText(image), routerJSONText(big), "fs.read", "<ws:view>", routerJSONText(text))
	if strings.Contains(explore, routerBodySentinel) {
		t.Fatal("explorer prompt inlined the text file body")
	}
	answer := "The entry point is internal/wsagent/router.go:42; the screenshot shows its error banner. " +
		strings.Repeat("The parser then validates each staged attachment. ", 4) +
		"\n\n<ws:view>\n<v:card title=\"Findings\">Parser entry confirmed.</v:card>\n</ws:view>\n"
	if len(answer) <= 240 {
		t.Fatalf("answer %d bytes", len(answer))
	}
	p.reply(answer)
	eventually(t, "first card settled", func() bool {
		cards := r.RouterHistory(id).Cards
		return len(cards) == 1 && cards[0].Status == TurnDone
	})
	var s wsdashboard.RouterSnapshot
	if err := json.Unmarshal(rd.request(t, http.MethodGet, "router", ""), &s); err != nil || len(s.Cards) != 1 {
		t.Fatalf("history %+v %v", s, err)
	}
	card := s.Cards[0]
	if card.ID != first.ID || card.Answer != answer || !slices.Contains(card.Citations, "internal/wsagent/router.go:42") {
		t.Fatalf("settled card %+v", card)
	}
	containsAll(t, "answer_html", card.AnswerHTML, `class="doc-frame"`, `data-doc-key="`+wsdashboard.RouterViewKey(card.ID)+`:0"`, "data-sandbox=", "Parser entry confirmed")
	if host, _, _ := strings.Cut(card.AnswerHTML, "data-srcdoc="); strings.Contains(host, "<ws:view") {
		t.Fatal("answer_html host kept raw view markup")
	}
	var again wsdashboard.RouterSnapshot
	if err := json.Unmarshal(rd.request(t, http.MethodGet, "router", ""), &again); err != nil || len(again.Cards) != 1 || again.Cards[0].AnswerHTML != card.AnswerHTML {
		t.Fatalf("answer_html changed between polls: %v", err)
	}

	// A binary file on the next send reaches the warm explorer.
	bin := "\x00\xffpayload"
	pool.script("haiku", supervisorPoolReply{text: routerDecision(reuseRouterSlot(card.Agent))})
	second := rd.post(t, `{"text":"And [File #1]?","files":[{"name":"dump.bin","data":"`+routerB64(bin)+`","n":1}]}`)
	in2, _ := rd.classifierInput(t, 1)
	binPath := rd.staged(t, in2, "dump.bin", "application/octet-stream", bin)
	if !second.Routed || in2.Query != "And [File #1]?" || in2.AttachmentCount != 1 {
		t.Fatalf("second send %+v, classifier %+v", second, in2)
	}
	reused := p.nextSent(t)
	containsAll(t, "reused explorer prompt", reused, routerJSONText(binPath), "<ws:view>")
	if rd.backend.startCount() != 1 || strings.Contains(reused, routerJSONText(image)) {
		t.Fatalf("explorer not reused (%d starts) or stale input:\n%s", rd.backend.startCount(), reused)
	}
	p.reply("dump.bin is a raw payload.")
	eventually(t, "second card settled", func() bool {
		cards := r.RouterHistory(id).Cards
		return len(cards) == 2 && cards[1].Status == TurnDone
	})
	rd.quiet(t)

	// The handoff names the first card; X-WS-Router never re-classifies it.
	calls := len(pool.requests())
	handoff := rd.post(t, `{"text":"Please fix it.","router_card_id":"`+card.ID+`"}`)
	if handoff.Routed || handoff.Steered == nil || *handoff.Steered || len(pool.requests()) != calls {
		t.Fatalf("handoff %+v, classifier calls %d -> %d", handoff, calls, len(pool.requests()))
	}
	entry := rd.leadEntry(t, handoff.ID)
	delivered := entry.Text()
	if len(entry.Parts) != 2 || entry.Parts[0] != "Please fix it." || entry.Steer {
		t.Fatalf("handoff entry %+v", entry)
	}
	containsAll(t, "Lead delivery", delivered, "Please fix it.", "[Explore handoff card=")
	containsAll(t, "Lead handoff", entry.Parts[1], text, answer,
		"- internal/wsagent/router.go:42", "shot.png (image/png): "+image, "big.txt (text/plain): "+big)
	if strings.Contains(delivered, "@lead") || strings.Contains(delivered, "no longer available") {
		t.Fatalf("handoff used the text prefix or lost attachments:\n%s", delivered)
	}
	if got := r.RouterHistory(id).Cards; len(got) != 2 {
		t.Fatalf("handoff dispatched Explore work: %d cards", len(got))
	}
}

// A Lead verdict forwards the uploaded text file, binary file and image
// losslessly; an explicit steer under X-WS-Router never reaches the
// classifier.
func TestRouterAttachmentDashboardLeadForward(t *testing.T) {
	rd := newRouterDashboard(t)
	r, id, pool := rd.runner, rd.id, rd.pool
	bin := "\x00\xffpayload"
	text := "Fix the bug in [Text #1] using [File #1] and the screenshot."
	pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	ack := rd.post(t, `{"text":"`+text+`",`+
		`"images":[{"name":"shot.png","data":"`+routerB64(routerPNG)+`","n":1}],`+
		`"textFiles":[{"name":"big.txt","data":"`+routerB64(routerBigText)+`","n":1}],`+
		`"files":[{"name":"dump.bin","data":"`+routerB64(bin)+`","n":1}]}`)
	if ack.Routed || ack.Steered == nil || *ack.Steered {
		t.Fatalf("lead ack %+v", ack)
	}
	in, prompt := rd.classifierInput(t, 0)
	if in.Query != text || in.AttachmentCount != 3 || strings.Contains(prompt, routerBodySentinel) {
		t.Fatalf("classifier input %+v (body leaked: %t)", in, strings.Contains(prompt, routerBodySentinel))
	}
	image := rd.staged(t, in, "shot.png", "image/png", routerPNG)
	big := rd.staged(t, in, "big.txt", "text/plain", routerBigText)
	binPath := rd.staged(t, in, "dump.bin", "application/octet-stream", bin)
	entry := rd.leadEntry(t, ack.ID)
	if entry.Steer || entry.Routing != nil || !slices.Equal(entry.Images, []string{image}) || len(entry.Parts) != 1 {
		t.Fatalf("Lead entry %+v", entry)
	}
	// The ordinary file blocks: the full body stays at its staged path (read
	// above) behind a sized preview, as on a direct send.
	containsAll(t, "Lead entry", entry.Parts[0], text, fmt.Sprintf(`<textfile id="#1" bytes="%d"`, len(routerBigText)),
		`path="`+big+`">`+routerBodySentinel, fmt.Sprintf(`<file id="#1" bytes="%d" name="dump.bin" path="%s"/>`, len(bin), binPath))
	containsAll(t, "Lead delivery", entry.Text(), text, routerBodySentinel, big, binPath, "Image #1: "+image)
	if len(r.RouterHistory(id).Cards) != 0 {
		t.Fatal("Lead verdict dispatched Explore work")
	}

	steer := rd.post(t, `{"text":"Stop, use the other parser instead.","steer":true}`)
	if steer.Routed || steer.Steered == nil || len(pool.requests()) != 1 {
		t.Fatalf("explicit steer %+v classified (%d calls)", steer, len(pool.requests()))
	}
	if len(r.RouterHistory(id).Cards) != 0 {
		t.Fatal("explicit steer dispatched Explore work")
	}
	if got := rd.leadEntry(t, steer.ID); got.Parts[0] != "Stop, use the other parser instead." || got.Steer != *steer.Steered {
		t.Fatalf("explicit steer entry %+v for %+v", got, steer)
	}
}
