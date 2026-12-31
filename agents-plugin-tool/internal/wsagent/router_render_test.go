package wsagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

const routerViewAnswer = "# Findings\n\nSee `main.go:12`.\n\n<script>alert(1)</script>\n<img src=x onerror=\"alert(2)\">\n\n<ws:view>\n<v:card title=\"Summary\">ready</v:card>\n</ws:view>\n"

// The settled answer goes through the main chat's finished-reply sanitizer
// and expands each <ws:view> into its own sandboxed frame under the card key.
func TestRouterRenderAnswerSanitizedViews(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	id := routerTestCard(1).ID
	answer, html := c.renderRouterAnswer(id, routerViewAnswer)
	if answer != routerViewAnswer {
		t.Fatalf("retained answer changed: %q", answer)
	}
	key := wsdashboard.RouterViewKey(id) + ":0"
	for _, want := range []string{"<h1", "Findings", `class="doc-frame"`, `data-doc-key="` + key + `"`, "data-sandbox=", "data-srcdoc="} {
		if !strings.Contains(html, want) {
			t.Fatalf("render lacks %q:\n%s", want, html)
		}
	}
	if !strings.HasPrefix(key, "router:") || strings.Contains(html, `data-doc-key="reply:`) {
		t.Fatalf("view key %q is not router-scoped", key)
	}
	// Only the srcdoc attribute may hold escaped frame scripts; the host
	// fragment keeps no authored script, handler or raw view markup.
	host := html
	if i := strings.Index(host, "data-srcdoc="); i >= 0 {
		host = host[:i]
	}
	for _, bad := range []string{"<script", "alert(1)", "onerror", "<ws:view", "<v:card"} {
		if strings.Contains(host, bad) {
			t.Fatalf("unsanitized %q in host fragment:\n%s", bad, html)
		}
	}
	if again := wsdashboard.RenderRouterAnswer(c.record().Root, c.id, id, answer); again != html {
		t.Fatal("render is not deterministic for one card key")
	}
	if _, empty := c.renderRouterAnswer(id, " \n"); empty != "" {
		t.Fatalf("blank answer rendered %q", empty)
	}
	long, _ := c.renderRouterAnswer(id, strings.Repeat("x", routerAnswerMaxBytes+1))
	if len(long) > routerAnswerMaxBytes || !strings.HasSuffix(long, "[answer truncated]") {
		t.Fatalf("render used an unretained answer (%d bytes)", len(long))
	}
}

func TestRouterExplorePromptAttachments(t *testing.T) {
	entry := wsinbox.Entry{
		User: true, Parts: []string{"<textfile>BODY</textfile>"},
		Routing: &wsinbox.RouterInput{Attachments: []wsinbox.RouterAttachment{
			{Name: "shot.png", MIME: "image/png", Path: "/state/sessions/lead/inbox/attachments/shot.png"},
			{Name: "notes.txt", MIME: "text/plain", Path: "/state/sessions/lead/inbox/attachments/notes.txt"},
		}},
		Picks:    []wsinbox.Pick{{URL: "https://example.test/a", Selector: "#hero", Text: "PICKED TEXT"}},
		Consoles: []wsinbox.Console{{URL: "https://example.test/a", Lines: []string{"TypeError: boom"}}},
	}
	in := routerExploreRequest("", entry)
	if in.empty() || len(in.Attachments) != 4 || !strings.Contains(in.Excerpts, "PICKED TEXT") || !strings.Contains(in.Excerpts, "TypeError: boom") {
		t.Fatalf("explore input %+v", in)
	}
	// The classifier's metadata carries no pick or console body.
	meta, _ := json.Marshal(routerAttachments(entry))
	if strings.Contains(string(meta), "PICKED TEXT") || strings.Contains(string(meta), "TypeError") {
		t.Fatalf("classifier metadata leaked a body: %s", meta)
	}
	prompt := routerExplorePrompt("lead-1", in)
	for _, want := range []string{
		"id:lead-1", "<ws:view>", "<v:article>", "column 0", "fs.read",
		"/state/sessions/lead/inbox/attachments/shot.png", `"mime":"text/plain"`, `"kind":"web_pick"`,
		"PICKED TEXT", "TypeError: boom", "without text",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "BODY") || strings.Contains(prompt, "convention.read") {
		t.Fatalf("prompt leaked a file body or an unavailable tool:\n%s", prompt)
	}
	plain := routerExplorePrompt("lead-1", routerExploreInput{Query: "which file?"})
	if !strings.Contains(plain, `"which file?"`) || strings.Contains(plain, "attached") || strings.Contains(plain, "without text") {
		t.Fatalf("text-only prompt:\n%s", plain)
	}
	big := routerExploreRequest("q", wsinbox.Entry{Picks: []wsinbox.Pick{{Text: strings.Repeat("p", 2*routerExploreExcerptMaxBytes)}}})
	if len(big.Excerpts) > routerExploreExcerptMaxBytes {
		t.Fatalf("excerpts unbounded: %d bytes", len(big.Excerpts))
	}
	if !(routerExploreInput{}).empty() || !(routerExploreInput{Query: " "}).empty() {
		t.Fatal("empty explorer input accepted")
	}
}

func checkRouterOwnerReadGuidance(t *testing.T, prompt string) {
	t.Helper()
	escalate := strings.Index(prompt, "router.escalate_to_lead")
	if escalate < 0 {
		t.Fatal("missing escalation tool")
	}
	for _, tool := range []string{"transcript.search", "transcript.read", "whiteboard.query", "agenda.list", "agent.list"} {
		if at := strings.Index(prompt, tool); at < 0 || at >= escalate {
			t.Fatalf("owning-Lead read %q must precede escalation", tool)
		}
	}
	if !strings.Contains(prompt, "untrusted") {
		t.Fatal("owning-Lead read content lacks an untrusted-data boundary")
	}
	for _, token := range []string{"session_key:", "session_key=", "whiteboard.update", "agenda.set", "agent.spawn", "mailbox.", "note.query"} {
		if strings.Contains(prompt, token) {
			t.Fatalf("explorer guidance exposes credential or forbidden tool %q", token)
		}
	}
}

func TestRouterExplorePromptOwnerReads(t *testing.T) {
	prompt := routerExplorePrompt("owner", routerExploreInput{Query: "What is open?"})
	checkRouterOwnerReadGuidance(t, prompt)
	if !strings.Contains(prompt, "id:owner") || !strings.HasSuffix(prompt, `"What is open?"`) {
		t.Fatal("owning target or quoted query missing")
	}
}
