package wsdashboard

// ProfileCall is one MCP tool call beside a heap capture. It holds only a
// registered tool name and sizes: no arguments, results, session keys or
// client text. EndUnixMS and RespBytes are set on completed calls only.
type ProfileCall struct {
	// ToolName is a registered tool's canonical name, or "unknown".
	ToolName    string `json:"tool_name"`
	StartUnixMS int64  `json:"start_unix_ms"`
	// ReqBytes is the length of the request's raw params.
	ReqBytes  int64 `json:"req_bytes"`
	EndUnixMS int64 `json:"end_unix_ms,omitempty"`
	// RespBytes sums the text and image data of the in-memory result; it is
	// not the encoded wire size.
	RespBytes int64 `json:"resp_bytes,omitempty"`
}

// ProfileCalls is a point-in-time copy of the MCP calls in flight and of the
// recent slow or large ones, both ordered by start time. An empty list does
// not prove that no call ran.
type ProfileCalls struct {
	InFlight  []ProfileCall `json:"in_flight"`
	Completed []ProfileCall `json:"completed"`
}
