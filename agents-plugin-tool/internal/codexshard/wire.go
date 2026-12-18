package codexshard

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

const maxIDBytes = 512

var errProtocol = errors.New("codexshard: invalid RPC frame")

// Keep opaque fields as raw JSON, including integer IDs outside float64's
// exact range. The routing key normalizes escapes but never goes on the wire.
type wire map[string]json.RawMessage

func readWire(line []byte) (wire, string, string, error) {
	line = bytes.TrimSpace(line)
	var m wire
	if bytes.IndexAny(line, "\r\n") >= 0 || json.Unmarshal(line, &m) != nil || m == nil {
		return nil, "", "", errProtocol
	}
	delete(m, "jsonrpc")
	method := text(m["method"])
	key := idKey(m["id"])
	if (m["method"] != nil && method == "") || (m["id"] != nil && key == "") {
		return nil, "", "", errProtocol
	}
	if method == "" {
		if key == "" || (m["result"] != nil) == m.failed() {
			return nil, "", "", errProtocol
		}
	} else if m["result"] != nil || m.failed() {
		return nil, "", "", errProtocol
	}
	return m, method, key, nil
}

func (m wire) failed() bool { return m["error"] != nil && string(m["error"]) != "null" }

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func idKey(raw json.RawMessage) string {
	if len(raw) == 0 || len(raw) > maxIDBytes {
		return ""
	}
	if raw[0] == '"' {
		return "s" + text(raw)
	}
	// Input has already passed JSON syntax validation.
	if (raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9') && bytes.IndexAny(raw, ".eE") < 0 {
		return string(raw)
	}
	return ""
}

func validThread(s string) bool {
	return s != "" && len(s) <= maxIDBytes && strings.TrimSpace(s) == s
}

func quoted(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// Only validated raw values and locally constructed JSON enter a wire.
// Encoder adds exactly one newline and leaves raw string IDs intact.
func (m wire) send(child string, id json.RawMessage) route {
	if id != nil {
		m["id"] = id
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		panic("codexshard: invalid internal frame")
	}
	return route{child: child, line: buf.Bytes()}
}

func refuse(id json.RawMessage) route {
	return wire{"error": json.RawMessage(`{"code":-32601,"message":"Unsupported Codex server request"}`)}.send("", id)
}

func decline(method string, id json.RawMessage) route {
	var result string
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		result = `{"decision":"decline"}`
	case "item/permissions/requestApproval":
		result = `{"permissions":{},"scope":"turn"}`
	case "mcpServer/elicitation/request":
		result = `{"action":"decline"}`
	default:
		// requestUserInput has no approval decision. Match the mapper's refusal.
		return refuse(id)
	}
	return wire{"result": json.RawMessage(result)}.send("", id)
}

// Remember only the credential, never the open payload. Keep masking late
// echoes after Stop. The shard retires after 64 admissions.
type privacy struct {
	pairs []string
	mask  *strings.Replacer
}

func (p *privacy) remember(config json.RawMessage) error {
	if len(config) == 0 {
		return nil
	}
	var c struct {
		Servers struct {
			WS struct {
				Headers struct {
					Authorization string
				} `json:"http_headers"`
			}
		} `json:"mcp_servers"`
	}
	if json.Unmarshal(config, &c) != nil {
		return errProtocol
	}
	auth := c.Servers.WS.Headers.Authorization
	if auth == "" {
		return nil
	}
	scheme, token, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > maxIDBytes || len(p.pairs) >= 2*64 {
		return errProtocol
	}
	p.pairs = append(p.pairs, token, "[redacted]")
	p.mask = strings.NewReplacer(p.pairs...)
	return nil
}

// Structural keys and explicit Bearer credential echoes are private. The
// same words in an explanation or a source file are ordinary content, so
// free-text masking requires the unambiguous Bearer scheme with a value that
// starts like a bearer token; shell placeholders such as $TOKEN stay intact.
// Remembered credential values are masked separately wherever they appear.
var (
	headerMarker   = regexp.MustCompile(`(?i)http[_-]?headers|authorization`)
	headerField    = regexp.MustCompile(`(?i)(^|\.)(http[_-]?headers|authorization)$`)
	embeddedBearer = regexp.MustCompile(`(?i)["']?authorization["']?\s*[:=]\s*["']?bearer\s+[A-Za-z0-9._~+/-][^"'\s,;}]*["']?`)
	maskedBearer   = regexp.MustCompile(`(?i)bearer\s+\[redacted\]`)
)

func (p *privacy) containsToken(s string) bool {
	return p.mask != nil && p.mask.Replace(s) != s
}

// IDs and methods must never be rewritten. Reject a credential used as
// routing metadata rather than forwarding it or guessing another identity.
func (p *privacy) unsafeIdentity(s string) bool {
	return p.containsToken(s) || embeddedBearer.MatchString(s)
}

// hostPreMaskID computes the userMessage identity before privacy.scrub
// rewrites the item text. Only item/started notifications carrying a
// userMessage item do identity work.
func hostPreMaskID(m wire, method, key string) string {
	if method != "item/started" || key != "" {
		return ""
	}
	var p struct {
		Item struct {
			Type    string            `json:"type"`
			Content []UserMessagePart `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(m["params"], &p) != nil || p.Item.Type != "userMessage" {
		return ""
	}
	return PreMaskID(UserMessageText(p.Item.Content))
}

// tagPreMaskID attaches the pre-mask identity to the already scrubbed
// notification params while preserving their other raw fields.
func tagPreMaskID(m wire, id string) error {
	if id == "" {
		return nil
	}
	var params wire
	if json.Unmarshal(m["params"], &params) != nil || params == nil {
		return errProtocol
	}
	params["wsPreMaskID"] = quoted(id)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(params); err != nil {
		return errProtocol
	}
	m["params"] = bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return nil
}

// Scrub host echoes before caching or routing. Decode escaped text as well,
// but leave opaque fields byte-for-byte intact when no edits are needed.
func (p *privacy) scrub(m wire) error {
	for k, raw := range m {
		if headerField.MatchString(k) || p.containsToken(k) {
			delete(m, k)
			continue
		}
		if k == "id" || k == "method" {
			if p.unsafeIdentity(text(raw)) {
				return errProtocol
			}
			continue
		}
		if !headerMarker.Match(raw) && !bytes.Contains(raw, []byte(`\u`)) && !p.containsToken(string(raw)) {
			continue
		}
		var v any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&v) != nil {
			return errProtocol
		}
		clean, changed := p.clean(v)
		if changed {
			b, err := json.Marshal(clean)
			if err != nil {
				return errProtocol
			}
			m[k] = b
		}
	}
	return nil
}

func (p *privacy) clean(v any) (any, bool) {
	changed := false
	switch x := v.(type) {
	case string:
		clean := embeddedBearer.ReplaceAllString(x, "[redacted]")
		if p.mask != nil {
			clean = p.mask.Replace(clean)
			clean = maskedBearer.ReplaceAllString(clean, "[redacted]")
		}
		return clean, clean != x
	case map[string]any:
		for k, value := range x {
			if headerField.MatchString(k) || p.containsToken(k) {
				delete(x, k)
				changed = true
			} else if clean, ok := p.clean(value); ok {
				x[k] = clean
				changed = true
			}
		}
	case []any:
		for i, value := range x {
			if clean, ok := p.clean(value); ok {
				x[i] = clean
				changed = true
			}
		}
	}
	return v, changed
}
