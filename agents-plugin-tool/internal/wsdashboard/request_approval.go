package wsdashboard

import "encoding/json"

// ApprovalCard is the session-independent Owner queue projection. Facts is a
// JSON object produced by the capability adapter. It contains no request body,
// caller header values, query values or credentials.
type ApprovalCard struct {
	ID        string          `json:"approval_id"`
	Requester string          `json:"requester"`
	Label     string          `json:"label,omitempty"`
	Kind      string          `json:"kind"`
	Scope     string          `json:"scope"`
	Digest    string          `json:"digest"`
	Facts     json.RawMessage `json:"facts"`
}

// OwnerApprovalHost is reached only through trusted Owner routes. Agent
// decisions have a separate entry point bound to the authenticated caller.
type OwnerApprovalHost interface {
	PendingOwnerApprovals() []ApprovalCard
	DecideOwnerApproval(id string, approve bool) error
}

// CurlApprovalFacts is the redacted, daemon-derived description of one
// logical transfer. Target includes scheme, host, port and escaped path.
type CurlApprovalFacts struct {
	SlotID              string `json:"slot_id"`
	SlotName            string `json:"slot_name"`
	Generation          uint64 `json:"generation"`
	Method              string `json:"method"`
	Target              string `json:"target"`
	HasQuery            bool   `json:"has_query"`
	HasHeaders          bool   `json:"has_headers"`
	BodyBytes           int64  `json:"body_bytes"`
	FileBytes           int64  `json:"file_bytes"`
	MetadataUnavailable bool   `json:"metadata_unavailable,omitempty"`
}

// CurlApproval is the broker input. Current rechecks the exact pre-consumption
// binding, including delegation policy. It must capture only bounded metadata
// and the service, never a transfer, session, credential or prepared payload.
type CurlApproval struct {
	Facts     CurlApprovalFacts
	Digest    string
	Shared    bool
	Delegable bool
	Current   func() bool
}

// CurlApprovalResult is either a pending ID or a consumed one-transfer
// authorization. Release follows the final pin check or failed job admission.
type CurlApprovalResult struct {
	PendingID string
	Granted   func(slotID string) bool
	Release   func()
}
