package wsdashboard

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const curlRedactedSentinel = "[REDACTED]"

func curlSensitiveName(key string) bool {
	key = strings.ToLower(key)
	for _, word := range []string{"authorization", "cookie", "token", "secret", "key", "password", "credential"} {
		if strings.Contains(key, word) {
			return true
		}
	}
	return false
}

func curlSensitiveQueryName(key string) bool {
	if curlSensitiveName(key) {
		return true
	}
	lower := strings.ToLower(key)
	for _, word := range []string{"signature", "passwd", "pwd"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	switch lower {
	case "login", "sig", "jwt", "bearer", "pass":
		return true
	}
	return false
}

func curlRedactor(req CurlRequest, active string, additional ...string) func(string) string {
	secrets := map[string]bool{}
	add := func(s string) {
		if s != "" {
			secrets[s] = true
		}
	}
	add(active)
	for _, value := range additional {
		add(value)
	}
	for key, value := range req.Headers {
		if curlSensitiveName(key) {
			add(value)
			if strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Proxy-Authorization") {
				if _, token, ok := strings.Cut(value, " "); ok {
					add(token)
					if raw, err := base64.StdEncoding.DecodeString(token); err == nil {
						add(string(raw))
						if _, password, ok := strings.Cut(string(raw), ":"); ok {
							add(password)
						}
					}
				}
			}
			if strings.Contains(strings.ToLower(key), "cookie") {
				for _, part := range strings.Split(value, ";") {
					if _, v, ok := strings.Cut(part, "="); ok {
						add(strings.TrimSpace(v))
					}
				}
			}
		}
	}
	for _, raw := range []string{req.URL, req.Path} {
		if u, err := url.Parse(raw); err == nil {
			for key, values := range u.Query() {
				if !curlSensitiveQueryName(key) {
					continue
				}
				for _, value := range values {
					add(value)
				}
			}
		}
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for key, value := range v {
				if curlSensitiveName(key) {
					if text, ok := value.(string); ok {
						add(text)
					}
				}
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	body := req.Body
	if text, ok := body.(string); ok {
		var v any
		if json.Unmarshal([]byte(text), &v) == nil {
			body = v
		}
	}
	walk(body)
	variants := map[string]bool{}
	for secret := range secrets {
		variants[secret] = true
		variants[url.QueryEscape(secret)] = true
		variants[url.PathEscape(secret)] = true
		encoded, _ := json.Marshal(secret)
		if len(encoded) > 2 {
			variants[string(encoded[1:len(encoded)-1])] = true
		}
	}
	// Preserve already-emitted sentinels atomically so repeated scans or
	// secrets overlapping "[REDACTED]" cannot amplify into nested markers.
	variants[curlRedactedSentinel] = true
	keys := make([]string, 0, len(variants))
	for value := range variants {
		if value != "" {
			keys = append(keys, value)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		if keys[i] == curlRedactedSentinel {
			return true
		}
		if keys[j] == curlRedactedSentinel {
			return false
		}
		return keys[i] < keys[j]
	})
	pairs := make([]string, 0, len(keys)*2)
	for _, value := range keys {
		pairs = append(pairs, value, curlRedactedSentinel)
	}
	replace := strings.NewReplacer(pairs...)
	return func(text string) string {
		if text == "" {
			return ""
		}
		// The bounded receiver may stop in a caller-secret prefix. Hide a
		// partial final secret before the preview's final UTF-8 truncation.
		if len(text) >= curlInlineCap {
			text = curlRedactPartialEdge(text, keys)
		}
		scrub := func(value string) string {
			return strings.ToValidUTF8(RedactCredentials(replace.Replace(value)), "\uFFFD")
		}
		if strings.Contains(text, "\\") {
			var root any
			decoder := json.NewDecoder(strings.NewReader(text))
			decoder.UseNumber()
			if decoder.Decode(&root) == nil && decoder.Decode(new(any)) == io.EOF {
				changed := false
				root = curlScrubJSON(root, func(value string) string {
					clean := scrub(value)
					if clean != value {
						changed = true
					}
					return clean
				})
				if changed {
					if raw, err := curlMarshalJSONNoEscape(root); err == nil {
						text = string(raw)
					}
				}
			}
		}
		return scrub(text)
	}
}

func curlRedactPartialEdge(text string, keys []string) string {
	// Never re-match inside a sentinel already emitted at the trailing edge.
	if strings.HasSuffix(text, curlRedactedSentinel) {
		return text
	}
	limit := len(text)
	best := -1
	for _, key := range keys {
		if key == curlRedactedSentinel || len(key) <= 1 {
			continue
		}
		start := limit - len(key) + 1
		if start < 0 {
			start = 0
		}
		for i := start; i < limit; i++ {
			if strings.HasPrefix(key, text[i:]) {
				if best < 0 || i < best {
					best = i
				}
				break
			}
		}
	}
	if best >= 0 {
		return text[:best] + curlRedactedSentinel
	}
	return text
}

func curlMarshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

func curlResponseHeaders(header http.Header, redact func(string) string) map[string]string {
	out := make(map[string]string, len(header))
	keys := make([]string, 0, len(header))
	for key := range header {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := strings.Join(header[key], ", ")
		sensitive := curlSensitiveName(key) || strings.EqualFold(key, "Location") || strings.EqualFold(key, "Content-Location")
		if sensitive {
			value = curlRedactedSentinel
		}
		outKey := key
		if redact != nil {
			outKey = redact(key)
			if !sensitive {
				value = redact(value)
			}
		}
		if existing, exists := out[outKey]; exists && existing != value {
			out[outKey] = curlRedactedSentinel
			continue
		}
		out[outKey] = value
	}
	return out
}

func curlRedactHeaders(headers map[string]string, scrub func(string) string) map[string]string {
	if len(headers) == 0 {
		return map[string]string{}
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(headers))
	for _, key := range keys {
		outKey := scrub(key)
		outVal := headers[key]
		if outVal != curlRedactedSentinel {
			outVal = scrub(outVal)
		}
		if existing, exists := out[outKey]; exists && existing != outVal {
			out[outKey] = curlRedactedSentinel
			continue
		}
		out[outKey] = outVal
	}
	return out
}
