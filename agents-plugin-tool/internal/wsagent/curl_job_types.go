package wsagent

import (
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CurlJobRequest is internal to the authenticated dispatch path. Owner and
// OpenGen come from the bound conversation, never from tool arguments.
type CurlJobRequest struct {
	Owner   string
	OpenGen uint64
	Request wsdashboard.CurlRequest
	// Wait bounds only the RPC wait. Zero detaches immediately.
	Wait    time.Duration
	Prepare func(wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error)
	// Audit runs once at settlement for admitted transfers. Only sanitized
	// metadata may be recorded, even on failure.
	Audit func(CurlJobResult, wsdashboard.CurlAudit)
}

// CurlJobResult preserves the synchronous response fields while a job runs.
type CurlJobResult struct {
	wsdashboard.CurlResponse
	State      string `json:"state"`
	JobID      string `json:"curl_job_id,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// CurlJobMetadata is the complete list and stop projection.
type CurlJobMetadata struct {
	JobID      string `json:"curl_job_id"`
	State      string `json:"state"`
	Status     int    `json:"status,omitempty"`
	Bytes      int64  `json:"bytes"`
	DurationMS int64  `json:"duration_ms"`
}
