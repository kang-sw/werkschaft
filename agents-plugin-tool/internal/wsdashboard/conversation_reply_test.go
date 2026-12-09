package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func replyEffect(id, body, about string) wswhiteboard.Effect {
	return wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: id, Field: "text", After: body, Role: wswhiteboard.EntryRoleReply, About: about}
}

// replyBlocks returns each rendered .wbupdate-reply block in document order.
func replyBlocks(html string) []string {
	var out []string
	for rest := html; ; {
		i := strings.Index(rest, `<div class="wbupdate-reply"`)
		if i < 0 {
			return out
		}
		rest = rest[i:]
		end := strings.Index(rest, `</div></div></div>`)
		if end < 0 {
			return append(out, rest)
		}
		out = append(out, rest[:end])
		rest = rest[end:]
	}
}

func TestConversationReplySplitBeforeLogGrouping(t *testing.T) {
	effects := []wswhiteboard.Effect{
		{Kind: "log", Topic: "plan", EntryID: "e1", Field: "text", After: "log one"},
		{Kind: "log", Topic: "plan", EntryID: "e2", Field: "text", After: "log two"},
		replyEffect("e3", "reply-body-marker", "why?"),
		{Kind: "log", Topic: "plan", EntryID: "e4", Field: "text", After: "log three"},
		{Kind: "panel", Topic: "plan", PanelID: "p1", EntryID: "e5", Field: "recap", After: "panel recap"},
		replyEffect("e6", "second reply", ""),
	}
	card := effectPresentation(t, effects...).WhiteboardCard()
	if len(card.Topics) != 1 {
		t.Fatalf("one topic expected: %+v", card)
	}
	var kinds []string
	for _, row := range card.Topics[0].Rows {
		kinds = append(kinds, row.Kind+":"+row.Target)
	}
	if got, want := strings.Join(kinds, " "), "log:e1 log:e2 reply:e3 log:e4 panel:p1 reply:e6"; got != want {
		t.Fatalf("committed order lost: got %q want %q", got, want)
	}
	groups := card.Topics[0].RowGroups()
	var shape []string
	for _, g := range groups {
		label := "row"
		if g.IsLog {
			label = "well"
		}
		shape = append(shape, label+":"+string(rune('0'+len(g.Rows))))
	}
	if got, want := strings.Join(shape, " "), "well:2 row:1 well:1 row:1 row:1"; got != want {
		t.Fatalf("a reply must end one log well and never join it: got %q want %q", got, want)
	}
	reply := card.Topics[0].Rows[2]
	if reply.About != "why?" || reply.TopicTarget != card.Topics[0].Target || reply.Cut {
		t.Fatalf("bad reply row: %+v", reply)
	}

	html := effectHTML(t, effects...)
	blocks := replyBlocks(html)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 reply blocks, got %d: %s", len(blocks), html)
	}
	for _, block := range blocks {
		if strings.Contains(block, "wbupdate-l") || strings.Contains(block, "wbupdate-log") {
			t.Fatalf("reply must not carry the L marker or log classes: %s", block)
		}
	}
	if n := strings.Count(html, `<div class="wbupdate-log-well">`); n != 2 {
		t.Fatalf("expected 2 wells split by the reply, got %d: %s", n, html)
	}
	for _, well := range strings.Split(html, `<div class="wbupdate-log-well">`)[1:] {
		if end := strings.Index(well, "</div>"); end >= 0 && strings.Contains(well[:end], "wbupdate-reply") {
			t.Fatalf("reply rendered inside a log well: %s", well)
		}
	}
	order := []string{">log one<", ">log two<", "reply-body-marker", ">log three<", "panel recap", "second reply"}
	last := -1
	for _, needle := range order {
		at := strings.Index(html, needle)
		if at <= last {
			t.Fatalf("%q out of committed order (at %d after %d): %s", needle, at, last, html)
		}
		last = at
	}
	for _, bad := range []string{"wbupdate-reply-more", "wbupdate-reply-open", "wbupdate-reply-close", "/s/wbupdate-reply-"} {
		if strings.Contains(html, bad) {
			t.Errorf("retired reply control or asset %q rendered", bad)
		}
	}
	first := blocks[0]
	for _, want := range []string{`data-wb-element="e3"`, `class="wbupdate-reply-about" title="why?"`, `<span class="wbupdate-reply-aq">why?</span>`, `class="wbupdate-reply-jump" href="#e3" data-wb-jump="e3" data-wb-topic="topic-706c616e">#e3 ↗</a>`, `>Reply</span>`} {
		if !strings.Contains(first, want) {
			t.Fatalf("reply block missing %q: %s", want, first)
		}
	}
	if strings.Contains(first, "wbupdate-reply-cut") {
		t.Fatalf("uncut reply must not show the cut marker: %s", first)
	}
	if strings.Contains(blocks[1], "wbupdate-reply-about") {
		t.Fatalf("empty about must omit the strip: %s", blocks[1])
	}
}

func TestConversationReplyAboutEscaping(t *testing.T) {
	long := strings.Repeat("질문이 길어집니다 🧪 ", 60)
	for _, about := range []string{`<img src=x onerror=alert(1)>"'&`, `</div><script>alert(1)</script>`, long} {
		html := effectHTML(t, replyEffect("e1", "body", about))
		blocks := replyBlocks(html)
		if len(blocks) != 1 {
			t.Fatalf("expected one reply block: %s", html)
		}
		block := blocks[0]
		if strings.Contains(block, "<img") || strings.Contains(block, "<script") || strings.Contains(block, "</div><script") {
			t.Fatalf("about must be escaped: %s", block)
		}
		if about == long && (!strings.Contains(block, "질문이 길어집니다 🧪") || !strings.Contains(block, `class="wbupdate-reply-aq"`)) {
			t.Fatalf("long Unicode about must survive intact for CSS ellipsis: %s", block)
		}
	}
}

func TestConversationReplyMarkdownAndRefs(t *testing.T) {
	lookup := wswhiteboard.NewReferenceLookup(&wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 1654, Topic: "plan"}}})
	body := "First **para** with `code` and <ws:wref q=\"1654\"/>.\n\n- one\n- two\n\n> quoted\n\n<script>alert(1)</script><img src=x onerror=alert(1)>\n\n[bad](javascript:alert(1)) [ok](https://example.com)\n\n<ws:view id=\"v1\"/>"
	got := string(renderConversationReplyMarkdown(body, "en", lookup))
	for _, want := range []string{"<strong>para</strong>", "<code>code</code>", `data-wb-nav="item-1654"`, "<ul>", "<li>one</li>", "<blockquote>", `href="https://example.com"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	for _, bad := range []string{"<script", "<img", "onerror", "javascript:", "<iframe", "ws:view", "<ws-"} {
		if strings.Contains(strings.ToLower(got), bad) {
			t.Errorf("unsafe %q survived: %s", bad, got)
		}
	}
	if got := renderConversationReplyMarkdown("  \n ", "en", lookup); got != "" {
		t.Fatalf("blank body must render empty: %q", got)
	}
}

func TestConversationReplyCutThroughCarrier(t *testing.T) {
	for _, tc := range []struct {
		size int
		cut  bool
	}{{4096, false}, {4097, true}} {
		body := strings.Repeat("a", tc.size)
		entry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
			{Kind: "log", Topic: "plan", EntryID: "e1", Field: "text", After: "before"},
			replyEffect("e2", body, "inquiry"),
			{Kind: "log", Topic: "plan", EntryID: "e3", Field: "text", After: "after"},
		})
		if !ok {
			t.Fatal("empty carrier")
		}
		decoded, ok := wslive.DecodeWhiteboardEffects(entry)
		if !ok || len(decoded) != 3 {
			t.Fatalf("size %d: carrier must decode whole: ok=%v n=%d", tc.size, ok, len(decoded))
		}
		card := ConvEntry{RingEntry: entry, Key: "effects", At: testNow.UnixMilli()}.WhiteboardCard()
		rows := card.Topics[0].Rows
		if len(rows) != 3 || rows[1].Kind != "reply" || rows[1].Cut != tc.cut {
			t.Fatalf("size %d: want reply cut=%v, got %+v", tc.size, tc.cut, rows)
		}
		if strings.Contains(rows[1].Text, wslive.WhiteboardReplyCutMarker) || strings.Contains(string(rows[1].TextHTML), wslive.WhiteboardReplyCutMarker) {
			t.Fatalf("size %d: the cut marker must never render as text", tc.size)
		}
		if want := min(tc.size, 4093); tc.cut && len(rows[1].Text) != want || !tc.cut && len(rows[1].Text) != tc.size {
			t.Fatalf("size %d: kept %d bytes", tc.size, len(rows[1].Text))
		}
		html := presentationHTML(t, []wslive.RingRecord{ringRecord(1, entry)}, PageContent{}, nil)
		blocks := replyBlocks(html)
		if len(blocks) != 1 {
			t.Fatalf("size %d: expected one reply block: %s", tc.size, html)
		}
		hasMarker := strings.Contains(blocks[0], `class="wbupdate-reply-cut" role="img" aria-label="`)
		if hasMarker != tc.cut {
			t.Fatalf("size %d: cut marker shown=%v want %v: %s", tc.size, hasMarker, tc.cut, blocks[0])
		}
		if tc.cut && !strings.Contains(blocks[0], `>…</span><a class="wbupdate-reply-jump"`) {
			t.Fatalf("cut marker must sit beside the #eN jump: %s", blocks[0])
		}
	}
}

func TestConversationReplyStylesAndTemplateBudget(t *testing.T) {
	raw, err := dashboardTestAsset("assets/dashboard-conv-turns.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".wbupdate-reply { --wbupdate-reply-bg:",
		"padding: 8px 12px 7px;",
		".wbupdate-reply-body { padding: 0 10px; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("reply CSS missing %q", want)
		}
	}
	for _, line := range strings.Split(css, "\n") {
		if strings.Contains(line, ".wbupdate-reply-prose") && (strings.Contains(line, "max-height") || strings.Contains(line, "::after")) || strings.Contains(line, ".wbupdate-reply-more") {
			t.Errorf("reply must stay fully visible: %s", line)
		}
	}
	for _, name := range []string{"assets/dashboard-conv-turns.css", "assets/dashboard-wbupdate.tmpl"} {
		raw, err := dashboardTestAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) >= 40960 {
			t.Errorf("%s is %d bytes; keep it under 40,960", name, len(raw))
		}
	}
}
