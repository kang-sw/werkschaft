//go:build !darwin && !windows

package wsdashboard

// LaunchExecutable keeps the content-addressed executable on other platforms.
func LaunchExecutable(exe, _ string) (string, error) {
	return exe, nil
}
