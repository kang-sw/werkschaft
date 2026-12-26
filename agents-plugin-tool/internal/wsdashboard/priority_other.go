//go:build !windows

package wsdashboard

// LiftProcessPriority is a Windows-only best-effort opt-out of inherited low
// priority and EcoQoS throttling. An inherited macOS task clamp cannot be
// lifted in process; macOS dashboards escape it by launching through a
// launchd ProcessType Interactive relay job. Other OSes need no action here.
func LiftProcessPriority() {}
