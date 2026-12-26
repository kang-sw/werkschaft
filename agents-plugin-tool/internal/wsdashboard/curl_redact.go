package wsdashboard

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// curlRedactedSentinel is the shared credential mask, so caller-secret,
// active-secret and token-shape masks are one atomic sentinel.
const curlRedactedSentinel = wsredact.CredentialMask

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
	for _, word := range []string{"signature", "passwd", "pwd", "private", "login"} {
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
		// One value past the cap is enough for newCurlSecretSet to withhold
		// instead of masking; collecting more would only grow the map.
		if s != "" && len(secrets) <= curlSecretMaxValues {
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
	values := make([]string, 0, len(secrets))
	for secret := range secrets {
		values = append(values, secret)
	}
	set := newCurlSecretSet(values...)
	scrub := func(value string) string {
		return strings.ToValidUTF8(RedactCredentials(set.mask(value)), "�")
	}
	return func(text string) string {
		if text == "" {
			return ""
		}
		// The bounded receiver may stop in a caller-secret prefix. Hide a
		// partial final secret before the preview's final UTF-8 truncation,
		// but never re-match inside a sentinel already emitted at the edge.
		if len(text) >= curlInlineCap && !strings.HasSuffix(text, curlRedactedSentinel) {
			if cut := set.partialEdge(text); cut >= 0 {
				text = text[:cut] + curlRedactedSentinel
			}
		}
		return curlScrubJSONText(text, scrub)
	}
}

// curlScrubJSONText runs scrub over text. When text is one JSON document with
// escapes, its decoded keys and strings are scrubbed first, so a secret
// spelled with JSON escapes (\u0061, \/) is caught too.
func curlScrubJSONText(text string, scrub func(string) string) string {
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

// Bounds on one secret set. Values are checked before any form is derived,
// derived forms while they are derived, and scrub work and spans per text.
// Past any bound the set never falls back to a partial mask: it withholds
// each affected text whole (see curlSecretSet).
const (
	// curlSecretMaxValues caps the distinct raw values of one set.
	curlSecretMaxValues = 256
	// curlSecretMaxValueBytes caps one raw value; a stored HTTP auth secret
	// is far smaller (wshttpauth caps it at 16 KiB).
	curlSecretMaxValueBytes = 128 << 10
	// curlSecretMaxValuesBytes caps all raw values together.
	curlSecretMaxValuesBytes = 1 << 20
	// curlSecretMaxForms and curlSecretMaxFormBytes cap the derived forms
	// (and so their int32 KMP tables at four bytes per form byte).
	curlSecretMaxForms     = 2048
	curlSecretMaxFormBytes = 4 << 20
	// curlScrubWorkBudget caps one set's total scan work, counted as forms
	// times scanned bytes, across every mask and contains call; the streaming
	// guard of each scanner has a budget of its own. A typical request (tens
	// of forms) fits a full 140 MiB media document several times over.
	curlScrubWorkBudget = 1 << 33
	// curlScrubMaxSpans caps the occurrences one mask call collects, so a
	// short dense value cannot grow the span list or the output (at most one
	// sentinel per span) without bound.
	curlScrubMaxSpans = 1 << 20
)

// curlSecretSet is one request's managed secret forms. Each form carries a
// KMP failure table built once, so masking, the partial-edge check and the
// streaming file guard stay linear in the scanned bytes plus each form's
// length, whatever the secret sizes or write chunking.
//
// The set is bounded (see curlSecretMaxValues and the related limits). A set
// whose values exceed a bound is over: it derives nothing and, since any text
// could hold an underived form, withholds every non-empty text as one
// sentinel, reports every text as containing a secret, and refuses every
// streamed file. A text whose scan would exceed the remaining work budget or
// collect too many spans is withheld the same way. The set is safe for
// concurrent use.
type curlSecretSet struct {
	forms  []curlSecretForm
	maxLen int
	over   bool
	// budget is the scan work left (forms times bytes).
	budget atomic.Int64
}

type curlSecretForm struct {
	text string
	fail []int32
}

// curlSentinelForm keeps emitted sentinels atomic: a secret overlapping one
// merges into it instead of nesting or exposing the secret's remainder.
var curlSentinelForm = newCurlSecretForm(curlRedactedSentinel)

func newCurlSecretForm(text string) curlSecretForm {
	fail := make([]int32, len(text))
	for i, k := 1, int32(0); i < len(text); i++ {
		for k > 0 && text[i] != text[k] {
			k = fail[k-1]
		}
		if text[i] == text[k] {
			k++
		}
		fail[i] = k
	}
	return curlSecretForm{text: text, fail: fail}
}

// newCurlSecretSet derives every form in which values could surface (see
// curlSecretVariants). Blank values are ignored; an empty set masks nothing.
// Values past the count or byte bounds make the set over before anything is
// derived; derived forms past their bounds do the same.
func newCurlSecretSet(values ...string) *curlSecretSet {
	set := &curlSecretSet{}
	set.budget.Store(curlScrubWorkBudget)
	distinct := make(map[string]bool, len(values))
	total := 0
	for _, value := range values {
		if value == "" || distinct[value] {
			continue
		}
		distinct[value] = true
		total += len(value)
		if len(distinct) > curlSecretMaxValues || len(value) > curlSecretMaxValueBytes || total > curlSecretMaxValuesBytes {
			set.over = true
			return set
		}
	}
	forms, ok := curlSecretVariants(values)
	if !ok {
		set.over = true
		return set
	}
	for _, form := range forms {
		set.forms = append(set.forms, newCurlSecretForm(form))
		if len(form) > set.maxLen {
			set.maxLen = len(form)
		}
	}
	return set
}

// curlSecretVariants returns values plus their derived forms, longest first:
// the token after a Basic/Bearer/Token scheme, a Basic payload's decoded
// user:password and password, the Basic encoding of a user:password value,
// and for each of those the query escape (spaces as + or %20), the path
// escape, and the JSON string escapes (HTML-escaped, unescaped, and \/).
// It reports false, deriving no further, once the forms exceed
// curlSecretMaxForms or curlSecretMaxFormBytes; callers bound the values.
func curlSecretVariants(values []string) ([]string, bool) {
	seen := map[string]bool{}
	var forms []string
	total := 0
	add := func(form string) bool {
		if form != "" && !seen[form] {
			seen[form] = true
			forms = append(forms, form)
			total += len(form)
		}
		return len(forms) <= curlSecretMaxForms && total <= curlSecretMaxFormBytes
	}
	derive := func(value string) bool {
		if !add(value) {
			return false
		}
		query := url.QueryEscape(value)
		if !add(query) || !add(strings.ReplaceAll(query, "+", "%20")) || !add(url.PathEscape(value)) {
			return false
		}
		if encoded, err := json.Marshal(value); err == nil && len(encoded) > 2 {
			inner := string(encoded[1 : len(encoded)-1])
			if !add(inner) || !add(strings.ReplaceAll(inner, "/", `\/`)) {
				return false
			}
		}
		if encoded, err := curlMarshalJSONNoEscape(value); err == nil && len(encoded) > 2 {
			return add(string(encoded[1 : len(encoded)-1]))
		}
		return true
	}
	for _, value := range values {
		if value == "" {
			continue
		}
		raw := []string{value}
		token := value
		if scheme, rest, ok := strings.Cut(value, " "); ok && curlAuthScheme(scheme) {
			token = strings.TrimSpace(rest)
			raw = append(raw, token)
		}
		if decoded, ok := curlBasicPayload(token); ok {
			_, password, _ := strings.Cut(decoded, ":")
			raw = append(raw, decoded, password)
		}
		if strings.Contains(value, ":") && curlPrintable(value) {
			raw = append(raw, base64.StdEncoding.EncodeToString([]byte(value)))
		}
		for _, form := range raw {
			if !derive(form) {
				return nil, false
			}
		}
	}
	sort.Slice(forms, func(i, j int) bool {
		if len(forms[i]) != len(forms[j]) {
			return len(forms[i]) > len(forms[j])
		}
		return forms[i] < forms[j]
	})
	return forms, true
}

func curlAuthScheme(scheme string) bool {
	for _, known := range []string{"basic", "bearer", "token"} {
		if strings.EqualFold(scheme, known) {
			return true
		}
	}
	return false
}

// curlBasicPayload decodes a Basic credential payload: standard base64 of a
// printable user:password.
func curlBasicPayload(token string) (string, bool) {
	if len(token) < 4 {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil || !strings.Contains(string(raw), ":") || !curlPrintable(string(raw)) {
		return "", false
	}
	return string(raw), true
}

func curlPrintable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// empty reports that the set guards nothing. An over set is never empty.
func (s *curlSecretSet) empty() bool { return s == nil || (len(s.forms) == 0 && !s.over) }

// charge takes the work of scanning n bytes for every form from the budget,
// or reports false, taking nothing, when too little is left.
func (s *curlSecretSet) charge(n int) bool {
	cost := int64(len(s.forms)) * int64(n)
	for {
		left := s.budget.Load()
		if cost > left {
			return false
		}
		if s.budget.CompareAndSwap(left, left-cost) {
			return true
		}
	}
}

// contains reports whether text holds any form. An over set, or a text past
// the work budget, conservatively holds one.
func (s *curlSecretSet) contains(text string) bool {
	if s.empty() {
		return false
	}
	if s.over || !s.charge(len(text)) {
		return true
	}
	for i := range s.forms {
		if strings.Contains(text, s.forms[i].text) {
			return true
		}
	}
	return false
}

// mask replaces every occurrence of every form with the sentinel. Overlapping
// occurrences (of one form, of several, or of a form and an emitted sentinel)
// merge into one sentinel, so no secret remainder survives; merely adjacent
// occurrences keep one sentinel each. An over set, a text past the work
// budget, or one with more than curlScrubMaxSpans occurrences is withheld
// whole as one sentinel instead.
func (s *curlSecretSet) mask(text string) string {
	if s.empty() || text == "" {
		return text
	}
	if s.over || !s.charge(len(text)) {
		return curlRedactedSentinel
	}
	var spans [][2]int
	for i := range s.forms {
		var ok bool
		if spans, ok = s.forms[i].appendSpans(spans, text); !ok {
			return curlRedactedSentinel
		}
	}
	if len(spans) == 0 {
		return text
	}
	spans, ok := curlSentinelForm.appendSpans(spans, text)
	if !ok {
		return curlRedactedSentinel
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i][0] != spans[j][0] {
			return spans[i][0] < spans[j][0]
		}
		return spans[i][1] > spans[j][1]
	})
	var out strings.Builder
	out.Grow(len(text))
	last := 0
	start, end := spans[0][0], spans[0][1]
	for _, span := range spans[1:] {
		if span[0] < end {
			if span[1] > end {
				end = span[1]
			}
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(curlRedactedSentinel)
		last = end
		start, end = span[0], span[1]
	}
	out.WriteString(text[last:start])
	out.WriteString(curlRedactedSentinel)
	out.WriteString(text[end:])
	return out.String()
}

// scrub masks text, also inside JSON escapes when text is one JSON document.
func (s *curlSecretSet) scrub(text string) string {
	if s.empty() || text == "" {
		return text
	}
	return curlScrubJSONText(text, s.mask)
}

// partialEdge returns the earliest offset whose suffix of text is a proper
// prefix of a form (a secret cut by a read limit), or -1. For an over set,
// whose forms are unknown, it is 0. Its work is bounded by the form bytes.
func (s *curlSecretSet) partialEdge(text string) int {
	if s.empty() {
		return -1
	}
	if s.over {
		return 0
	}
	best := -1
	for i := range s.forms {
		f := &s.forms[i]
		if len(f.text) <= 1 || f.text == curlRedactedSentinel {
			continue
		}
		start := len(text) - len(f.text) + 1
		if start < 0 {
			start = 0
		}
		// The window is shorter than the form, so the state never completes:
		// it ends as the longest suffix of text that prefixes the form.
		state := 0
		for j := start; j < len(text); j++ {
			state = f.step(state, text[j])
		}
		if state > 0 && (best < 0 || len(text)-state < best) {
			best = len(text) - state
		}
	}
	return best
}

// step advances a KMP match state (matched prefix length) by one byte.
func (f *curlSecretForm) step(state int, b byte) int {
	if state == len(f.text) {
		state = int(f.fail[state-1])
	}
	for state > 0 && f.text[state] != b {
		state = int(f.fail[state-1])
	}
	if f.text[state] == b {
		state++
	}
	return state
}

// appendSpans appends every occurrence of f in text as [start, end) byte
// spans, overlapping occurrences merged. It reports false, stopping early,
// once spans would exceed curlScrubMaxSpans.
func (f *curlSecretForm) appendSpans(spans [][2]int, text string) ([][2]int, bool) {
	from := strings.Index(text, f.text)
	if from < 0 {
		return spans, true
	}
	base := len(spans)
	state := 0
	for i := from; i < len(text); {
		if state == 0 {
			next := strings.IndexByte(text[i:], f.text[0])
			if next < 0 {
				break
			}
			i += next
		}
		state = f.step(state, text[i])
		i++
		if state != len(f.text) {
			continue
		}
		start := i - len(f.text)
		if n := len(spans); n > base && start < spans[n-1][1] {
			spans[n-1][1] = i
		} else {
			if len(spans) >= curlScrubMaxSpans {
				return spans, false
			}
			spans = append(spans, [2]int{start, i})
		}
	}
	return spans, true
}

// scan advances state over p and reports whether f completed in p.
func (f *curlSecretForm) scan(state int, p []byte) (int, bool) {
	for i := 0; i < len(p); {
		if state == 0 {
			next := bytes.IndexByte(p[i:], f.text[0])
			if next < 0 {
				return 0, false
			}
			i += next
		}
		state = f.step(state, p[i])
		i++
		if state == len(f.text) {
			return state, true
		}
	}
	return state, false
}

// curlSecretScanner detects any form across arbitrary write boundaries.
type curlSecretScanner struct {
	set    *curlSecretSet
	state  []int
	budget int64 // scan work left, forms times bytes
}

// scanner returns a streaming detector, or nil when there is nothing to find.
// An over set's scanner refuses every non-empty stream: no unguarded form
// may reach a file.
func (s *curlSecretSet) scanner() *curlSecretScanner {
	if s.empty() {
		return nil
	}
	return &curlSecretScanner{set: s, state: make([]int, len(s.forms)), budget: curlScrubWorkBudget}
}

// feed reports whether p completes any form begun earlier in the stream or
// in p itself. It also reports true, refusing the stream, for an over set or
// once the stream exceeds the scanner's work budget.
func (sc *curlSecretScanner) feed(p []byte) bool {
	if len(p) == 0 {
		return false
	}
	cost := int64(len(sc.set.forms)) * int64(len(p))
	if sc.set.over || cost > sc.budget {
		return true
	}
	sc.budget -= cost
	for i := range sc.set.forms {
		state, found := sc.set.forms[i].scan(sc.state[i], p)
		if found {
			return true
		}
		sc.state[i] = state
	}
	return false
}

// pending is the length of the longest stream suffix that may still begin a
// form; earlier bytes can never be part of one.
func (sc *curlSecretScanner) pending() int {
	longest := 0
	for _, state := range sc.state {
		if state > longest {
			longest = state
		}
	}
	return longest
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
		sensitive := curlSensitiveName(key)
		if strings.EqualFold(key, "Location") || strings.EqualFold(key, "Content-Location") {
			value = curlResponseLocation(value, redact)
		}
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
			if strings.EqualFold(key, "Location") || strings.EqualFold(key, "Content-Location") {
				// A link is kept verbatim or hidden whole, never half-masked.
				outVal = curlResponseLocation(outVal, scrub)
			} else {
				outVal = scrub(outVal)
			}
		}
		if existing, exists := out[outKey]; exists && existing != outVal {
			out[outKey] = curlRedactedSentinel
			continue
		}
		out[outKey] = outVal
	}
	return out
}

// Keep usable polling/redirect links verbatim, but hide the entire link when
// validation or secret checks fail. Relative links inherit the HTTP(S) scheme
// of the request; the fixed base validates their authority without network I/O.
func curlResponseLocation(value string, redact func(string) string) string {
	u, err := url.Parse(value)
	base := &url.URL{Scheme: "https", Host: "location.invalid", Path: "/"}
	if err != nil || curlValidateURL(base.ResolveReference(u)) != nil {
		return curlRedactedSentinel
	}
	// Parse validates path escapes but not all query escapes.
	if _, err := url.PathUnescape(value); err != nil {
		return curlRedactedSentinel
	}
	for _, r := range value {
		if unicode.IsSpace(r) {
			return curlRedactedSentinel
		}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || !curlLocationTextSafe(value, redact, false) {
		return curlRedactedSentinel
	}
	for key, values := range query {
		if !curlLocationTextSafe(key, redact, true) {
			return curlRedactedSentinel
		}
		for _, value := range values {
			// ParseQuery distinguishes literal %2B from a space encoded as +.
			if !curlLocationTextSafe(value, redact, false) {
				return curlRedactedSentinel
			}
		}
	}
	return value
}

func curlLocationTextSafe(value string, redact func(string) string, queryName bool) bool {
	for depth := 0; depth < 8; depth++ {
		if !utf8.ValidString(value) || strings.Contains(value, "\\") ||
			(queryName && curlSensitiveQueryName(value)) ||
			(redact != nil && redact(value) != value) {
			return false
		}
		for _, r := range value {
			if unicode.IsControl(r) {
				return false
			}
		}
		// Decode alternate spellings and nested encodings without letting a
		// decoded literal percent hide a later encoded secret in the same text.
		// The original URL's escapes have already been validated above.
		var next strings.Builder
		for i := 0; i < len(value); i++ {
			if value[i] == '%' && i+2 < len(value) {
				b, err := strconv.ParseUint(value[i+1:i+3], 16, 8)
				if err == nil {
					next.WriteByte(byte(b))
					i += 2
					continue
				}
			}
			next.WriteByte(value[i])
		}
		decoded := next.String()
		if decoded == value {
			return true
		}
		value = decoded
	}
	return false
}
