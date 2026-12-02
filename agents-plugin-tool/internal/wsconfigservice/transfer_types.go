package wsconfigservice

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// TransferRecord is a raw stored leaf, never a resolved/default value.
// ID is computed by TransferRecordID; callers cannot grant authority with it.
type TransferRecord struct {
	ID        string            `json:"id"`
	Scope     wsconfig.Scope    `json:"scope"`
	Key       string            `json:"key"`
	Selectors map[string]string `json:"selectors,omitempty"`
	Value     json.RawMessage   `json:"value"`
}

type TransferDiagnostic struct {
	Code  string         `json:"code"`
	Key   string         `json:"key,omitempty"`
	Scope wsconfig.Scope `json:"scope,omitempty"`
}

// TransferBundle is transient. Config persistence never reads this format.
type TransferBundle struct {
	Records     []TransferRecord
	Diagnostics []TransferDiagnostic
}
