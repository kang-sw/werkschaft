package wsdashboard

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// renderConversationReplyMarkdown renders a committed wb:reply body for the
// chat .wbupdate-reply block. Unlike renderConversationLogMarkdown it keeps
// block structure (paragraphs, lists, quotes, code, tables), reusing the
// panel preview's parser, fragment sentinels and final allow-list pass. It
// never projects ws:view, ws:act or panel embeds: the reply writer rejects
// them, and the shared fragment pass reduces one to a neutral badge. The
// input is the carrier's bounded After value (<= 4096 bytes), so the work is
// bounded before sanitization; the caller strips the cut marker first.
func renderConversationReplyMarkdown(body, lang string, lookup wswhiteboard.ReferenceLookup) template.HTML {
	clean := strings.NewReplacer(
		"\r\n", "\n",
		"\r", "\n",
		previewSentinelOpen, "",
		previewSentinelClose, "",
		"", "",
		"", "",
		"\x00", "",
	).Replace(body)
	if strings.TrimSpace(clean) == "" {
		return ""
	}
	refs := wswhiteboard.PrepareReferenceText(clean, lookup)
	prepared := collapseAdjacentSentinels(replacePreviewFragments(refs.Source, refs.RetainMarkers))
	var raw bytes.Buffer
	if err := getPreviewMarkdown().Convert([]byte(prepared), &raw); err != nil {
		return template.HTML(template.HTMLEscapeString(clean))
	}
	rendered := substituteSentinels(raw.String(), loadPreviewLabels(lang))
	return refs.HTML(string(sanitizePreviewHTML(rendered)))
}
