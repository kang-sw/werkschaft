//go:build !darwin

package wsdashboard

// AcceptDashboardRelay is a no-op outside macOS: only darwin launches
// through the relay, so args are returned unchanged and no descriptor
// is touched.
func AcceptDashboardRelay(args []string) []string { return args }
