package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"html"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseWsextMarkupVocabularyAndFallback(t *testing.T) {
	source := `Build: <wsext:image ref="img" alt="Coverage" width="640" height="360"/> <wsext:mention user="u" label="Minsu"/> <wsext:channel id="c" label="release"/> <wsext:file ref="file" name="notes.pdf" mime="application/pdf" size="24576"/> <wsext:quote msg="m" author="Haeun"/> <wsext:card title="v1" subtitle="Passed" url="https://example.test/rel">Ready.</wsext:card>`
	m := ParseWsextMarkup(source, "")
	want := "Build: [Image: Coverage] @Minsu #release [File: notes.pdf] > [Quote: Haeun] v1 — Passed (https://example.test/rel)\nReady."
	if m.Version != 1 || m.PlainFallback != want {
		t.Fatalf("%+v", m)
	}
	kinds := []string{}
	for _, n := range m.Nodes {
		if n.Kind != "text" {
			kinds = append(kinds, n.Kind)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"image", "mention", "channel", "file", "quote", "card"}) {
		t.Fatal(kinds)
	}
	var decoded Markup
	if err := json.Unmarshal([]byte(m.JSON()), &decoded); err != nil || !reflect.DeepEqual(m, decoded) {
		t.Fatalf("roundtrip=%+v %v", decoded, err)
	}
	for _, tt := range []struct{ source, want string }{
		{`<wsext:image ref='r'/>`, "[Image]"},
		{`<wsext:mention user="u"/>`, "@u"},
		{`<wsext:channel id="c"/>`, "#c"},
		{`<wsext:quote msg="m"/>`, "> [Quoted message]"},
		{`<wsext:card title="title"/>`, "title"},
	} {
		if got := ParseWsextMarkup(tt.source, "").PlainFallback; got != tt.want {
			t.Fatalf("%s: %q", tt.source, got)
		}
	}
}

func TestParseWsextMarkupMalformedAndBounds(t *testing.T) {
	for _, source := range []string{
		`<wsext:action name="reserved"/>`, `<wsext:unknown/>`,
		`<wsext:image/>`, `<wsext:file ref="r"/>`,
		`<wsext:image ref="x" ref="y"/>`, `<wsext:image ref=x/>`,
		`<wsext:image ref="x" width="0"/>`, `<wsext:image ref="x" height="4097"/>`,
		`<wsext:image ref="x" onclick="alert(1)"/>`,
		`<wsext:image ref="x">`, `<wsext:card title="x">`,
		`<wsext:file ref="x" name="x" size="-1"/>`,
		`<wsext:file ref="x" name="x" size="9223372036854775808"/>`,
		`<wsext:mention user="` + strings.Repeat("u", 129) + `"/>`,
		`<wsext:image ref="` + strings.Repeat("r", 513) + `"/>`,
		`<wsext:card title="x" url="` + strings.Repeat("a", 2049) + `"/>`,
		`<wsext:card title="x">` + strings.Repeat("b", 2049) + `</wsext:card>`,
		`<wsext:image ref="x" a="1" b="2" c="3" d="4" e="5" f="6" g="7" h="8"/>`,
	} {
		t.Run(source[:min(len(source), 55)], func(t *testing.T) {
			m := ParseWsextMarkup(source, "")
			for _, n := range m.Nodes {
				if n.Kind != "text" {
					t.Fatalf("accepted malformed %q: %+v", source, n)
				}
			}
			if html.UnescapeString(m.PlainFallback) != source {
				t.Fatalf("literal fallback=%q", m.PlainFallback)
			}
		})
	}
	m := ParseWsextMarkup(strings.Repeat(`<wsext:image ref="r"/>`, 65), "")
	count := 0
	for _, n := range m.Nodes {
		if n.Kind == "image" {
			count++
		}
	}
	if count != 64 || !strings.Contains(m.PlainFallback, "&lt;wsext:image") {
		t.Fatalf("tag bound: %d %s", count, m.JSON())
	}
	m = ParseWsextMarkup(`<wsext:card title="outer"><wsext:image ref="nested"/></wsext:card>`, "")
	if len(m.Nodes) != 1 || m.Nodes[0].Kind != "card" || !strings.Contains(m.Nodes[0].Body, "&lt;wsext:image") {
		t.Fatalf("nested=%+v", m)
	}
	for _, s := range []string{strings.Repeat("x", 100000), strings.Repeat("<&", 40000), strings.Repeat("한", 40000), strings.Repeat(string([]byte{255}), 100000)} {
		m = ParseWsextMarkup(s, strings.Repeat("&", 100000))
		if len(m.JSON()) > maxMarkupJSON || !utf8.ValidString(m.JSON()) {
			t.Fatalf("size=%d", len(m.JSON()))
		}
	}
}

func TestParseWsextMarkupSecurity(t *testing.T) {
	for _, u := range []string{"javascript:alert(1)", "java\nscript:alert(1)", "data:text/html,x", "vbscript:x", "file:///x", "//example.test/x", "/relative", "&#106;avascript:alert(1)", "https:\\evil.test", "https:"} {
		if got := SafeMarkupURL(u); got != "" {
			t.Fatalf("unsafe %q => %q", u, got)
		}
		m := ParseWsextMarkup(`<wsext:card title="test" url="`+html.EscapeString(u)+`"/>`, "")
		for _, n := range m.Nodes {
			if n.URL != "" {
				t.Fatalf("unsafe card=%+v", n)
			}
		}
	}
	for _, u := range []string{"https://example.test", "http://example.test", "mailto:a@example.test"} {
		if got := SafeMarkupURL(u); got != u {
			t.Fatalf("safe %q => %q", u, got)
		}
	}
	for _, s := range []string{
		`<script>alert(1)</script><svg onload="x"/>`,
		`[click](javascript:alert%281%29)`, "[click][x]\n\n[x]: javascript:alert%281%29",
		`[click](data:text/html,x)`, `![direct](https://example.test/image.png)`,
	} {
		m := ParseWsextMarkup(s, "")
		if strings.Contains(m.PlainFallback, "<") {
			t.Fatalf("raw HTML=%s", m.JSON())
		}
		if strings.Contains(s, "[") && !strings.Contains(m.PlainFallback, "\\[") {
			t.Fatalf("link remained active=%s", m.JSON())
		}
	}
	m := ParseWsextMarkup(`<wsext:image ref="r" alt="&lt;img onerror='x'&gt;"/>`, "<img onerror=x>")
	if m.PlainFallback != "&lt;img onerror=x&gt;" || strings.Contains(m.Nodes[0].Alt, "<") {
		t.Fatal(m)
	}
	if got := ParseWsextMarkup("[safe](https://example.test)", "").PlainFallback; got != "[safe](https://example.test)" {
		t.Fatal(got)
	}
}

func TestMarkupProjectionAndUpgrade(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	source := `hello <wsext:mention user="user" label="searchable"/> <script>x</script>`
	wantJSON := Markup{Version: 1, Nodes: []MarkupNode{{Kind: "text", Text: "hello "}, {Kind: "mention", User: "user", Label: "searchable"}, {Kind: "text", Text: " &lt;script&gt;x&lt;/script&gt;"}}, PlainFallback: "hello @searchable &lt;script&gt;x&lt;/script&gt;"}.JSON()
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"ts_ms": 1, "text_md": source, "ext_tags_json": "malicious"}))
	msg, found, err := store.Message(ctx, "test-chat", "w", "c", "m")
	if err != nil || !found || msg.ExtTagsJSON != wantJSON || !strings.Contains(msg.PlainFallback, "@searchable") || strings.Contains(msg.TextMD, "<script>") {
		t.Fatalf("%+v %v %v", msg, found, err)
	}
	hits, err := store.Search(ctx, SearchQuery{Query: "searchable"})
	if err != nil || len(hits.Hits) != 1 {
		t.Fatalf("%+v %v", hits, err)
	}
	testSQL(t, cache, "UPDATE chat_messages SET ext_tags_json='',plain_fallback='old' WHERE ext_msg_id='m'")
	if err := cache.RegisterProjector(ctx, NewProjector(nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	msg, _, _ = store.Message(ctx, "test-chat", "w", "c", "m")
	if msg.ExtTagsJSON != wantJSON {
		t.Fatal(msg)
	}
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"deleted_at_ms": 2}))
	msg, _, _ = store.Message(ctx, "test-chat", "w", "c", "m")
	if msg.ExtTagsJSON != "" || msg.PlainFallback != "" {
		t.Fatal(msg)
	}
	// Backfill never modifies raw adapter authority.
	if err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var raw string
		if err := tx.QueryRowContext(ctx, "SELECT data_json FROM ext_records WHERE record_type='chat.message'").Scan(&raw); err != nil {
			return err
		}
		if !strings.Contains(raw, "malicious") {
			t.Fatal(raw)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMarkupOptimisticSend(t *testing.T) {
	service, r := serviceFixture(t)
	source := `Hello <wsext:image ref="img" alt="view"/>`
	wantJSON := Markup{Version: 1, Nodes: []MarkupNode{{Kind: "text", Text: "Hello "}, {Kind: "image", Ref: "img", Alt: "view"}}, PlainFallback: "Hello [Image: view]"}.JSON()
	observed := false
	r.handle = func(method string, p, out any) error {
		if method == "msg/send" {
			page, err := NewStore(service.cache).Messages(context.Background(), MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
			if err != nil || len(page.Messages) != 1 {
				t.Fatalf("%+v %v", page, err)
			}
			m := page.Messages[0]
			if m.ExtTagsJSON != wantJSON || m.PlainFallback != "Hello [Image: view]" {
				t.Fatal(m)
			}
			observed = true
			return reply(out, SendResult{ExtMsgID: "m", TsMs: 1})
		}
		return nil
	}
	if _, err := service.Send(context.Background(), "test-chat", SendParams{ConversationTarget: ConversationTarget{WorkspaceID: "w", ConversationExtID: "c"}, ClientMsgID: "id", TextMD: source}); err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("send not observed")
	}
}

func FuzzParseWsextMarkup(f *testing.F) {
	for _, s := range []string{"", `<wsext:image ref="r"/>`, `<wsext:card title="x"><wsext:image/></wsext:card>`, `<wsext:image ref="`, `[x](javascript:x)`, `<wsext:card title="x" url="https://x.test/?a=1&amp;region=us"/>`, strings.Repeat("<wsext:", 70)} {
		f.Add(s, "")
	}
	f.Fuzz(func(t *testing.T, source, fallback string) {
		m := ParseWsextMarkup(source, fallback)
		encoded := m.JSON()
		if len(encoded) > maxMarkupJSON || !json.Valid([]byte(encoded)) || !utf8.ValidString(encoded) {
			t.Fatalf("invalid AST size %d", len(encoded))
		}
		var decoded Markup
		if err := json.Unmarshal([]byte(encoded), &decoded); err != nil || decoded.Version != 1 {
			t.Fatalf("decode %v", err)
		}
		tags := 0
		for _, n := range m.Nodes {
			if n.Kind != "text" {
				tags++
			}
			if n.URL != "" && SafeMarkupURL(n.URL) != n.URL {
				t.Fatalf("unsafe URL: %+v", n)
			}
		}
		if tags > maxMarkupTags {
			t.Fatal(tags)
		}
		if ParseWsextMarkup(source, fallback).JSON() != encoded {
			t.Fatal("nondeterministic")
		}
	})
}

func TestMarkupURLQueryEntitiesAndLiteralQuotes(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"https://x.test/?a=1&amp;region=us", "https://x.test/?a=1&region=us"},
		{"https://x.test/?a=1&region=us&section=body", "https://x.test/?a=1&region=us&section=body"},
		{"https://x.test/?a=1&amp;amp;region=us", "https://x.test/?a=1&amp;region=us"},
		{"https://x.test/?times=1&not=2&copy=3&para=4&sect=5&reg=6", "https://x.test/?times=1&not=2&copy=3&para=4&sect=5&reg=6"},
	} {
		m := ParseWsextMarkup(`<wsext:card title="query" url="`+tt.input+`"/>`, "")
		if len(m.Nodes) != 1 || m.Nodes[0].URL != tt.want || SafeMarkupURL(m.Nodes[0].URL) != tt.want {
			t.Fatalf("%q => %+v, want %q", tt.input, m, tt.want)
		}
	}
	for _, dest := range []string{"https://x.test/?a=1&region=us", "https://x.test/?a=1&section=body", "https://x.test/?a=1&amp;region=us"} {
		source := "[safe](" + dest + ")"
		m := ParseWsextMarkup(source, "")
		want := html.EscapeString(decodeMarkupEntities(source))
		if m.PlainFallback != want {
			t.Fatalf("%q => %q, want %q", source, m.PlainFallback, want)
		}
	}
	m := ParseWsextMarkup(`don't "click" [x](javascript:alert%281%29)`, "")
	if strings.Contains(m.PlainFallback, `&\#`) || !strings.Contains(m.PlainFallback, "&#39;") || !strings.Contains(m.PlainFallback, "&#34;") {
		t.Fatal(m.PlainFallback)
	}
}
func TestMarkupLargeMessageKeepsFullTextAndSearchTail(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	source := strings.Repeat("prefix ", 12000) + "distincttailword"
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "large", map[string]any{"ts_ms": 1, "text_md": source}))
	store := NewStore(cache)
	msg, found, err := store.Message(ctx, "test-chat", "w", "c", "large")
	if err != nil || !found || msg.TextMD != source || len(msg.ExtTagsJSON) > maxMarkupJSON || !strings.Contains(msg.ExtTagsJSON, "Message preview truncated") {
		t.Fatalf("text=%d AST=%d %v %v", len(msg.TextMD), len(msg.ExtTagsJSON), found, err)
	}
	hits, err := store.Search(ctx, SearchQuery{Query: "distincttailword"})
	if err != nil || len(hits.Hits) != 1 {
		t.Fatalf("tail search=%+v %v", hits, err)
	}
}
