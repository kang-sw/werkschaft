// latency_log_middleware.go times authenticated short dashboard HTTP requests
// for the daemon-global slow request ring (latency_log.go). accessGuard calls
// serveTimed only on its authenticated branches, so every accessExempt route
// is served untimed at zero cost.
package wsdashboard

import (
	"bufio"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// latencyWriter is the pooled status-capturing ResponseWriter. It forwards
// the optional interfaces (Flusher, Hijacker, ReaderFrom, StringWriter,
// Unwrap for http.ResponseController) so a streaming or upgrading handler
// the classifier did not bypass keeps working.
type latencyWriter struct {
	http.ResponseWriter
	status   int  // first final (>= 200) status written, 0 before any
	hijacked bool // a Hijack succeeded; never pooled again
	// reads is the audit read collector a handler handed over for this
	// request. It never survives into the writer's next request.
	reads *wsauditstore.ReadCollector
}

var latencyWriterPool = sync.Pool{New: func() any { return new(latencyWriter) }}

func (w *latencyWriter) WriteHeader(code int) {
	if w.status == 0 && code >= http.StatusOK {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *latencyWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// WriteString keeps io.WriteString on the underlying writer's copy-free path.
func (w *latencyWriter) WriteString(s string) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if sw, ok := w.ResponseWriter.(io.StringWriter); ok {
		return sw.WriteString(s)
	}
	return w.ResponseWriter.Write([]byte(s))
}

// latencyWriterOnly hides every method but Write so io.Copy cannot find a
// ReaderFrom on it and recurse.
type latencyWriterOnly struct{ io.Writer }

// ReadFrom keeps http.ServeContent's sendfile path when the underlying writer
// has one.
func (w *latencyWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(latencyWriterOnly{w.ResponseWriter}, src)
}

func (w *latencyWriter) Flush() { _ = w.FlushError() }

// FlushError is what http.ResponseController.Flush prefers, so a flush
// failure reaches a controller-based caller.
func (w *latencyWriter) FlushError() error {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack answers http.ErrNotSupported (wrapped) when the underlying writer
// cannot hijack.
func (w *latencyWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.hijacked = true
	}
	return conn, rw, err
}

func (w *latencyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withReadCollector returns r counting audit reads into the slow request ring.
// The collector is handed to the latencyWriter in w's chain because serveTimed
// holds only the outer request. An untimed request is returned unchanged.
func withReadCollector(w http.ResponseWriter, r *http.Request) *http.Request {
	tw, ok := findWriter[*latencyWriter](w)
	if !ok {
		return r
	}
	tw.reads = new(wsauditstore.ReadCollector)
	return r.WithContext(wsauditstore.WithReadCollector(r.Context(), tw.reads))
}

// findWriter returns the outermost T in w's Unwrap chain.
func findWriter[T http.ResponseWriter](w http.ResponseWriter) (T, bool) {
	for w != nil {
		if t, ok := w.(T); ok {
			return t, true
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		w = u.Unwrap()
	}
	var none T
	return none, false
}

// serveTimed serves an authenticated request through next, timing it when
// latencyEligible admits it. A request under the threshold costs a pool
// round trip and two clock reads: no allocation, no ring lock, no session
// lookup, no file I/O.
func (d *Daemon) serveTimed(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if _, canFlush := w.(http.Flusher); !canFlush || !latencyEligible(r) {
		next.ServeHTTP(w, r)
		return
	}
	ring := &d.latencyLog
	tw := latencyWriterPool.Get().(*latencyWriter)
	tw.ResponseWriter, tw.status, tw.hijacked, tw.reads = w, 0, false, nil
	start := ring.clock()
	next.ServeHTTP(tw, r)
	end := ring.clock()
	status, hijacked, reads := tw.status, tw.hijacked, tw.reads
	tw.reads = nil
	if !hijacked {
		tw.ResponseWriter = nil
		latencyWriterPool.Put(tw)
	}
	elapsed := end.Sub(start)
	if elapsed < serverLatencyThreshold || hijacked || eventStreamType(w.Header().Get("Content-Type")) {
		return
	}
	if status == 0 {
		status = http.StatusOK // net/http answers 200 when the handler wrote nothing
	}
	entry := serverLatencyEntry{
		Route:        latencyRoute(r),
		Method:       latencyMethod(r.Method),
		Status:       status,
		DurationMS:   elapsed.Milliseconds(),
		CompletedAt:  end.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		CompletedMS:  end.UnixMilli(),
		SessionLabel: d.latencySessionLabel(r.URL.Path),
		Phases:       serverTimingPhases(w.Header().Values("Server-Timing")),
	}
	if reads != nil {
		s := reads.Snapshot()
		entry.QueueWaitMS = s.QueueWait.Milliseconds()
		entry.Attempts = s.Attempts
		entry.SegmentsVisited = s.SegmentsVisited
		entry.ArchivesOpened = s.ArchivesOpened
		entry.BytesInflated = s.BytesInflated
	}
	ring.record(entry)
}

// Bounds of one entry's phase map; a declared Server-Timing list fits.
const (
	latencyPhaseMax     = 32
	latencyPhaseNameMax = 32
)

// serverTimingPhases reads metric names and durations (milliseconds) out of
// Server-Timing field values. Descriptions and every other parameter are
// dropped, as are metrics without a valid name and a finite non-negative
// duration. It returns nil when nothing qualifies.
func serverTimingPhases(values []string) map[string]float64 {
	var out map[string]float64
	for _, value := range values {
		for _, metric := range splitUnquoted(value, ',') {
			params := splitUnquoted(metric, ';')
			name := strings.Trim(params[0], " \t")
			if !timingToken(name) || len(name) > latencyPhaseNameMax {
				continue
			}
			if _, seen := out[name]; seen || len(out) >= latencyPhaseMax {
				continue
			}
			for _, param := range params[1:] {
				key, raw, ok := strings.Cut(param, "=")
				if !ok || !strings.EqualFold(strings.Trim(key, " \t"), "dur") {
					continue
				}
				dur, err := strconv.ParseFloat(strings.Trim(raw, " \t\""), 64)
				if err == nil && dur >= 0 && !math.IsInf(dur, 1) {
					if out == nil {
						out = map[string]float64{}
					}
					out[name] = dur
				}
				break // the first dur parameter decides
			}
		}
	}
	return out
}

// splitUnquoted splits s at each sep outside a quoted string, honoring
// backslash escapes inside one.
func splitUnquoted(s string, sep byte) []string {
	var parts []string
	start, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case c == sep && !quoted:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// timingToken reports whether s is a non-empty HTTP token.
func timingToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return s != ""
}

func eventStreamType(ctype string) bool {
	const sse = "text/event-stream"
	return len(ctype) >= len(sse) && strings.EqualFold(ctype[:len(sse)], sse)
}

// latencyEligible is the allocation-free classifier run before wrapping:
// short browser dashboard routes only. Machine bearer calls, upgrades,
// EventSource streams, non-dashboard/internal surfaces, extension ingress,
// the latency route itself, and known streaming routes are bypassed.
func latencyEligible(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" || eventStreamType(r.Header.Get("Accept")) {
		return false
	}
	if a := r.Header.Get("Authorization"); len(a) >= 6 && strings.EqualFold(a[:6], "bearer") {
		return false
	}
	p := r.URL.Path
	switch p {
	case ServerLatencyLogPath, "/events", railEventsRoute, ProxyPath, ProxyHTTPPath,
		"/holders", SupportRoutePrefix, AgentRoutePrefix,
		sceneryPacksRoute + "/events",
		companionStudioRoute + "/events",
		"/api/ext/chat/events",
		remoteChatPrefix + "local/ws":
		return false
	}
	if strings.HasPrefix(p, "/holders/") || strings.HasPrefix(p, SupportRoutePrefix+"/") ||
		strings.HasPrefix(p, AgentRoutePrefix+"/") || strings.HasPrefix(p, pprofPrefix) ||
		strings.HasPrefix(p, "/internal/") || strings.HasPrefix(p, "/meta/") || isExtensionIngressPath(p) {
		return false
	}
	if strings.HasPrefix(p, accountPrefix) && (strings.HasSuffix(p, "/events") || strings.HasSuffix(p, "/ws")) {
		return false
	}
	if rest, ok := strings.CutPrefix(p, "/s/"); ok {
		if _, sub, ok := strings.Cut(rest, "/"); ok {
			switch {
			case sub == "events", sub == "fs/watch",
				sub == "terminals", strings.HasPrefix(sub, "terminals/"),
				sub == "web", strings.HasPrefix(sub, "web/"):
				return false
			}
		}
	}
	return true
}

func latencyMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return m
	}
	return "OTHER"
}

// latencySessionLabel reads only the in-memory label cache (never label.json),
// so the slow path performs no file I/O. Empty when unresolved.
func (d *Daemon) latencySessionLabel(path string) string {
	rest, ok := strings.CutPrefix(path, "/s/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	if !ValidReplyID(id) {
		return ""
	}
	d.labelMu.RLock()
	label := d.labels[id]
	d.labelMu.RUnlock()
	return label
}

// latencyRoute builds the privacy-safe route label from the ServeMux pattern
// that matched r (ServeMux sets r.Pattern on this same request). An exact
// pattern is a registered constant; a prefix pattern maps through a fixed
// allowlist of templates, collapsing anything else to "<pattern>*". It never
// returns a raw path segment, query string, or other request data.
func latencyRoute(r *http.Request) string {
	pattern := r.Pattern
	if i := strings.IndexByte(pattern, ' '); i >= 0 { // "METHOD [host]/path"
		pattern = strings.TrimLeft(pattern[i+1:], " \t")
	}
	if pattern != "" && pattern[0] != '/' { // "host/path"
		i := strings.IndexByte(pattern, '/')
		if i < 0 {
			return "(unmatched)"
		}
		pattern = pattern[i:]
	}
	if pattern == "" {
		return "(unmatched)"
	}
	if !strings.HasSuffix(pattern, "/") {
		return pattern
	}
	p := r.URL.Path
	switch pattern {
	case "/":
		if p == "/" {
			return "/"
		}
		return "/*"
	case "/s/":
		route := latencySessionRoute(strings.TrimPrefix(p, "/s/"))
		// The call join is timed apart from paging. Only the parameter's
		// presence is read.
		if route == latencyAuditEventsRoute && r.URL.Query().Has("call") {
			return latencyAuditCallRoute
		}
		return route
	case "/w/":
		rest := strings.TrimPrefix(p, "/w/")
		if rest == "" {
			return "/w/*"
		}
		if strings.Contains(rest, "/") {
			return "/w/{worktree}/*"
		}
		return "/w/{worktree}"
	case "/api/alerts/":
		id, action, ok := strings.Cut(strings.TrimPrefix(p, "/api/alerts/"), "/")
		if ok && id != "" {
			switch action {
			case "dismiss":
				return "/api/alerts/{id}/dismiss"
			case "run":
				return "/api/alerts/{id}/run"
			}
		}
		return "/api/alerts/*"
	case "/api/insights/jobs/", "/api/insights/reports/":
		rest := strings.TrimPrefix(p, pattern)
		if rest == "" {
			return pattern + "*"
		}
		if strings.Contains(rest, "/") {
			return pattern + "{id}/*"
		}
		return pattern + "{id}"
	}
	return pattern + "*"
}

// latencySessionSubs are the /s/<reply-id>/<sub> literals page_routes.go
// dispatches exactly.
var latencySessionSubs = map[string]bool{
	"fragment": true, "files": true, "file": true, "history": true, "topic": true,
	"notes": true, "usage": true, "image": true, "entry": true, "closed": true,
	"events": true, "board/topics": true, "board/overview-agents": true,
	"board/ref": true, "board/audit": true, "board/mockup": true, "board/holds": true,
	"board/hold": true, "board/close": true, "board/mermaid-error": true, "board/render-error": true,
	"board-export": true, "board.zip": true, "git": true, "git/status": true,
	"git/log": true, "git/worktree/diff": true, "label": true, "hiring": true,
	"worktrees": true, "worktrees/cleanup": true, "manuals": true,
	"review-ledger": true, "tickets/idea": true, "tickets/graph": true, "open": true,
	"message": true, "cancel": true, "steer": true, "steer-all": true,
	"interrupt": true, "whiteboard-only": true, "bootstrap-prompt": true,
	"bootstrap-prompt/dismiss": true, "composer-exec": true, "user-commands": true,
	"cron": true, "alarms": true, "mini-chat": true, "terminals": true, "web": true,
}

// latencySessionFamilies are /s/<reply-id>/<family>/... prefixes whose tail
// is collapsed to "*".
var latencySessionFamilies = map[string]bool{
	"audit": true, "attachment": true, "exec": true, "composer-exec": true,
	"user-commands": true, "cron": true, "alarms": true, "terminals": true,
	"web": true, "mini-chat": true, "board": true, "tickets": true,
	"worktrees": true, "bootstrap-prompt": true, "git": true,
}

// latencyFSOps are the file browser operations handleSessionRoutes and
// handleFSRoutes dispatch exactly.
var latencyFSOps = map[string]bool{
	"stat": true, "act": true, "clipboard-copy": true, "drag-prepare": true,
	"drag-redeem": true, "save": true, "preview-markdown": true, "copy": true,
	"move": true, "mkdir": true, "upload": true, "outside": true, "roots": true,
	"worktrees": true, "list": true, "git-marks": true, "source": true,
	"watch": true, "preview": true, "raw": true, "download": true, "find": true,
	"search": true,
}

// latencyFSCapabilityFamilies carry capability tokens in their tail, which
// is always collapsed.
var latencyFSCapabilityFamilies = map[string]bool{
	"cap": true, "view": true, "ocap": true, "oview": true, "mock": true,
}

var latencyMiniChatOps = map[string]bool{
	"ensure": true, "send": true, "stop": true, "reset": true, "harness": true,
	"history": true, "digest": true,
}

const (
	latencyAuditEventsRoute = "/s/{session}/audit/events"
	latencyAuditCallRoute   = "/s/{session}/audit/events?call"
)

// latencySessionRoute maps rest (the path after "/s/") to a template. Every
// returned suffix is either a constant or a raw string proven equal to an
// allowlist key.
func latencySessionRoute(rest string) string {
	id, sub, slash := strings.Cut(rest, "/")
	if !slash {
		if ValidReplyID(id) {
			return "/s/{session}"
		}
		return "/s/{asset}"
	}
	if latencySessionSubs[sub] {
		return "/s/{session}/" + sub
	}
	if op, ok := strings.CutPrefix(sub, "fs/"); ok {
		if latencyFSOps[op] {
			return "/s/{session}/fs/" + op
		}
		if fam, _, ok := strings.Cut(op, "/"); ok && latencyFSCapabilityFamilies[fam] {
			return "/s/{session}/fs/" + fam + "/*"
		}
		return "/s/{session}/fs/*"
	}
	if action, ok := strings.CutPrefix(sub, "git/"); ok {
		if gitActions[action] {
			return "/s/{session}/git/" + action
		}
		if strings.HasPrefix(action, "commit/") {
			if strings.HasSuffix(action, "/diff") {
				return "/s/{session}/git/commit/{commit}/diff"
			}
			return "/s/{session}/git/commit/{commit}"
		}
		return "/s/{session}/git/*"
	}
	if fam, tail, ok := strings.Cut(sub, "/"); ok && latencySessionFamilies[fam] {
		if fam == "mini-chat" && latencyMiniChatOps[tail] {
			return "/s/{session}/mini-chat/" + tail
		}
		if fam == "audit" {
			switch id, ok := strings.CutPrefix(tail, "event/"); {
			case tail == "events":
				return latencyAuditEventsRoute
			case tail == "search":
				return "/s/{session}/audit/search"
			case ok && id != "": // handleAudit takes the whole remainder as one ID
				return "/s/{session}/audit/event/{id}"
			}
		}
		return "/s/{session}/" + fam + "/*"
	}
	return "/s/{session}/*"
}
