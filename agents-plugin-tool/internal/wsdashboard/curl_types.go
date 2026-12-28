package wsdashboard

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// CurlSession comes from the authenticated MCP connection. Recheck access
// before dispatch and before committing a download after a long transfer.
type CurlSession struct {
	Files     *wsfs.FileWriteSession
	Authorize func() error
	// Granted reports whether the bound session currently holds an explicit
	// grant for the immutable HTTP auth slot ID. It reads live state on every
	// call; a nil func, blank ID, or unavailable session means not granted.
	Granted func(slotID string) bool
	// ManagedAllowed checks live top-level lead authority even for shared slots.
	// A missing check permits only unmanaged requests.
	ManagedAllowed func() bool
	// RequestApproval is set only for a writable hosted child. Its presence
	// permits preparing a request for review and confers no slot access.
	RequestApproval func(CurlApproval) (CurlApprovalResult, error)
}

func (s CurlSession) managedAllowed() bool { return s.ManagedAllowed != nil && s.ManagedAllowed() }

// CurlTransfer pins the target and its credential binding before detachment.
// Check revalidates the pin without sending or reading a credential, and may
// run beside Run. Run performs the single transfer; a second call is refused.
// Its error matches context.DeadlineExceeded or context.Canceled when the
// request deadline or the caller ended it.
type CurlTransfer struct {
	// Preflight, when present, must succeed with an authorization before
	// admission. A pending result ends the call without creating a job. It runs
	// once and reads the request's files; Run sends exactly what it prepared.
	// Until it succeeds, and again after Release, Check and Run refuse.
	Preflight func(context.Context) (CurlApprovalResult, error)
	Check     func() error
	Run       func(context.Context) (CurlResponse, CurlAudit, error)
}

// CurlRequest contains only caller-supplied HTTP and media options.
type CurlRequest struct {
	URL               string            `json:"url,omitempty"`
	Domain            string            `json:"domain,omitempty"`
	Path              string            `json:"path,omitempty"`
	Method            string            `json:"method,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	Body              any               `json:"body,omitempty"`
	Files             []CurlFile        `json:"files,omitempty"`
	OutputPath        string            `json:"output_path,omitempty"`
	ExtractBase64Path string            `json:"extract_base64_path,omitempty"`
	TimeoutSec        float64           `json:"timeout_sec,omitempty"`
	// Slot names the stored HTTP auth slot (ID or name) when several match.
	Slot string `json:"slot,omitempty"`
}

type CurlFile struct {
	Path        string `json:"path"`
	As          string `json:"as"`
	Field       string `json:"field,omitempty"`
	MIME        string `json:"mime,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	// Raw uploads default to offset zero and the rest of the file. A present
	// zero length sends an empty body. Other modes reject either field.
	Offset *int64 `json:"offset,omitempty"`
	Length *int64 `json:"length,omitempty"`
}

// CurlUsage preserves the distinction between missing and zero-cost usage.
type CurlUsage struct {
	PromptTokens     *int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens *int64   `json:"completion_tokens,omitempty"`
	TotalTokens      *int64   `json:"total_tokens,omitempty"`
	Cost             *float64 `json:"cost,omitempty"`
}

type CurlResponse struct {
	Status          int               `json:"status"`
	StatusText      string            `json:"status_text"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body,omitempty"`
	Hint            string            `json:"hint,omitempty"`
	Truncated       bool              `json:"truncated"`
	Binary          bool              `json:"binary"`
	OutputPath      string            `json:"output_path,omitempty"`
	Bytes           int64             `json:"bytes"`
	DurationMS      int64             `json:"duration_ms"`
	ManagedProvider string            `json:"managed_provider,omitempty"`
	Usage           *CurlUsage        `json:"usage,omitempty"`
}

// CurlAudit holds scrubbed request metadata only. Body byte counts describe
// HTTP transfers, which can differ from the number of decoded bytes saved.
type CurlAudit struct {
	Method, Host, Path  string
	ReqBytes, RespBytes int64
}
