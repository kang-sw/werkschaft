package wsdashboard

import "github.com/kang-sw/devenv/internal/wspricing"

// Choices travel with the RAM-only history projection. IDs are opaque to
// viewers. The server resolves the slot again before reading the ledger.
type telemetrySlot struct {
	ID         string           `json:"id"`
	Harness    string           `json:"harness"`
	Label      string           `json:"label"`
	Historical bool             `json:"historical,omitempty"`
	Unified    bool             `json:"unified,omitempty"`
	Resets     map[string]int64 `json:"resets,omitempty"`
}

// GET /rail/usage/telemetry accepts startMs and endMs, a slot with preset,
// or a slot with reset=1 (AgY also supplies group and optionally allAgy=1).
// Bounds are half-open epoch milliseconds. A missing harness has zero usage.
type telemetryResponse struct {
	StartMs   int64                               `json:"startMs"`
	EndMs     int64                               `json:"endMs"`
	Pricing   wspricing.Metadata                  `json:"pricing"`
	Harnesses map[string]tokenMatrixRollingWindow `json:"harnesses"`
}
