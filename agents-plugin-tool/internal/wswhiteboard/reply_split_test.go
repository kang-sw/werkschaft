package wswhiteboard

import (
	"slices"
	"strings"
	"testing"
)

func TestSplitReplySegments(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"plain", "one\n\n two  ", []string{"one\n\n two  "}},
		{"standalone", "one\r\n   <ws:split/> \t\r\ntwo", []string{"one", "two"}},
		{"inline", "one <ws:split/> two", []string{"one <ws:split/> two"}},
		{"indented", "    <ws:split/>\n\t<ws:split/>", []string{"    <ws:split/>\n\t<ws:split/>"}},
		{"indented segment", "one\n<ws:split/>\n    code", []string{"one", "    code"}},
		{"escaped", "one\n\\<ws:split/>\ntwo", []string{"one\n\\<ws:split/>\ntwo"}},
		{"backtick fence", "````go\r\n```\r\n<ws:split/>\r\n`````\r\n<ws:split/>\r\nend", []string{"````go\r\n```\r\n<ws:split/>\r\n`````", "end"}},
		{"tilde fence", "~~~lang\n```\n<ws:split/>\n   ~~~~  \n<ws:split/>\nend", []string{"~~~lang\n```\n<ws:split/>\n   ~~~~  ", "end"}},
		{"unclosed fence", "~~~\n<ws:split/>", []string{"~~~\n<ws:split/>"}},
		{"empty", "<ws:split/>\n \n<ws:split/>\n\tone\n<ws:split/>\n<ws:split/>", []string{"\tone"}},
		{"blank", " \r\n\t\n<ws:split/>", nil},
		{"unmatched ticks", "one ``\n<ws:split/>\nend `", []string{"one ``", "end `"}},
		{"ticks across blank", "one `\r\n \t\r\n<ws:split/>\r\nend `", []string{"one `", "end `"}},
		{"heading interrupts ticks", "one `\n<ws:split/>\n## heading `", []string{"one `", "## heading `"}},
		{"heading ticks stay on their line", "## heading `\n<ws:split/>\nend `", []string{"## heading `", "end `"}},
		{"list item fence", "- ```text\n  <ws:split/>\n  ```\n\nAfter", []string{"- ```text\n  <ws:split/>\n  ```\n\nAfter"}},
		{"numbered list fence", "1) ~~~\n   <ws:split/>\n   ~~~\n<ws:split/>\nAfter", []string{"1) ~~~\n   <ws:split/>\n   ~~~", "After"}},
		{"list fence ends with item", "- item\n  ```\n  <ws:split/>\n<ws:split/>\nAfter", []string{"- item\n  ```\n  <ws:split/>", "After"}},
		{"nested item fence", "- - ```\n    inside\n    ```\n<ws:split/>\nAfter", []string{"- - ```\n    inside\n    ```", "After"}},
		{"setext heading ends ticks", "Title `\n<ws:split/>\n---\nTail `", []string{"Title `", "---\nTail `"}},
		{"setext heading with matching ticks", "Title `\n<ws:split/>\nTail `\n===\n<ws:split/>\nAfter", []string{"Title `\n<ws:split/>\nTail `\n===", "After"}},
		{"fence interrupts ticks", "one `\n~~~\nclosing `\n~~~\n<ws:split/>\nend", []string{"one `\n~~~\nclosing `\n~~~", "end"}},
		{"closed ws:view guards split", "<ws:view>\n<v:card>\n<ws:split/>\n</v:card>\n</ws:view>\n<ws:split/>\nAfter", []string{"<ws:view>\n<v:card>\n<ws:split/>\n</v:card>\n</ws:view>", "After"}},
		{"ws:view with attrs and case", "<WS:VIEW state=\"a=1\">\n<ws:split/>\n</WS:VIEW >\n<ws:split/>\nTail", []string{"<WS:VIEW state=\"a=1\">\n<ws:split/>\n</WS:VIEW >", "Tail"}},
		{"unclosed ws:view guards split", "Before\n<ws:split/>\n<ws:view>\n<v:card>\n<ws:split/>\nstill inside", []string{"Before", "<ws:view>\n<v:card>\n<ws:split/>\nstill inside"}},
		{"single-line ws:view does not leak backtick", "<ws:view><v:card>`</v:card></ws:view>\n<ws:split/>\nAfter", []string{"<ws:view><v:card>`</v:card></ws:view>", "After"}},
		{"ws:view in code fence does not guard later split", "```xml\n<ws:view>\n```\n<ws:split/>\nAfter", []string{"```xml\n<ws:view>\n```", "After"}},
		{"indented ws:view does not guard split", "  <ws:view>\n<ws:split/>\n</ws:view>", []string{"  <ws:view>", "</ws:view>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SplitReplySegments(tc.text); !slices.Equal(got, tc.want) {
				t.Errorf("SplitReplySegments = %q, want %q", got, tc.want)
			}
			if got := SplitReplySegmentsStreaming(tc.text); !slices.Equal(got, tc.want) {
				t.Errorf("SplitReplySegmentsStreaming = %q, want %q", got, tc.want)
			}
			if got, want := StripReplySplitTags(tc.text), strings.Join(tc.want, "\n"); got != want {
				t.Errorf("StripReplySplitTags = %q, want %q", got, want)
			}
		})
	}
	for _, count := range []int{1, 2, 3, 4} {
		ticks := strings.Repeat("`", count)
		span := "one " + ticks + "\n<ws:split/>\n" + "middle " + ticks + "`\n<ws:split/>\nend " + ticks
		if got := SplitReplySegments(span + "\n<ws:split/>\ntwo"); !slices.Equal(got, []string{span, "two"}) {
			t.Errorf("%d-tick span: %q", count, got)
		}
	}
}

func TestSplitReplySegmentsStreamingHoldback(t *testing.T) {
	const tag = "<ws:split/>"
	for _, indent := range []string{"", "  ", "   "} {
		for n := 1; n <= len(tag); n++ {
			text := "one\n" + indent + tag[:n]
			if got := SplitReplySegmentsStreaming(text); !slices.Equal(got, []string{"one"}) {
				t.Errorf("%q: %q", text, got)
			}
			if n < len(tag) && !slices.Equal(SplitReplySegments(text), []string{text}) {
				t.Errorf("finished prefix lost: %q", text)
			}
		}
	}
	for _, suffix := range []string{tag + " \t", tag + "\r", tag + "\n", tag + "\n\ntwo", tag + "x", "    <ws:spl", "\t<ws:spl", "\\<ws:spl", "<ws:spl ", "~~~\n<ws:spl", "<ws:view>\n<ws:spl", "<ws:view>\n<ws:split/>"} {
		text := "one\n" + suffix
		if got, want := SplitReplySegmentsStreaming(text), SplitReplySegments(text); !slices.Equal(got, want) {
			t.Errorf("%q: streaming %q, finished %q", text, got, want)
		}
	}
}

func TestRenderTextSplitSalt(t *testing.T) {
	const sample = "Note[^1].\n\n[^1]: details\n\n<svg viewBox=\"0 0 4 4\"><defs><linearGradient id=\"paint\"><stop offset=\"0\" stop-color=\"red\"/></linearGradient></defs><path fill=\"url(#paint)\" d=\"M0 0L4 4\"/></svg>"
	for _, raw := range []bool{false, true} {
		first := string(RenderText(sample, TextTargets{HTML: raw, Salt: "entry/0"}))
		second := string(RenderText(sample, TextTargets{HTML: raw, Salt: "entry/1"}))
		for _, prefix := range []string{"wbf-", "wbr-"} {
			if prefix == "wbr-" && !raw {
				continue
			}
			_, rest, found := strings.Cut(first, `id="`+prefix)
			id, _, _ := strings.Cut(rest, `"`)
			if !found || !strings.Contains(second, `id="`+prefix) || strings.Contains(second, `id="`+prefix+id+`"`) {
				t.Errorf("raw=%t, prefix %s must differ between rendered bubbles:\n%s\n%s", raw, prefix, first, second)
			}
		}
	}
	for _, raw := range []bool{false, true} {
		parts := SplitReplySegments("Note[^1].\n<ws:split/>\n[^1]: details")
		if got := string(RenderText(parts[0], TextTargets{HTML: raw})); !strings.Contains(got, "[^1]") || strings.Contains(got, "wbf-") {
			t.Errorf("cross-bubble footnote unexpectedly resolved: %s", got)
		}
	}
}
