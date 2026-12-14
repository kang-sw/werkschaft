package wssplash

import (
	"os"
	"runtime"
	"strings"
)

// GuardInput supplies platform, environment, and session probes for ShouldShow.
// Zero fields default to the current process's OS, environment, and session probe.
type GuardInput struct {
	GOOS               string
	Getenv             func(string) string
	DesktopStart       bool
	InteractiveSession func() bool
}

// GuardResult reports whether the standalone startup splash may be shown and,
// when suppressed, the machine-readable suppression reason.
type GuardResult struct {
	Allow  bool
	Reason string
}

// ShouldShow evaluates the suppression guard matrix in deterministic order.
func ShouldShow(in GuardInput) GuardResult {
	goos := in.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "windows" {
		return GuardResult{Allow: false, Reason: "unsupported_os"}
	}
	if in.DesktopStart {
		return GuardResult{Allow: false, Reason: "desktop_start"}
	}

	getenv := in.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}

	if isEnvExplicitTrue(getenv(EnvNoSplash)) {
		return GuardResult{Allow: false, Reason: "env_no_splash"}
	}
	if isEnvExplicitTrue(getenv(EnvStartProgress)) {
		return GuardResult{Allow: false, Reason: "desktop_progress"}
	}
	if isEnvTruthy(getenv(EnvDesktop)) {
		return GuardResult{Allow: false, Reason: "desktop_env"}
	}
	if isEnvTruthy(getenv("CI")) {
		return GuardResult{Allow: false, Reason: "ci"}
	}
	if strings.TrimSpace(getenv("SSH_CONNECTION")) != "" ||
		strings.TrimSpace(getenv("SSH_CLIENT")) != "" ||
		strings.TrimSpace(getenv("SSH_TTY")) != "" {
		return GuardResult{Allow: false, Reason: "ssh"}
	}

	interactive := in.InteractiveSession
	if interactive == nil {
		interactive = osInteractiveSession
	}
	if !interactive() {
		return GuardResult{Allow: false, Reason: "non_interactive_session"}
	}

	return GuardResult{Allow: true}
}

// InteractiveSessionProbes decomposes the interactive desktop check into
// session ID, window-station visibility, and thread-desktop input status so
// every fail-closed path (including a visible station during an inactive/secure
// desktop switch) is unit-testable on every OS.
type InteractiveSessionProbes struct {
	SessionID       func() (uint32, bool)
	StationVisible  func() (bool, bool)
	DesktopHasInput func() (bool, bool)
}

// evaluateInteractiveSession returns true only when all three probes succeed
// and confirm a non-zero session, a visible window station, and an active
// thread desktop receiving input. Any nil or failing probe fails closed.
func evaluateInteractiveSession(p InteractiveSessionProbes) bool {
	if p.SessionID == nil || p.StationVisible == nil || p.DesktopHasInput == nil {
		return false
	}
	sid, ok := p.SessionID()
	if !ok || sid == 0 {
		return false
	}
	visible, ok := p.StationVisible()
	if !ok || !visible {
		return false
	}
	hasInput, ok := p.DesktopHasInput()
	if !ok || !hasInput {
		return false
	}
	return true
}

func isEnvExplicitTrue(v string) bool {
	trimmed := strings.TrimSpace(v)
	return trimmed == "1" || strings.EqualFold(trimmed, "true")
}

func isEnvTruthy(v string) bool {
	trimmed := strings.TrimSpace(v)
	return trimmed != "" && trimmed != "0" && !strings.EqualFold(trimmed, "false")
}
