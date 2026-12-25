//go:build !windows && !darwin

package wsdashboard

func LaunchCandidate(exe, dir string) (string, error) { return LaunchExecutable(exe, dir) }
