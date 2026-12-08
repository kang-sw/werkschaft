package wslockremote

import "encoding/json"

const (
	ControlHello    = "hello"
	ControlStart    = "start"
	ControlState    = "state"
	ControlNotice   = "notice"
	ControlError    = "error"
	ControlOpen     = "open"
	ControlOpened   = "opened"
	ControlExit     = "exit"
	ControlCancel   = "cancel"
	ControlFence    = "fence"
	ControlFenced   = "fenced"
	ControlRun      = "run"
	ControlFinish   = "finish"
	ControlSnapshot = "snapshot"
)

// Control is the version-1 message envelope. JSON decoding deliberately ignores
// unknown fields and preserves unknown Type values for the caller to handle.
// Code holds a string for error messages and an integer for exit messages.
type Control struct {
	Type         string            `json:"type"`
	Version      int               `json:"version,omitempty"`
	Release      string            `json:"release,omitempty"`
	OS           string            `json:"os,omitempty"`
	Arch         string            `json:"arch,omitempty"`
	Features     []string          `json:"features,omitempty"`
	TimeoutSec   int               `json:"timeout_sec,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
	HasRsync     bool              `json:"has_rsync,omitempty"`
	Lane         string            `json:"lane,omitempty"`
	Domain       string            `json:"domain,omitempty"`
	ETA          string            `json:"eta,omitempty"`
	Priority     string            `json:"priority,omitempty"`
	Exclusive    bool              `json:"exclusive,omitempty"`
	JobBreakaway bool              `json:"job_breakaway,omitempty"`
	Capacity     int               `json:"capacity,omitempty"`
	Slot         int               `json:"slot,omitempty"`
	Slots        []int             `json:"slots,omitempty"`
	Project      string            `json:"project,omitempty"`
	WorktreeKey  string            `json:"worktree_key,omitempty"`
	RemoteRoot   string            `json:"remote_root,omitempty"`
	KeepaliveSec int               `json:"keepalive_sec,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Cwd          string            `json:"cwd,omitempty"`
	Shell        string            `json:"shell,omitempty"`
	Argv         []string          `json:"argv,omitempty"`
	StdinOpen    bool              `json:"stdin_open,omitempty"`
	Sync         []string          `json:"sync,omitempty"`
	Fetch        []string          `json:"fetch,omitempty"`
	Excludes     []string          `json:"excludes,omitempty"`
	Transport    string            `json:"transport,omitempty"`
	State        string            `json:"state,omitempty"`
	Position     int               `json:"position,omitempty"`
	Holder       json.RawMessage   `json:"holder,omitempty"`
	Lanes        json.RawMessage   `json:"lanes,omitempty"`
	Text         string            `json:"text,omitempty"`
	Code         any               `json:"code,omitempty"`
	Channel      uint32            `json:"channel,omitempty"`
	Kind         string            `json:"kind,omitempty"`
	Path         string            `json:"path,omitempty"`
	Signal       string            `json:"signal,omitempty"`
	Error        string            `json:"error,omitempty"`
	Attempt      string            `json:"attempt,omitempty"`
}
