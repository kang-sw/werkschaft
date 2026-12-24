package wsdashboard

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

func curlSensitiveName(key string) bool {
	key = strings.ToLower(key)
	for _, word := range []string{"authorization", "cookie", "token", "secret", "key", "password", "credential"} {
		if strings.Contains(key, word) {
			return true
		}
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
			for _, values := range u.Query() {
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
	keys := make([]string, 0, len(variants))
	for value := range variants {
		if value != "" {
			keys = append(keys, value)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pairs := make([]string, 0, len(keys)*2)
	for _, value := range keys {
		pairs = append(pairs, value, "[REDACTED]")
	}
	replace := strings.NewReplacer(pairs...)
	return func(text string) string {
		// The bounded receiver may stop in a caller-secret prefix. Hide a
		// partial final secret before the preview's final UTF-8 truncation.
		if len(text) >= curlInlineCap {
			for _, key := range keys {
				start := len(text) - len(key) + 1
				if start < 0 {
					start = 0
				}
				for i := start; i < len(text); i++ {
					if strings.HasPrefix(key, text[i:]) {
						text = text[:i] + "[REDACTED]"
						break
					}
				}
			}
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
					if raw, err := json.Marshal(root); err == nil {
						text = string(raw)
					}
				}
			}
		}
		return scrub(text)
	}
}

func curlResponseHeaders(header http.Header, redact func(string) string) map[string]string {
	out := make(map[string]string, len(header))
	for key, values := range header {
		value := strings.Join(values, ", ")
		if curlSensitiveName(key) || strings.EqualFold(key, "Location") || strings.EqualFold(key, "Content-Location") {
			value = "[REDACTED]"
		}
		out[redact(key)] = redact(value)
	}
	return out
}
