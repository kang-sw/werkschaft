package wsdashboard

import (
	"net/http"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const (
	ephemeralCallsRoute  = "/api/ephemeral/calls"
	ephemeralCallsEvent  = "ephemeral-calls"
	ephemeralAuditModule = "ephemeral-audit.mjs"
)

var ephemeralAuditOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, ephemeralAuditModule)
	return hashFrontendModule("ephemeral-audit", body, err)
})

func ephemeralAuditAsset() (string, []byte) {
	name, data, _ := ephemeralAuditAssetFor(wsdevassets.Current())
	return name, data
}
func ephemeralAuditAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, ephemeralAuditModule)
		return liveFrontendModule("ephemeral-audit", body, err)
	}
	name, data := ephemeralAuditOnce()
	return name, data, nil
}

// EphemeralCallFlags summarizes redaction, truncation, and rejection
// status across a call's fields.
type EphemeralCallFlags struct {
	Redacted  bool `json:"redacted"`
	Truncated bool `json:"truncated"`
	Rejected  bool `json:"rejected"`
}

// EphemeralCallUsage holds aggregate counters and an optional output
// breakdown. A reported zero in the breakdown differs from an unknown count.
type EphemeralCallUsage struct {
	Input               int64  `json:"input,omitempty"`
	Output              int64  `json:"output,omitempty"`
	CacheRead           int64  `json:"cache_read,omitempty"`
	CacheWrite          int64  `json:"cache_write,omitempty"`
	ThoughtTokens       *int64 `json:"thought_tokens,omitempty"`
	VisibleOutputTokens *int64 `json:"visible_output_tokens,omitempty"`
}

// EphemeralCallBody is one redacted and capped text body field.
type EphemeralCallBody struct {
	Text          string `json:"text"`
	OriginalBytes int    `json:"original_bytes"`
	Truncated     bool   `json:"truncated"`
	Redactions    int    `json:"redactions"`
}

// EphemeralFoldDiagnostics describes one attempted projection. FixedBytes
// includes repair space even on the first attempt. No prompt text is retained.
type EphemeralFoldDiagnostics struct {
	ObservedWindow  int    `json:"observed_window"`
	EffectiveWindow int    `json:"effective_window"`
	Source          string `json:"source"`
	FixedBytes      int    `json:"fixed_bytes"`
	DeltaBytes      int    `json:"delta_bytes"`
	DeltaBudget     int    `json:"delta_budget"`
	Pass            int    `json:"pass"`
	Attempt         int    `json:"attempt"`
	Validation      string `json:"validation,omitempty"`
}

// EphemeralCallSummary is one row returned by GET /api/ephemeral/calls.
type EphemeralCallSummary struct {
	ID        string                    `json:"id"`
	Seq       uint64                    `json:"seq"`
	Status    string                    `json:"status"`
	Role      string                    `json:"role"`
	Tier      string                    `json:"tier"`
	Session   string                    `json:"session"`
	Harness   string                    `json:"harness"`
	Model     string                    `json:"model"`
	Effort    string                    `json:"effort"`
	Mode      string                    `json:"mode"`
	CreatedAt int64                     `json:"created_at"`
	StartedAt *int64                    `json:"started_at"`
	EndedAt   *int64                    `json:"ended_at"`
	Usage     *EphemeralCallUsage       `json:"usage"`
	Fold      *EphemeralFoldDiagnostics `json:"fold,omitempty"`
	ErrorCode *string                   `json:"error_code"`
	Flags     EphemeralCallFlags        `json:"flags"`
}

// RouterPreExecuteSummary follows the call list's session filter. Counts
// are global and recent skips are newest first, limited to that session.
type RouterPreExecuteSummary struct {
	Counts map[string]uint64 `json:"counts"`
	Recent []RouterSkip      `json:"recent"`
}

// RouterSkip contains only a timestamp in milliseconds, a reply ID and
// fixed diagnostic codes. Message contents and backend errors stay private.
type RouterSkip struct {
	At        int64  `json:"at"`
	Session   string `json:"session"`
	Stage     string `json:"stage"`
	Reason    string `json:"reason"`
	SubReason string `json:"sub_reason,omitempty"`
}

// EphemeralCallList is the JSON payload of GET /api/ephemeral/calls.
type EphemeralCallList struct {
	Rev              uint64                   `json:"rev"`
	Capacity         int                      `json:"capacity"`
	OnCount          int                      `json:"on_count"`
	ErrCount         int                      `json:"err_count"`
	TotalRecorded    uint64                   `json:"total_recorded"`
	EvictedCount     uint64                   `json:"evicted_count"`
	Calls            []EphemeralCallSummary   `json:"calls"`
	RouterPreExecute *RouterPreExecuteSummary `json:"router_pre_execute,omitempty"`
}

// RouterVerdict describes a successful classification before admission.
// Route is the effective target after applying both possible Lead overrides.
type RouterVerdict struct {
	Route          string   `json:"route"`
	Confidence     string   `json:"confidence"`
	Mixed          bool     `json:"mixed"`
	OverrideReason []string `json:"override_reason,omitempty"`
	RouteReason    string   `json:"route_reason,omitempty"`
}

// EphemeralCallDetail is the JSON payload of GET /api/ephemeral/calls/<id>.
type EphemeralCallDetail struct {
	EphemeralCallSummary
	SystemPrompt  *EphemeralCallBody `json:"system_prompt"`
	Prompt        *EphemeralCallBody `json:"prompt"`
	Output        *EphemeralCallBody `json:"output"`
	Error         *EphemeralCallBody `json:"error"`
	RouterVerdict *RouterVerdict     `json:"router_verdict,omitempty"`
}

// EphemeralCallLogSource is the narrow read-only view of wsagent.EphemeralCallLog
// consumed by the dashboard daemon (wsdashboard cannot import wsagent).
type EphemeralCallLogSource interface {
	List(session string) EphemeralCallList
	Get(id string) (EphemeralCallDetail, bool)
	Status() (rev uint64, on int, errCount int, wake <-chan struct{})
}

func (d *Daemon) ephemeralCallsOffered() bool {
	return d.ephemeralCalls != nil
}

// handleEphemeralCalls serves the read-only ephemeral call log routes:
//
//   - GET /api/ephemeral/calls[?session=<reply-id>]
//   - GET /api/ephemeral/calls/<id>
//
// Both routes are gated by localViewer(r) after the daemon's access guard: a
// non-local viewer (LAN token) receives 404 as if the routes did not exist.
func (d *Daemon) handleEphemeralCalls(w http.ResponseWriter, r *http.Request) {
	if d.ephemeralCalls == nil || !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == ephemeralCallsRoute {
		session := strings.TrimSpace(r.URL.Query().Get("session"))
		list := d.ephemeralCalls.List(session)
		if list.Calls == nil {
			list.Calls = []EphemeralCallSummary{}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, list)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, ephemeralCallsRoute+"/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	detail, ok := d.ephemeralCalls.Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}
