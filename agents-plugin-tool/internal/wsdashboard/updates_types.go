package wsdashboard

// HarnessUpdateSession is the affected session shown in the status and
// confirmation views. A runner session and its holder share one reply ID.
type HarnessUpdateSession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
}

// The dashboard must never close durable conversations or cascade through
// children on other backends. Pause rechecks the backend before stopping.
type harnessUpdateHost interface {
	HarnessUpdateDir() string
	HarnessUpdateSessions(name string) []HarnessUpdateSession
	PauseHarnessSession(name, id string) error
}

type updatesPayload struct {
	CheckedAt          int64           `json:"checked_at"`
	CheckError         string          `json:"check_error"`
	RemoteCheckEnabled bool            `json:"remote_check_enabled"`
	TTLSeconds         int             `json:"ttl_seconds"`
	Platform           string          `json:"platform"`
	Harnesses          []harnessUpdate `json:"harnesses"`
}

type harnessUpdate struct {
	Name            string                 `json:"name"`
	Label           string                 `json:"label"`
	Available       bool                   `json:"available"`
	Current         string                 `json:"current"`
	CurrentRaw      string                 `json:"current_raw"`
	Latest          string                 `json:"latest"`
	UpdateAvailable bool                   `json:"update_available"`
	RemoteCheck     string                 `json:"remote_check"`
	Channel         string                 `json:"channel"`
	CanAutoUpdate   bool                   `json:"can_auto_update"`
	Cmd             string                 `json:"cmd"`
	BinaryPath      string                 `json:"binary_path"`
	Sessions        []HarnessUpdateSession `json:"sessions"`
}

// Only server-side resolution can populate Argv. Cmd is display text.
type harnessInstall struct {
	Channel string
	Cmd     string
	Argv    []string
}
