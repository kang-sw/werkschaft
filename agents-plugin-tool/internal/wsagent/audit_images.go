package wsagent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// auditImageMaxDepth bounds how deep countAuditImages follows nested
// containers.
const auditImageMaxDepth = 4

// auditImageStats summarizes the image blocks of one tool result. Bytes sums
// the inline Base64 payload lengths; AllInline is false when any counted
// image had none, so Bytes is then only a partial sum.
type auditImageStats struct {
	Count     int
	Bytes     int
	AllInline bool
}

// countAuditImages counts the image blocks in a tool result body: a content
// block, an array of them, or a container holding them under "content" or
// "contentItems".
func countAuditImages(raw json.RawMessage) auditImageStats {
	stats := auditImageStats{AllInline: true}
	// Every counted block type contains "image"; skip decoding other bodies.
	if !bytes.Contains(raw, []byte("image")) {
		return stats
	}
	stats.walk(raw, 0)
	return stats
}

func (s *auditImageStats) walk(raw json.RawMessage, depth int) {
	if depth > auditImageMaxDepth {
		return
	}
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 {
		return
	}
	// A map keeps one ill-typed field from hiding the others.
	var obj map[string]json.RawMessage
	switch trimmed[0] {
	case '[':
		var list []json.RawMessage
		if json.Unmarshal(trimmed, &list) == nil {
			for _, item := range list {
				s.walk(item, depth+1)
			}
		}
		return
	case '{':
		if json.Unmarshal(trimmed, &obj) != nil {
			return
		}
	default:
		return
	}
	switch auditJSONString(obj["type"]) {
	case "image", "input_image", "image_url":
		s.Count++
		if n := auditImageInlineBytes(obj); n > 0 {
			s.Bytes += n
		} else {
			s.AllInline = false
		}
		return
	}
	for _, key := range []string{"content", "contentItems"} {
		if nested, ok := obj[key]; ok {
			s.walk(nested, depth+1)
		}
	}
}

// auditImageInlineBytes is the length of an image block's inline Base64
// payload, or 0 when the block only references the image.
func auditImageInlineBytes(block map[string]json.RawMessage) int {
	if data := auditJSONString(block["data"]); data != "" {
		return len(data)
	}
	var source map[string]json.RawMessage
	if json.Unmarshal(block["source"], &source) == nil {
		if data := auditJSONString(source["data"]); data != "" {
			return len(data)
		}
	}
	for _, key := range []string{"image_url", "url", "uri"} {
		url := auditJSONString(block[key])
		var obj map[string]json.RawMessage
		if url == "" && key == "image_url" && json.Unmarshal(block[key], &obj) == nil {
			url = auditJSONString(obj["url"])
		}
		if n := auditDataURLBytes(url); n > 0 {
			return n
		}
	}
	return 0
}

// auditDataURLBytes is the payload length of a Base64 data URL, else 0.
func auditDataURLBytes(url string) int {
	header, payload, ok := strings.Cut(url, ",")
	if !ok {
		return 0
	}
	header = strings.ToLower(header)
	if !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
		return 0
	}
	return len(payload)
}

func auditJSONString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func attachAuditImageMeta(ev *wsaudit.Envelope, stats auditImageStats) {
	if stats.Count <= 0 {
		return
	}
	setMeta(ev, wsaudit.MetaImageCount, stats.Count)
	if stats.AllInline {
		setMeta(ev, wsaudit.MetaImageBytes, stats.Bytes)
	}
}

var auditRequestNonceSeq atomic.Uint64

// newAuditRequestNonce is 16 hex characters that keep synthetic request ID
// prefixes unique across resumes and restarts.
func newAuditRequestNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%016x", uint64(time.Now().UnixNano())+auditRequestNonceSeq.Add(1))
	}
	return hex.EncodeToString(b[:])
}
