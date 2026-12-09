package wslock

import "strings"

// BreakawayPayloadNotice describes shell propagation on the target OS, without
// probing the filesystem or starting a process.
func BreakawayPayloadNotice(goos string, enabled bool, payload []string) string {
	if goos != "windows" || !enabled || len(payload) == 0 {
		return ""
	}
	exe := strings.ToLower(strings.ReplaceAll(payload[0], `\`, "/"))
	exe = exe[strings.LastIndex(exe, "/")+1:]
	switch exe {
	case "bash", "bash.exe", "sh", "sh.exe":
		return "wslock: job_breakaway enabled for this run; broken-away child helpers are outside JobObject Empty() accounting. MSYS2/Git Bash/Cygwin automatically passes CREATE_BREAKAWAY_FROM_JOB to child Windows processes, allowing the entire child tree to escape the Job Object and defeating ws/exec.stop tree termination and P-core affinity/EcoQoS control. Set job_breakaway: false in sys_lock_profile.json; opt in per-call with direct exe: only when needed."
	}
	return ""
}
