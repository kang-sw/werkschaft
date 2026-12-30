package wsharnessupdate

import "time"

// InstallTimeout bounds one non-interactive vendor installer.
const InstallTimeout = 5 * time.Minute

// InstallPreview is host-specific manual guidance. Execution always rebuilds
// its own command from the harness name. The dashboard owns viewer permissions.
type InstallPreview struct {
	HostOS  string `json:"host_os"`
	Shell   string `json:"shell"`
	Command string `json:"command"`
}
