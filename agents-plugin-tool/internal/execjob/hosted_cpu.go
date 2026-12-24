package execjob

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/cpubudget"
)

// monitorHostedCPU excludes controllers and launches outside the local tool path.
func monitorHostedCPU(req HostedLaunch) bool {
	return (req.Tool == "exec.shell" || req.Tool == "exec.run") &&
		req.Lock == nil && req.Probe == nil && (req.Origin == "" || req.Origin == OriginAgent)
}

// cpuAdvisoryLocked latches holder metadata independently of lock admission.
// The caller holds h.mu and snapshots only when the value changes.
func (h *Hosted) cpuAdvisoryLocked(j *hostedJob, advisory *cpubudget.Advisory) bool {
	if advisory == nil || advisory.CPUTime <= 0 || j.row.CPUAdvisory.CPUTime > 0 {
		return false
	}
	j.row.CPUAdvisory = *advisory
	return true
}

// CPUAdvisoryText renders persisted measurements using the recipient's eligibility.
func (row HostedJobRow) CPUAdvisoryText(lockedAvailable bool) string {
	if row.CPUAdvisory.CPUTime <= 0 {
		return ""
	}
	text := fmt.Sprintf("Observed %.1f CPU seconds.", row.CPUAdvisory.CPUTime.Seconds())
	if row.CPUAdvisory.Demoted {
		text += " Background priority was applied."
	} else {
		text += " Background priority was not applied."
	}
	if lockedAvailable {
		text += " If this is heavy local compute, prefer exec.locked."
	}
	return text
}
