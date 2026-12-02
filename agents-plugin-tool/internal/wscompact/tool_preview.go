package wscompact

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var whiteboardTargetRE = regexp.MustCompile(`\bname="([^"]+)"`)

func toolToken(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

func toolSearch(name string) bool { return strings.HasSuffix(toolToken(name), "toolsearch") }

// Historical arguments may contain another JSON document inside a string. Decode
// those before deleting keys; elision is never a credential boundary. A broken
// structured preview has no safe prefix or suffix to show.
func sanitizePreview(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		if strings.ContainsAny(raw, "{}[]\\\"") || strings.Contains(toolToken(raw), "sessionkey") {
			return "[unsafe preview omitted]"
		}
		return raw
	}
	clean, ok := sanitizeValue(value, 0)
	if !ok {
		return "[unsafe preview omitted]"
	}
	data, err := json.Marshal(clean)
	if err != nil {
		return "[unsafe preview omitted]"
	}
	return string(data)
}

func sanitizeValue(value any, depth int) (any, bool) {
	if depth > 16 {
		return nil, false
	}
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			if toolToken(k) == "sessionkey" {
				continue
			}
			cleaned, ok := sanitizeValue(x, depth+1)
			if !ok {
				return nil, false
			}
			out[k] = cleaned
		}
		return out, true
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			cleaned, ok := sanitizeValue(x, depth+1)
			if !ok {
				return nil, false
			}
			out[i] = cleaned
		}
		return out, true
	case string:
		var nested any
		nestedErr := json.Unmarshal([]byte(v), &nested)
		trimmed := strings.TrimSpace(v)
		if nestedErr != nil && trimmed != "" && strings.ContainsAny(trimmed[:1], "{[\"") {
			return "[unsafe preview omitted]", true
		}
		if nestedErr == nil && trimmed != "" && strings.ContainsAny(v, "{[\"") {
			cleaned, ok := sanitizeValue(nested, depth+1)
			if !ok {
				return nil, false
			}
			data, _ := json.Marshal(cleaned)
			return string(data), true
		}
		if strings.Contains(toolToken(v), "sessionkey") {
			return "[unsafe preview omitted]", true
		}
	}
	return value, true
}

func prepareTool(item DialogItem) DialogItem {
	item.ToolArgs = sanitizePreview(item.ToolArgs)
	var args map[string]any
	if json.Unmarshal([]byte(item.ToolArgs), &args) != nil {
		return item
	}
	name := toolToken(item.ToolName)
	if strings.HasSuffix(name, "mailboxsend") {
		for _, k := range []string{"to", "recipient", "address"} {
			if peer, ok := args[k].(string); ok {
				item.Peer = peer
				break
			}
		}
		for _, k := range []string{"content", "body", "text"} {
			if body, ok := args[k].(string); ok {
				item.Text = body
				break
			}
		}
		if item.Peer != "" && item.Text != "" {
			item.ToolArgs = fmt.Sprintf("to=%s bytes=%d", item.Peer, len(item.Text))
			// Retain useful flags and metadata without copying the body into the line.
			for _, k := range []string{"scope", "relation", "format"} {
				if v, ok := args[k]; ok {
					item.ToolArgs += fmt.Sprintf(" %s=%v", k, v)
				}
			}
		}
	} else if strings.HasSuffix(name, "whiteboardupdate") {
		for _, k := range []string{"commands", "content", "xml", "text"} {
			if body, ok := args[k].(string); ok {
				item.ToolArgs = fmt.Sprintf("operation=update bytes=%d", len(body))
				if m := whiteboardTargetRE.FindStringSubmatch(body); len(m) > 1 {
					item.ToolArgs += " target=" + m[1]
				}
				for _, tag := range []string{"topic", "panel", "change", "answer", "close", "state", "add", "log"} {
					if strings.Contains(body, "<wb:"+tag) {
						item.ToolArgs += " " + tag
					}
				}
				break
			}
		}
	}
	return item
}
