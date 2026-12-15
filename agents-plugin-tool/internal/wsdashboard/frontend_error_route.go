package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	frontendErrorRoute          = "/api/frontend-errors"
	frontendErrorMaxBytes       = 64 << 10
	frontendErrorMaxBreadcrumbs = 32
)

func (d *Daemon) handleFrontendError(w http.ResponseWriter, r *http.Request) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !own || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if r.ContentLength > frontendErrorMaxBytes {
		http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
		return
	}
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	at, ok := d.frontendErrors.admit()
	if !ok {
		http.Error(w, "too many frontend reports", http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, frontendErrorMaxBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "report unreadable", http.StatusBadRequest)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var report frontendErrorRecord
	if !utf8.Valid(body) || !report.read(dec, false) || len(bytes.Trim(body[dec.InputOffset():], " \t\r\n")) != 0 {
		http.Error(w, "invalid frontend report", http.StatusBadRequest)
		return
	}
	if err := d.frontendErrors.append(d.dir, at, report); err != nil {
		if errors.Is(err, os.ErrClosed) {
			http.Error(w, "dashboard shutting down", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "could not save frontend report", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type frontendErrorRecord struct {
	Kind        string                `json:"kind"`
	Message     string                `json:"message"`
	Source      string                `json:"source,omitempty"`
	Session     string                `json:"session,omitempty"`
	Tab         string                `json:"tab,omitempty"`
	Stack       string                `json:"stack,omitempty"`
	Breadcrumbs []frontendErrorRecord `json:"breadcrumbs,omitempty"`
	Seq         int64                 `json:"seq,omitempty"`
	T           int64                 `json:"t,omitempty"`
}

func frontendErrorKind(kind string, breadcrumb bool) bool {
	switch kind {
	case "error", "unhandledrejection", "csp", "webgl", "canvas", "boot", "intervention", "unclean-exit", "resource-error":
		return true
	case "console.error", "console.warn", "lifecycle":
		return breadcrumb
	}
	return false
}

// Decode tokens directly. Struct unmarshalling would fold key case, merge
// duplicates and accept null for scalar fields. Never decode arbitrary trees.
func (e *frontendErrorRecord) read(dec *json.Decoder, breadcrumb bool) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return false
		}
		seen[name] = true
		value, err := dec.Token()
		if err != nil {
			return false
		}
		switch name {
		case "breadcrumbs":
			if breadcrumb || value != json.Delim('[') {
				return false
			}
			var previous int64
			for dec.More() {
				var entry frontendErrorRecord
				if len(e.Breadcrumbs) >= frontendErrorMaxBreadcrumbs || !entry.read(dec, true) || entry.Seq <= previous {
					return false
				}
				previous = entry.Seq
				e.Breadcrumbs = append(e.Breadcrumbs, entry)
			}
			if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
				return false
			}
		case "seq", "t":
			number, ok := value.(json.Number)
			if !breadcrumb || !ok {
				return false
			}
			n, err := number.Int64()
			if err != nil || n <= 0 || n > 1<<53-1 {
				return false
			}
			if name == "seq" {
				e.Seq = n
			} else if n <= 8_640_000_000_000_000 {
				e.T = n
			} else {
				return false
			}
		default:
			s, ok := value.(string)
			if !ok || !e.readText(name, s, breadcrumb) {
				return false
			}
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false
	}
	return seen["kind"] && seen["message"] && (!breadcrumb || seen["seq"] && seen["t"])
}

func (e *frontendErrorRecord) readText(name, s string, breadcrumb bool) bool {
	var dst *string
	var limit int
	switch name {
	case "kind":
		e.Kind = s
		return frontendErrorKind(s, breadcrumb)
	case "message":
		if !breadcrumb && strings.TrimSpace(s) == "" {
			return false
		}
		dst, limit = &e.Message, 2048
	case "source":
		dst, limit = &e.Source, 512
	case "session":
		dst, limit = &e.Session, 128
	case "tab":
		dst, limit = &e.Tab, 128
	case "stack":
		if breadcrumb {
			return false
		}
		dst, limit = &e.Stack, 4096
	default:
		return false
	}
	if len(s) > limit {
		return false
	}
	*dst = scrubFrontendText(s)
	if len(*dst) > limit {
		*dst = "[redacted]"
	}
	return true
}

var (
	// Cover the manual dump's key families in text, quoted JSON and HTML.
	// Mask the field as a unit for headers or assignments: a quoted,
	// escaped, nested or multi-part credential can span several words.
	frontendSecret      = regexp.MustCompile(`(?i)(?:ws_dashboard_(?:localhost|screenshot_render)|token|secret|passw|pwd|auth|cookie|bearer|credential|signature|ticket|session[-_. ]?(?:key|link)|(?:api|access|private)[-_. ]?key|code_challenge|(?:user|device)_?code|verifier)[\w.:-]*\\*["']?\s*[:=]`)
	frontendShortSecret = regexp.MustCompile(`(?i)(?:\b(?:session|login|code|key|link|sig|state|otp|private)\b|(?:^|[-_. ])(?:state|otp|private)(?:[-_. ][\w.-]*)?)(?:\\*["']\s*[:=]|\s*=)`)
	frontendCredentials = regexp.MustCompile(`(?i)\b(?:bearer|basic|digest)\s+\S|//[^\s/]*@|[^\s:@/]+:[^\s@/]+@|<(?:input|script|style)\b`)
	frontendURL         = regexp.MustCompile(`(?i)(?:data|blob):[^\s"'<>]+|[?#][^\s<>]+`)
	frontendJWT         = regexp.MustCompile(`\beyJ[\w-]+\.[\w-]+\.[\w-]*`)
	frontendHex         = regexp.MustCompile(`(?i)[0-9a-f]{32,}`)
)

func scrubFrontendText(s string) string {
	if s == "" {
		return s
	}
	if frontendSecret.MatchString(s) || frontendShortSecret.MatchString(s) || frontendCredentials.MatchString(s) {
		return "[redacted]"
	}
	s = frontendURL.ReplaceAllString(s, "[url]")
	s = frontendJWT.ReplaceAllString(s, "[jwt]")
	s = frontendHex.ReplaceAllString(s, "[hex]")
	return RedactCredentials(s)
}
