//go:build !unix && !windows

package wstestutil

// processAlive has no liveness probe on this platform, so every PID counts as
// alive and the suite-home sweep falls back to its age rule.
func processAlive(int) bool { return true }
