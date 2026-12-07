package wsremote

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const webPushMaxPayloadBytes = 2048

type PushPreviewMode string

const (
	PushPreviewFull       PushPreviewMode = "full"
	PushPreviewSenderOnly PushPreviewMode = "sender_only"
	PushPreviewGeneric    PushPreviewMode = "generic"
)

func (p WebPushPayload) Redacted(mode PushPreviewMode) WebPushPayload {
	switch mode {
	case PushPreviewFull:
		return p
	case PushPreviewSenderOnly:
		p.Preview = ""
	default:
		// Unknown modes use generic redaction so malformed preferences cannot disclose text.
		p.Preview, p.RoomTitle, p.SenderLabel, p.HostLabel = "", "", "", ""
	}
	return p
}

var pushAttachmentTag = regexp.MustCompile(`(?i)<(?:ws:attach\b(?:[^>"']|"[^"]*"|'[^']*')*|/ws:attach[[:space:]]*)>`)
var pushAttachmentStart = regexp.MustCompile(`(?i)</?ws:attach\b`)
var pushMarkupTag = regexp.MustCompile(`<[A-Za-z/!](?:[^>"']|"[^"]*"|'[^']*')*>`)

func sanitizePushText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "�")
	s = pushAttachmentTag.ReplaceAllString(s, "[attachment]")
	// Incomplete attachment markup can contain a private path through end of input.
	if loc := pushAttachmentStart.FindStringIndex(s); loc != nil {
		s = s[:loc[0]] + "[attachment]"
	}
	s = pushMarkupTag.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
	return truncatePushText(strings.Join(strings.Fields(s), " "), maxRunes)
}

func truncatePushText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes-1]) + "…"
}

func marshalWebPushPayload(p WebPushPayload) []byte {
	p.V = 1
	if p.Kind == "" {
		p.Kind = WebPushKindRemoteActivity
	}
	p.Preview = sanitizePushText(p.Preview, 160)
	p.RoomTitle = sanitizePushText(p.RoomTitle, 80)
	p.SenderLabel = sanitizePushText(p.SenderLabel, 80)
	p.HostLabel = sanitizePushText(p.HostLabel, 80)
	encode := func() []byte { b, _ := json.Marshal(p); return b }
	b := encode()
	// Prefer preview, then labels when JSON escaping expands otherwise bounded text.
	// Bound opaque metadata last too: even malformed caller input must fit one record.
	for _, field := range []*string{&p.Preview, &p.RoomTitle, &p.SenderLabel, &p.HostLabel, &p.ConvID, &p.TS, &p.Kind} {
		for len(b) > webPushMaxPayloadBytes && *field != "" {
			n := utf8.RuneCountInString(*field)
			if n <= 1 {
				*field = ""
			} else {
				*field = truncatePushText(*field, n-1)
			}
			b = encode()
		}
	}
	return b
}
