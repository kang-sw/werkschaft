package wsattach

import (
	"strings"
	"testing"
)

func TestTagsCodeAndMalformed(t *testing.T) {
	tag := `<ws:attach path="a" name="A"/>`
	for _, text := range []string{
		"```go\n" + tag + "\n```", "~~~\n" + tag + "\n~~~",
		"````\n```\n" + tag + "\n````", "~~~\n" + tag,
		"`" + tag + "`", "``a ` " + tag + "``", "``" + tag + "` x ``",
		`<ws:attach path="a">`, `<ws:attach path="a"`, `<ws:attach path='a'/>`,
		`<ws:attachment path="a"/>`, `<ws:attach path="a" broken/>`,
	} {
		if HasTags(text) || len(Parse(text)) != 0 || Rewrite(text, func(Tag) string { return "BAD" }) != text {
			t.Errorf("changed protected/malformed text %q", text)
		}
	}
	for _, text := range []string{"`unclosed " + tag, "    ```\n" + tag, "~~~\n~~~\n" + tag, "```\n~~~\n```\n" + tag} {
		if len(Parse(text)) != 1 {
			t.Errorf("missing visible tag in %q", text)
		}
	}
}

func TestTagsRoundTripAndRewrite(t *testing.T) {
	name := `a "quote" & < > ' Ω`
	for _, text := range []string{SenderTag(`/tmp/a&".txt`, name), WireTag("0123456789abcdef", name), ReceiverTag(`/tmp/a&".txt`, name, "text/plain", 42)} {
		tags := Parse(text)
		if len(tags) != 1 || tags[0].Name != name || tags[0].Start != 0 || tags[0].End != len(text) {
			t.Fatalf("round trip %q: %+v", text, tags)
		}
	}
	text := " Ω\r\n" + SenderTag("a", name) + "\t`" + WireTag("hidden", "b") + "`\n" + `<ws:attach path="b" unknown="&quot;&amp;&lt;&gt;&apos;"/>` + " END\r\n"
	tags := Parse(text)
	if len(tags) != 2 || tags[1].Attrs["unknown"] != `"&<>'` {
		t.Fatalf("tags: %+v", tags)
	}
	if got := Rewrite(text, func(tag Tag) string { return text[tag.Start:tag.End] }); got != text {
		t.Fatal("identity rewrite lost bytes")
	}
	want := text[:tags[0].Start] + "X" + text[tags[0].End:tags[1].Start] + "X" + text[tags[1].End:]
	if got := Rewrite(text, func(Tag) string { return "X" }); got != want {
		t.Fatalf("rewrite %q != %q", got, want)
	}
	if Placeholder("../a.txt") != "[attachment: a.txt]" {
		t.Fatal("placeholder")
	}
	if Parse(ReceiverTag("p", "n", "text/plain", 42))[0].Size != 42 {
		t.Fatal("size")
	}
}

func TestSanitizeName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`C:\dir/a.txt`, "a.txt"}, {" /a/ \x00\n\ta\u202eb\u2066c\u2069 ", "abc"},
		{" ", "attachment"}, {"a/", "attachment"}, {strings.Repeat("界", 100), strings.Repeat("界", 85)},
		{string([]byte{0xff}), "�"},
	} {
		if got := SanitizeName(tc.in); got != tc.want {
			t.Errorf("%q: %q != %q", tc.in, got, tc.want)
		}
	}
}
