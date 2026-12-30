package wsdashboard

import "github.com/kang-sw/devenv/internal/wsharnessupdate"

type harnessInstallInfo struct {
	wsharnessupdate.InstallPreview
	CanRun bool `json:"can_run"`
}

// harnessInstallAttempt is a point-in-time copy for local viewers only.
// The installer owns its lifetime independently of any browser request.
type harnessInstallAttempt struct {
	Attempt   string `json:"attempt"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	ElapsedMS int64  `json:"elapsed_ms"`
	LogTail   string `json:"log_tail"`
}

type harnessInstallReply struct {
	InstallAttempt harnessInstallAttempt `json:"install_attempt"`
}
